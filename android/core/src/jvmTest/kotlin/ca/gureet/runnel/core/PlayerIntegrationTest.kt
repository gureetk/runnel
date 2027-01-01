// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import java.io.File
import java.net.InetAddress
import java.net.ServerSocket
import java.net.StandardProtocolFamily
import java.net.UnixDomainSocketAddress
import java.nio.ByteBuffer
import java.nio.channels.SocketChannel
import java.nio.file.Files
import java.util.concurrent.CompletableFuture
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger
import kotlin.concurrent.thread
import kotlin.test.*
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.asCoroutineDispatcher
import kotlinx.coroutines.cancel
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.*
import org.junit.Assume.assumeTrue

/**
 * The desktop's mpv, steered over its own socket. It is not the build or the version that the TV
 * ships, draws nothing and makes no sound. It reads the same addresses with the same commands.
 */
private class DesktopMpv(private val folder: File) : Mpv {
    private lateinit var process: Process
    private lateinit var channel: SocketChannel
    private val answers = ConcurrentHashMap<Int, CompletableFuture<JsonObject>>()
    private val ids = AtomicInteger()
    private val told = Executors.newSingleThreadExecutor()
    val refused = mutableListOf<String>()

    override fun start(options: Map<String, String>, listener: MpvListener): Boolean {
        val socket = folder.resolve("mpv.sock")
        process = ProcessBuilder(listOf("mpv", "--log-file=${folder.resolve("mpv.log").path}", "--vo=null", "--ao=null", "--input-ipc-server=${socket.path}") +
            options.map { (name, value) -> "--$name=$value" }).redirectErrorStream(true)
            .redirectOutput(ProcessBuilder.Redirect.DISCARD).start()
        val deadline = System.nanoTime() + TimeUnit.SECONDS.toNanos(10)
        while (true) try {
            channel = SocketChannel.open(StandardProtocolFamily.UNIX)
            channel.connect(UnixDomainSocketAddress.of(socket.toPath()))
            break
        } catch (e: java.io.IOException) {
            check(process.isAlive && System.nanoTime() < deadline) { "mpv ended with ${process.exitValue()}" }
            Thread.sleep(50)
        }
        thread(isDaemon = true) { read(listener) }
        for (property in MpvEngine.OBSERVED) ask("observe_property", 1, property)
        return true
    }

    private fun read(listener: MpvListener) = try {
        val line = StringBuilder()
        val buffer = ByteBuffer.allocate(4096)
        while (channel.read(buffer.clear()) >= 0) for (byte in buffer.flip().let { ByteArray(it.remaining()).also(it::get) }) {
            if (byte != '\n'.code.toByte()) line.append(byte.toInt().toChar()) else {
                val message = json.parseToJsonElement(line.toString()).jsonObject
                line.clear()
                val event = message["event"]?.jsonPrimitive?.content
                if (event == null) answers.remove(message["request_id"]?.jsonPrimitive?.int)?.complete(message)
                else told.execute { tell(event, message, listener) }
            }
        }
    } catch (_: java.io.IOException) {
        // It was closed.
    }

    private fun tell(event: String, message: JsonObject, listener: MpvListener) = when (event) {
        "start-file" -> listener.fileStarted()
        "file-loaded" -> listener.fileLoaded()
        "playback-restart" -> listener.playbackRestarted()
        "end-file" -> when (message["reason"]?.jsonPrimitive?.content) {
            "eof" -> listener.fileEnded(false)
            "error" -> listener.fileEnded(true)
            else -> Unit
        }
        "property-change" -> message.getValue("name").jsonPrimitive.content.let { name ->
            val data = message["data"] as? JsonPrimitive
            listener.changed(name, data?.booleanOrNull?.let { if (it) 1.0 else 0.0 } ?: data?.doubleOrNull)
        }
        else -> Unit
    }

    private fun ask(vararg command: Any): JsonObject {
        val id = ids.incrementAndGet()
        val answer = CompletableFuture<JsonObject>().also { answers[id] = it }
        val text = buildJsonObject {
            put("command", JsonArray(command.map { if (it is Int) JsonPrimitive(it) else JsonPrimitive(it.toString()) }))
            put("request_id", id)
        }.toString() + "\n"
        synchronized(channel) { channel.write(ByteBuffer.wrap(text.encodeToByteArray())) }
        return answer.get(10, TimeUnit.SECONDS)
    }

    override fun command(vararg args: String) {
        // loadfile takes an index before its options since mpv 0.38. This one is older.
        val known = if (args[0] == "loadfile" && old) args.filterIndexed { i, _ -> i != 3 }.toTypedArray() else args
        val answer = ask(*known)
        if (answer["error"]?.jsonPrimitive?.content != "success") refused += known.joinToString(" ") + ": $answer"
    }
    private val old by lazy { get("mpv-version").orEmpty().substringAfter("mpv ").substringAfter("0.").substringBefore('.').toInt() < 38 }

