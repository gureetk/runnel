// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import androidx.sqlite.driver.bundled.BundledSQLiteDriver
import java.io.File
import java.io.IOException
import java.net.InetAddress
import java.net.ServerSocket
import java.net.URI
import java.net.http.HttpClient
import java.net.http.HttpRequest
import java.net.http.HttpResponse
import java.nio.file.Files
import java.time.Duration
import java.time.LocalDate
import java.time.ZoneId
import java.util.concurrent.TimeUnit
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertFalse
import kotlin.test.assertNotEquals
import kotlin.test.assertNotNull
import kotlin.test.assertTrue
import kotlin.test.fail
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.int
import kotlinx.serialization.json.long
import kotlinx.serialization.json.longOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assume.assumeNotNull

/** Answers of the calls a test makes itself: making a library, a person, a backup. */
@Serializable
private class MadeRoot(val id: Long, val path: String)

@Serializable
private class MadeLibrary(val id: Long, val name: String, val roots: List<MadeRoot> = emptyList())

@Serializable
private class MadeUser(val id: Long, val name: String)

@Serializable
private class MadeBackup(val path: String, val size: Long)

/** Sign-ins kept in memory: this test's device has no keystore. */
private class MemoryStorage : SignInStorage {
    var bytes: ByteArray? = null
    override suspend fun read() = bytes
    override suspend fun replace(bytes: ByteArray) { this.bytes = bytes }
}

/** A runnel binary serving one temporary data folder on one loopback port, across restarts. */
private class RunnelServer(private val binary: String, private val port: Int, private val data: File) {
    val address = "http://127.0.0.1:$port"
    var process: Process? = null
        private set

    private fun command(action: String): ProcessBuilder = ProcessBuilder(binary, action).apply {
        environment().apply {
            put("RUNNEL_LISTEN", "127.0.0.1:$port")
            put("RUNNEL_DATA", data.path)
            put("RUNNEL_NAME", "Orchid")
            put("RUNNEL_UPDATE_CHECK", "off")
            put("RUNNEL_NIGHTLY_BACKUP", "off")
        }
        redirectError(ProcessBuilder.Redirect.DISCARD)
    }

    fun start() {
        process = command("serve").redirectOutput(ProcessBuilder.Redirect.DISCARD).start()
    }

    /** The code the first run asks for, printed by the binary itself. */
    fun setupCode(): String {
        val made = command("setup-code").start()
        try {
            assertTrue(made.waitFor(10, TimeUnit.SECONDS) && made.exitValue() == 0, "runnel setup-code failed")
            return made.inputStream.bufferedReader().use { it.readText().trim() }
        } finally {
            made.destroy()
        }
    }

    /** SIGTERM, and a wait: a clean stop leaves the server at exit 0. */
    fun stopCleanly() {
        val running = assertNotNull(process)
        running.destroy()
        assertTrue(running.waitFor(15, TimeUnit.SECONDS), "the server did not stop in 15 seconds")
        assertEquals(0, running.exitValue(), "a clean stop should exit 0")
    }

    /** SIGKILL: the server has no say in how it goes. */
    fun kill() {
        val running = assertNotNull(process)
        running.destroyForcibly()
        assertTrue(running.waitFor(15, TimeUnit.SECONDS), "the server did not die in 15 seconds")
    }

    /** Whatever the state of the test, no runnel is left behind. */
    fun stop() {
        val running = process ?: return
        running.destroy()
        if (!running.waitFor(10, TimeUnit.SECONDS)) running.destroyForcibly().waitFor()
    }
}

/**
 * The engine against a live server (04-api.md, section 5): a first sync in small pages, a
 * change, a deletion, a clean restart, a killed server, an older database put back, and two
 * people on one device. After every scenario, the copy the engine keeps must be what a first
 * sync from nothing makes, and its counts must be what the server tells the person.
 *
 * Needs `RUNNEL_TEST_BINARY`, a runnel binary, and `ffmpeg` on PATH, which makes the tiny
 * videos the libraries serve. Without the binary the test skips.
 */
class SyncIntegrationTest {

    // Titles as the server reads them: the year in a folder's name is not part of the title.
    private val movieFiles = listOf(
        "Amber Clockwork (2020)/Amber Clockwork (2020).mkv",
        "Paper Comets (2021)/Paper Comets (2021).mkv",
        "Silver Lantern (2022)/Silver Lantern (2022).mkv",
    )
    private val showFiles = listOf(
        "Harbor Lantern (2021)/Season 01/Harbor Lantern - S01E01.mkv",
        "Harbor Lantern (2021)/Season 01/Harbor Lantern - S01E02.mkv",
        "Harbor Lantern (2021)/Season 02/Harbor Lantern - S02E01.mkv",
    )

