// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.content.Context
import android.provider.Settings
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import ca.gureet.runnel.core.ClientIdentity
import ca.gureet.runnel.core.RunnelClient
import ca.gureet.runnel.core.SignIns
import java.security.KeyStore
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext

/** Shared by discovery and sign-in. Accessing the gallery does not open storage. */
internal object TvAccounts {
    val client = RunnelClient(ClientIdentity("runnel-androidtv", BuildConfig.VERSION_NAME, "android-tv"))
    private val lock = Mutex()
    private var accounts: SignIns? = null

    suspend fun open(context: Context, erase: Boolean = false): SignIns = lock.withLock {
        if (erase) {
            accounts = null
            EncryptedFile(context.noBackupFilesDir.resolve("sign-ins"), AndroidKey).erase(AndroidKey::delete)
        }
        accounts ?: withContext(Dispatchers.IO) {
            val name = Settings.Global.getString(context.contentResolver, Settings.Global.DEVICE_NAME)
            val file = context.noBackupFilesDir.resolve("sign-ins")
            SignIns.open(client, EncryptedFile(file, AndroidKey), name.orEmpty().ifBlank { "Android TV" })
        }.also { accounts = it }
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
