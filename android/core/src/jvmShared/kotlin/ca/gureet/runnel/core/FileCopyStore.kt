// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import androidx.sqlite.SQLiteDriver
import androidx.sqlite.driver.bundled.BundledSQLiteDriver
import java.io.File
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/**
 * Keeps one SQLite file per person in a directory (D107, 04-api.md, section 5): `user_<id>.db`.
 * It names files and hands out [LocalCopy] objects, nothing else — a token has no way in.
 */
class FileCopyStore(
    private val directory: File,
    private val driver: SQLiteDriver = BundledSQLiteDriver(),
    private val ioDispatcher: CoroutineDispatcher = Dispatchers.IO,
) : LocalCopyStore {

    constructor(path: String) : this(File(path))

    override suspend fun open(userId: Long): LocalCopy = withContext(ioDispatcher) {
        try {
            if (directory.exists()) {
                if (!directory.isDirectory) throw CopyStorageException(CopyStorageFailure.UNAVAILABLE)
            } else if (!directory.mkdirs() && !directory.isDirectory) {
                throw CopyStorageException(CopyStorageFailure.UNAVAILABLE)
            }
            LocalCopy(file(userId).path, userId, driver, ioDispatcher)
        } catch (e: CancellationException) {
            throw e
        } catch (e: CopyStorageException) {
            throw e
        } catch (e: Exception) {
            throw classifyCopyStorageFailure(e)
        }
    }

    override suspend fun exists(userId: Long): Boolean = withContext(ioDispatcher) {
        try {
            file(userId).exists()
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            throw classifyCopyStorageFailure(e)
        }
    }

    override suspend fun storedUserIds(): Set<Long> = withContext(ioDispatcher) {
        val entries = try {
            directory.listFiles()
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            null
        } ?: return@withContext emptySet()
        val ids = LinkedHashSet<Long>()
        for (entry in entries) {
            if (!entry.isFile) continue
            parseCopyUserId(entry.name)?.let(ids::add)
        }
        ids
    }

    override suspend fun remove(userId: Long): Boolean = withContext(ioDispatcher) {
        var allRemoved = true
        for (target in files(userId)) {
            val gone = try {
                !target.exists() || target.delete() || !target.exists()
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                false
            }
            if (!gone) allRemoved = false
        }
        allRemoved
    }

    override suspend fun removeAll(): Boolean {
        val users = storedUserIds().sorted()
        var allRemoved = true
        for (userId in users) {
            if (!remove(userId)) allRemoved = false
        }
        return allRemoved
    }

    private fun file(userId: Long): File = File(directory, "$PREFIX$userId$DB")

    private fun files(userId: Long): List<File> = listOf(
        file(userId),
        File(directory, "$PREFIX$userId$DB_WAL"),
        File(directory, "$PREFIX$userId$DB_SHM"),
        File(directory, "$PREFIX$userId$DB_JOURNAL"),
    )

    private fun parseCopyUserId(name: String): Long? {
        if (!name.startsWith(PREFIX)) return null
        val rest = name.removePrefix(PREFIX)
        val suffix = COPY_SUFFIXES.firstOrNull { rest.endsWith(it) } ?: return null
        return rest.removeSuffix(suffix).toLongOrNull()
    }

    private companion object {
        const val PREFIX = "user_"
        const val DB = ".db"
        const val DB_WAL = ".db-wal"
        const val DB_SHM = ".db-shm"
        const val DB_JOURNAL = ".db-journal"
        val COPY_SUFFIXES = listOf(DB_WAL, DB_SHM, DB_JOURNAL, DB)
    }
}
