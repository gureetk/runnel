// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import ca.gureet.runnel.core.SignInStorage
import java.io.File
import java.nio.file.Files
import java.nio.file.NoSuchFileException
import java.nio.file.StandardCopyOption.ATOMIC_MOVE
import javax.crypto.AEADBadTagException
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
    private val pending get() = File(file.parentFile, file.name + ".new")

    /** Confirmation is required. Never try to open the key we are discarding. */
    suspend fun erase(deleteKey: () -> Unit) = withContext(Dispatchers.IO) {
        Files.deleteIfExists(pending.toPath())
        Files.deleteIfExists(file.toPath())
        deleteKey()
    }

    override suspend fun read(): ByteArray? = withContext(Dispatchers.IO) {
        val bytes = try {
            Files.readAllBytes(file.toPath())
        } catch (_: NoSuchFileException) {
            return@withContext null
        }
        // Even an empty plaintext needs both the IV and the authentication tag.
        if (bytes.size < IV_BYTES + TAG_BITS / 8) return@withContext null
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.DECRYPT_MODE, key.get(), GCMParameterSpec(TAG_BITS, bytes, 0, IV_BYTES))
        try {
            cipher.doFinal(bytes, IV_BYTES, bytes.size - IV_BYTES)
        } catch (_: AEADBadTagException) {
            null
        }
    }

    override suspend fun replace(bytes: ByteArray) {
        withContext(Dispatchers.IO) {
            val cipher = Cipher.getInstance("AES/GCM/NoPadding")
            cipher.init(Cipher.ENCRYPT_MODE, key.get())
            check(cipher.iv.size == IV_BYTES)
            pending.outputStream().use {
                it.write(cipher.iv)
                it.write(cipher.doFinal(bytes))
                it.fd.sync()
            }
            Files.move(pending.toPath(), file.toPath(), ATOMIC_MOVE)
        }
    }

    private companion object {
        const val IV_BYTES = 12
        const val TAG_BITS = 128
    }
}
