// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlin.math.abs
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put

/** What the player asks of the person's server. Each call throws [ApiError]. */
interface PlayServer {
    suspend fun detail(id: Long): ItemDetail
    /** Keeps what [detail] answered for the next visit. Nothing waits for that. */
    fun keep() = Unit
    /** A file of the version that the person chose for the item on this device. */
    suspend fun chosen(id: Long): Long? = null
    /** The file's own bytes, or those of a track's file beside it. */
    suspend fun source(file: MediaFile, external: Long? = null): MediaSource
    suspend fun encoders(): Encoders = Encoders()
    /** The file made into something else as it is sent. It takes the warm-up of the same request with it, where there is one. */
    suspend fun stream(file: MediaFile, request: StreamRequest, session: String): Stream = throw ApiError.MissingCall()
    /** Has the server get a file or a stream ready. It answers as the request for the stream would, and says why where it refuses. */
    suspend fun prepare(file: MediaFile, request: StreamRequest?, atMs: Long) = Unit
    /** The folder with the file's fonts, or null while they are not here. They are fetched then. */
    suspend fun fonts(file: MediaFile, wait: Boolean = false): String? = null
    /** Whether the file can be read at this moment. */
    suspend fun available(file: MediaFile): Boolean
    /** Keeps a choice of tracks for a season, or for a series. */
    suspend fun remember(id: Long, prefs: TrackPrefs)
}

class Stream(val source: MediaSource, val warmed: Boolean = false)

/** Why nothing plays. */
enum class PlayProblem {
    /** The server does not answer. */
    AWAY,
    /** The disk with the file is away. */
    DISK,
    /** The item, or its last file, is gone. */
    GONE,
    /** It started, or should have, and broke off twice. */
    STREAM,
    /** The server has no room to convert it now. */
    BUSY,
    /** A kind of Dolby Vision that the server cannot convert (D117). */
    DOLBY,
    SERVER,
}

/** [code] is for whoever has to help. [asItIs] says that the file could be tried without converting it. */
data class PlayFailure(val problem: PlayProblem, val code: String? = null, val asItIs: Boolean = false,
    /** Why there is no room, and who is watching a video that is converted. */
    val reason: String? = null, val holders: List<SlotHolder> = emptyList())

enum class PlayPhase { OPENING, PLAYING, FAILED, FINISHED, SIGNED_OUT }

/** Everything the player's screen shows. Places are counted over the whole item, whatever its parts. */
data class PlayerState(
    val phase: PlayPhase = PlayPhase.OPENING,
    val detail: ItemDetail? = null,
    val version: Version? = null,
    val part: Int = 0,
    val positionMs: Long = 0,
    /** Where a seek is going: it is chosen, or on its way. */
    val targetMs: Long? = null,
    val bufferedMs: Long = 0,
    val paused: Boolean = false,
    val waiting: Boolean = false,
    val audio: AudioTrack? = null,
    val subtitles: SubtitleTrack? = null,
    val forcedOnly: Boolean = false,
    val startedMs: Long? = null,
    /** The person wants no offer of the next episode. */
    val staying: Boolean = false,
    val failure: PlayFailure? = null,
    /** What the server makes of the file, or null when it plays as it is. */
    val conversion: Conversion? = null,
) {
    val file: MediaFile? get() = version?.files?.getOrNull(part)?.let { if (conversion == null) it else it.converted }
    val lengthMs: Long? get() = version?.lengthMs
    val placeMs: Long get() = targetMs ?: positionMs
    val next: NextEpisode? get() = detail?.next
    /** The credits are on, or the last seconds, and there is an episode after this one. */
    val offersNext: Boolean get() = phase == PlayPhase.PLAYING && next != null && !staying && targetMs == null &&
        version?.creditsMs()?.let { positionMs >= it } == true
    val leftMs: Long? get() = lengthMs?.let { (it - placeMs).coerceAtLeast(0) }
}