    override fun set(name: String, value: String) {
        val answer = ask("set_property_string", name, value)
        if (answer["error"]?.jsonPrimitive?.content != "success") refused += "$name=$value: $answer"
    }
    override fun get(name: String): String? = (ask("get_property_string", name)["data"] as? JsonPrimitive)?.contentOrNull

    override fun close() {
        if (!::process.isInitialized) return
        process.destroy()
        if (!process.waitFor(5, TimeUnit.SECONDS)) process.destroyForcibly().waitFor()
        told.shutdown()
    }
}

/** The player's own state and engine against a live server and a real mpv. Needs `mpv` as well. */
@OptIn(ExperimentalCoroutinesApi::class)
class PlayerIntegrationTest : LiveServerTest() {
    private val seconds = 100

    // Two sound tracks, two of subtitles, chapters, and a keyframe every four seconds.
    private fun makeEpisode(to: File, title: String) {
        val work = to.resolveSibling("work").apply { mkdirs() }
        val lines = work.resolve("lines.srt").apply {
            writeText((0 until seconds / 10).joinToString("\n") { "${it + 1}\n00:00:${it}1,000 --> 00:00:${it}4,000\nLine $it\n" }) }
        val chapters = work.resolve("chapters.txt").apply { writeText(""";FFMETADATA1
            title=$title
            [CHAPTER]
            TIMEBASE=1/1
            START=0
            END=80
            title=The Watch
            [CHAPTER]
            TIMEBASE=1/1
            START=80
            END=$seconds
            title=End Credits
            """.trimIndent()) }
        to.parentFile.mkdirs()
        runFfmpeg(listOf("ffmpeg", "-y", "-loglevel", "error",
            "-f", "lavfi", "-i", "testsrc2=s=160x90:r=10:d=$seconds", "-f", "lavfi", "-i", "anullsrc=r=48000:cl=5.1",
            "-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo", "-i", lines.path, "-i", lines.path, "-i", chapters.path,
            "-map", "0", "-map", "1", "-map", "2", "-map", "3", "-map", "4", "-map_metadata", "5", "-map_chapters", "5",
            "-t", "$seconds", "-c:v", "libx264", "-preset", "ultrafast", "-g", "40", "-keyint_min", "40", "-sc_threshold", "0",
            "-pix_fmt", "yuv420p", "-c:a", "aac", "-c:s", "srt",
            "-metadata:s:a:0", "language=eng", "-metadata:s:a:1", "language=jpn", "-disposition:a:0", "default",
            "-metadata:s:s:0", "language=eng", "-metadata:s:s:0", "title=Full", "-metadata:s:s:1", "language=eng",
            "-metadata:s:s:1", "title=Signs", to.path), "ffmpeg could not make an episode")
        assertTrue(to.setLastModified(System.currentTimeMillis() - 60_000))
    }

