// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.content.ContentValues
import android.content.Context
import android.graphics.Bitmap
import android.media.tv.TvContract
import android.media.tv.TvContract.WatchNextPrograms
import androidx.test.platform.app.InstrumentationRegistry
import ca.gureet.runnel.core.ApiError
import ca.gureet.runnel.core.SignOut
import coil3.ImageLoader
import coil3.SingletonImageLoader
import coil3.annotation.DelicateCoilApi
import coil3.asImage
import coil3.disk.DiskCache
import coil3.memory.MemoryCache
import com.sun.net.httpserver.HttpServer
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.InetSocketAddress
import java.security.Key
import java.security.KeyStoreSpi
import java.security.Provider
import java.security.SecureRandom
import java.security.Security
import java.security.cert.Certificate
import java.security.spec.AlgorithmParameterSpec
import java.util.Collections
import java.util.Date
import javax.crypto.KeyGenerator
import javax.crypto.KeyGeneratorSpi
import javax.crypto.SecretKey
import kotlinx.coroutines.runBlocking
import okio.Path.Companion.toOkioPath
import org.junit.After
import org.junit.Assert.*
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowContentResolver

/** The real stores of TvAccounts, over a stand-in for the Android Keystore and a loopback server. */
@OptIn(DelicateCoilApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class TvAccountsTest {
    private val context: Context = InstrumentationRegistry.getInstrumentation().targetContext
    private val artwork = context.cacheDir.resolve("artwork")
    @Volatile private var instance = "alpha"
    @Volatile private var revoked = false
    private lateinit var server: HttpServer
    private val address get() = "http://127.0.0.1:${server.address.port}"

    @Before
    fun start() {
        Security.addProvider(TestKeystore())
        SingletonImageLoader.reset()
        server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
        server.createContext("/api/v1/") { exchange ->
            exchange.use {
                val user = """{"id":1,"name":"Iris","is_admin":false}"""
                val (status, body) = when (it.requestURI.path.removePrefix("/api/v1/")) {
                    "server" -> 200 to """{"product":"runnel","name":"Juniper","version":"dev","instance_id":"$instance",
                        "epoch":"epoch-one","setup_done":true,"api":{"version":1,"revision":38,"features":["token_scope","pairing","changes","epoch"]}}"""
                    "auth/login" -> 200 to """{"user":$user,"token":"example1","scope":"playback"}"""
                    "auth/me" -> if (revoked) 401 to "{}" else 200 to """{"user":$user,"device":{"scope":"playback"}}"""
                    "auth/logout" -> 401 to "{}"
                    else -> 404 to "{}"
                }
                it.sendResponseHeaders(status, body.length.toLong())
                it.responseBody.write(body.encodeToByteArray())
            }
        }
        server.start()
    }

    @After
    fun stop() {
        runBlocking { TvAccounts.open(context, erase = true) }
        server.stop(0)
        SingletonImageLoader.reset()
        Security.removeProvider(TestKeystore.NAME)
    }

    private suspend fun signIn() = TvAccounts.open(context).also {
        it.accounts.connect(address)
        it.accounts.login("Iris", "example")
    }

    private fun DiskCache.put(key: String) {
        val editor = checkNotNull(openEditor(key))
        fileSystem.write(editor.metadata) { writeUtf8("synthetic") }
        fileSystem.write(editor.data) { writeUtf8("synthetic") }
        editor.commit()
    }

    private val memoryKey = MemoryCache.Key("poster")

    private fun cachePoster() {
        val loader = artworkLoader(context)
        loader.diskCache!!.put("poster")
        row.insert(WatchNextPrograms.CONTENT_URI, ContentValues().apply {
            put(WatchNextPrograms.COLUMN_INTERNAL_PROVIDER_ID, "alpha/1/7")
            put(WatchNextPrograms.COLUMN_LAST_ENGAGEMENT_TIME_UTC_MILLIS, 1L)
            put(WatchNextPrograms.COLUMN_INTERNAL_PROVIDER_FLAG1, 1)
        })
        loader.memoryCache!![memoryKey] =
            MemoryCache.Value(Bitmap.createBitmap(8, 8, Bitmap.Config.ARGB_8888).asImage())
        assertTrue(loader.diskCache!!.size > 0)
        assertNotNull(loader.memoryCache!![memoryKey])
    }

    private val row = TvHomeTest.Table().also { ShadowContentResolver.registerProviderInternal(TvContract.AUTHORITY, it) }

    /** What the TV's own home screen shows of Iris goes with the artwork. */
    private fun assertNoArtwork(after: String) {
        assertEquals("on the TV's home screen after $after", 0, row.rows.size)
        val loader = artworkLoader(context)
        assertEquals("on disk after $after", 0L, loader.diskCache!!.size)
        assertNull("on disk after $after", loader.diskCache!!.openSnapshot("poster"))
        assertNull("in memory after $after", loader.memoryCache!![memoryKey])
    }

    @Test
    fun artworkLeavesWithThePerson() = runBlocking {
        cachePoster()
        val accounts = signIn().accounts
        assertEquals("signing in keeps it", 1, accounts.read()!!.people.size)
        assertNotNull(artworkLoader(context).memoryCache!![memoryKey])
        assertEquals(SignOut.REVOKED, accounts.logout(1))
        assertNoArtwork("signing out")

        signIn()
        cachePoster()
        revoked = true
        try {
            accounts.select(1)
            fail("the token was revoked")
        } catch (_: ApiError.SignedOut) {
        }
        assertNoArtwork("a revoked token")
        revoked = false

        signIn()
        cachePoster()
        instance = "beta"
        accounts.connect(address)
        assertNoArtwork("another server at the address")

        signIn()
        cachePoster()
        accounts.disconnect()
        assertNoArtwork("leaving the server")
    }

    @Test
    fun eraseRemovesArtworkThatAnEarlierProcessLeft() = runBlocking {
        cachePoster()
        TvAccounts.open(context, erase = true)
        assertNoArtwork("erasing")

        // Nothing has loaded an image in this process, and the sign-ins were never opened.
        SingletonImageLoader.reset()
        val earlier = DiskCache.Builder().directory(artwork.toOkioPath()).build()
        earlier.put("poster")
        earlier.shutdown()
        TvAccounts.open(context, erase = true)
        assertNoArtwork("erasing in a new process")
    }

    @Test
    fun aCacheThatCannotBeClearedDoesNotStopTheSignOut() = runBlocking {
        val loader = artworkLoader(context)
        var tried = false
        SingletonImageLoader.setUnsafe(object : ImageLoader by loader {
            override val diskCache: DiskCache get() {
                tried = true
                throw IOException("synthetic")
            }
        })
        val accounts = signIn().accounts
        assertEquals(SignOut.REVOKED, accounts.logout(1))
        assertTrue(tried)
        assertTrue(accounts.read()!!.people.isEmpty())
    }
}

/** Robolectric has no Android Keystore. Only what TvAccounts asks of one is here. */
class TestKeystore : Provider(NAME, 1.0, "Test stand-in") {
    init {
        put("KeyStore.$NAME", Store::class.java.name)
        put("KeyGenerator.AES", Generator::class.java.name)
    }

    class Generator : KeyGeneratorSpi() {
        override fun engineInit(random: SecureRandom?) = Unit
        override fun engineInit(params: AlgorithmParameterSpec?, random: SecureRandom?) = Unit
        override fun engineInit(keysize: Int, random: SecureRandom?) = Unit
        override fun engineGenerateKey(): SecretKey =
            KeyGenerator.getInstance("AES", "SunJCE").generateKey().also { key = it }
    }

    class Store : KeyStoreSpi() {
        override fun engineGetKey(alias: String?, password: CharArray?): Key? = key
        override fun engineDeleteEntry(alias: String?) { key = null }
        override fun engineLoad(stream: InputStream?, password: CharArray?) = Unit
        override fun engineGetCertificateChain(alias: String?): Array<Certificate>? = null
        override fun engineGetCertificate(alias: String?): Certificate? = null
        override fun engineGetCreationDate(alias: String?): Date? = null
        override fun engineSetKeyEntry(alias: String?, key: Key?, password: CharArray?, chain: Array<Certificate>?) = Unit
        override fun engineSetKeyEntry(alias: String?, key: ByteArray?, chain: Array<Certificate>?) = Unit
        override fun engineSetCertificateEntry(alias: String?, cert: Certificate?) = Unit
        override fun engineAliases() = Collections.emptyEnumeration<String>()
        override fun engineContainsAlias(alias: String?) = key != null
        override fun engineSize() = if (key == null) 0 else 1
        override fun engineIsKeyEntry(alias: String?) = key != null
        override fun engineIsCertificateEntry(alias: String?) = false
        override fun engineGetCertificateAlias(cert: Certificate?): String? = null
        override fun engineStore(stream: OutputStream?, password: CharArray?) = Unit
    }

    companion object {
        const val NAME = "AndroidKeyStore"
        @Volatile private var key: SecretKey? = null
    }
}