/**
 * One visit to the player: a title, and the episodes after it. It tells the engine what to
 * play and the server how far it is. Call it from one thread, the one [scope] runs on.
 */
class Playback(
    private val scope: CoroutineScope,
    private val engine: PlayerEngine,
    private val server: PlayServer,
    private val reports: PersonReports,
    /** A clock that only goes forward, in milliseconds. */
    private val clock: () -> Long,
    private val nextByItself: () -> Boolean = { true },
    private val decoding: Decoding = Decoding({ _, _, _ -> true }),
) {
    private val shown = MutableStateFlow(PlayerState())
    val state: StateFlow<PlayerState> = shown.asStateFlow()
    private val now get() = shown.value

    private var reporter: Reporter? = null
    /** The person's choices for what plays, the most specific first. */
    private var levels = emptyList<TrackPrefs>()
    /** What was picked in this visit, and the season, series or film it was picked in. */
    private var picked: TrackPrefs? = null
    private var pickedIn: Long? = null
    /** What was last asked for. The server may not have said anything of it yet. */
    private var asked: (() -> Unit)? = null
    private var opening: Job? = null
    private var steering: Job? = null
    private var load = 0
    private var pressedAt = 0L
    private var loadedMs: Long? = null
    // Until the engine has the file open, it has nowhere to go to in it.
    private var fileOpen = false
    // The one more try that an early end gets, until the playback has gone on for a while (10-clients.md, 3.10).
    private var retriedAt: Long? = null

    // What is known of this title's conversion. All of it is forgotten with the next title.
    private var stream: StreamRequest? = null
    private var warmed = false
    /** The person wants it without, or the server did not take the codec or the height. */
    private var asItIs = false
    /** The person plays what the server cannot convert at all without converting it. They are asked once in a visit. */
    private var unmappedToo = false
    private val refused = mutableSetOf<String>()
    private var maxHeight: Int? = null
    private var waitedForRoom = false
    private var roomAgain = false
    private var arrivedAt = 0L
    /** What of a stream can be gone to without a new one, within the file. */
    private var atHand = LongRange.EMPTY
    /** A track was picked that is not in it, while a place was being chosen. */
    private var outdated = false
    private var readied = false

    // The engine is there before and after this visit, and each of its events is heard by one.
    private val listening = scope.launch { for (event in engine.events) if (event.load == load) take(event) }

    fun open(id: Long, fromStart: Boolean = false, file: Long? = null, atMs: Long? = null, asItIs: Boolean = false) {
        finish()
        asked = { open(id, fromStart, file, atMs, asItIs) }
        this.asItIs = asItIs
        refused.clear()
        maxHeight = null
        waitedForRoom = false
        roomAgain = false
        readied = false
        warmed = false
        pressedAt = clock()
        loadedMs = null
        retriedAt = null
        val before = now.takeIf { it.detail?.id == id }
        shown.value = PlayerState(detail = before?.detail, paused = before?.paused == true && atMs != null)
        opening = scope.launch {
            try {
                val detail = server.detail(id)
                // What was picked before goes on in the same season or film, saved or not. Another
                // season can have a choice of its own, which the server knows.
                val about = detail.keepsPicks ?: detail.id
                if (about != pickedIn) picked = null
                pickedIn = about
                levels = listOfNotNull(picked) + detail.levels
                shown.update { it.copy(detail = detail) }
                val start = detail.start(file ?: server.chosen(id), fromStart, atMs)
                    ?: return@launch fail(PlayFailure(PlayProblem.GONE))
                if (!start.version.available) return@launch fail(PlayFailure(PlayProblem.DISK))
                reporter = Reporter(reports, clock, ::report)
                play(start)
            } catch (e: ApiError) {
                fail(e)
            } finally {
                server.keep()
            }
        }
    }

    // Starts a part. The tracks are chosen for each file by the same rule, since each has its own.
    private suspend fun play(start: PlayStart, keepTracks: Boolean = false, exact: Boolean = false) {
        val whole = start.version.files[start.part]
        val conversion = if (asItIs || unmappedToo && whole.video?.unmapped == true) null else whole.video?.takeIf { !decoding.plays(it) }
            ?.conversion(decoding, server.encoders(), refused, maxHeight)
        val file = if (conversion == null) whole else whole.converted
        val audio = if (keepTracks) now.audio else file.startAudio(levels)
        val (subtitles, forcedOnly) = if (keepTracks) StartSubtitles(now.subtitles, now.forcedOnly) else file.startSubtitles(levels, audio)
        val at = start.version.partStart(start.part) + start.atMs
        shown.update { it.copy(version = start.version, part = start.part, positionMs = at, targetMs = at, bufferedMs = at,
            audio = audio, subtitles = subtitles, forcedOnly = forcedOnly, waiting = keepTracks, conversion = conversion) }
        fileOpen = false
        atHand = LongRange.EMPTY
        outdated = false
        // What the last load still has to say is of another place, and its end is not this one's.
        load = 0
        val opened = if (conversion == null) EngineFile(server.source(file)).also { stream = null } else {
            val fonts = if (file.fonts.isEmpty()) null else server.fonts(file)
            val request = StreamRequest(conversion, start.atMs, exact, fonts = file.fonts.isNotEmpty() && fonts == null)
            stream = request
            val stream = server.stream(file, request, reporter?.session.orEmpty())
            if (loadedMs == null) warmed = stream.warmed
            EngineFile(stream.source, piped = true, fonts = fonts)
        }
        // What is asked for is what the chip decodes.
        load = engine.load(opened, start.atMs, now.paused, conversion != null || file.video?.let(decoding::hardware) ?: true,
            engineTrack(file, audio), engineTrack(file, subtitles))
    }

    private suspend fun engineTrack(file: MediaFile, track: AudioTrack?) = track?.let { chosen ->
        chosen.externalId?.let { EngineTrack.Beside(server.source(file, it), chosen.title, chosen.lang) }
            ?: EngineTrack.Inside(file.audio.filter { it.idx != null }.indexOf(chosen) + 1, chosen.idx.takeIf { now.conversion == null })
    }

    private suspend fun engineTrack(file: MediaFile, track: SubtitleTrack?) = track?.let { chosen ->
        chosen.externalId?.let { EngineTrack.Beside(server.source(file, it), chosen.title, chosen.lang) }
            ?: EngineTrack.Inside(file.subtitles.filter { it.idx != null }.indexOf(chosen) + 1, chosen.idx.takeIf { now.conversion == null })
    }

    private fun take(event: EngineEvent) {
        val base = now.version?.partStart(now.part) ?: return
        when (event) {
            is EngineEvent.Loaded -> {
                fileOpen = true
                if (loadedMs == null) loadedMs = clock() - pressedAt
            }
            is EngineEvent.Arrived -> arrived()
            is EngineEvent.Position -> {
                // Before it has arrived the engine still says where it was, or the start of the file.
                if (now.phase != PlayPhase.PLAYING || now.targetMs != null) return
                shown.update { it.copy(positionMs = base + event.ms) }
                if (retriedAt?.let { now.positionMs - it > STEADY_MS } == true) retriedAt = null
                if (clock() - arrivedAt > STEADY_MS) {
                    roomAgain = false
                    waitedForRoom = false
                }
                reporter?.tick(now.paused)
                makeNextReady()
            }
            is EngineEvent.Buffered -> {
                // An exact stream brings its sound from the keyframe before, and its picture from where it was asked to start.
                event.within?.let { atHand = maxOf(it.first, stream?.takeIf { it.exact }?.startMs ?: 0)..it.last }
                shown.update { it.copy(bufferedMs = base + event.ms) }
            }
            is EngineEvent.Lost -> {
                val version = now.version ?: return
                // What is being opened takes the new screen by itself.
                if (stream == null || opening?.isActive == true) return
                if (steering?.isActive == true) {
                    outdated = true
                    return
                }
                val at = reachable(now.placeMs)
                shown.update { it.copy(targetMs = at, waiting = true) }
                opening = scope.launch { guarded { play(version.locate(at), keepTracks = true, exact = true) } }
            }
            is EngineEvent.Waiting -> shown.update { it.copy(waiting = event.waiting) }
            is EngineEvent.Ended -> ended(event.failed)
        }
    }

    private fun arrived() {
        if (now.phase == PlayPhase.FAILED) return
        fileOpen = true
        arrivedAt = clock()
        // While the person is still choosing a place, this is an earlier one.
        if (steering?.isActive == true) return
        // The engine also says this when it is given a new screen to draw on. Nothing has moved then.
        val moved = now.targetMs != null
        shown.update { it.copy(phase = PlayPhase.PLAYING, positionMs = it.placeMs, targetMs = null, waiting = false,
            startedMs = it.startedMs ?: if (it.paused) null else clock() - pressedAt) }
        if (moved) tell()
    }

    // One that was paused before its first picture has not been watched, and can wait for hours behind
    // another app. It has nothing to tell until it plays.
    private fun tell() {
        val reporter = reporter ?: return
        if (reporter.begun) reporter.change(now.paused)
        else if (!now.paused && now.phase == PlayPhase.PLAYING) {
            reporter.begin(false, ProgressReport.Timings(loadedMs, now.startedMs), engine.stats(), warmed)
        }
    }

    // The server holds a warm-up for 30 seconds. One that is refused is not asked for again.
    private fun makeNextReady() {
        val next = now.next ?: return
        if (readied || now.leftMs?.let { it <= READY_MS } != true) return
        readied = true
        scope.launch { server.makeReady(next.id, decoding) }
    }

    private fun report() = ProgressReport("", 0, now.detail?.id ?: 0, now.file?.id ?: 0, now.placeMs, "",
        if (now.conversion == null) "direct" else "transcode",
        now.audio?.idx, now.subtitles?.idx)

    suspend fun stats(): EngineStats = engine.stats().await()

    private fun ended(failed: Boolean) {
        val version = now.version ?: return
        val file = now.file ?: return
        val at = now.positionMs - version.partStart(now.part)
        // The engine cannot be relied on to tell an end from a break, so the place it has reached decides.
        val whole = file.durationMs?.let { now.phase == PlayPhase.PLAYING && now.targetMs == null && at >= it - END_MS }
            ?: (!failed && stream == null && now.phase == PlayPhase.PLAYING)
        // A file can be longer than its picture and its sound. Near the end, a second end at the same place is one.
        // The same goes for a stream of it. Of one whose length nobody knows there is nothing else to go by.
        val stuck = !failed && fileOpen && retriedAt?.let { abs(now.positionMs - it) < SAME_MS } == true &&
            (now.lengthMs?.let { now.positionMs >= it / 10 * 9 } ?: (stream != null))
        if (!whole && !stuck) return broke()
        if (now.part < version.files.lastIndex) {
            opening = scope.launch { guarded { play(PlayStart(version, now.part + 1, 0)) } }
            return
        }
        shown.update { it.copy(positionMs = it.lengthMs ?: it.positionMs, targetMs = null) }
        val next = now.next?.takeIf { nextByItself() && !now.staying }
        if (next != null) open(next.id)
        else {
            finish()
            shown.update { it.copy(phase = PlayPhase.FINISHED) }
        }
    }

    // An end before the file's own is not the end of the item. It is asked for once more from where it
    // got to, and then the person is told. It never counts as watched and never starts the next one.
    private fun broke() {
        val version = now.version ?: return
        shown.update { it.copy(waiting = true) }
        opening = scope.launch {
            guarded {
                val file = now.file ?: return@guarded
                if (!server.available(file)) return@guarded fail(PlayFailure(PlayProblem.DISK, "unavailable · 503"))
                val asked = stream?.takeIf { !fileOpen }
                if (if (asked != null) !canAskAgain(file, asked) else retriedAt != null) {
                    return@guarded fail(PlayFailure(PlayProblem.STREAM))
                }
                // The person can have chosen another place while the server was asked.
                val at = now.placeMs
                if (asked == null) retriedAt = at
                play(version.locate(at), keepTracks = true, exact = asked?.exact == true)
            }
        }
    }

    // The engine cannot say why it was refused a stream. Asked to get the same one ready, the server can,
    // and where there is room after all, the next try finds it waiting. False when that has been tried.
    private suspend fun canAskAgain(file: MediaFile, request: StreamRequest): Boolean {
        suspend fun ask() = server.prepare(file, request, request.startMs)
        try {
            try {
                ask()
            } catch (e: ApiError.TooMany) {
                delay((e.retryAfterSeconds ?: 3) * 1_000)
                ask()
            }
        } catch (e: ApiError.Busy) {
            // Another device's warm-up makes way for a stream, though not for this question.
            if (e.reason == "warmup" && !roomAgain) return true.also { roomAgain = true }
            // Another playback has just started. That passes, and is waited for once.
            if (e.reason != "starting" || waitedForRoom) throw e
            delay((e.retryAfterSeconds ?: 5) * 1_000)
            waitedForRoom = true
            return true
        } catch (e: ApiError.Unsupported) {
            if (e.reason.isNotEmpty()) throw e
            val height = e.maxHeight
            if (height != null && request.conversion.maxHeight.let { it == null || it > height }) maxHeight = height
            else if (!refused.add(request.conversion.codec)) throw e
            return true
        }
        return !roomAgain.also { roomAgain = true }
    }

    // The last second of an item is as far as one can go in it.
    private fun reachable(ms: Long) = ms.coerceIn(0, now.lengthMs?.let { maxOf(0, it - 1_000) } ?: Long.MAX_VALUE)

    private suspend fun guarded(block: suspend () -> Unit) = try {
        block()
    } catch (e: ApiError) {
        fail(e)
    }

    private fun fail(e: ApiError) {
        if (e is ApiError.SignedOut || e is ApiError.InstanceChanged) {
            finish()
            shown.update { it.copy(phase = PlayPhase.SIGNED_OUT) }
            return
        }
        fail(when (e) {
            is ApiError.NoAnswer -> PlayFailure(PlayProblem.AWAY)
            is ApiError.Busy -> PlayFailure(PlayProblem.BUSY, "busy · 503", reason = e.reason, holders = e.holders)
            is ApiError.Unsupported -> PlayFailure(if (e.reason == "dolby_vision") PlayProblem.DOLBY else PlayProblem.SERVER)
            is ApiError.Http -> PlayFailure(when (e.status) {
                404 -> PlayProblem.GONE
                503 -> PlayProblem.DISK
                else -> PlayProblem.SERVER
            }, e.status.toString())
            else -> PlayFailure(PlayProblem.SERVER)
        })
    }

    private fun fail(failure: PlayFailure) {
        val reached = now.placeMs
        val could = now.conversion != null && failure.problem in setOf(PlayProblem.BUSY, PlayProblem.DOLBY, PlayProblem.STREAM, PlayProblem.SERVER)
        finish()
        shown.update { it.copy(phase = PlayPhase.FAILED, failure = failure.copy(asItIs = could), positionMs = reached, targetMs = null, waiting = false) }
    }

    /** Tries again from where it stopped, as a playback of its own. */
    fun retry() {
        val id = now.detail?.id
        if (id == null || now.version == null) asked?.invoke()
        else open(id, file = now.file?.id, atMs = now.positionMs, asItIs = asItIs)
    }

    /** Plays the file without converting it, in software where it has to be. */
    fun playAsItIs() {
        if (now.failure?.problem == PlayProblem.DOLBY) unmappedToo = true
        open(now.detail?.id ?: return, file = now.file?.id, atMs = now.positionMs, asItIs = true)
    }

    fun pause(paused: Boolean) {
        if (now.paused == paused || now.phase == PlayPhase.FAILED || now.phase == PlayPhase.FINISHED) return
        shown.update { it.copy(paused = paused) }
        engine.pause(paused)
        tell()
    }

    /** Moves the place that a seek will go to. It goes once the person stops choosing, or at [settle]. */
    fun steer(byMs: Long) {
        if (now.phase != PlayPhase.PLAYING) return
        val to = reachable(now.placeMs + byMs)
        shown.update { it.copy(targetMs = to) }
        steering?.cancel()
        steering = scope.launch {
            delay(CHOOSING_MS)
            steering = null
            seek(to)
        }
    }

    /** Goes to the place that was chosen, now. False when none was being chosen. */
    fun settle(): Boolean {
        val to = now.targetMs
        if (steering?.isActive != true || to == null) return false
        steering?.cancel()
        steering = null
        seek(to)
        return true
    }

    private fun seek(to: Long) {
        val version = now.version ?: return
        val from = now.positionMs
        shown.update { it.copy(targetMs = to) }
        retriedAt = null
        val place = version.locate(to)
        val exact = abs(to - from) <= SHORT_MS
        if (place.part == now.part && fileOpen && opening?.isActive != true && (stream == null || place.atMs in atHand && !outdated)) {
            engine.seek(place.atMs, exact)
        } else {
            // Another part, what is being opened again after a break, or a place that the stream has not got to.
            opening?.cancel()
            opening = scope.launch { guarded { play(place, keepTracks = place.part == now.part, exact) } }
        }
    }

    // A stream cannot seek, and a track of it that was not playing starts where its buffer ends
    // (05-playback.md, rule 8). So another track inside it takes another stream, from the same place.
    private fun switch(inside: Boolean, change: suspend () -> Unit) {
        val version = now.version ?: return
        if (stream == null || !inside) {
            scope.launch { guarded { change() } }
            return
        }
        // A place that is being chosen takes the tracks with it.
        if (steering?.isActive == true) {
            outdated = true
            return
        }
        opening?.cancel()
        val at = reachable(now.placeMs)
        shown.update { it.copy(targetMs = at, waiting = true) }
        opening = scope.launch { guarded { play(version.locate(at), keepTracks = true, exact = true) } }
    }

    fun audio(track: AudioTrack) {
        val file = now.file ?: return
        if (track == now.audio) return
        shown.update { it.copy(audio = track) }
        remember(choice.picking(track))
        switch(track.externalId == null) { engine.audio(engineTrack(file, track)) }
    }

    fun subtitles(pick: SubtitlePick) {
        val file = now.file ?: return
        val kept = choice.picking(pick, file)
        val track = when (pick) {
            SubtitlePick.Off -> null
            SubtitlePick.ForcedOnly -> file.startSubtitles(listOfNotNull(kept), now.audio).track
            is SubtitlePick.Track -> pick.track
        }
        shown.update { it.copy(subtitles = track, forcedOnly = pick == SubtitlePick.ForcedOnly) }
        remember(kept)
        switch(track != null && track.externalId == null) { engine.subtitles(engineTrack(file, track)) }
    }

    /** A pick changes one half of it. The other stays as the most specific choice has it. */
    private val choice get() = levels.firstOrNull() ?: TrackPrefs(subMode = "off")

    // One made in a film lasts as long as the film plays (7.8).
    private fun remember(choice: TrackPrefs?) {
        picked = choice ?: return
        levels = listOf(choice) + now.detail?.levels.orEmpty()
        val id = now.detail?.keepsPicks ?: return
        reports.keep { server.remember(id, choice) }
    }

    fun look(look: SubtitleLook) = engine.look(look)

    fun stay() = shown.update { it.copy(staying = true) }

    fun next() {
        now.next?.let { open(it.id) }
    }

    /** Plays another version from the same place. */
    fun version(file: Long) {
        val detail = now.detail ?: return
        if (now.version?.files?.any { it.id == file } != true) open(detail.id, file = file, atMs = now.placeMs)
    }

    // The last report of the item, while the state still says where it is.
    private fun finish() {
        opening?.cancel()
        steering?.cancel()
        steering = null
        load = 0
        reporter?.stop(engine.stats())
        reporter = null
        engine.stop()
    }

    /** The person leaves the player. The engine is free for the next visit. */
    fun close() {
        finish()
        listening.cancel()
    }

    private companion object {
        /** How long after the last press a chosen place counts as chosen. */
        const val CHOOSING_MS = 600L
        /** A short hop lands where it was asked to. A longer one lands on the keyframe before. */
        const val SHORT_MS = 60_000L
        /** An end this close to the file's own is the end. */
        const val END_MS = 5_000L
        const val STEADY_MS = 30_000L
        const val SAME_MS = 2_000L
        /** How long before the end the next episode is got ready. */
        const val READY_MS = 25_000L
    }
}

