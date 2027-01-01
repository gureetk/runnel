// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import java.io.File
import java.nio.file.Files
import kotlin.test.*
import kotlinx.coroutines.runBlocking

class FileFontStoreTest {
    private val directory = Files.createTempDirectory("fonts").toFile()
    private val own = directory.resolve("own.ttf").apply { writeText("own") }
    private val store = FileFontStore(directory.resolve("kept"), { listOf(own) }, capBytes = 250)

    @AfterTest fun clean() { directory.deleteRecursively() }

    private fun keep(key: String, size: Int = 50, broken: Boolean = false) = runBlocking {
        store.keep(key, listOf("4", "5")) { _, begin ->
            begin()(ByteArray(10), 10) // A first try that did not get to its end.
            val write = begin()
            write(ByteArray(size), size)
            if (broken) throw ApiError.NoAnswer()
        }
    }

    @Test
    fun aFolderIsThereWholeOrNotAtAll() = runBlocking {
        assertFailsWith<ApiError.NoAnswer> { keep("here-1-a", broken = true) }
        assertNull(store.folder("here-1-a"))
        assertTrue(keep("here-1-a"))
        val folder = File(assertNotNull(store.folder("here-1-a")))
        assertEquals(mapOf("own.ttf" to 3L, "4" to 50L, "5" to 50L), folder.listFiles()!!.associate { it.name to it.length() })
        assertEquals(listOf(folder.name), directory.resolve("kept").list()!!.toList())
        // A key is no path, whatever the server calls itself.
        assertTrue(keep("../../out-1-a"))
        assertEquals(directory.resolve("kept"), File(store.folder("../../out-1-a")!!).parentFile)
    }

    @Test
    fun theOneUsedLongestAgoMakesRoom() = runBlocking {
        assertTrue(keep("a"))
        assertTrue(keep("b"))
        for ((name, age) in listOf("a" to 90_000, "b" to 50_000)) directory.resolve("kept/$name").setLastModified(System.currentTimeMillis() - age)
        assertNotNull(store.folder("a"))
        val left = directory.resolve("kept/left.part").apply { mkdirs(); setLastModified(System.currentTimeMillis() - 7_200_000) }
        assertTrue(keep("c"))
        assertEquals(setOf("a", "c"), directory.resolve("kept").list()!!.toSet())
        assertFalse(left.exists())
    }
}
