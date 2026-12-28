// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import ca.gureet.runnel.core.SignInStorage
import java.io.File
import java.nio.file.Files
import java.nio.file.StandardCopyOption.ATOMIC_MOVE
import javax.crypto.Cipher
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

internal fun interface SignInKey {
    fun get(): SecretKey
}

/** One atomic file containing the provider's fresh 96-bit IV, ciphertext and 128-bit GCM tag. */
internal class EncryptedFile(private val file: File, private val key: SignInKey) : SignInStorage {
    override suspend fun read(): ByteArray? = withContext(Dispatchers.IO) {
        if (!file.exists()) return@withContext null
        val bytes = file.readBytes()
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.DECRYPT_MODE, key.get(), GCMParameterSpec(128, bytes, 0, 12))
        cipher.doFinal(bytes, 12, bytes.size - 12)
    }

    override suspend fun replace(bytes: ByteArray) {
        withContext(Dispatchers.IO) {
            val cipher = Cipher.getInstance("AES/GCM/NoPadding")
            cipher.init(Cipher.ENCRYPT_MODE, key.get())
            check(cipher.iv.size == 12)
            val pending = File(file.parentFile, file.name + ".new")
            pending.outputStream().use {
                it.write(cipher.iv)
                it.write(cipher.doFinal(bytes))
                it.fd.sync()
            }
            Files.move(pending.toPath(), file.toPath(), ATOMIC_MOVE)
        }
    }
}
