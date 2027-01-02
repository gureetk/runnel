// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlin.math.abs
import kotlin.math.roundToLong
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.getAndUpdate
import kotlinx.coroutines.launch
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive

/** mpv's client API, as much of it as [MpvEngine] uses. All of it may wait for mpv. */
interface Mpv {
    /** Called before anything else, with the options to start it with. False when mpv cannot run here. */
    fun start(options: Map<String, String>, listener: MpvListener): Boolean
    fun command(vararg args: String)
    fun set(name: String, value: String)
    fun get(name: String): String?
    fun close()
}

/** mpv's events, on mpv's own thread. Reading a property there is allowed. */
interface MpvListener {
    fun fileStarted()
    fun fileLoaded()
    fun playbackRestarted()
    fun fileEnded(failed: Boolean)
    /** The properties of [MpvEngine.OBSERVED]. Null while mpv has no value for it. */
    fun changed(property: String, value: Double?)
}

/**
 * The player's engine over libmpv, with the settings of 05-playback.md, section 11. Commands
 * are handed to one worker in order, since some of them wait for the network.
 */
class MpvEngine(
    private val mpv: Mpv,
    dispatcher: CoroutineDispatcher,
    private val options: Map<String, String> = emptyMap(),
    /** What there is to draw on, each with a number of its own, or 0. Without it mpv would play the sound alone. */
    private val screen: StateFlow<Int> = MutableStateFlow(1),
    private val marks: Marks = Marks.None,
) : PlayerEngine {
    companion object {
        val OBSERVED = listOf("time-pos", "demuxer-cache-time", "paused-for-cache")

        private val OPTIONS = mapOf(
            // Nothing of a desktop player: no files of its own, no keys, no controls, no scripts.
            "config" to "no", "terminal" to "no", "input-default-bindings" to "no", "osc" to "no",
            "osd-level" to "0", "load-scripts" to "no", "ytdl" to "no",
            // The server says what lies beside a video. mpv looks for nothing there by itself.
            "sub-auto" to "no", "audio-file-auto" to "no", "cover-art-auto" to "no",
            // A disk that has to spin up first is waited for. A server that is gone is not, for a minute.
            "network-timeout" to "30",
            "idle" to "yes", "keep-open" to "no",
            // A start and a long jump land on a keyframe. What has to be exact asks for it.
            "hr-seek" to "no", "cache-pause-initial" to "no",
            // Within what a TV's memory allows.
            "demuxer-max-bytes" to "48MiB", "demuxer-max-back-bytes" to "32MiB",
        )
    }

    override val events = Channel<EngineEvent>(Channel.UNLIMITED)
    private val work = Channel<suspend () -> Unit>(Channel.UNLIMITED)
    private var loads = 0
    /** The load that is wanted now. A load that waits for a screen makes way for what comes after it. */
    private val wanted = MutableStateFlow(0)
    private var running = false
    /** The last load that was a stream made as it is sent. */
    @Volatile private var piped = 0
    @Volatile private var drawnOn = 0
    /** The last load that was handed to mpv. */
    @Volatile private var issued = 0

    /** The load whose first frame is on its way, with its mark. */
    private val unseen = MutableStateFlow<Pair<Int, Int>?>(null)
    private fun seen(load: Int? = null) {
        unseen.getAndUpdate { if (load == null || it?.first == load) null else it }
            ?.let { (of, mark) -> if (load == null || of == load) marks.end(Marks.Step.PICTURE, mark) }
    }

    private fun queue(task: suspend () -> Unit) {
        work.trySend { if (running) task() }
    }

    private val listener = object : MpvListener {
        // The load that mpv is at, which can be behind the one last asked for. Each load puts its
        // number in the title, which mpv keeps with the file, so it is read as the file starts.
        private var at = 0
        // mpv tells of every frame. Four times a second is enough for a clock and a bar.
        private val told = mutableMapOf<String, Long>()
        override fun fileStarted() {
            told.clear()
            // A server that refuses at once can have ended the file by now, and its title is gone with it.
            at = mpv.get("force-media-title")?.toIntOrNull() ?: issued
        }
        override fun fileLoaded() {
            val load = at
            work.trySend { settle(load) }
            send(EngineEvent.Loaded(load))
        }
        // With another screen, or none, mpv starts a file again where it was. In a stream it cannot go
        // there, and goes on from wherever the next keyframe is.
        private fun astray() = at == piped && screen.value != drawnOn
        override fun playbackRestarted() {
            told.clear()
            if (astray()) return
            seen(at)
            send(EngineEvent.Arrived(at))
        }
        override fun fileEnded(failed: Boolean) {
            seen(at)
            send(EngineEvent.Ended(at, failed))
        }
        override fun changed(property: String, value: Double?) {
            if (astray()) return
            when (property) {
                "time-pos" -> if (value != null && moved(property, millis(value))) send(EngineEvent.Position(at, millis(value)))
                "demuxer-cache-time" -> if (value != null && moved(property, millis(value))) {
                    send(EngineEvent.Buffered(at, millis(value), if (at == piped) within() else null))
                }
                "paused-for-cache" -> send(EngineEvent.Waiting(at, value == 1.0))
            }
        }
        private fun moved(property: String, ms: Long): Boolean {
            if (told[property]?.let { abs(ms - it) < 250 } == true) return false
            told[property] = ms
            return true
        }
        private fun send(event: EngineEvent) {
            if (event.load > 0) events.trySend(event)
        }
    }

    // Of a stream, mpv can go to what it still has from one keyframe to another.
    private fun within(): LongRange = try {
        val range = json.parseToJsonElement(mpv.get("demuxer-cache-state").orEmpty()).jsonObject["seekable-ranges"]?.jsonArray
            ?.firstOrNull()?.jsonObject
        fun end(name: String) = range?.get(name)?.jsonPrimitive?.doubleOrNull?.let(::millis)
        end("start")?.let { start -> end("end")?.let { start..it } }
    } catch (_: IllegalArgumentException) {
        null
    } ?: LongRange.EMPTY

    override fun load(file: EngineFile, atMs: Long, paused: Boolean, hardware: Boolean, audio: EngineTrack?,
        subtitles: EngineTrack?): Int {
        val load = ++loads
        wanted.value = load
        work.trySend {
            if (!running) {
                events.trySend(EngineEvent.Ended(load, failed = true))
                return@trySend
            }
            val current = marks.around(Marks.Step.SCREEN) {
                combine(screen, wanted) { drawn, now -> if (now != load) false else if (drawn != 0) true else null }.first { it != null }
            }
            if (current != true) return@trySend
            val source = file.source
            if (file.piped) {
                drawnOn = screen.value
                piped = load
            }
            mpv.set("http-header-fields", source.headers.entries.joinToString(",") { "${it.key}: ${it.value}" })
            // A stream begins where it was asked to, and says so in its times.
            mpv.set("start", if (file.piped) "none" else seconds(atMs))
            mpv.set("rebase-start-time", flag(!file.piped))
            // The encoder runs no further ahead than this. With a cache it is mpv's cache-secs that counts.
            mpv.set("cache-secs", if (file.piped) "5" else "3600000")
            mpv.set("demuxer-readahead-secs", if (file.piped) "5" else "20")
            (file.fonts ?: options["sub-fonts-dir"])?.let { mpv.set("sub-fonts-dir", it) }
            mpv.set("pause", flag(paused))
            mpv.set("hwdec", if (hardware) options["hwdec"] ?: "auto" else "no")
            mpv.set("aid", (audio as? EngineTrack.Inside)?.order?.toString() ?: if (audio == null) "no" else "auto")
            mpv.set("sid", (subtitles as? EngineTrack.Inside)?.order?.toString() ?: "no")
            issued = load
            seen()
            unseen.value = load to marks.begin(Marks.Step.PICTURE)
            mpv.command("loadfile", source.url, "replace", "-1", "force-media-title=$load")
            started = Triple(load, audio, subtitles)
        }
        return load
    }

    // The tracks were asked for by their order, before mpv had read the file. Now it knows their
    // numbers, and a file beside the video can only be added to one that is open.
    private var started = Triple<Int, EngineTrack?, EngineTrack?>(0, null, null)
    private fun settle(load: Int) {
        val (of, audio, subtitles) = started
        if (of != load) return
        if (audio is EngineTrack.Beside || audio is EngineTrack.Inside && number("audio", audio).let { it != null && it != audio.order }) {
            switch("aid", "audio", "audio-add", audio)
        }
        if (subtitles is EngineTrack.Beside || subtitles is EngineTrack.Inside && number("sub", subtitles).let { it != null && it != subtitles.order }) {
            switch("sid", "sub", "sub-add", subtitles)
        }
    }

    override fun pause(paused: Boolean) = queue { mpv.set("pause", flag(paused)) }

    override fun seek(ms: Long, exact: Boolean) = queue {
        // Outside of what it holds of a stream mpv would do nothing, and say nothing. That can have moved on by now.
        if (piped == wanted.value && ms !in within()) {
            events.trySend(EngineEvent.Lost(piped))
            return@queue
        }
        mpv.command("seek", seconds(ms), if (exact) "absolute+exact" else "absolute+keyframes")
    }

    override fun audio(track: EngineTrack?) = queue {
        started = started.copy(second = track)
        switch("aid", "audio", "audio-add", track)
    }
    override fun subtitles(track: EngineTrack?) = queue {
        started = started.copy(third = track)
        switch("sid", "sub", "sub-add", track)
    }

    private fun switch(property: String, type: String, add: String, track: EngineTrack?) {
        when (track) {
            null -> mpv.set(property, "no")
            is EngineTrack.Inside -> mpv.set(property, (number(type, track) ?: track.order).toString())
            is EngineTrack.Beside -> mpv.command(add, track.source.url, "cached", track.title.orEmpty(), track.lang.orEmpty())
        }
    }

    // mpv numbers the tracks of each kind by itself. The stream's own index settles which is meant.
    private fun number(type: String, track: EngineTrack.Inside): Int? {
        if (track.index == null) return track.order
        val count = mpv.get("track-list/count")?.toIntOrNull() ?: return null
        return (0 until count).firstOrNull { i ->
            mpv.get("track-list/$i/type") == type && mpv.get("track-list/$i/external") != "yes" &&
                mpv.get("track-list/$i/ff-index")?.toIntOrNull() == track.index
        }?.let { mpv.get("track-list/$it/id")?.toIntOrNull() }
    }

    override fun look(look: SubtitleLook) = queue {
        mpv.set("sub-scale", look.size.toString())
        mpv.set("sub-pos", (100 - look.lift * 100).toString())
        mpv.set("sub-border-style", if (look.box) "background-box" else "outline-and-shadow")
        mpv.set("sub-back-color", if (look.box) "#BF000000" else "#00000000")
    }

    override fun stats(): Deferred<EngineStats> {
        val answer = CompletableDeferred<EngineStats>()
        val asked = work.trySend {
            if (!running) {
                answer.complete(EngineStats())
                return@trySend
            }
            val decoder = mpv.get("hwdec-current").orEmpty()
            val dropped = listOf("frame-drop-count", "decoder-frame-drop-count").sumOf { mpv.get(it)?.toLongOrNull() ?: 0 }
            answer.complete(EngineStats(
                decoder = if (decoder.isEmpty() || decoder == "no") mpv.get("video-codec") else decoder,
                hardware = decoder.isNotEmpty() && decoder != "no", dropped = dropped,
                width = mpv.get("video-params/w")?.toIntOrNull(), height = mpv.get("video-params/h")?.toIntOrNull(),
                bitRate = mpv.get("video-bitrate")?.toDoubleOrNull()?.roundToLong(),
            ))
        }.isSuccess
        if (!asked) answer.complete(EngineStats())
        return answer
    }

    override fun stop() {
        wanted.value = 0
        queue { mpv.command("stop") }
    }

    override fun release() {
        wanted.value = 0
        work.close()
    }

    private fun flag(on: Boolean) = if (on) "yes" else "no"
    private fun seconds(ms: Long) = "${ms / 1000}.${(ms % 1000).toString().padStart(3, '0')}"
    private fun millis(seconds: Double) = (seconds * 1000).roundToLong()

    // Last, since the worker may run before the constructor has ended and needs all of the above.
    init {
        val scope = CoroutineScope(dispatcher + SupervisorJob())
        val watching = scope.launch {
            screen.collect { if (it != 0 && it != drawnOn && piped != 0 && piped == wanted.value) events.trySend(EngineEvent.Lost(piped)) }
        }
        scope.launch {
            running = marks.around(Marks.Step.ENGINE) { mpv.start(OPTIONS + options, listener) }
            for (task in work) try {
                task()
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                // Only a load needs something that can fail. What was asked for does not come.
                events.trySend(EngineEvent.Ended(loads, failed = true))
            }
            watching.cancel()
            seen()
            mpv.close()
        }
    }
}
