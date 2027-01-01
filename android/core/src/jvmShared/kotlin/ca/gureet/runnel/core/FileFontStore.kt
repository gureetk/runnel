// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import java.io.File
import java.io.IOException
import java.io.OutputStream
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/**
 * A folder of fonts for each file, up to [capBytes] of them together. The one used longest ago goes
 * first. The player looks for fonts in one folder alone, so [own], the app's, goes into each.
 */
class FileFontStore(
    private val directory: File, private val own: () -> List<File> = { emptyList() },
    private val capBytes: Long = 256L * 1024 * 1024, private val io: CoroutineDispatcher = Dispatchers.IO,
) : FontStore {
    // It goes into a path, and part of it is the server's word.
    private fun place(key: String) = directory.resolve(key.map { if (it.isLetterOrDigit() && it.code < 128 || it == '-') it else '_' }.joinToString(""))

    override suspend fun folder(key: String): String? = withContext(io) {
        place(key).takeIf { it.isDirectory }?.also { it.setLastModified(System.currentTimeMillis()) }?.path
    }

    override suspend fun keep(key: String, names: List<String>,
        fetch: suspend (name: String, begin: () -> (ByteArray, Int) -> Unit) -> Unit): Boolean = withContext(io) {
        val part = directory.resolve("${place(key).name}.part")
        try {
            part.deleteRecursively()
            if (!part.mkdirs()) return@withContext false
            for (file in own()) file.copyTo(part.resolve(file.name), overwrite = true)
            for (name in names) {
                var out: OutputStream? = null
                try {
                    fetch(name) {
                        out?.close()
                        val to = part.resolve(name).outputStream().also { out = it }
                        ({ bytes, count -> to.write(bytes, 0, count) })
                    }
                } finally {
                    out?.close()
                }
            }
            makeRoom(part.walk().sumOf { it.length() })
            part.renameTo(place(key))
        } catch (_: IOException) {
            false
        } finally {
            part.deleteRecursively()
        }
    }

    private fun makeRoom(forBytes: Long) {
        val kept = directory.listFiles().orEmpty().filter { it.isDirectory && !it.name.endsWith(".part") }.sortedBy { it.lastModified() }
        val sizes = kept.associateWith { folder -> folder.walk().sumOf { it.length() } }
        var all = sizes.values.sum() + forBytes
        for (folder in kept) {
            if (all <= capBytes) return
            all -= sizes.getValue(folder)
            folder.deleteRecursively()
        }
    }
}