    @Test
    fun aLiveServerKeepsEveryPersonInStep() {
        val found = System.getenv("RUNNEL_TEST_BINARY")
        assumeNotNull(found)
        runBlocking {
            val port = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).use { it.localPort }
            val media = Files.createTempDirectory("runnel-sync-media").toFile()
            val data = Files.createTempDirectory("runnel-sync-data").toFile()
            val copies = Files.createTempDirectory("runnel-sync-copies").toFile()
            val seed = Files.createTempDirectory("runnel-sync-seed").toFile()
            val server = RunnelServer(found!!, port, data)
            val client = RunnelClient(ClientIdentity("runnel-androidtv", "0.1.0", "android-tv"))
            try {
                makeSeedVideo(seed)
                val movies = File(media, "movies")
                val shows = File(media, "shows")
                plant(seed, movies, movieFiles)
                plant(seed, shows, showFiles)

                // The server, its first person and its two libraries (8.2).
                server.start()
                awaitReady(client, server)
                val code = server.setupCode()
                val admin = json.decodeFromString<SignIn>(
                    call("POST", server.address, "setup", 200, body =
                        """{"code":"$code","name":"Iris","password":"violet petals","device":{"id":"first"}}""")
                )
                assertTrue(admin.user.isAdmin)
                val adminToken = admin.token
                val films = json.decodeFromString<MadeLibrary>(
                    call("POST", server.address, "admin/libraries", 201, token = adminToken,
                        body = """{"name":"Films","kind":"movies","roots":["${movies.absolutePath}"]}""")
                )
                val showsLibrary = json.decodeFromString<MadeLibrary>(
                    call("POST", server.address, "admin/libraries", 201, token = adminToken,
                        body = """{"name":"Shows","kind":"shows","roots":["${shows.absolutePath}"]}""")
                )
                // A library's first scan starts at once; the counts prove it committed (8.2).
                awaitSettled(client, server.address, adminToken, mapOf("Films" to 3, "Shows" to 1))

                // One device: Iris signs in, and the engine keeps her copy in step.
                val store = FileCopyStore(copies)
                val accounts = SignIns.open(client, MemoryStorage(), "Sync Test", store)
                val sync = LibrarySync(client, accounts, store)
                accounts.connect(server.address)
                val iris = accounts.login("Iris", "violet petals")
                assertEquals(admin.user.id, iris.user.id)

                // 1. A first sync in small pages.
                val first = sync.sync(iris.user.id, limit = 2)
                assertTrue(first.pages > 1, "a first sync in pages of two took ${first.pages} pages")
                assertEquals(0, first.resets)
                assertTrue(first.state.completed)
                assertTrue(
                    first.state.itemCount >= 9,
                    "three films, a series, two seasons, three episodes: ${first.state.itemCount}",
                )
                val afterFirst = snapshotOf(copies, iris.user.id)
                val amber = idOf(afterFirst, "Amber Clockwork")
                val paper = idOf(afterFirst, "Paper Comets")
                val silver = idOf(afterFirst, "Silver Lantern")
                assertEquals(2020, afterFirst.items.first { it.card.id == amber }.card.year)
                val series = afterFirst.items.first { it.card.type == ItemType.SERIES }.card.id
                assertEquals("Harbor Lantern", afterFirst.items.first { it.card.id == series }.card.title)
                assertEquals(showsLibrary.id, afterFirst.items.first { it.card.id == series }.card.libraryId)
                assertMatchesFresh(client, server.address, adminToken, iris.user.id, copies)

                // 2. A change: watch state, My list, a series' tracks, and a fourth film in a
                //    second root of Films (so scenario 3 can remove that root and emit a real
                //    tombstone immediately, without waiting out the 30-day missing grace period).
                call("PUT", server.address, "items/$amber/played", 204, token = adminToken)
                call("PUT", server.address, "items/$amber/list", 204, token = adminToken)
                call("PUT", server.address, "items/$series/prefs", 204, token = adminToken,
                    body = """{"sub_mode":"on","sub_lang":"eng"}""")
                val moviesExtra = File(media, "movies-extra")
                plant(seed, moviesExtra, listOf("Velvet Harbor (2023)/Velvet Harbor (2023).mkv"))
                val withExtra = json.decodeFromString<MadeLibrary>(
                    call("PATCH", server.address, "admin/libraries/${films.id}", 200, token = adminToken,
                        body = """{"add_roots":["${moviesExtra.absolutePath}"]}""")
                )
                val extraRoot = withExtra.roots.single { it.path == moviesExtra.canonicalPath }
                awaitSettled(client, server.address, adminToken, mapOf("Films" to 4, "Shows" to 1))
                val second = sync.sync(iris.user.id, limit = 2)
                assertEquals(0, second.resets)
                val afterChange = snapshotOf(copies, iris.user.id)
                val velvet = afterChange.items.first { it.card.title == "Velvet Harbor" }
                assertEquals(ItemType.MOVIE, velvet.card.type)
                assertEquals(2023, velvet.card.year)
                assertTrue(afterChange.state.single { it.itemId == amber }.played)
                assertEquals(listOf(amber), afterChange.list.map { it.itemId })
                val prefs = afterChange.prefs.single()
                assertEquals(series, prefs.seriesId)
                assertEquals(SubMode.ON, prefs.subMode)
                assertEquals("eng", prefs.subLang)
                assertMatchesFresh(client, server.address, adminToken, iris.user.id, copies)

                // 3. A deletion: removing a root deletes its items and writes a tombstone at once
                //    (whereas deleting a file from disk keeps it as missing for 30 days, KeptFor),
                //    and the film is gone from the copy at the next sync (5).
                call("PATCH", server.address, "admin/libraries/${films.id}", 200, token = adminToken,
                    body = """{"remove_roots":[${extraRoot.id}]}""")
                call("DELETE", server.address, "items/$amber/list", 204, token = adminToken)
                call("DELETE", server.address, "items/$series/prefs", 204, token = adminToken)
                awaitSettled(client, server.address, adminToken, mapOf("Films" to 3, "Shows" to 1))
                val third = sync.sync(iris.user.id, limit = 2)
                assertEquals(0, third.resets)
                val afterDeletion = snapshotOf(copies, iris.user.id)
                assertTrue(afterDeletion.items.none { it.card.id == velvet.card.id }, "the deleted film is gone")
                assertTrue(afterDeletion.list.isEmpty())
                assertTrue(afterDeletion.prefs.isEmpty())
                assertMatchesFresh(client, server.address, adminToken, iris.user.id, copies)

                // 4. A clean restart: another epoch, the same run of the sequence, the copy
                //    kept (5).
                server.stopCleanly()
                server.start()
                awaitReady(client, server)
                accounts.connect(server.address)
                val keptEpoch = assertNotNull(sync.state(iris.user.id)).epoch
                val cleanEpoch = client.check(server.address).info.epoch
                assertTrue(cleanEpoch.isNotEmpty())
                assertNotEquals(keptEpoch, cleanEpoch, "a clean start names another epoch")
                call("PUT", server.address, "items/$amber/list", 204, token = adminToken)
                val fourth = sync.sync(iris.user.id, limit = 2)
                assertEquals(0, fourth.resets, "a clean restart keeps the copy")
                assertEquals(cleanEpoch, fourth.state.epoch)
                assertMatchesFresh(client, server.address, adminToken, iris.user.id, copies)

                // 5. A killed server: no clean stop, so the copy is built again (5).
                server.kill()
                server.start()
                awaitReady(client, server)
                accounts.connect(server.address)
                val fifth = sync.sync(iris.user.id, limit = 2)
                assertTrue(fifth.resets >= 1, "a server that did not stop cleanly makes the copy start again")
                assertMatchesFresh(client, server.address, adminToken, iris.user.id, copies)

                // 6. An older database put back (D60): the sequence goes back with it, the
                //    three changes after carry it past the copy's, and only the epoch can
                //    tell that what the copy holds was lost.
                val backup = json.decodeFromString<MadeBackup>(
                    call("POST", server.address, "admin/backup", 200, token = adminToken)
                )
                assertTrue(backup.size > 0)
                call("PUT", server.address, "items/$paper/list", 204, token = adminToken)
                call("PUT", server.address, "items/$silver/list", 204, token = adminToken)
                sync.sync(iris.user.id, limit = 2)
                val beforeRestore = assertNotNull(sync.state(iris.user.id))
                server.stopCleanly()
                // The way the server's own restore does it: over runnel.db, and the
                // write-ahead and shared-memory files go (docs/03-data-model.md, section 7).
                File(backup.path).copyTo(File(data, "runnel.db"), overwrite = true)
                File(data, "runnel.db-wal").delete()
                File(data, "runnel.db-shm").delete()
                server.start()
                awaitReady(client, server)
                accounts.connect(server.address)
                call("DELETE", server.address, "items/$amber/list", 204, token = adminToken)
                call("PUT", server.address, "items/$amber/list", 204, token = adminToken)
                call("DELETE", server.address, "items/$amber/list", 204, token = adminToken)
                call("PUT", server.address, "items/$amber/list", 204, token = adminToken)
                val sixth = sync.sync(iris.user.id, limit = 2)
                assertTrue(sixth.resets >= 1, "an older database put back makes the copy start again")
                assertTrue(
                    sixth.state.seq > beforeRestore.seq,
                    "the restored run carries the copy's sequence (${sixth.state.seq} > ${beforeRestore.seq})",
                )
                val rebuilt = snapshotOf(copies, iris.user.id)
                assertEquals(listOf(amber), rebuilt.list.map { it.itemId }, "the lost listings are not held")
                assertMatchesFresh(client, server.address, adminToken, iris.user.id, copies)

                // 7. Two people on one device: each copy holds only its person's libraries
                //    and only its person's watch state (5).
                val sage = json.decodeFromString<MadeUser>(
                    call("POST", server.address, "admin/users", 201, token = adminToken,
                        body = """{"name":"Sage","password":"cedar breeze","is_admin":false,
                            "libraries":[${films.id}]}""")
                )
                val sagePerson = accounts.login("Sage", "cedar breeze")
                assertEquals(sage.id, sagePerson.user.id)
                assertFalse(sagePerson.canAdminister)
                // Sage's other device asks the server for changes of its own.
                val sageSignIn = json.decodeFromString<SignIn>(
                    call("POST", server.address, "auth/login", 200, body =
                        """{"name":"Sage","password":"cedar breeze","device":{"id":"second"}}""")
                )
                call("PUT", server.address, "items/$paper/played", 204, token = sageSignIn.token)
                call("PUT", server.address, "items/$silver/list", 204, token = sageSignIn.token)
                sync.sync(iris.user.id, limit = 2)
                sync.sync(sage.id, limit = 2)
                val irisSnap = snapshotOf(copies, iris.user.id)
                val sageSnap = snapshotOf(copies, sage.id)
                assertEquals(listOf("Films", "Shows"), irisSnap.libraries.map { it.name })
                assertEquals(listOf(amber), irisSnap.state.map { it.itemId }, "Sage's watch state is not Iris's")
                assertEquals(listOf(amber), irisSnap.list.map { it.itemId }, "Sage's list is not Iris's")
                assertEquals(listOf("Films"), sageSnap.libraries.map { it.name }, "Sage sees the Films library only")
                assertTrue(sageSnap.items.all { it.card.libraryId == films.id })
                assertEquals(3, sageSnap.items.size, "the three films, and nothing of Shows")
                assertEquals(listOf(paper), sageSnap.state.map { it.itemId }, "Iris's watch state is not Sage's")
                assertEquals(listOf(silver), sageSnap.list.map { it.itemId }, "Iris's list is not Sage's")
                assertMatchesFresh(client, server.address, adminToken, iris.user.id, copies)
                assertMatchesFresh(client, server.address, sageSignIn.token, sage.id, copies)

                // Independent raw-SQLite check of Iris and Sage's stored rows and library seq values.
                val irisRaw = inspectRawCopy(copies, iris.user.id)
                assertEquals(listOf("Films", "Shows"), irisRaw.libraries.map { it.name })
                assertTrue(irisRaw.libraries.all { it.seq > 0L }, "every stored library has a positive seq")
                assertEquals(setOf("movies", "shows"), irisRaw.libraries.map { it.kind }.toSet())
                assertEquals(9, irisRaw.items.size)
                assertEquals(mapOf(amber to true), irisRaw.playedByItem)
                assertEquals(setOf(amber), irisRaw.listedItems)

                val sageRawInitial = inspectRawCopy(copies, sage.id)
                assertEquals(listOf("Films"), sageRawInitial.libraries.map { it.name })
                assertTrue(sageRawInitial.libraries.single().seq > 0L)
                assertEquals(setOf("Amber Clockwork", "Paper Comets", "Silver Lantern"), sageRawInitial.items.map { it.title }.toSet())
                assertEquals(mapOf(paper to true), sageRawInitial.playedByItem)
                assertEquals(setOf(silver), sageRawInitial.listedItems)

                // 8. Changing an existing person's library access on the real server (D99, 5):
                // 8a. Grant Shows to Sage and add personal data inside Shows.
                call("PATCH", server.address, "admin/users/${sage.id}", 200, token = adminToken,
                    body = """{"libraries":[${films.id},${showsLibrary.id}]}""")
                val sageGranted = sync.sync(sage.id, limit = 2)
                assertTrue(sageGranted.resets >= 1, "granting library access bumps access generation and resets feed")
                call("PUT", server.address, "items/$series/list", 204, token = sageSignIn.token)
                call("PUT", server.address, "items/$series/prefs", 204, token = sageSignIn.token,
                    body = """{"sub_mode":"off"}""")
                sync.sync(sage.id, limit = 2)
                val sageRawBoth = inspectRawCopy(copies, sage.id)
                assertEquals(listOf("Films", "Shows"), sageRawBoth.libraries.map { it.name })
                assertTrue(sageRawBoth.libraries.all { it.seq > 0L })
                assertEquals(9, sageRawBoth.items.size)
                assertEquals(setOf(silver, series), sageRawBoth.listedItems)
                assertEquals(mapOf(series to "off"), sageRawBoth.subModeBySeries)
                assertMatchesFresh(client, server.address, sageSignIn.token, sage.id, copies)

                // 8b. Revoke Shows from Sage -> Shows items, roots, and dependent personal rows vanish with zero orphans.
                call("PATCH", server.address, "admin/users/${sage.id}", 200, token = adminToken,
                    body = """{"libraries":[${films.id}]}""")
                val sageRevokedShows = sync.sync(sage.id, limit = 2)
                assertTrue(sageRevokedShows.resets >= 1, "revoking library access resets Sage's feed")
                val sageRawFilmsOnly = inspectRawCopy(copies, sage.id)
                assertEquals(listOf("Films"), sageRawFilmsOnly.libraries.map { it.name })
                assertTrue(sageRawFilmsOnly.items.all { it.libraryId == films.id })
                assertEquals(3, sageRawFilmsOnly.items.size)
                assertEquals(setOf(silver), sageRawFilmsOnly.listedItems)
                assertTrue(sageRawFilmsOnly.subModeBySeries.isEmpty(), "revoked series prefs must not survive")
                assertEquals(mapOf(paper to true), sageRawFilmsOnly.playedByItem)
                assertMatchesFresh(client, server.address, sageSignIn.token, sage.id, copies)

                // 8c. Revoke ALL libraries from Sage -> explicit empty library_ids clears every table cleanly.
                call("PATCH", server.address, "admin/users/${sage.id}", 200, token = adminToken,
                    body = """{"libraries":[]}""")
                sync.sync(sage.id, limit = 2)
                val sageRawEmpty = inspectRawCopy(copies, sage.id)
                assertTrue(sageRawEmpty.libraries.isEmpty())
                assertTrue(sageRawEmpty.items.isEmpty())
                assertTrue(sageRawEmpty.playedByItem.isEmpty())
                assertTrue(sageRawEmpty.listedItems.isEmpty())
                assertTrue(sageRawEmpty.subModeBySeries.isEmpty())
                assertEquals("", sageRawEmpty.meta["library_ids"])
                assertEquals("1", sageRawEmpty.meta["completed"])
                assertEquals("1", sageRawEmpty.meta["caught_up"])
                assertMatchesFresh(client, server.address, sageSignIn.token, sage.id, copies)

                // 8d. Restore Films access -> Films and Sage's Films personal data return cleanly.
                call("PATCH", server.address, "admin/users/${sage.id}", 200, token = adminToken,
                    body = """{"libraries":[${films.id}]}""")
                sync.sync(sage.id, limit = 2)
                val sageRawRestored = inspectRawCopy(copies, sage.id)
                assertEquals(listOf("Films"), sageRawRestored.libraries.map { it.name })
                assertEquals(3, sageRawRestored.items.size)
                assertEquals(mapOf(paper to true), sageRawRestored.playedByItem)
                assertEquals(setOf(silver), sageRawRestored.listedItems)
                assertMatchesFresh(client, server.address, sageSignIn.token, sage.id, copies)

                // Leaving takes the person's copy, and only theirs (5).
                assertTrue(File(copies, "user_${iris.user.id}.db").exists())
                assertEquals(SignOut.REVOKED, accounts.logout(iris.user.id))
                assertFalse(File(copies, "user_${iris.user.id}.db").exists())
                assertTrue(File(copies, "user_${sage.id}.db").exists())
                assertMatchesFresh(client, server.address, sageSignIn.token, sage.id, copies)
            } finally {
                client.close()
                server.stop()
                seed.deleteRecursively()
                media.deleteRecursively()
                data.deleteRecursively()
                copies.deleteRecursively()
            }
        }
    }

    @Test
    fun gridsPagesHomeRowsAndPicksMatchTheLiveServerForTwoPeople() {
        val binary = System.getenv("RUNNEL_TEST_BINARY")
        assumeNotNull(binary)
        runBlocking {
            val port = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).use { it.localPort }
            val temporary = Files.createTempDirectory("runnel-home").toFile()
            val seed = temporary.resolve("seed").apply { mkdirs() }
            val data = temporary.resolve("data").apply { mkdirs() }
            val copies = temporary.resolve("copies").apply { mkdirs() }
            val movies = temporary.resolve("movies")
            val shows = temporary.resolve("shows")
            val server = RunnelServer(binary!!, port, data)
            val client = RunnelClient(ClientIdentity("runnel-androidtv", "0.1.0", "android-tv"))
            try {
                makeSeedVideo(seed, seconds = 65)
                plant(seed, movies, movieFiles)
                plant(seed, shows, showFiles + listOf(
                    "Harbor Lantern (2021)/Season 01/Harbor Lantern - S01E03-E04.mkv",
                    "Harbor Lantern (2021)/Season 01/Harbor Lantern - 02.5.mkv",
                    "Long Crossing (2018)/Long Crossing - 001.mkv",
                    "Long Crossing (2018)/Long Crossing - 113-114.mkv",
                    "Copper Meadow (2022)/Season 01/Copper Meadow - S01E01.mkv",
                    "Copper Meadow (2022)/Season 01/Copper Meadow - S01E02.mkv",
                    "Copper Meadow (2022)/Season 00/Copper Meadow - S00E01.mkv",
                ))
                server.start()
                awaitReady(client, server)
                val admin = json.decodeFromString<SignIn>(call("POST", server.address, "setup", 200,
                    body = """{"code":"${server.setupCode()}","name":"Iris","password":"violet petals","device":{"id":"first"}}"""))
                val films = json.decodeFromString<MadeLibrary>(call("POST", server.address, "admin/libraries", 201,
                    token = admin.token, body = """{"name":"Films","kind":"movies","roots":["${movies.absolutePath}"]}"""))
                val showLibrary = json.decodeFromString<MadeLibrary>(call("POST", server.address, "admin/libraries", 201,
                    token = admin.token, body = """{"name":"Shows","kind":"shows","roots":["${shows.absolutePath}"]}"""))
                awaitSettled(client, server.address, admin.token, mapOf("Films" to 3, "Shows" to 3))
                // Seed provider fields offline before the first /changes, without a provider key.
                server.stopCleanly()
                BundledSQLiteDriver().open(data.resolve("runnel.db").path).use { db ->
                    db.prepare("INSERT INTO item_genres SELECT id, 'Drama' FROM items WHERE title IN ('Amber Clockwork','Paper Comets')").use { it.step() }
                    db.prepare("UPDATE items SET rating=8.5, release_date='2020-01-02' WHERE title='Amber Clockwork'").use { it.step() }
                    db.prepare("UPDATE items SET rating=9.0 WHERE title='Paper Comets'").use { it.step() }
                    // Let the server map the running count to a matched series' seasons on rescan.
                    db.prepare("""UPDATE items SET match_state='matched', season_counts='[[1,100],[2,24]]'
                        WHERE type='series' AND title='Long Crossing'""").use { it.step() }
                }
                server.start()
                awaitReady(client, server)
                val store = FileCopyStore(copies)
                val accounts = SignIns.open(client, MemoryStorage(), "Home Test", store)
                val sync = LibrarySync(client, accounts, store)
                val instance = accounts.connect(server.address).info.instanceId
                val iris = accounts.login("Iris", "violet petals")
                val userId = iris.user.id
                // A previous scan can already look idle. Wait for the startup walk to remap the file.
                await("the matched running count") {
                    sync.sync(userId, limit = 2)
                    snapshotOf(copies, userId).items.any { it.card.absolute == 113 && it.card.season == 2 }
                }
                val all = snapshotOf(copies, userId)
                fun film(title: String) = all.items.single { it.card.title == title }.card
                fun episode(series: String, season: Int, number: Int) = all.items.single {
                    it.card.seriesTitle == series && it.card.season == season && it.card.episode == number
                }.card
                val amber = film("Amber Clockwork")
                val paper = film("Paper Comets")
                val harborFirst = episode("Harbor Lantern", 1, 1)
                val harborNext = episode("Harbor Lantern", 1, 2)
                val copperFirst = episode("Copper Meadow", 1, 1)
                val copperNext = episode("Copper Meadow", 1, 2)
                val special = episode("Copper Meadow", 0, 1)
                // With no history, a numbered special would sort before the first regular episode.
                val copperSeries = film("Copper Meadow")
                val fresh = comparePage(sync, instance, server.address, userId, admin.token, copperSeries.id)
                assertFalse(fresh.episodes.single { it.id == special.id }.played)
                assertEquals(copperFirst.id, fresh.resume?.id)
                suspend fun started(card: ItemCard, token: String) {
                    call("POST", server.address, "progress", 204, token = token, body =
                        """{"session":"home-${card.id}","item_id":${card.id},"file_id":${assertNotNull(card.play).fileId},"position_ms":40000,"seq":1,"state":"paused","mode":"direct"}""")
                }
                call("PUT", server.address, "items/${harborFirst.id}/played", 204, token = admin.token)
                call("PUT", server.address, "items/${copperFirst.id}/played", 204, token = admin.token)
                call("PUT", server.address, "items/${special.id}/played", 204, token = admin.token)
                started(paper, admin.token)
                started(harborNext, admin.token)
                call("PUT", server.address, "items/${amber.id}/list", 204, token = admin.token)
                call("PUT", server.address, "items/${copperSeries.id}/list", 204, token = admin.token)
                sync.sync(userId, limit = 2)
                val cutoff = LocalDate.now().minusDays(30).atStartOfDay(ZoneId.systemDefault()).toInstant().toEpochMilli()
                suspend fun compare(id: Long, token: String): HomeRows {
                    val actual = sync.homeRows(id, instance, cutoff)
                    val response = json.decodeFromString<JsonObject>(call("GET", server.address, "home", 200, token = token))
                    for ((name, row) in listOf("continue" to actual.continuing, "next_up" to actual.nextUp,
                        "recent" to actual.recent, "list" to actual.listed)) {
                        val expected = response.getValue(name).jsonArray.map { it.jsonObject }
                        assertEquals(expected.map { it.getValue("id").jsonPrimitive.long }, row.map { it.card.id }, name)
                        for ((wire, card) in expected.zip(row)) {
                            assertEquals(wire.getValue("title").jsonPrimitive.content, card.card.title, name)
                            if (name == "recent") assertEquals(wire["new_episodes"]?.jsonPrimitive?.int, card.newEpisodes, name)
                            assertEquals(wire["listed_at"]?.jsonPrimitive?.longOrNull, card.listedAt, name)
                            val position = (wire["state"] as? JsonObject)?.get("position_ms")?.jsonPrimitive?.longOrNull ?: 0L
                            assertEquals(position, card.state?.positionMs ?: 0L, name)
                        }
                    }
                    return actual
                }
                val rows = compare(userId, admin.token)
                assertEquals(setOf(paper.id, harborNext.id), rows.continuing.map { it.card.id }.toSet())
                assertEquals(listOf(copperNext.id), rows.nextUp.map { it.card.id })
                assertEquals(2, rows.listed.size)
                assertEquals(3, rows.recent.single { it.card.id == copperSeries.id }.newEpisodes)
                // D56 excludes the library from Recent alone, not the other rows or picks.
                call("PATCH", server.address, "admin/libraries/${showLibrary.id}", 200, token = admin.token,
                    body = """{"new_on_home":false}""")
                sync.sync(userId, limit = 2)
                assertTrue(compare(userId, admin.token).recent.all { it.card.libraryId == films.id })

                suspend fun picks(id: Long, token: String): List<Long> {
                    sync.refreshPicks(id, instance)
                    val ids = mutableListOf<Long>()
                    for (skip in 0..7) {
                        val reply = json.decodeFromString<JsonObject>(call("GET", server.address, "home/pick?skip=$skip", 200, token = token))
                        val count = reply.getValue("count").jsonPrimitive.int
                        if (count == 0) break
                        ids.add(reply.getValue("pick").jsonObject.getValue("item").jsonObject.getValue("id").jsonPrimitive.long)
                        if (ids.size == count) break
                    }
                    assertTrue(ids.isNotEmpty())
                    assertEquals(ids, sync.homeRows(id, instance, cutoff).picks.map { it.card.id })
                    return ids
                }
                val irisPicks = picks(userId, admin.token)

                val sage = json.decodeFromString<MadeUser>(call("POST", server.address, "admin/users", 201, token = admin.token,
                    body = """{"name":"Sage","password":"cedar breeze","is_admin":false,"libraries":[${films.id}]}"""))
                accounts.login("Sage", "cedar breeze")
                val other = json.decodeFromString<SignIn>(call("POST", server.address, "auth/login", 200,
                    body = """{"name":"Sage","password":"cedar breeze","device":{"id":"second"}}"""))
                started(amber, other.token)
                call("PUT", server.address, "items/${paper.id}/list", 204, token = other.token)
                sync.sync(sage.id, limit = 2)
                val onlyFilms = compare(sage.id, other.token)
                assertEquals(listOf(amber.id), onlyFilms.continuing.map { it.card.id })
                assertEquals(listOf(paper.id), onlyFilms.listed.map { it.card.id })
                assertTrue(onlyFilms.nextUp.isEmpty())
                assertTrue(onlyFilms.recent.all { it.card.libraryId == films.id })
                val sagePicks = picks(sage.id, other.token)
                assertTrue(sync.homeRows(sage.id, instance, cutoff).picks.all { it.card.libraryId == films.id })
                assertEquals(irisPicks, sync.homeRows(userId, instance, cutoff).picks.map { it.card.id })

                call("PUT", server.address, "items/${amber.id}/played", 204, token = admin.token)
                call("PUT", server.address, "items/${copperNext.id}/played", 204, token = admin.token)
                sync.sync(userId)
                suspend fun compareGrid(id: Long, token: String, library: Long) {
                    val genres = if (library == films.id) listOf(null, "Drama", "Mystery") else listOf(null)
                    for (sort in LibrarySort.entries - LibrarySort.LISTED) for (genre in genres) for (unwatched in listOf(false, true)) {
                        val path = "items?library=$library&sort=${sort.name.lowercase()}" +
                            (genre?.let { "&genre=$it" } ?: "") + if (unwatched) "&played=false" else ""
                        val response = json.decodeFromString<JsonObject>(call("GET", server.address, path, 200, token = token))
                        val expected = response.getValue("items").jsonArray.map { it.jsonObject.getValue("id").jsonPrimitive.long }
                        val actual = sync.grid(id, instance, GridQuery(library, sort, genre, unwatched))
                        assertEquals(expected, actual.cards.map { it.card.id }, path)
                        assertEquals(response.getValue("total").jsonPrimitive.int, actual.total, path)
                        if (library == films.id) assertEquals(mapOf("Drama" to 2), actual.genres)
                    }
                }
                compareGrid(userId, admin.token, films.id)
                compareGrid(userId, admin.token, showLibrary.id)
                compareGrid(sage.id, other.token, films.id)
                // My list and the genres are of every library that the person may see.
                for ((id, token) in listOf(userId to admin.token, sage.id to other.token)) {
                    for (type in listOf(null, ItemType.MOVIE, ItemType.SERIES)) for (sort in listOf(LibrarySort.LISTED, LibrarySort.TITLE)) {
                        val path = "items?list=true&sort=${sort.name.lowercase()}" + (type?.let { "&type=${it.name.lowercase()}" } ?: "")
                        val response = json.decodeFromString<JsonObject>(call("GET", server.address, path, 200, token = token))
                        assertEquals(response.getValue("items").jsonArray.map { it.jsonObject.getValue("id").jsonPrimitive.long },
                            sync.grid(id, instance, GridQuery(sort = sort, listed = true, type = type)).cards.map { it.card.id }, path)
                    }
                    val response = json.decodeFromString<JsonObject>(call("GET", server.address, "genres", 200, token = token))
                    assertEquals(response.getValue("genres").jsonArray.associate {
                        it.jsonObject.getValue("name").jsonPrimitive.content to it.jsonObject.getValue("items").jsonPrimitive.int
                    }, sync.genres(id, instance).associate { it.name to it.items })
                }
                call("GET", server.address, "items?library=${showLibrary.id}", 404, token = other.token)
                assertEquals(GridPage(), sync.grid(sage.id, instance, GridQuery(showLibrary.id)))

                // Use a real paired token for both kinds of write. The separate admin sign-in
                // reads the result, so the comparison cannot be satisfied by a local edit.
                val pair = accounts.startPairing()
                call("POST", server.address, "auth/pair/approve", 204, body = """{"code":"${pair.code}"}""", token = admin.token)
                assertEquals(Scope.PLAYBACK, assertNotNull(accounts.poll(pair)).accept().scope)
                val harbor = film("Harbor Lantern")
                suspend fun page(id: Long) = comparePage(sync, instance, server.address, userId, admin.token, id)
                suspend fun write(id: Long, kind: ItemChange, value: Boolean) {
                    accounts.change(userId, instance, id, kind, value)
                    sync.sync(userId, limit = 2)
                }
                assertEquals(40_000L, page(paper.id).item.state?.positionMs)
                write(paper.id, ItemChange.LIST, true)
                assertNotNull(page(paper.id).item.listedAt)
                write(paper.id, ItemChange.LIST, false)
                assertEquals(null, page(paper.id).item.listedAt)
                write(paper.id, ItemChange.PLAYED, true)
                assertTrue(page(paper.id).played)
                write(paper.id, ItemChange.PLAYED, false)
                assertFalse(page(paper.id).played)
                val running = page(film("Long Crossing").id)
                assertTrue(running.absolute)
                val pairOfEpisodes = running.episodes.single { it.absolute == 113 }
                assertEquals(2, pairOfEpisodes.season)
                assertEquals(13, pairOfEpisodes.number)
                assertEquals(14, pairOfEpisodes.end)
                assertEquals(0, page(copperSeries.id).seasons.last().number)
                assertEquals(harborNext.id, page(harbor.id).resume?.id)
                write(harborNext.id, ItemChange.PLAYED, true)
                val next = page(harbor.id)
                assertEquals(4, next.resume?.end)
                val recap = next.episodes.single { it.number == null }
                assertEquals(2.5, recap.order)
                started(all.items.single { it.card.id == recap.id }.card, admin.token)
                sync.sync(userId)
                assertEquals(recap.id, page(harbor.id).resume?.id)
                write(recap.seasonId, ItemChange.PLAYED, true)
                assertEquals(2, page(harbor.id).resume?.season)
                write(recap.seasonId, ItemChange.PLAYED, false)
                assertTrue(page(harbor.id).seasons.first().episodes.none { it.played })
                write(harbor.id, ItemChange.LIST, true)
                assertNotNull(page(harbor.id).item.listedAt)
                write(harbor.id, ItemChange.PLAYED, true)
                assertTrue(page(harbor.id).played)
                assertEquals(harborFirst.id, page(harbor.id).resume?.id)
                write(harbor.id, ItemChange.PLAYED, false)
                assertTrue(page(harbor.id).episodes.none { it.played })
                assertEquals(null, sync.itemPage(sage.id, instance, harbor.id))
                call("GET", server.address, "items/${harbor.id}", 404, token = other.token)
                assertNotNull(comparePage(sync, instance, server.address, sage.id, other.token, paper.id).item.listedAt)
                assertEquals(null, sync.itemPage(userId, "another-instance", paper.id))

                server.stopCleanly()
                sync.close(userId)
                sync.close(sage.id)
                assertEquals(irisPicks, sync.homeRows(userId, instance, cutoff).picks.map { it.card.id })
                assertEquals(sagePicks, sync.homeRows(sage.id, instance, cutoff).picks.map { it.card.id })
                sync.close(userId)
                sync.close(sage.id)
            } finally {
                client.close()
                server.stop()
                temporary.deleteRecursively()
            }
        }
    }

    @Test
    fun detailsPeopleAndCollectionsComeFromTheLiveServerAndStayWithTheCopy() {
        val binary = System.getenv("RUNNEL_TEST_BINARY")
        assumeNotNull(binary)
        runBlocking {
            val port = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).use { it.localPort }
            val temporary = Files.createTempDirectory("runnel-details").toFile()
            val seed = temporary.resolve("seed").apply { mkdirs() }
            val data = temporary.resolve("data").apply { mkdirs() }
            val copies = temporary.resolve("copies").apply { mkdirs() }
            val movies = temporary.resolve("movies")
            val shows = temporary.resolve("shows")
            val server = RunnelServer(binary!!, port, data)
            val client = RunnelClient(ClientIdentity("runnel-androidtv", "0.1.0", "android-tv"))
            try {
                makeSeedVideo(seed, seconds = 2)
                plant(seed, movies, movieFiles + "Paper Comets (2021)/Paper Comets (2021) - Festival cut.mkv")
                plant(seed, shows, showFiles)
                movies.resolve("Amber Clockwork (2020)/Amber Clockwork (2020).en.forced.srt")
                    .writeText("1\n00:00:00,500 --> 00:00:01,000\nThe bell.\n")
                server.start()
                awaitReady(client, server)
                val admin = json.decodeFromString<SignIn>(call("POST", server.address, "setup", 200,
                    body = """{"code":"${server.setupCode()}","name":"Iris","password":"violet petals","device":{"id":"first"}}"""))
                val films = json.decodeFromString<MadeLibrary>(call("POST", server.address, "admin/libraries", 201,
                    token = admin.token, body = """{"name":"Films","kind":"movies","roots":["${movies.absolutePath}"]}"""))
                call("POST", server.address, "admin/libraries", 201, token = admin.token,
                    body = """{"name":"Shows","kind":"shows","roots":["${shows.absolutePath}"]}""")
                awaitSettled(client, server.address, admin.token, mapOf("Films" to 3, "Shows" to 1))
                // What a metadata provider would bring, without a key and without the network.
                server.stopCleanly()
                BundledSQLiteDriver().open(data.resolve("runnel.db").path).use { db ->
                    fun run(sql: String) = db.prepare(sql).use { it.step() }
                    run("""INSERT INTO items(id, library_id, type, title, sort_title, added_at, match_state, updated_seq)
                        VALUES (9001, ${films.id}, 'collection', 'Night Sky Collection', 'night sky collection', 1, 'matched', 1)""")
                    run("UPDATE items SET collection_id=9001 WHERE title IN ('Paper Comets', 'Silver Lantern', 'Amber Clockwork')")
                    run("UPDATE items SET release_date='2023-04-01' WHERE title='Amber Clockwork'")
                    run("""INSERT INTO people(id, provider, provider_id, name, department, image_key) VALUES
                        (501, 'tmdb', '1', 'Maren Ostrova', 'Acting', '0123456789abcdef0123456789abcdef'),
                        (502, 'tmdb', '2', 'Lise Varnholt', 'Directing', NULL)""")
                    run("""INSERT INTO credits(item_id, ord, person_id, kind, role, department, episodes)
                        SELECT id, 0, 501, 'cast', 'Ida', NULL, NULL FROM items WHERE title='Paper Comets' UNION ALL
                        SELECT id, 1, 502, 'crew', 'Writer', 'Writing', NULL FROM items WHERE title='Paper Comets' UNION ALL
                        SELECT id, 2, 502, 'crew', 'Director', 'Directing', NULL FROM items WHERE title='Paper Comets' UNION ALL
                        SELECT id, 0, 501, 'cast', 'Edda', NULL, 2 FROM items WHERE title='Harbor Lantern' AND type='series'""")
                }
                server.start()
                awaitReady(client, server)
                val store = FileCopyStore(copies)
                val accounts = SignIns.open(client, MemoryStorage(), "Details", store)
                val sync = LibrarySync(client, accounts, store)
                val instance = accounts.connect(server.address).info.instanceId
                val iris = accounts.login("Iris", "violet petals").user.id
                sync.sync(iris)
                val all = snapshotOf(copies, iris)
                val paper = idOf(all, "Paper Comets")
                val harbor = idOf(all, "Harbor Lantern")
                suspend fun page(id: Long) = assertNotNull(sync.itemPage(iris, instance, id))

                assertEquals(listOf(paper), page(paper).stale)
                sync.fetchDetail(iris, instance, paper)
                val film = page(paper)
                assertEquals(emptyList(), film.stale, "the detail's seq is its card's")
                val detail = assertNotNull(film.kept?.detail)
                val versions = detail.versions
                assertEquals(2, versions.size)
                assertEquals(film.item.card.play?.fileId, detail.version(null)?.files?.first()?.id)
                assertEquals(film.item.card.play?.versions, versions.size)
                val picture = assertNotNull(versions.first().files.single().video)
                assertEquals(listOf<Any>("h264", 64, 64), listOf(picture.codec, picture.width, picture.height))
                assertEquals("aac", versions.first().files.single().audio.single().codec)
                assertTrue(assertNotNull(versions.first().files.single().durationMs) in 1_500..2_500)
                assertEquals(listOf("Ida", "Director", "Writer"), detail.credits?.row?.map { it.role })
                assertEquals(listOf(240, 420), detail.credits?.cast?.single()?.image?.widths)
                sync.chooseVersion(iris, instance, paper, versions.last().files.single().id)

                // The films of the collection, in the server's order.
                val wire = json.decodeFromString<JsonObject>(call("GET", server.address, "items/9001", 200, token = admin.token))
                val collection = page(9001)
                assertEquals(wire.getValue("items").jsonArray.map { it.jsonObject.getValue("id").jsonPrimitive.long },
                    collection.films.map { it.card.id })
                assertEquals("Amber Clockwork", collection.films.last().card.title)
                assertEquals(9001L, film.collection?.card?.id)
                assertEquals(3, film.films.size)

                // A subtitle file beside the film has no index, and its own id.
                val amber = idOf(all, "Amber Clockwork")
                sync.fetchDetail(iris, instance, amber)
                val beside = assertNotNull(page(amber).kept?.detail).files.single().subtitles.single()
                assertEquals(null, beside.idx)
                assertNotNull(beside.externalId)
                assertEquals("eng", beside.lang)
                assertTrue(beside.forced)

                // A series' chips describe the episode that Play would start.
                val shown = page(harbor)
                assertEquals(listOf(harbor, assertNotNull(shown.resume).id), shown.stale)
                for (id in shown.stale) sync.fetchDetail(iris, instance, id)
                assertEquals(1, page(harbor).playing?.detail?.files?.size)
                assertEquals(2, page(harbor).kept?.detail?.credits?.cast?.single()?.episodes)

                sync.fetchPerson(iris, instance, 501)
                val person = assertNotNull(sync.person(iris, instance, 501))
                assertEquals("Maren Ostrova", person.name)
                assertEquals("Acting", person.department)
                assertEquals(setOf(paper to "Ida", harbor to "Edda"), person.titles.map { it.item.card.id to it.role }.toSet())
                assertEquals(2, person.titles.single { it.item.card.id == harbor }.episodes)
                assertEquals(404, assertFailsWith<ApiError.Http> { sync.fetchPerson(iris, instance, 777) }.status)
                assertEquals(404, assertFailsWith<ApiError.Http> { sync.fetchDetail(iris, instance, 777) }.status)

                // A search goes to the server and is drawn from the copy. Two letters match a title's start.
                suspend fun found(text: String) = sync.search(iris, instance, text).also { assertFalse(it.more || it.missing) }
                    .cards.map { it.card.title }
                assertEquals(listOf("Harbor Lantern", "Silver Lantern"), found("LANT").sorted())
                assertEquals(listOf("Silver Lantern"), found("si"))
                assertEquals(emptyList(), found("la"))
                assertEquals(emptyList(), found("xqz"))
                assertEquals(listOf("Amber Clockwork"), found("amber clock"))
                assertEquals(emptyList(), found("100% & _"))

                // My list in every library, as the server lists it.
                for (id in listOf(idOf(all, "Silver Lantern"), harbor, paper)) {
                    accounts.change(iris, instance, id, ItemChange.LIST, true)
                    delay(5)
                }
                sync.sync(iris)
                suspend fun listed(sort: LibrarySort = LibrarySort.LISTED, type: ItemType? = null) =
                    sync.grid(iris, instance, GridQuery(listed = true, sort = sort, type = type)).cards.map { it.card.id }
                suspend fun served(query: String) = json.decodeFromString<JsonObject>(
                    call("GET", server.address, "items?list=true$query", 200, token = admin.token)).getValue("items")
                    .jsonArray.map { it.jsonObject.getValue("id").jsonPrimitive.long }
                assertEquals(served(""), listed())
                assertEquals(3, listed().size)
                assertEquals(served("&sort=title"), listed(LibrarySort.TITLE))
                assertEquals(served("&type=movie"), listed(type = ItemType.MOVIE))
                assertEquals(listOf(harbor), listed(type = ItemType.SERIES))

                // A file that comes moves the film, and its details with it.
                plant(seed, movies, listOf("Silver Lantern (2022)/Silver Lantern (2022) - Long cut.mkv"))
                val silver = idOf(all, "Silver Lantern")
                sync.fetchDetail(iris, instance, silver)
                call("POST", server.address, "admin/scan", 202, token = admin.token, body = """{"library_id":${films.id}}""")
                await("the film's second version") {
                    sync.sync(iris)
                    page(silver).stale == listOf(silver)
                }
                await("its details") {
                    sync.sync(iris)
                    sync.fetchDetail(iris, instance, silver)
                    page(silver).kept?.detail?.versions?.size == 2
                }

                // The server goes away. What was kept is still there, with the choice made here.
                server.stopCleanly()
                sync.close(iris)
                assertNotNull(sync.state(iris, instance))
                assertFailsWith<ApiError.NoAnswer> { sync.fetchDetail(iris, instance, harbor) }
                val kept = assertNotNull(page(paper).kept)
                assertEquals("Festival cut", kept.detail?.version(kept.chosen)?.label)
                assertEquals("Maren Ostrova", sync.person(iris, instance, 501)?.name)
            } finally {
                client.close()
                server.stop()
                temporary.deleteRecursively()
            }
        }
    }

    private suspend fun comparePage(sync: LibrarySync, instance: String, address: String,
        user: Long, token: String, id: Long): ItemPage {
        fun get(path: String) = json.decodeFromString<JsonObject>(call("GET", address, path, 200, token = token))
        val wire = get("items/$id")
        val actual = assertNotNull(sync.itemPage(user, instance, id))
        assertEquals(json.decodeFromJsonElement<ItemCard>(wire), actual.item.card)
        assertEquals(wire["listed_at"]?.jsonPrimitive?.longOrNull, actual.item.listedAt)
        fun checkState(item: JsonObject, played: Boolean, position: Long) {
            val state = item.getValue("state").jsonObject
            assertEquals(state.getValue("played").jsonPrimitive.boolean, played)
            assertEquals(state.getValue("position_ms").jsonPrimitive.long, position)
        }
        if (actual.item.card.type != ItemType.SERIES) {
            checkState(wire, actual.played, actual.item.state?.positionMs ?: 0)
            return actual
        }
        val resume = wire.getValue("resume").jsonObject
        assertEquals(resume.getValue("id").jsonPrimitive.long, actual.resume?.id)
        assertEquals(resume.getValue("position_ms").jsonPrimitive.long, actual.resume?.positionMs)
        assertEquals(wire.getValue("numbering").jsonPrimitive.content == "absolute", actual.absolute)
        assertEquals(wire.getValue("counts").jsonObject.getValue("unplayed").jsonPrimitive.int, actual.unplayed)
        val seasons = wire.getValue("seasons").jsonArray.map { it.jsonObject }
        assertEquals(seasons.map { it.getValue("id").jsonPrimitive.long }, actual.seasons.map { it.id })
        for ((expected, season) in seasons.zip(actual.seasons)) {
            assertEquals(expected.getValue("season").jsonPrimitive.int, season.number)
            assertEquals(expected.getValue("counts").jsonObject.getValue("unplayed").jsonPrimitive.int, season.unplayed)
            val episodes = get("items?parent=${season.id}").getValue("items").jsonArray.map { it.jsonObject }
            assertEquals(episodes.map { it.getValue("id").jsonPrimitive.long }, season.episodes.map { it.id })
            for ((entry, episode) in episodes.zip(season.episodes)) {
                val card = json.decodeFromJsonElement<ItemCard>(entry)
                assertEquals(card.title, episode.title)
                assertEquals(card.episode, episode.number)
                assertEquals(card.episodeEnd, episode.end)
                assertEquals(card.absolute, episode.absolute)
                assertEquals(card.date, episode.date)
                assertEquals(card.runtimeMs, episode.runtimeMs)
                assertEquals(card.overview, episode.overview)
                assertEquals(card.images["thumb"], episode.thumb)
                assertEquals(card.available, episode.available)
                checkState(entry, episode.played, episode.positionMs)
            }
        }
        return actual
    }

    // ---- the tiny videos the libraries serve ---------------------------------

    private var plantedCount = 0

    /** One tiny valid video, made once and remuxed with unique metadata under every invented name. */
    private fun makeSeedVideo(seed: File, seconds: Int = 1) {
        val output = seed.resolve("seed.mkv")
        runFfmpeg(
            listOf(
                "ffmpeg", "-y", "-loglevel", "error",
                "-f", "lavfi", "-i", "color=c=black:s=64x64:d=$seconds",
                "-f", "lavfi", "-i", "anullsrc=r=48000:cl=mono",
                "-t", seconds.toString(),
                "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
                "-c:a", "aac", "-shortest", output.path,
            ),
            "ffmpeg could not make a tiny video",
        )
        assertTrue(output.isFile && output.length() > 0, "ffmpeg made no video")
    }

    private fun plant(seed: File, root: File, files: List<String>) {
        val from = seed.resolve("seed.mkv")
        val older = System.currentTimeMillis() - 60_000L
        for (path in files) {
            val to = root.resolve(path)
            to.parentFile.mkdirs()
            // Remux with unique metadata of varying length so each file has a distinct size and
            // fingerprint (avoiding move-detection matches on delete), and backdate mtime past
            // the scanner's being_written window.
            val tag = "$path ${"x".repeat(++plantedCount)}"
            runFfmpeg(
                listOf(
                    "ffmpeg", "-y", "-loglevel", "error",
                    "-i", from.path,
                    "-c", "copy",
                    "-metadata", "comment=$tag",
                    to.path,
                ),
                "ffmpeg could not remux $path",
            )
            assertTrue(to.isFile && to.length() > 0, "ffmpeg made no video for $path")
            assertTrue(to.setLastModified(older), "could not backdate $path")
        }
    }

    private fun runFfmpeg(command: List<String>, failure: String) {
        val made = try {
            ProcessBuilder(command).redirectErrorStream(true).start()
        } catch (e: IOException) {
            fail("ffmpeg is needed to make the tiny videos the sync tests serve: $e")
        }
        try {
            val printed = made.inputStream.bufferedReader().use { it.readText() }
            assertTrue(made.waitFor(60, TimeUnit.SECONDS), "ffmpeg did not finish in 60 seconds")
            assertEquals(0, made.exitValue(), "$failure:\n$printed")
        } finally {
            made.destroy()
        }
    }

    // ---- waiting on a live server ---------------------------------------------

    private suspend fun awaitReady(client: RunnelClient, server: RunnelServer): Server {
        var ready: Server? = null
        withTimeout(30_000) {
            while (ready == null) {
                val running = server.process
                assertTrue(running != null && running.isAlive, "the server died before it answered")
                try {
                    ready = client.check(server.address)
                } catch (_: ApiError.NoAnswer) {
                    delay(100)
                }
            }
        }
        return assertNotNull(ready)
    }

    private suspend fun await(what: String, timeoutMs: Long = 30_000, probe: suspend () -> Boolean) {
        val deadline = System.currentTimeMillis() + timeoutMs
        while (!probe()) {
            assertTrue(System.currentTimeMillis() < deadline, "timed out waiting for $what")
            delay(100)
        }
    }

    /**
     * Waits until every library's scan is idle with a last scan on each root, and every
     * count is what the files on disk now make: a count is only there once the build's
     * transaction has committed, so there is no race with the scan (8.2).
     */
    private suspend fun awaitSettled(
        client: RunnelClient, address: String, adminToken: String, want: Map<String, Int>,
    ) {
        val wanted = want.entries.joinToString { "${it.key} ${it.value}" }
        await("the scans of $wanted") {
            val reply = request("GET", address, "admin/libraries", token = adminToken)
            if (reply.status != 200) return@await false
            val libraries = json.decodeFromString<JsonObject>(reply.body)["libraries"]?.jsonArray
                ?: return@await false
            val idle = libraries.all { library ->
                val obj = library.jsonObject
                obj["scan"]!!.jsonObject["state"]!!.jsonPrimitive.content == "idle" &&
                    obj["roots"]!!.jsonArray.isNotEmpty() &&
                    obj["roots"]!!.jsonArray.all { root ->
                        val scan = root.jsonObject["last_scan"]
                        scan != null && scan !is JsonNull
                    }
            }
            if (!idle) return@await false
            val counted = client.libraries(client.check(address), adminToken)
            want.all { (name, items) -> counted.firstOrNull { it.name == name }?.items == items }
        }
    }

    // ---- what a copy holds, against a copy built from nothing ------------------

    private data class RawLibraryRow(
        val id: Long,
        val name: String,
        val kind: String,
        val newOnHome: Boolean,
        val seq: Long,
    )

    private data class RawItemRow(
        val id: Long,
        val type: String,
        val libraryId: Long,
        val title: String,
        val year: Int?,
        val seq: Long,
    )

    private data class RawCopyView(
        val meta: Map<String, String>,
        val libraries: List<RawLibraryRow>,
        val items: List<RawItemRow>,
        val playedByItem: Map<Long, Boolean>,
        val listedItems: Set<Long>,
        val subModeBySeries: Map<Long, String>,
    )

    /**
     * Reads stored SQLite rows directly through BundledSQLiteDriver, independent of
     * [LocalCopy.snapshot] and [LocalCopy.libraries], and checks that no dependent table holds
     * orphaned rows.
     */
    private fun inspectRawCopy(directory: File, userId: Long): RawCopyView {
        val dbPath = File(directory, "user_$userId.db").path
        BundledSQLiteDriver().open(dbPath).use { conn ->
            val meta = LinkedHashMap<String, String>()
            conn.prepare("SELECT key, value FROM copy_meta ORDER BY key").use { stmt ->
                while (stmt.step()) meta[stmt.getText(0)] = stmt.getText(1)
            }
            val libraries = ArrayList<RawLibraryRow>()
            conn.prepare("SELECT id, name, kind, new_on_home, seq FROM libraries ORDER BY id").use { stmt ->
                while (stmt.step()) {
                    libraries += RawLibraryRow(
                        id = stmt.getLong(0),
                        name = stmt.getText(1),
                        kind = stmt.getText(2),
                        newOnHome = stmt.getLong(3) != 0L,
                        seq = stmt.getLong(4),
                    )
                }
            }
            val items = ArrayList<RawItemRow>()
            conn.prepare("SELECT id, type, library_id, title, year, seq FROM items ORDER BY id").use { stmt ->
                while (stmt.step()) {
                    items += RawItemRow(
                        id = stmt.getLong(0),
                        type = stmt.getText(1),
                        libraryId = stmt.getLong(2),
                        title = stmt.getText(3),
                        year = if (stmt.isNull(4)) null else stmt.getLong(4).toInt(),
                        seq = stmt.getLong(5),
                    )
                }
            }
            val playedByItem = LinkedHashMap<Long, Boolean>()
            conn.prepare("SELECT item_id, played FROM item_state ORDER BY item_id").use { stmt ->
                while (stmt.step()) playedByItem[stmt.getLong(0)] = stmt.getLong(1) != 0L
            }
            val listedItems = LinkedHashSet<Long>()
            conn.prepare("SELECT item_id FROM item_list ORDER BY item_id").use { stmt ->
                while (stmt.step()) listedItems += stmt.getLong(0)
            }
            val subModeBySeries = LinkedHashMap<Long, String>()
            conn.prepare("SELECT series_id, sub_mode FROM series_prefs ORDER BY series_id").use { stmt ->
                while (stmt.step()) subModeBySeries[stmt.getLong(0)] = stmt.getText(1)
            }
            val orphanQueries = listOf(
                "library_roots" to "SELECT COUNT(*) FROM library_roots WHERE library_id NOT IN (SELECT id FROM libraries)",
                "items" to "SELECT COUNT(*) FROM items WHERE library_id NOT IN (SELECT id FROM libraries)",
                "item_genres" to "SELECT COUNT(*) FROM item_genres WHERE item_id NOT IN (SELECT id FROM items)",
                "item_images" to "SELECT COUNT(*) FROM item_images WHERE item_id NOT IN (SELECT id FROM items)",
                "item_state" to "SELECT COUNT(*) FROM item_state WHERE item_id NOT IN (SELECT id FROM items)",
                "item_list" to "SELECT COUNT(*) FROM item_list WHERE item_id NOT IN (SELECT id FROM items)",
                "series_prefs" to "SELECT COUNT(*) FROM series_prefs WHERE series_id NOT IN (SELECT id FROM items)",
                "item_details" to "SELECT COUNT(*) FROM item_details WHERE item_id NOT IN (SELECT id FROM items)",
                "version_choice" to "SELECT COUNT(*) FROM version_choice WHERE item_id NOT IN (SELECT id FROM items)",
            )
            for ((table, sql) in orphanQueries) {
                conn.prepare(sql).use { stmt ->
                    assertTrue(stmt.step())
                    assertEquals(0L, stmt.getLong(0), "unexpected orphaned rows in $table for user $userId")
                }
            }
            return RawCopyView(meta, libraries, items, playedByItem, listedItems, subModeBySeries)
        }
    }

    private suspend fun snapshotOf(directory: File, userId: Long): CopySnapshot =
        FileCopyStore(directory).open(userId).use { it.snapshot() }

    private fun idOf(snapshot: CopySnapshot, title: String): Long =
        snapshot.items.first { it.card.title == title }.card.id

    /**
     * A copy built from nothing at `since` 0, the way a person's first sync makes one, in a
     * temporary folder that goes away when it has been read (5).
     */
    private suspend fun freshCopy(
        client: RunnelClient, address: String, token: String, userId: Long,
    ): Pair<CopySnapshot, RawCopyView> {
        val directory = Files.createTempDirectory("runnel-fresh").toFile()
        val copy = FileCopyStore(directory).open(userId)
        try {
            val server = client.check(address)
            var since = 0L
            var epoch: String? = null
            while (true) {
                val page = client.changes(server, token, since, epoch, limit = 500)
                copy.applyPage(page)
                if (page.upto == page.latest) break
                since = page.upto
                epoch = page.epoch
            }
            val snapshot = copy.snapshot()
            copy.close()
            return snapshot to inspectRawCopy(directory, userId)
        } finally {
            copy.close()
            directory.deleteRecursively()
        }
    }

    /**
     * What the engine keeps must be what a first sync from nothing makes: the same rows,
     * stored library sequence values, feed position, and server-reported counts (4.1, 5), with
     * zero orphaned rows in any dependent table. `sync_total` is left out: it is only sent on
     * a first page, so a copy carried on names the total its first sync named (5).
     */
    private suspend fun assertMatchesFresh(
        client: RunnelClient, address: String, token: String, userId: Long, directory: File,
    ) {
        val maintained = snapshotOf(directory, userId)
        val maintainedRaw = inspectRawCopy(directory, userId)
        val (fresh, freshRaw) = freshCopy(client, address, token, userId)
        assertEquals(fresh.meta - "sync_total", maintained.meta - "sync_total", "the copy's meta")
        assertEquals(fresh.libraries, maintained.libraries, "the copy's libraries")
        assertEquals(freshRaw.libraries, maintainedRaw.libraries, "the copy's stored library rows including seq")
        assertEquals(fresh.items, maintained.items, "the copy's items")
        assertEquals(fresh.state, maintained.state, "the copy's watch state")
        assertEquals(fresh.list, maintained.list, "the copy's My list")
        assertEquals(fresh.prefs, maintained.prefs, "the copy's series prefs")
        assertEquals("1", maintainedRaw.meta["completed"])
        assertEquals("1", maintainedRaw.meta["caught_up"])
        assertEquals("0", maintainedRaw.meta["needs_reconcile"])
        assertEquals(
            maintainedRaw.libraries.map { it.id }.sorted().joinToString(","),
            maintainedRaw.meta["library_ids"],
            "authoritative library_ids metadata",
        )
        val counted = client.libraries(client.check(address), token).sortedBy { it.id }
        assertEquals(
            counted.map { listOf(it.id, it.name, it.kind, it.items, it.unplayed) },
            maintained.libraries.sortedBy { it.id }
                .map { listOf(it.id, it.name, it.kind, it.items, it.unplayed) },
            "the copy's libraries against what the server tells the person",
        )
    }

    // ---- the calls the client does not make itself -----------------------------

    private class Reply(val status: Int, val body: String)

    private val http: HttpClient = HttpClient.newBuilder()
        .connectTimeout(Duration.ofSeconds(5))
        .followRedirects(HttpClient.Redirect.NEVER)
        .build()

    private fun request(
        method: String, address: String, path: String, body: String? = null, token: String? = null,
    ): Reply {
        val publisher = if (body != null) {
            HttpRequest.BodyPublishers.ofString(body)
        } else {
            HttpRequest.BodyPublishers.noBody()
        }
        val builder = HttpRequest.newBuilder(URI("$address/api/v1/$path"))
            .timeout(Duration.ofSeconds(30))
            .method(method, publisher)
        if (body != null) builder.header("Content-Type", "application/json")
        if (token != null) builder.header("Authorization", "Bearer $token")
        val response = http.send(builder.build(), HttpResponse.BodyHandlers.ofString())
        return Reply(response.statusCode(), response.body())
    }

    private fun call(
        method: String, address: String, path: String, want: Int, body: String? = null, token: String? = null,
    ): String {
        val reply = request(method, address, path, body, token)
        assertEquals(want, reply.status, "$method /api/v1/$path answered ${reply.status}: ${reply.body.take(200)}")
        return reply.body
    }
}
