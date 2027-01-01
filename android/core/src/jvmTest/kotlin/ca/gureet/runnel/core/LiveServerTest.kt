// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import java.io.File
import java.io.IOException
import java.net.URI
import java.net.http.HttpClient
import java.net.http.HttpRequest
import java.net.http.HttpResponse
import java.time.Duration
import java.util.concurrent.TimeUnit
import kotlin.test.assertEquals
import kotlin.test.assertNotNull
import kotlin.test.assertTrue
import kotlin.test.fail
import kotlinx.coroutines.delay
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive

/** Answers of the calls a test makes itself: making a library, a person, a backup. */
@Serializable
internal class MadeRoot(val id: Long, val path: String)

@Serializable
internal class MadeLibrary(val id: Long, val name: String, val roots: List<MadeRoot> = emptyList())

@Serializable
internal class MadeUser(val id: Long, val name: String)

@Serializable
internal class MadeBackup(val path: String, val size: Long)

/** Sign-ins kept in memory: this test's device has no keystore. */
internal class MemoryStorage : SignInStorage {
    var bytes: ByteArray? = null
    override suspend fun read() = bytes
    override suspend fun replace(bytes: ByteArray) { this.bytes = bytes }
}

/** A runnel binary serving one temporary data folder on one loopback port, across restarts. */
internal class RunnelServer(private val binary: String, private val port: Int, private val data: File,
    private val environment: Map<String, String> = emptyMap()) {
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
            putAll(environment)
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
 * What a test of a live server needs: tiny videos under invented names, the server's own
 * calls, and waiting for its scans. Such a test needs `RUNNEL_TEST_BINARY` and `ffmpeg`.
 */
abstract class LiveServerTest internal constructor() {
    private var plantedCount = 0

    /** One tiny valid video, made once and remuxed with unique metadata under every invented name. */
    protected fun makeSeedVideo(seed: File, seconds: Int = 1) {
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

    protected fun plant(seed: File, root: File, files: List<String>) {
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

    protected fun runFfmpeg(command: List<String>, failure: String) {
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

    internal suspend fun awaitReady(client: RunnelClient, server: RunnelServer): Server {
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

    protected suspend fun await(what: String, timeoutMs: Long = 30_000, probe: suspend () -> Boolean) {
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
    protected suspend fun awaitSettled(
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

    protected class Reply(val status: Int, val body: String)

    private val http: HttpClient = HttpClient.newBuilder()
        .connectTimeout(Duration.ofSeconds(5))
        .followRedirects(HttpClient.Redirect.NEVER)
        .build()

    protected fun request(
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

    protected fun call(
        method: String, address: String, path: String, want: Int, body: String? = null, token: String? = null,
    ): String {
        val reply = request(method, address, path, body, token)
        assertEquals(want, reply.status, "$method /api/v1/$path answered ${reply.status}: ${reply.body.take(200)}")
        return reply.body
    }
}
