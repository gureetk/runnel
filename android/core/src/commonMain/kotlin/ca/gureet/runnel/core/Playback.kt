// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlin.math.abs
import kotlin.uuid.Uuid
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

/** What the player asks of the person's server. Each call throws [ApiError]. */
interface PlayServer {
    suspend fun detail(id: Long): ItemDetail
    /** A file of the version that the person chose for the item on this device. */
    suspend fun chosen(id: Long): Long? = null
    /** The file's own bytes, or those of a track's file beside it. */
    suspend fun source(file: MediaFile, external: Long? = null): MediaSource
    /** Whether the file can be read at this moment. */
    suspend fun available(file: MediaFile): Boolean
    /** Keeps a choice of tracks for a series. */
    suspend fun remember(series: Long, prefs: TrackPrefs)
}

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
    SERVER,
}

/** [code] is for whoever has to help. */
data class PlayFailure(val problem: PlayProblem, val code: String? = null)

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
) {
    val file: MediaFile? get() = version?.files?.getOrNull(part)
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
    /** Whether the device's own decoder takes the video. */
    private val hardware: (VideoTrack) -> Boolean = { true },
) {
    private val shown = MutableStateFlow(PlayerState())
    val state: StateFlow<PlayerState> = shown.asStateFlow()
    private val now get() = shown.value

    private var reporter: Reporter? = null
    private var prefs: TrackPrefs? = null
    private var prefsOf: Long? = null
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

    // The engine is there before and after this visit, and each of its events is heard by one.
    private val listening = scope.launch { for (event in engine.events) if (event.load == load) take(event) }

    fun open(id: Long, fromStart: Boolean = false, file: Long? = null, atMs: Long? = null) {
        finish()
        asked = { open(id, fromStart, file, atMs) }
        pressedAt = clock()
        loadedMs = null
        retriedAt = null
        val before = now.takeIf { it.detail?.id == id }
        shown.value = PlayerState(detail = before?.detail, paused = before?.paused == true && atMs != null)
        opening = scope.launch {
            try {
                val detail = server.detail(id)
                // What was picked before goes on in the same series or film, saved or not.
                val about = detail.seriesId ?: detail.id
                if (about != prefsOf) prefs = detail.prefs
                prefsOf = about
                shown.update { it.copy(detail = detail) }
                val start = detail.start(file ?: server.chosen(id), fromStart, atMs)
                    ?: return@launch fail(PlayFailure(PlayProblem.GONE))
                if (!start.version.available) return@launch fail(PlayFailure(PlayProblem.DISK))
                reporter = Reporter(reports, Uuid.random().toString(), clock, ::report)
                play(start)
            } catch (e: ApiError) {
                fail(e)
            }
        }
    }

    // Starts a part. The tracks are chosen for each file by the same rule, since each has its own.
    private suspend fun play(start: PlayStart, keepTracks: Boolean = false) {
        val file = start.version.files[start.part]
        val audio = if (keepTracks) now.audio else file.startAudio(prefs)
        val subtitles = if (keepTracks) now.subtitles else file.startSubtitles(prefs, audio)
        val at = start.version.partStart(start.part) + start.atMs
        shown.update { it.copy(version = start.version, part = start.part, positionMs = at, targetMs = at, bufferedMs = at,
            audio = audio, subtitles = subtitles, forcedOnly = prefs?.subMode == "forced", waiting = keepTracks) }
        fileOpen = false
        val source = server.source(file)
        load = engine.load(source, start.atMs, now.paused, file.video?.let(hardware) ?: true,
            engineTrack(file, audio), engineTrack(file, subtitles))
    }

    private suspend fun engineTrack(file: MediaFile, track: AudioTrack?) = track?.let { chosen ->
        chosen.externalId?.let { EngineTrack.Beside(server.source(file, it), chosen.title, chosen.lang) }
            ?: EngineTrack.Inside(file.audio.filter { it.idx != null }.indexOf(chosen) + 1, chosen.idx ?: -1)
    }

    private suspend fun engineTrack(file: MediaFile, track: SubtitleTrack?) = track?.let { chosen ->
        chosen.externalId?.let { EngineTrack.Beside(server.source(file, it), chosen.title, chosen.lang) }
            ?: EngineTrack.Inside(file.subtitles.filter { it.idx != null }.indexOf(chosen) + 1, chosen.idx ?: -1)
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
                reporter?.tick(now.paused)
            }
            is EngineEvent.Buffered -> shown.update { it.copy(bufferedMs = base + event.ms) }
            is EngineEvent.Waiting -> shown.update { it.copy(waiting = event.waiting) }
            is EngineEvent.Ended -> ended(event.failed)
        }
    }

    private fun arrived() {
        if (now.phase == PlayPhase.FAILED) return
        fileOpen = true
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
            reporter.begin(false, ProgressReport.Timings(loadedMs, now.startedMs), engine.stats())
        }
    }

    private fun report() = ProgressReport("", 0, now.detail?.id ?: 0, now.file?.id ?: 0, now.placeMs, "", "direct",
        now.audio?.idx, now.subtitles?.idx)

    suspend fun stats(): EngineStats = engine.stats().await()

    private fun ended(failed: Boolean) {
        val version = now.version ?: return
        val file = now.file ?: return
        val at = now.positionMs - version.partStart(now.part)
        // The engine cannot be relied on to tell an end from a break, so the place it has reached decides.
        val whole = file.durationMs?.let { now.phase == PlayPhase.PLAYING && now.targetMs == null && at >= it - END_MS }
            ?: (!failed && now.phase == PlayPhase.PLAYING)
        // A file can be longer than its picture and its sound. Near the end, a second end at the same place is one.
        val stuck = !failed && retriedAt?.let { abs(now.positionMs - it) < SAME_MS } == true &&
            now.lengthMs?.let { now.positionMs >= it / 10 * 9 } == true
        if (!whole && !stuck) return broke()
        if (now.part < version.files.lastIndex) {
            opening = scope.launch { guarded { play(PlayStart(version, now.part + 1, 0)) } }
            return
        }
        shown.update { it.copy(positionMs = it.lengthMs ?: it.positionMs, targetMs = null) }
        val next = now.next?.takeIf { nextByItself() && !now.staying }
        if (next != null) open(next.id, fromStart = false)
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
                if (retriedAt != null) return@guarded fail(PlayFailure(PlayProblem.STREAM))
                // The person can have chosen another place while the server was asked.
                val at = now.placeMs
                retriedAt = at
                play(version.locate(at), keepTracks = true)
            }
        }
    }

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
        finish()
        shown.update { it.copy(phase = PlayPhase.FAILED, failure = failure, positionMs = reached, targetMs = null, waiting = false) }
    }

    /** Tries again from where it stopped, as a playback of its own. */
    fun retry() {
        val id = now.detail?.id
        if (id == null || now.version == null) asked?.invoke() else open(id, file = now.file?.id, atMs = now.positionMs)
    }

    fun pause(paused: Boolean) {
        if (now.paused == paused || now.phase == PlayPhase.FAILED || now.phase == PlayPhase.FINISHED) return
        shown.update { it.copy(paused = paused) }
        engine.pause(paused)
        tell()
    }

    /** Moves the place that a seek will go to. It goes once the person stops choosing, or at [settle]. */
    fun steer(byMs: Long) {
        val length = now.lengthMs
        if (now.phase != PlayPhase.PLAYING) return
        val to = (now.placeMs + byMs).coerceIn(0, length?.let { maxOf(0, it - 1_000) } ?: Long.MAX_VALUE)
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
        if (place.part == now.part && fileOpen && opening?.isActive != true) engine.seek(place.atMs, exact = abs(to - from) <= SHORT_MS)
        else {
            // Another part, or what is being opened again after a break.
            opening?.cancel()
            opening = scope.launch { guarded { play(place, keepTracks = place.part == now.part) } }
        }
    }

    fun audio(track: AudioTrack) {
        val file = now.file ?: return
        if (track == now.audio) return
        shown.update { it.copy(audio = track) }
        remember((prefs ?: TrackPrefs(subMode = "off")).picking(track))
        scope.launch { guarded { engine.audio(engineTrack(file, track)) } }
    }

    fun subtitles(pick: SubtitlePick) {
        val file = now.file ?: return
        val choice = (prefs ?: TrackPrefs(subMode = "off"))
        val track = when (pick) {
            SubtitlePick.Off -> null
            SubtitlePick.ForcedOnly -> file.startSubtitles(choice.copy(subMode = "forced"), now.audio)
            is SubtitlePick.Track -> pick.track
        }
        shown.update { it.copy(subtitles = track, forcedOnly = pick == SubtitlePick.ForcedOnly) }
        remember(choice.picking(pick))
        scope.launch { guarded { engine.subtitles(engineTrack(file, track)) } }
    }

    // A choice belongs to the series. One made in a film lasts as long as the film plays (7.8).
    private fun remember(choice: TrackPrefs?) {
        prefs = choice ?: return
        val series = now.detail?.takeIf { it.type == ItemType.EPISODE }?.seriesId ?: return
        reports.keep { server.remember(series, choice) }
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
    }
}

/** The server as one person's player sees it. */
class PersonPlayServer(
    private val signIns: SignIns, private val sync: LibrarySync, private val userId: Long, private val instance: String,
) : PlayServer {
    // A refused token that could not be taken out of storage is refused all the same.
    private suspend fun <T> ask(call: suspend () -> T): T = try {
        call()
    } catch (_: SignInStorageUnavailable) {
        throw ApiError.SignedOut()
    }

    override suspend fun detail(id: Long) = ask { sync.fetchDetail(userId, instance, id, toPlay = true) }
    override suspend fun chosen(id: Long) = try {
        sync.detail(userId, instance, id)?.chosen
    } catch (_: CopyStorageException) {
        null
    }
    override suspend fun source(file: MediaFile, external: Long?) = ask {
        signIns.media(userId, instance, if (external == null) "/files/${file.id}/raw" else "/files/${file.id}/external/$external")
    }
    override suspend fun available(file: MediaFile) = ask { signIns.file(userId, instance, file.id).available }
    override suspend fun remember(series: Long, prefs: TrackPrefs) = ask { signIns.setPrefs(userId, instance, series, prefs) }
    suspend fun report(report: ProgressReport) = ask { signIns.progress(userId, instance, report) }
}