    @Test
    fun anEpisodePlaysResumesAndGoesOnToTheNext() {
        val binary = System.getenv("RUNNEL_TEST_BINARY")
        assumeTrue(binary != null && System.getenv("PATH").split(':').any { File(it, "mpv").canExecute() })
        val port = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).use { it.localPort }
        val temporary = Files.createTempDirectory("runnel-play").toFile()
        val server = RunnelServer(binary, port, temporary.resolve("data").apply { mkdirs() })
        val client = RunnelClient(ClientIdentity("runnel-androidtv", "0.1.0", "android-tv"))
        val one = Executors.newSingleThreadExecutor().asCoroutineDispatcher()
        val scope = CoroutineScope(one + SupervisorJob())
        val mpv = DesktopMpv(temporary)
        val engine = MpvEngine(mpv, Dispatchers.IO.limitedParallelism(1), mapOf("hwdec" to "auto"))
        try {
            runBlocking {
                val shows = temporary.resolve("shows/Harbor Lantern (2021)/Season 01")
                makeEpisode(shows.resolve("Harbor Lantern - S01E01.mkv"), "The Quiet Morning")
                makeEpisode(shows.resolve("Harbor Lantern - S01E02.mkv"), "Low Water")
                server.start()
                awaitReady(client, server)
                val admin = json.decodeFromString<SignIn>(call("POST", server.address, "setup", 200,
                    body = """{"code":"${server.setupCode()}","name":"Iris","password":"violet petals","device":{"id":"first"}}"""))
                call("POST", server.address, "admin/libraries", 201, token = admin.token,
                    body = """{"name":"Shows","kind":"shows","roots":["${temporary.resolve("shows").absolutePath}"]}""")
                awaitSettled(client, server.address, admin.token, mapOf("Shows" to 1))

                val accounts = SignIns.open(client, MemoryStorage(), "Play Test", FileCopyStore(temporary.resolve("copies")))
                val sync = LibrarySync(client, accounts, FileCopyStore(temporary.resolve("copies")))
                val instance = accounts.connect(server.address).info.instanceId
                val iris = accounts.login("Iris", "violet petals").user.id
                sync.sync(iris)
                val series = sync.grid(iris, instance, GridQuery(client.libraries(client.check(server.address), admin.token).single().id)).cards.single().card.id
                val (first, second) = assertNotNull(sync.itemPage(iris, instance, series)).episodes.map { it.id }

                fun raw(id: Long) = json.parseToJsonElement(runBlocking { call("GET", server.address, "items/$id", 200,
                    token = admin.token) }).jsonObject
                fun saved(id: Long) = raw(id)["state"]?.jsonObject?.get("position_ms")?.jsonPrimitive?.long ?: 0
                fun played(id: Long) = raw(id)["state"]?.jsonObject?.get("played")?.jsonPrimitive?.boolean ?: false

                fun visit(): Pair<Playback, Reports> {
                    val person = PersonPlayServer(accounts, sync, iris, instance)
                    val reports = Reports(scope)
                    return Playback(scope, engine, person, PersonReports(reports, "$iris") { person.report(it) }, { System.nanoTime() / 1_000_000 }) to reports
                }
                suspend fun Playback.on(block: Playback.() -> Unit) = withContext(one) { block() }
                suspend fun Playback.until(what: String, probe: (PlayerState) -> Boolean) = try {
                    await(what, 20_000) { probe(state.value) }
                } catch (e: AssertionError) {
                    throw AssertionError("$what: ${state.value.copy(detail = null, version = null)} ${mpv.refused}\n" +
                        temporary.resolve("mpv.log").takeIf { it.exists() }?.readText()?.takeLast(9000), e)
                }
                fun playing(of: PlayerState) = of.phase == PlayPhase.PLAYING && of.targetMs == null

                // From the start, and on to a place well inside.
                var (play, reports) = visit()
                play.on { open(first) }
                play.until("the first picture") { playing(it) && it.positionMs in 300..5_000 }
                assertEquals(listOf("eng", null), listOf(play.state.value.audio?.lang, play.state.value.subtitles?.lang))
                assertEquals(emptyList(), mpv.refused)
                play.on { steer(41_000); settle() }
                play.until("the seek") { playing(it) && it.positionMs in 41_000..46_000 }
                play.on { pause(true) }
                await("the pause") { mpv.get("pause") == "yes" }
                // A seek while it is paused lands too, and a long one on a keyframe.
                val from = play.state.value.positionMs
                play.on { steer(-10_000); settle() }
                play.until("the seek while paused") { playing(it) && it.positionMs in from - 10_500..from - 9_500 }

                // The tracks that were picked are the ones that play, by mpv's own word.
                play.on {
                    audio(state.value.file!!.audio[1])
                    subtitles(SubtitlePick.Track(state.value.file!!.subtitles[1]))
                }
                await("the tracks") { mpv.get("current-tracks/audio/lang") == "jpn" && mpv.get("current-tracks/sub/title") == "Signs" }
                val left = play.state.value.positionMs
                play.on { close() }
                reports.settled("$iris")
                assertEquals(left, saved(first))
                assertFalse(played(first))

                // Another visit starts there, at the keyframe before, on those tracks.
                visit().let { (again, its) -> play = again; reports = its }
                play.on { open(first) }
                play.until("the resume") { playing(it) && it.positionMs in left - 4_200..left + 3_000 }
                await("the tracks again") { mpv.get("current-tracks/audio/lang") == "jpn" && mpv.get("current-tracks/sub/title") == "Signs" }
                assertTrue(assertNotNull(mpv.get("time-pos")).toDouble() * 1000 > left - 4_300)
                val stats = play.stats()
                assertEquals(160 to 90, stats.width to stats.height)
                // The credits offer the next episode, which starts by itself at the end.
                play.on { steer(86_000 - state.value.placeMs); settle() }
                play.until("the credits") { playing(it) && it.offersNext }
                play.on { steer(97_500 - state.value.placeMs); settle() }
                play.until("the next episode") { playing(it) && it.detail?.id == second && it.positionMs > 200 }
                await("its tracks") { mpv.get("current-tracks/audio/lang") == "jpn" && mpv.get("current-tracks/sub/title") == "Signs" }
                await("the end to be told") { played(first) }
                assertEquals(0, saved(first))

                // Leaving right after a resume loses nothing.
                play.on { steer(50_000 - state.value.placeMs); settle() }
                play.until("the place to keep") { playing(it) && it.positionMs > 49_000 }
                play.on { close() }
                reports.settled("$iris")
                val kept = saved(second)
                assertTrue(kept > 49_000)
                visit().let { (again, its) -> play = again; reports = its }
                play.on { open(second) }
                play.on { close() }
                reports.settled("$iris")
                assertEquals(kept, saved(second))

                assertEquals(emptyList(), mpv.refused)
                // What the log of starts has of it (7.6).
                val log = call("GET", server.address, "admin/playlog", 200, token = admin.token)
                assertTrue("\"client_playing_ms\":" in log && "\"hardware\":false" in log, log.take(400))
            }
        } finally {
            engine.release()
            scope.cancel()
            one.close()
            client.close()
            server.stop()
            mpv.close()
            temporary.deleteRecursively()
        }
    }
}
