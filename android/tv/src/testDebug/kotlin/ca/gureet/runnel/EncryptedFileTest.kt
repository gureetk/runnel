// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import ca.gureet.runnel.core.ClientIdentity
import ca.gureet.runnel.core.RunnelClient
import ca.gureet.runnel.core.SignInStorageUnavailable
import ca.gureet.runnel.core.SignIns
import java.nio.file.Files
import java.security.KeyStoreException
import javax.crypto.KeyGenerator
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class EncryptedFileTest {
    @Test
    fun resetRemovesBothFilesAndTheKeyEvenWhenItCannotBeOpened() {
        val dir = Files.createTempDirectory("accounts").toFile()
        try {
            val file = dir.resolve("sign-ins")
            file.writeText("unreadable")
            dir.resolve("sign-ins.new").writeText("incomplete")
            var deleted = false
            val store = EncryptedFile(file) { error("cannot open key") }
            runBlocking { store.erase { deleted = true } }
            assertTrue(deleted)
            assertTrue(dir.list()!!.isEmpty())
        } finally {
            dir.deleteRecursively()
        }
    }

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
            assertNull(runBlocking { store.read() })
        } finally {
            dir.deleteRecursively()
        }
    }

    @Test
    fun truncatedFileAndWrongKeyAreReplacedButATemporaryKeyFailureKeepsTheFile() {
        val dir = Files.createTempDirectory("accounts").toFile()
        val client = RunnelClient(ClientIdentity("runnel-androidtv", "1.2.3", "android-tv"))
        try {
            val file = dir.resolve("sign-ins")
            val generator = KeyGenerator.getInstance("AES")
            val key = generator.generateKey()
            val store = EncryptedFile(file) { key }
            file.writeBytes(ByteArray(5))
            runBlocking {
                assertNull(SignIns.open(client, store, "TV").read())
                val original = requireNotNull(store.read())
                val ciphertext = file.readBytes()
                val unavailable = EncryptedFile(file) { throw KeyStoreException("temporary failure") }
                assertThrows(SignInStorageUnavailable::class.java) {
                    runBlocking { SignIns.open(client, unavailable, "TV") }
                }
                assertArrayEquals(ciphertext, file.readBytes())
                assertArrayEquals(original, store.read())

                val otherKey = generator.generateKey()
                val changed = EncryptedFile(file) { otherKey }
                assertNull(SignIns.open(client, changed, "TV").read())
                val replacement = requireNotNull(changed.read())
                assertFalse(original.contentEquals(replacement))
                assertNull(store.read())
                assertNull(SignIns.open(client, changed, "TV").read())
                assertArrayEquals(replacement, changed.read())
            }
        } finally {
            client.close()
            dir.deleteRecursively()
        }
    }
}
