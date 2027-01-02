// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import java.io.File
import java.net.InetAddress
import java.net.ServerSocket
import java.net.URI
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
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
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
    private fun makeVideo(to: File, title: String, video: List<String> = listOf("-c:v", "libx264", "-preset", "ultrafast"), extra: List<String> = emptyList()) {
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
            "-t", "$seconds", *video.toTypedArray(), "-g", "40", "-keyint_min", "40", "-sc_threshold", "0",
            "-pix_fmt", "yuv420p", "-c:a", "aac", "-c:s", "srt",
            "-metadata:s:a:0", "language=eng", "-metadata:s:a:1", "language=jpn", "-disposition:a:0", "default",
            "-metadata:s:s:0", "language=eng", "-metadata:s:s:0", "title=Full", "-metadata:s:s:1", "language=eng",
            "-metadata:s:s:1", "title=Signs", *extra.toTypedArray(), to.path), "ffmpeg could not make a video")
        assertTrue(to.setLastModified(System.currentTimeMillis() - 60_000))
    }

    /** A server, a person on it, the player's engine, and whatever a test does with them. */
    private inner class Stage(val folder: File, binary: String, environment: Map<String, String>) {
        private val port = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).use { it.localPort }
        val server = RunnelServer(binary, port, folder.resolve("data").apply { mkdirs() }, environment)
        val client = RunnelClient(ClientIdentity("runnel-androidtv", "0.1.0", "android-tv"))
        val one = Executors.newSingleThreadExecutor().asCoroutineDispatcher()
        val scope = CoroutineScope(one + SupervisorJob())
        val mpv = DesktopMpv(folder)
        val screen = MutableStateFlow(1)
        val engine = MpvEngine(mpv, Dispatchers.IO.limitedParallelism(1), mapOf("hwdec" to "auto"), screen)
        lateinit var admin: SignIn
        lateinit var accounts: SignIns
        lateinit var sync: LibrarySync
        lateinit var instance: String
        var iris = 0L
        val warmUp = WarmUp()
        val fonts = Fonts(FileFontStore(folder.resolve("fonts")), scope)
        val person get() = PersonPlayServer(accounts, sync, iris, instance, warmUp, fonts) { scope.launch { it() } }

        suspend fun start(library: String, kind: String, items: Int = 1) {
            server.start()
            awaitReady(client, server)
            admin = json.decodeFromString<SignIn>(call("POST", server.address, "setup", 200,
                body = """{"code":"${server.setupCode()}","name":"Iris","password":"violet petals","device":{"id":"first"}}"""))
            call("POST", server.address, "admin/libraries", 201, token = admin.token,
                body = """{"name":"$library","kind":"$kind","roots":["${folder.resolve(kind).absolutePath}"]}""")
            awaitSettled(client, server.address, admin.token, mapOf(library to items))
            accounts = SignIns.open(client, MemoryStorage(), "Play Test", FileCopyStore(folder.resolve("copies")))
            sync = LibrarySync(client, accounts, FileCopyStore(folder.resolve("copies")))
            instance = accounts.connect(server.address).info.instanceId
            iris = accounts.login("Iris", "violet petals").user.id
            sync.sync(iris)
        }

        suspend fun firstTitle() = sync.grid(iris, instance,
            GridQuery(client.libraries(client.check(server.address), admin.token).single().id)).cards.first().card.id

        private fun raw(id: Long) = json.parseToJsonElement(runBlocking { call("GET", server.address, "items/$id", 200,
            token = admin.token) }).jsonObject
        fun saved(id: Long) = raw(id)["state"]?.jsonObject?.get("position_ms")?.jsonPrimitive?.long ?: 0
        fun played(id: Long) = raw(id)["state"]?.jsonObject?.get("played")?.jsonPrimitive?.boolean ?: false

        fun visit(decoding: Decoding = Decoding({ _, _, _ -> true })): Pair<Playback, Reports> {
            val person = person
            val reports = Reports(scope)
            return Playback(scope, engine, person, PersonReports(reports, "$iris") { person.report(it) },
                { System.nanoTime() / 1_000_000 }, decoding = decoding) to reports
        }
        suspend fun Playback.on(block: Playback.() -> Unit) = withContext(one) { block() }
        suspend fun Playback.until(what: String, probe: (PlayerState) -> Boolean) = try {
            await(what, 20_000) { probe(state.value) }
        } catch (e: AssertionError) {
            throw AssertionError("$what: ${state.value.copy(detail = null, version = null)} ${mpv.refused}\n" +
                folder.resolve("mpv.log").takeIf { it.exists() }?.readText()?.takeLast(9000), e)
        }
        fun playing(of: PlayerState) = of.phase == PlayPhase.PLAYING && of.targetMs == null

        fun close() {
            engine.release()
            scope.cancel()
            one.close()
            client.close()
            server.stop()
            mpv.close()
        }
    }

    private fun stage(environment: Map<String, String> = emptyMap(), make: (File) -> Unit, test: suspend Stage.() -> Unit) {
        val binary = System.getenv("RUNNEL_TEST_BINARY")
        assumeTrue(binary != null && System.getenv("PATH").split(':').any { File(it, "mpv").canExecute() })
        val temporary = Files.createTempDirectory("runnel-play").toFile()
        val stage = Stage(temporary, binary, environment)
        try {
            runBlocking {
                make(temporary)
                stage.test()
            }
        } finally {
            stage.close()
            temporary.deleteRecursively()
        }
    }

    @Test
    fun anEpisodePlaysResumesAndGoesOnToTheNext() = stage(make = { folder ->
        val shows = folder.resolve("shows/Harbor Lantern (2021)/Season 01")
        makeVideo(shows.resolve("Harbor Lantern - S01E01.mkv"), "The Quiet Morning")
        makeVideo(shows.resolve("Harbor Lantern - S01E02.mkv"), "Low Water")
        shows.resolve("Harbor Lantern - S01E02.mkv").copyTo(shows.resolveSibling("Season 02/Harbor Lantern - S02E01.mkv"))
            .setLastModified(System.currentTimeMillis() - 60_000)
    }) {
        start("Shows", "shows")
        val (first, second, later) = assertNotNull(sync.itemPage(iris, instance, firstTitle())).episodes.map { it.id }
        // The second season has a choice of its own (D110).
        call("PUT", server.address, "items/${person.detail(later).keepsPicks}/prefs", 204, token = admin.token,
            body = """{"audio_lang":"eng","sub_mode":"off"}""")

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

        // What was picked in the first season left the second season's choice alone.
        visit().let { (again, its) -> play = again; reports = its }
        play.on { open(later) }
        play.until("the other season") { playing(it) }
        await("its own tracks") { mpv.get("current-tracks/audio/lang") == "eng" && mpv.get("current-tracks/sub/title") == null }
        play.on { close() }
        reports.settled("$iris")

        assertEquals(emptyList(), mpv.refused)
        // What the log of starts has of it (7.6).
        val log = call("GET", server.address, "admin/playlog", 200, token = admin.token)
        assertTrue("\"client_playing_ms\":" in log && "\"hardware\":false" in log, log.take(400))
    }

    /** A film that the chip does not decode, on a server that converts one at a time. */
    @Test
    fun aFilmIsConvertedAsItPlays() = stage(mapOf("RUNNEL_HWACCEL" to "none", "RUNNEL_TRANSCODE_SLOTS" to "1"), make = { folder ->
        val font = File("../tv/src/main/res/font/figtree_600.ttf")
        makeVideo(folder.resolve("movies/Amber Tide (2020)/Amber Tide (2020).mkv"), "Amber Tide",
            listOf("-c:v", "libvpx-vp9", "-deadline", "realtime", "-cpu-used", "8", "-row-mt", "1"),
            // Sound as large as it gets. Otherwise what is left of a stream fits between ffmpeg and mpv, and ffmpeg
            // can be done before anyone breaks it off.
            listOf("-c:a", "pcm_s16le", "-ac:a:1", "6", "-attach", font.path, "-metadata:s:t", "mimetype=font/ttf"))
    }) {
        start("Films", "movies")
        val film = firstTitle()
        val chip = Decoding({ format, _, _ -> format == VideoFormat("h264", 8) })

        // Got ready first, with its fonts, and then played from what the server holds.
        person.makeReady(film, chip)
        var (play, reports) = visit(chip)
        play.on { open(film) }
        play.until("the first picture") { playing(it) && it.positionMs in 300..5_000 }
        assertEquals(Conversion("h264"), play.state.value.conversion)
        assertEquals("h264", mpv.get("video-format"))
        assertEquals(1, assertNotNull(File(assertNotNull(mpv.get("sub-fonts-dir"))).list()).size)
        fun address() = mpv.get("path").orEmpty()
        assertTrue("fonts=false" in address() && "ticket=" in address(), address().substringAfter('?'))

        // Far on, it takes another stream. What is at hand it goes to by itself: the encoder's keyframes are 25 seconds apart.
        play.on { steer(41_000); settle() }
        play.until("the seek") { playing(it) && it.positionMs in 37_000..48_000 }
        val stream = address()
        mpv.set("speed", "12")
        play.until("a keyframe and another") { it.positionMs > 72_000 }
        mpv.set("speed", "1")
        play.on { steer(-15_000); settle() }
        play.until("the hop") { playing(it) && it.positionMs in 56_000..67_000 }
        assertEquals(stream, address())

        // Another track inside takes another stream from the same place, and the picture goes on from there.
        val before = play.state.value.positionMs
        play.on { audio(state.value.file!!.audio[1]) }
        await("the other sound") { mpv.get("current-tracks/audio/lang") == "jpn" }
        play.on { subtitles(SubtitlePick.Track(state.value.file!!.subtitles[1])) }
        await("the subtitles") { mpv.get("current-tracks/sub/title") == "Signs" && mpv.get("current-tracks/audio/lang") == "jpn" }
        play.until("the picture again") { playing(it) && it.positionMs in before - 500..before + 12_000 }

        // The app goes away and comes back, and mpv gets another screen. It goes on from the same place, in step.
        play.on { pause(true) }
        await("the pause") { mpv.get("pause") == "yes" }
        val paused = play.state.value.positionMs
        val load = mpv.get("force-media-title")
        screen.value = 0
        mpv.set("vo", "null,")
        screen.value = 2
        play.until("the same place again") { mpv.get("force-media-title") != load && playing(it) }
        assertEquals(paused.toDouble(), play.state.value.positionMs.toDouble(), 300.0)
        assertEquals(mpv.get("time-pos")!!.toDouble(), paused / 1000.0, 0.3)
        play.on { pause(false) }

        // The server breaks it off. It is asked for once more, from where it was.
        val running = json.parseToJsonElement(call("GET", server.address, "admin/sessions", 200, token = admin.token))
            .jsonObject.getValue("sessions").jsonArray.single().jsonObject.getValue("session").jsonPrimitive.content
        val broken = address()
        call("DELETE", server.address, "admin/sessions/$running", 204, token = admin.token)
        play.until("the stream after the break") { address() != broken && playing(it) && it.positionMs >= before }
        assertEquals(emptyList(), mpv.refused)

        play.on { steer(40_000 - state.value.placeMs); settle() }
        play.until("the place to keep") { playing(it) && it.positionMs in 36_000..45_000 }
        play.on { close() }
        reports.settled("$iris")
        val left = saved(film)
        assertEquals(play.state.value.positionMs, left)

        // Someone else has the one place. The film says who, and plays on once it is free.
        val noor = json.decodeFromString<SignIn>(call("POST", server.address, "admin/users", 201, token = admin.token,
            body = """{"name":"Noor","password":"green harbor","is_admin":false}""").let {
            call("POST", server.address, "auth/login", 200,
                body = """{"name":"Noor","password":"green harbor","device":{"id":"second","name":"Bedroom TV"}}""") })
        val file = assertNotNull(play.state.value.file).id
        val theirs = URI("${server.address}/api/v1/files/$file/transcode.mkv?v=h264").toURL().openConnection()
            .apply { setRequestProperty("Authorization", "Bearer ${noor.token}") }.getInputStream()
        theirs.read()
        visit(chip).let { (again, its) -> play = again; reports = its }
        play.on { open(film) }
        play.until("the refusal") { it.phase == PlayPhase.FAILED }
        assertEquals(listOf(PlayProblem.BUSY, "slots", listOf("Noor" to "Bedroom TV")), play.state.value.failure!!
            .let { failure -> listOf(failure.problem, failure.reason, failure.holders.map { it.user to it.device }) })
        theirs.close()
        play.until("the film after all") { state ->
            if (state.phase == PlayPhase.FAILED) scope.launch { play.retry() }
            playing(state) && state.positionMs in left - 4_200..left + 9_000
        }

        // Its end is the film's.
        play.on { steer(97_000 - state.value.placeMs); settle() }
        play.until("the end") { it.phase == PlayPhase.FINISHED }
        reports.settled("$iris")
        assertTrue(played(film))
        val log = call("GET", server.address, "admin/playlog", 200, token = admin.token)
        assertTrue("\"mode\":\"transcode\"" in log && "\"warmed\":true" in log, log.take(600))
    }
}
