// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import androidx.sqlite.SQLiteDriver
import androidx.sqlite.driver.bundled.BundledSQLiteDriver
import java.io.File

/**
 * Keeps one SQLite file per person in a directory (D107, 04-api.md, section 5): `user_<id>.db`.
 * It names files and hands out [LocalCopy] objects, nothing else — a token has no way in.
 */
class FileCopyStore(
    private val directory: File,
    private val driver: SQLiteDriver = BundledSQLiteDriver(),
) : LocalCopyStore {

    constructor(path: String) : this(File(path))

    override fun open(userId: Long): LocalCopy {
        directory.mkdirs()
        return LocalCopy(file(userId).path, userId, driver)
    }

    override fun exists(userId: Long): Boolean = file(userId).exists()

    override fun remove(userId: Long) {
        for (file in files(userId)) file.delete()
    }

    override fun removeAll() {
        val copies = directory
            .listFiles { file -> file.isFile && file.name.startsWith(PREFIX) && file.name.endsWith(DB) }
            ?.mapNotNull { file -> file.name.removePrefix(PREFIX).removeSuffix(DB).toLongOrNull() }
            ?: emptyList()
        for (userId in copies) remove(userId)
    }

    private fun file(userId: Long): File = File(directory, "$PREFIX$userId$DB")

    private fun files(userId: Long): List<File> = listOf(
        file(userId),
        File(directory, "$PREFIX$userId$DB_WAL"),
        File(directory, "$PREFIX$userId$DB_SHM"),
    )

    private companion object {
        const val PREFIX = "user_"
        const val DB = ".db"
        const val DB_WAL = ".db-wal"
        const val DB_SHM = ".db-shm"
    }
}
