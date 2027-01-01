// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.content.Context
import android.provider.Settings
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import ca.gureet.runnel.core.ClientIdentity
import ca.gureet.runnel.core.FileCopyStore
import ca.gureet.runnel.core.FileFontStore
import ca.gureet.runnel.core.FontStore
import ca.gureet.runnel.core.Fonts
import ca.gureet.runnel.core.LibrarySync
import ca.gureet.runnel.core.LocalCopyStore
import ca.gureet.runnel.core.Reports
import ca.gureet.runnel.core.RunnelClient
import ca.gureet.runnel.core.SignIns
import java.security.KeyStore
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext

/** What one process has of the server. It outlives the activity. */
internal class TvSession(val accounts: SignIns, val sync: LibrarySync, fonts: FontStore? = null) {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    /** What the server still has to hear of a playback does not end with its page. */
    val reports = Reports(scope)
    val fonts = fonts?.let { Fonts(it, scope) }

    /** Whose Home or player was opened last. The TV's own home screen is theirs. This and the next two are for the main thread only. */
    var inApp: Long? = null
    /** What is on its way to that screen. */
    var telling: Job? = null
    /** What is still asked of the server since the app was left. */
    var leaving: Job? = null

    /** Work that is finished even when the app is left. */
    fun finish(work: suspend () -> Unit) = scope.launch { work() }

    /** Nobody is signed in any more, and nothing is to be told of them. */
    fun end() = scope.cancel()
}

// Android may take it away when it needs the room. It is fetched again then.
private fun fontsDir(context: Context) = context.cacheDir.resolve("fonts")

private suspend fun clearKept(context: Context, person: Long? = null) {
    clearArtwork(context)
    WatchNextRow.clear(context, person)
    withContext(Dispatchers.IO) { fontsDir(context).deleteRecursively() }
}

/** A person's artwork goes with their copy, and so do the fonts and what the TV's own home screen shows. A reset empties the copy in place and keeps them. */
private class ArtworkClearingStore(private val context: Context, private val copies: LocalCopyStore) :
    LocalCopyStore by copies {
    override suspend fun remove(userId: Long) = copies.remove(userId).also { clearKept(context, userId) }
    override suspend fun removeAll() = copies.removeAll().also { clearKept(context) }
}

/** Shared by discovery and sign-in. Accessing the gallery does not open storage. */
internal object TvAccounts {
    val client = RunnelClient(ClientIdentity("runnel-androidtv", BuildConfig.VERSION_NAME, "android-tv"))
    private val lock = Mutex()
    private var session: TvSession? = null

    suspend fun open(context: Context, erase: Boolean = false): TvSession = lock.withLock {
        if (erase) {
            session?.sync?.removeAll()
            withContext(Dispatchers.IO) {
                val copiesDir = context.noBackupFilesDir.resolve("copies")
                FileCopyStore(copiesDir.path).removeAll()
                copiesDir.deleteRecursively()
                clearKept(context)
                EncryptedFile(context.noBackupFilesDir.resolve("sign-ins"), AndroidKey).erase(AndroidKey::delete)
            }
            session?.end()
            session = null
        }
        session ?: withContext(Dispatchers.IO) {
            val copiesDir = context.noBackupFilesDir.resolve("copies")
            val name = Settings.Global.getString(context.contentResolver, Settings.Global.DEVICE_NAME)
            val file = context.noBackupFilesDir.resolve("sign-ins")
            val store = ArtworkClearingStore(context, FileCopyStore(copiesDir.path))
            val accounts = SignIns.open(
                client,
                EncryptedFile(file, AndroidKey),
                name.orEmpty().ifBlank { "Android TV" },
                store,
            )
            val sync = LibrarySync(client, accounts, store)
            sync.reconcile()
            TvSession(accounts, sync, FileFontStore(fontsDir(context), { listOf(ownFont(context)) }))
        }.also { session = it }
    }
}

private object AndroidKey : SignInKey {
    private const val ALIAS = "runnel-sign-ins"

    fun delete() {
        KeyStore.getInstance("AndroidKeyStore").apply { load(null) }.deleteEntry(ALIAS)
    }

    override fun get(): SecretKey {
        val store = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        (store.getKey(ALIAS, null) as? SecretKey)?.let { return it }
        val generator = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")
        val purposes = KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT
        generator.init(
            KeyGenParameterSpec.Builder(ALIAS, purposes)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256)
                .build()
        )
        return generator.generateKey()
    }
}