/** The server as one person's player sees it. */
class PersonPlayServer(
    private val signIns: SignIns, private val sync: LibrarySync, private val userId: Long, private val instance: String,
    private val warmUp: WarmUp? = null, private val fonts: Fonts? = null, private val marks: Marks = Marks.None,
    /** Runs what has to be finished, and is not waited for, beside the playback and after it. */
    private val beside: (suspend () -> Unit) -> Unit,
) : PlayServer {
    // A refused token that could not be taken out of storage is refused all the same.
    private suspend fun <T> ask(call: suspend () -> T): T = try {
        call()
    } catch (_: SignInStorageUnavailable) {
        throw ApiError.SignedOut()
    }

    private val unkept = mutableListOf<Pair<ItemDetail, String>>()

    override suspend fun detail(id: Long): ItemDetail =
        marks.around(Marks.Step.DETAILS) { ask { sync.askDetail(userId, instance, id) } }.also { unkept += it }.first
    override fun keep() {
        val answers = unkept.toList()
        unkept.clear()
        for ((detail, body) in answers) beside {
            try {
                marks.around(Marks.Step.KEEP) { sync.keepDetail(userId, instance, detail, body) }
            } catch (_: CopyStorageException) {
                // A copy that cannot be written is no reason to play nothing.
            }
        }
    }
    override suspend fun chosen(id: Long) = try {
        sync.detail(userId, instance, id)?.chosen
    } catch (_: CopyStorageException) {
        null
    }
    override suspend fun source(file: MediaFile, external: Long?) = ask {
        signIns.media(userId, instance, if (external == null) "/files/${file.id}/raw" else "/files/${file.id}/external/$external")
    }
    override suspend fun encoders() = ask { signIns.encoders(userId, instance) }
    override suspend fun stream(file: MediaFile, request: StreamRequest, session: String) = ask {
        val ticket = warmUp?.claim(WarmUp.Key(instance, userId, file.id, request))
        Stream(signIns.media(userId, instance, "/files/${file.id}/transcode.mkv", request.query(session, ticket)), ticket != null)
    }
    override suspend fun prepare(file: MediaFile, request: StreamRequest?, atMs: Long) {
        val body = request?.body() ?: buildJsonObject { put("mode", "direct"); put("start_ms", atMs) }
        val ticket = suspend { ask { signIns.prepare(userId, instance, file.id, body) } }
        if (request == null || warmUp == null) ticket()
        else warmUp.start(WarmUp.Key(instance, userId, file.id, request.copy(fonts = false)), ticket)
    }
    override suspend fun fonts(file: MediaFile, wait: Boolean) = fonts?.of(instance, file, wait) { idx, begin ->
        ask { signIns.attachment(userId, instance, file, idx, begin) }
    }
    override suspend fun available(file: MediaFile) = ask { signIns.file(userId, instance, file.id).available }
    override suspend fun remember(id: Long, prefs: TrackPrefs) = ask { signIns.setPrefs(userId, instance, id, prefs) }
    suspend fun report(report: ProgressReport) = ask { signIns.progress(userId, instance, report) }
}
