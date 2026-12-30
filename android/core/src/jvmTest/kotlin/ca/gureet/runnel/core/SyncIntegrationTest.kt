// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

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
import java.util.concurrent.TimeUnit
import kotlin.test.Test
import kotlin.test.assertEquals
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
import kotlinx.serialization.json.int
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

    // ---- the tiny videos the libraries serve ---------------------------------

    private var plantedCount = 0

    /** One tiny valid video, made once and remuxed with unique metadata under every invented name. */
    private fun makeSeedVideo(seed: File) {
        val output = seed.resolve("seed.mkv")
        runFfmpeg(
            listOf(
                "ffmpeg", "-y", "-loglevel", "error",
                "-f", "lavfi", "-i", "color=c=black:s=64x64:d=1",
                "-f", "lavfi", "-i", "anullsrc=r=48000:cl=mono",
                "-t", "1",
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

    private suspend fun snapshotOf(directory: File, userId: Long): CopySnapshot =
        FileCopyStore(directory).open(userId).use { it.snapshot() }

    private fun idOf(snapshot: CopySnapshot, title: String): Long =
        snapshot.items.first { it.card.title == title }.card.id

    /**
     * A copy built from nothing at `since` 0, the way a person's first sync makes one, in a
     * temporary folder that goes away when it has been read (5).
     */
    private suspend fun freshSnapshot(
        client: RunnelClient, address: String, token: String, userId: Long,
    ): CopySnapshot {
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
            return copy.snapshot()
        } finally {
            copy.close()
            directory.deleteRecursively()
        }
    }

    /**
     * What the engine keeps must be what a first sync from nothing makes: the same rows,
     * the same position in the feed, the same counts the server tells the person (4.1, 5).
     * `sync_total` is left out: it is only sent on a first page, so a copy carried on
     * names the total its first sync named (5).
     */
    private suspend fun assertMatchesFresh(
        client: RunnelClient, address: String, token: String, userId: Long, directory: File,
    ) {
        val maintained = snapshotOf(directory, userId)
        val fresh = freshSnapshot(client, address, token, userId)
        assertEquals(fresh.meta - "sync_total", maintained.meta - "sync_total", "the copy's meta")
        assertEquals(fresh.libraries, maintained.libraries, "the copy's libraries")
        assertEquals(fresh.items, maintained.items, "the copy's items")
        assertEquals(fresh.state, maintained.state, "the copy's watch state")
        assertEquals(fresh.list, maintained.list, "the copy's My list")
        assertEquals(fresh.prefs, maintained.prefs, "the copy's series prefs")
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
