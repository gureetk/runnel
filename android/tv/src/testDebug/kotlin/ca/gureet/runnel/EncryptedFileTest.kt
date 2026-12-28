// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import java.nio.file.Files
import javax.crypto.AEADBadTagException
import javax.crypto.KeyGenerator
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class EncryptedFileTest {
    @Test
    fun freshIvAndAuthenticatedContents() {
        val dir = Files.createTempDirectory("accounts").toFile()
        try {
            val key = KeyGenerator.getInstance("AES").generateKey()
            val file = dir.resolve("sign-ins")
            val store = EncryptedFile(file) { key }
            val bytes = "synthetic-token".encodeToByteArray()
            runBlocking {
                assertNull(store.read())
                store.replace(bytes)
                val first = file.readBytes()
                assertFalse(first.decodeToString().contains("synthetic-token"))
                store.replace(bytes)
                assertFalse(first.contentEquals(file.readBytes()))
                assertArrayEquals(bytes, store.read())
                file.writeBytes(first.apply { this[lastIndex] = (last().toInt() xor 1).toByte() })
            }
            assertThrows(AEADBadTagException::class.java) { runBlocking { store.read() } }
        } finally {
            dir.deleteRecursively()
        }
    }
}
