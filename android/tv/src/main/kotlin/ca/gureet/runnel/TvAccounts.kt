// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.content.Context
import android.provider.Settings
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import ca.gureet.runnel.core.ClientIdentity
import ca.gureet.runnel.core.FileCopyStore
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
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext

/** What one process has of the server. It outlives the activity. */
internal class TvSession(val accounts: SignIns, val sync: LibrarySync) {
    /** What the server still has to hear of a playback does not end with its page. */
    val reports = Reports(CoroutineScope(SupervisorJob() + Dispatchers.Default))
}

/** A person's artwork goes with their copy. A reset empties the copy in place and keeps the images. */
private class ArtworkClearingStore(private val context: Context, private val copies: LocalCopyStore) :
    LocalCopyStore by copies {
    override suspend fun remove(userId: Long) = copies.remove(userId).also { clearArtwork(context) }
    override suspend fun removeAll() = copies.removeAll().also { clearArtwork(context) }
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
                clearArtwork(context)
                EncryptedFile(context.noBackupFilesDir.resolve("sign-ins"), AndroidKey).erase(AndroidKey::delete)
            }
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
            TvSession(accounts, sync)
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
