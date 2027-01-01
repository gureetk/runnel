// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlin.test.*
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.currentTime
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest

/** Plays nothing, and says what the test tells it to. */
private class FakeEngine : PlayerEngine {
    override val events = Channel<EngineEvent>(Channel.UNLIMITED)
    val calls = mutableListOf<String>()
    var load = 0
    var stats = EngineStats("mediacodec", true, 3)
    override fun load(source: MediaSource, atMs: Long, paused: Boolean, hardware: Boolean, audio: EngineTrack?,
        subtitles: EngineTrack?): Int {
        calls += "load ${source.url} at $atMs audio ${name(audio)} subtitles ${name(subtitles)}" +
            (if (paused) " paused" else "") + if (hardware) "" else " in software"
        return ++load
    }
    private fun name(track: EngineTrack?) = when (track) {
        null -> "none"
        is EngineTrack.Inside -> "${track.order}/${track.index}"
        is EngineTrack.Beside -> track.source.url
    }
    override fun pause(paused: Boolean) { calls += if (paused) "pause" else "play" }
    override fun seek(ms: Long, exact: Boolean) { calls += "seek $ms" + if (exact) " exactly" else "" }
    override fun audio(track: EngineTrack?) { calls += "audio ${name(track)}" }
    override fun subtitles(track: EngineTrack?) { calls += "subtitles ${name(track)}" }
    override fun look(look: SubtitleLook) = Unit
    override fun stats() = CompletableDeferred(stats)
    override fun stop() { calls += "stop" }
    override fun release() = Unit
}

private class FakeServer(vararg details: ItemDetail) : PlayServer {
    val details = details.associateBy { it.id }.toMutableMap()
    var failure: ApiError? = null
    var diskHere = true
    var gate: CompletableDeferred<Unit>? = null
    val chosen = mutableMapOf<Long, Long>()
    val remembered = mutableListOf<Pair<Long, TrackPrefs>>()
    val reports = mutableListOf<ProgressReport>()
    var reportFailure: ApiError? = null
    override suspend fun detail(id: Long) = failure?.let { throw it } ?: details[id] ?: throw ApiError.Http(404, null)
    override suspend fun source(file: MediaFile, external: Long?) = MediaSource("${file.id}" + (external?.let { "+$it" } ?: ""))
    override suspend fun available(file: MediaFile): Boolean {
        gate?.await()
        return failure?.let { throw it } ?: diskHere
    }
    override suspend fun chosen(id: Long) = chosen[id]
    override suspend fun remember(series: Long, prefs: TrackPrefs) { remembered += series to prefs }
    fun report(report: ProgressReport) { reportFailure?.let { throw it }; reports += report }
    val told get() = reports.map { "${it.itemId} ${it.seq} ${it.state} ${it.positionMs}" }
}

@OptIn(ExperimentalCoroutinesApi::class)
class PlaybackTest {
    private val minute = 60_000L
    private val english = AudioTrack(1, lang = "eng", channels = 6, default = true)
    private val japanese = AudioTrack(2, lang = "jpn", channels = 2)
    private val talk = AudioTrack(3, lang = "eng", channels = 2, comment = true)
    private val full = SubtitleTrack(4, lang = "eng", title = "Full")
    private val beside = SubtitleTrack(null, externalId = 9, lang = "fra")
    private fun file(id: Long, part: Int = 0, length: Long? = 24 * minute, chapters: List<Chapter> = emptyList()) =
        MediaFile(id, part = part, durationMs = length, audio = listOf(english, japanese, talk), subtitles = listOf(full, beside),
            chapters = chapters, video = VideoTrack("h264"))
    private fun episode(id: Long, next: Long? = id + 1, files: List<MediaFile> = listOf(file(id * 10)), at: Long = 0) =
        ItemDetail(id, 1, files, type = ItemType.EPISODE, title = "Episode $id", seriesId = 7, seriesTitle = "Harbor Lantern",
            season = 1, episode = id.toInt(), next = next?.let { NextEpisode(it, "Episode $it", 1, it.toInt()) },
            state = WatchState(at, false, files.first().id), prefs = TrackPrefs("eng", null, "off"))

    private class Stage(val test: TestScope, vararg details: ItemDetail, byItself: Boolean = true) {
        val engine = FakeEngine()
        val server = FakeServer(*details)
        val reports = Reports(test.backgroundScope)
        val playback = Playback(test.backgroundScope, engine, server, PersonReports(reports, "Iris") { server.report(it) }, { test.currentTime }, { byItself })
        val state get() = playback.state.value
        fun say(event: (Int) -> EngineEvent) {
            engine.events.trySend(event(engine.load))
            test.runCurrent()
        }
        fun open(id: Long, fromStart: Boolean = false) {
            playback.open(id, fromStart)
            test.runCurrent()
        }
        fun start(id: Long) {
            open(id)
            say { EngineEvent.Loaded(it) }
            say { EngineEvent.Arrived(it) }
        }
        fun at(ms: Long) = say { EngineEvent.Position(it, ms) }
        fun end(failed: Boolean = false) = say { EngineEvent.Ended(it, failed) }
        fun pass(ms: Long) {
            test.advanceTimeBy(ms)
            test.runCurrent()
        }
        fun close() {
            playback.close()
            test.runCurrent()
        }
    }

    @Test
    fun aResumeReportsNothingUntilItIsThere() = runTest {
        val it = Stage(this, episode(1, at = 8 * minute))
        it.open(1)
        assertEquals("load 10 at 480000 audio 1/1 subtitles none", it.engine.calls.last())
        it.at(0)
        it.pass(30_000)
        assertEquals(emptyList(), it.server.told)
        assertEquals(PlayPhase.OPENING, it.state.phase)
        it.say { load -> EngineEvent.Loaded(load) }
        it.pass(250)
        it.say { load -> EngineEvent.Arrived(load) }
        assertEquals(listOf("1 1 playing 480000"), it.server.told)
        val first = it.server.reports.single()
        assertEquals(ProgressReport.Timings(30_000, 30_250), first.timings)
        assertEquals(ProgressReport.Stats("mediacodec", true, 3), first.stats)
        assertEquals(1, first.audioIdx)
        // A keyframe before the place.
        it.at(478_000)
        it.pass(9_000)
        it.at(487_000)
        assertEquals(1, it.server.told.size)
        it.pass(1_500)
        it.at(488_500)
        it.close()
        assertEquals(listOf("1 2 playing 488500", "1 3 stopped 488500"), it.server.told.drop(1))
        assertEquals(1, it.server.reports.map { report -> report.session }.toSet().size)
        assertEquals(3, it.server.reports.last().stats?.dropped)
    }

    @Test
    fun aFilmLeftBeforeItStartedKeepsItsPlace() = runTest {
        val it = Stage(this, episode(1, at = 8 * minute))
        it.open(1)
        it.say { load -> EngineEvent.Loaded(load) }
        it.at(0)
        it.close()
        it.pass(600_000)
        assertEquals(emptyList(), it.server.told)
    }

    @Test
    fun aPauseASeekAndAResumeAreToldAtOnce() = runTest {
        val it = Stage(this, episode(1))
        it.start(1)
        it.at(60_000)
        it.playback.pause(true)
        runCurrent()
        // Three quick presses make one seek. Nothing moves until the person stops choosing.
        repeat(3) { _ -> it.playback.steer(10_000) }
        assertEquals(90_000, it.state.placeMs)
        it.at(60_100)
        assertEquals(90_000, it.state.placeMs)
        it.pass(700)
        assertEquals("seek 90000 exactly", it.engine.calls.last())
        it.say { load -> EngineEvent.Arrived(load) }
        assertNull(it.state.targetMs)
        it.playback.pause(false)
        runCurrent()
        assertEquals(listOf("1 1 playing 0", "1 2 paused 60000", "1 3 paused 90000", "1 4 playing 90000"), it.server.told)
        it.playback.steer(5 * minute)
        assertTrue(it.playback.settle())
        assertEquals("seek 390000", it.engine.calls.last())
        assertFalse(it.playback.settle())
        // Leaving while it is on its way keeps the place that was chosen.
        it.close()
        assertEquals("1 5 stopped 390000", it.server.told.last())
    }

    @Test
    fun aSeekStaysInsideTheFile() = runTest {
        val it = Stage(this, episode(1))
        it.start(1)
        it.playback.steer(-10_000)
        assertEquals(0, it.state.placeMs)
        it.playback.steer(100 * minute)
        assertEquals(24 * minute - 1_000, it.state.placeMs)
    }

    @Test
    fun theNextEpisodeStartsOnTheTracksThatWerePicked() = runTest {
        val it = Stage(this, episode(1), episode(2), episode(3, next = null))
        it.start(1)
        it.playback.audio(japanese)
        it.playback.subtitles(SubtitlePick.Track(full))
        runCurrent()
        assertEquals(listOf("audio 2/2", "subtitles 1/4"), it.engine.calls.takeLast(2))
        val choice = TrackPrefs("jpn", "eng", "on", null, 2, "Full", false)
        assertEquals(7L to choice, it.server.remembered.last())
        it.at(23 * minute)
        assertFalse(it.state.offersNext)
        it.at(24 * minute - 20_000)
        assertTrue(it.state.offersNext)
        assertEquals(20_000, it.state.leftMs)
        it.at(24 * minute - 40)
        it.end()
        assertEquals("1 2 stopped 1440000", it.server.told.last())
        assertEquals("load 20 at 0 audio 2/2 subtitles 1/4", it.engine.calls.last())
        assertEquals(2, it.state.detail?.id)
        it.say { load -> EngineEvent.Arrived(load) }
        assertEquals("2 1 playing 0", it.server.told.last())
        assertEquals(2, it.server.reports.map { report -> report.session }.toSet().size)
        // A commentary plays, and is not what the next one starts on.
        it.playback.audio(talk)
        it.playback.next()
        runCurrent()
        assertEquals("load 30 at 0 audio 2/2 subtitles 1/4", it.engine.calls.last())
        assertEquals(2, it.server.remembered.size)
        it.say { load -> EngineEvent.Arrived(load) }
        it.at(24 * minute)
        it.end()
        assertEquals(PlayPhase.FINISHED, it.state.phase)
    }

    @Test
    fun theNextOneWaitsWhenThePersonWantsThat() = runTest {
        val off = Stage(this, episode(1), episode(2), byItself = false)
        off.start(1)
        off.at(24 * minute - 100)
        assertTrue(off.state.offersNext)
        off.end()
        assertEquals(PlayPhase.FINISHED, off.state.phase)

        val hidden = Stage(this, episode(1), episode(2))
        hidden.start(1)
        hidden.at(24 * minute - 10_000)
        hidden.playback.stay()
        assertFalse(hidden.state.offersNext)
        hidden.at(24 * minute - 100)
        hidden.end()
        assertEquals(PlayPhase.FINISHED, hidden.state.phase)
        assertEquals("1 2 stopped 1440000", hidden.server.told.last())
    }

    @Test
    fun theCreditsOfferTheNextOne() {
        fun credits(vararg chapters: Pair<Long, String>) = Version("", listOf(file(1,
            chapters = chapters.map { (at, title) -> Chapter(at * minute, title) }))).creditsMs()
        assertEquals(22 * minute, credits(0L to "Opening Credits", 22L to "End credits"))
        assertEquals(24 * minute - 30_000, credits(0L to "Opening Credits", 12L to "Act two"))
        assertNull(Version("", listOf(file(1, length = 50_000))).creditsMs())
        assertNull(Version("", listOf(file(1, length = null))).creditsMs())
    }

    @Test
    fun anEarlyEndIsAskedForOnceMoreAndNeverGoesOn() = runTest {
        val it = Stage(this, episode(1), episode(2))
        it.start(1)
        it.at(10 * minute)
        // mpv calls it an end, as it does for a connection that was reset.
        it.end()
        assertEquals("load 10 at 600000 audio 1/1 subtitles none", it.engine.calls.last())
        it.say { load -> EngineEvent.Arrived(load) }
        it.at(10 * minute + 5_000)
        it.end(failed = true)
        assertEquals(PlayFailure(PlayProblem.STREAM), it.state.failure)
        assertEquals(PlayPhase.FAILED, it.state.phase)
        assertEquals("1 3 stopped 605000", it.server.told.last())
        assertEquals(1, it.state.detail?.id)
        // Trying again is a playback of its own, from there.
        it.playback.retry()
        runCurrent()
        assertEquals("load 10 at 605000 audio 1/1 subtitles none", it.engine.calls.last())
        it.say { load -> EngineEvent.Arrived(load) }
        assertEquals("1 1 playing 605000", it.server.told.last())
    }

    @Test
    fun aBreakLongAfterAnotherGetsATryOfItsOwn() = runTest {
        val it = Stage(this, episode(1))
        it.start(1)
        for (place in listOf(5L, 10L, 15L)) {
            it.at(place * minute)
            it.end()
            assertEquals(place * minute, it.state.placeMs)
            it.say { load -> EngineEvent.Arrived(load) }
            it.at(place * minute + 40_000)
            assertNull(it.state.failure)
        }
    }

    @Test
    fun partsPlayAsOne() = runTest {
        val parts = listOf(file(11, 1, 10 * minute), file(12, 2, 14 * minute))
        val it = Stage(this, episode(1, next = null, files = parts))
        it.start(1)
        it.at(10 * minute - 50)
        it.end()
        assertEquals("load 12 at 0 audio 1/1 subtitles none", it.engine.calls.last())
        it.say { load -> EngineEvent.Arrived(load) }
        it.at(minute)
        assertEquals(11 * minute, it.state.positionMs)
        assertEquals("1 2 playing 600000", it.server.told.last())
        it.playback.steer(-2 * minute)
        it.playback.settle()
        runCurrent()
        assertEquals("load 11 at 540000 audio 1/1 subtitles none", it.engine.calls.last())
        it.say { load -> EngineEvent.Arrived(load) }
        assertEquals("1 3 playing 540000", it.server.told.last())
        assertEquals(11, it.server.reports.last().fileId)
        // Resuming a place in the second part.
        val again = Stage(this, episode(1, files = parts, at = 12 * minute))
        again.open(1)
        assertEquals("load 12 at 120000 audio 1/1 subtitles none", again.engine.calls.last())
    }

    @Test
    fun whatIsSaidWhenNothingPlays() = runTest {
        fun failure(prepare: Stage.() -> Unit) = Stage(this, episode(1)).run { prepare(); open(1); state.failure }
        assertEquals(PlayFailure(PlayProblem.AWAY), failure { server.failure = ApiError.NoAnswer() })
        assertEquals(PlayFailure(PlayProblem.GONE, "404"), failure { server.details.clear() })
        assertEquals(PlayFailure(PlayProblem.DISK), failure {
            server.details[1] = episode(1, files = listOf(file(10).copy(available = false)))
        })
        val away = Stage(this, episode(1))
        away.start(1)
        away.at(minute)
        away.server.diskHere = false
        away.end(failed = true)
        assertEquals(PlayProblem.DISK, away.state.failure?.problem)
        val out = Stage(this, episode(1))
        out.server.failure = ApiError.SignedOut()
        out.open(1)
        assertEquals(PlayPhase.SIGNED_OUT, out.state.phase)
    }

    @Test
    fun whatIsLateFromTheFileBeforeChangesNothing() = runTest {
        val it = Stage(this, episode(1), episode(2))
        it.start(1)
        it.at(24 * minute - 20_000)
        it.playback.next()
        runCurrent()
        for (late in listOf(EngineEvent.Position(1, 5), EngineEvent.Arrived(1), EngineEvent.Ended(1, false))) {
            it.engine.events.trySend(late)
            runCurrent()
        }
        assertEquals(PlayPhase.OPENING, it.state.phase)
        assertEquals(2, it.state.detail?.id)
        assertEquals("1 2 stopped 1420000", it.server.told.last())
    }

    @Test
    fun theLastReportIsSentAgainUnderItsNumber() = runTest {
        val it = Stage(this, episode(1))
        it.start(1)
        it.server.reportFailure = ApiError.NoAnswer()
        it.at(5 * minute)
        it.playback.pause(true)
        it.pass(4_000)
        it.close()
        it.pass(20_000)
        it.server.reportFailure = null
        it.pass(30_000)
        it.reports.settled("Iris")
        assertEquals(listOf("1 1 playing 0", "1 3 stopped 300000"), it.server.told)
    }

    @Test
    fun theStopOfAnEpisodeIsNotLostToTheFirstReportOfTheNext() = runTest {
        val it = Stage(this, episode(1), episode(2))
        it.start(1)
        it.at(24 * minute - 500)
        it.server.reportFailure = ApiError.NoAnswer()
        it.end()
        it.say { load -> EngineEvent.Arrived(load) }
        it.pass(3_000)
        it.server.reportFailure = null
        it.at(20_000)
        it.pass(10_000)
        it.at(30_000)
        assertEquals(1, it.server.told.count { told -> told.startsWith("1 ") && told.endsWith("stopped 1440000") })
    }

    @Test
    fun anOldStopNeverComesAfterSomethingNewerOfTheSameItem() = runTest {
        val it = Stage(this, episode(1, next = null))
        it.start(1)
        it.at(20 * minute)
        it.server.reportFailure = ApiError.NoAnswer()
        it.close()
        it.pass(60_000)
        it.server.reportFailure = null
        // The next visit reports before the old stop has had its turn.
        val again = Playback(backgroundScope, it.engine, it.server, PersonReports(it.reports, "Iris") { report -> it.server.report(report) },
            { currentTime })
        again.open(1)
        runCurrent()
        it.say { load -> EngineEvent.Arrived(load) }
        it.pass(300_000)
        assertEquals(listOf("1 1 playing 0", "1 1 playing 0"), it.server.told)
    }

    @Test
    fun anotherPersonsReportOfTheSameTitleLeavesAHeldStopAlone() = runTest {
        val it = Stage(this, episode(1, next = null))
        it.start(1)
        it.at(20 * minute)
        it.server.reportFailure = ApiError.NoAnswer()
        it.close()
        it.pass(60_000)
        it.server.reportFailure = null
        val sage = mutableListOf<String>()
        PersonReports(it.reports, "Sage") { report -> sage += report.state }
            .add(ProgressReport("other", 1, 1, 10, 0, "playing", "direct"))
        it.pass(1_000)
        assertEquals(listOf("playing"), sage)
        assertEquals("1 2 stopped 1200000", it.server.told.last())
    }

    @Test
    fun aServerThatIsAwayKeepsNobodyElseWaiting() = runTest {
        val it = Stage(this, episode(1, next = null))
        it.start(1)
        it.server.reportFailure = ApiError.NoAnswer()
        it.close()
        var away = true
        val sage = mutableListOf<String>()
        PersonReports(it.reports, "Sage") { report -> if (away) throw ApiError.NoAnswer() else sage += report.state }
            .add(ProgressReport("other", 1, 1, 10, 0, "stopped", "direct"))
        it.pass(1_000)
        away = false
        val before = currentTime
        it.reports.settled("Sage")
        assertEquals(before, currentTime)
        assertEquals(listOf("stopped"), sage)
    }

    @Test
    fun whatWasPausedBeforeItsFirstPictureTellsNothingUntilItPlays() = runTest {
        val it = Stage(this, episode(1, at = 8 * minute))
        it.open(1)
        it.playback.pause(true)
        it.pass(3_600_000)
        it.say { load -> EngineEvent.Loaded(load) }
        it.say { load -> EngineEvent.Arrived(load) }
        assertEquals(emptyList(), it.server.told)
        assertEquals(PlayPhase.PLAYING, it.state.phase)
        it.playback.pause(false)
        runCurrent()
        assertEquals(listOf("1 1 playing 480000"), it.server.told)
    }

    @Test
    fun aJumpWhileTheFileIsStillOpeningIsNotLost() = runTest {
        val it = Stage(this, episode(1))
        it.start(1)
        it.at(5 * minute)
        it.end()
        assertEquals("load 10 at 300000 audio 1/1 subtitles none", it.engine.calls.last())
        it.playback.steer(10 * minute)
        it.playback.settle()
        runCurrent()
        assertEquals("load 10 at 900000 audio 1/1 subtitles none", it.engine.calls.last())
        it.say { load -> EngineEvent.Loaded(load) }
        it.say { load -> EngineEvent.Arrived(load) }
        it.playback.steer(10_000)
        it.playback.settle()
        assertEquals("seek 910000 exactly", it.engine.calls.last())
    }

    @Test
    fun aStopThatIsHeldGoesAtOnceWhenSomeoneWaitsForIt() = runTest {
        val it = Stage(this, episode(1))
        it.start(1)
        it.at(20 * minute)
        it.server.reportFailure = ApiError.NoAnswer()
        it.close()
        it.pass(60_000)
        it.server.reportFailure = null
        val before = currentTime
        it.reports.settled("Iris")
        assertEquals(before, currentTime)
        assertEquals("1 2 stopped 1200000", it.server.told.last())
    }

    @Test
    fun aNewScreenUnderAPausedPictureTellsNothing() = runTest {
        val it = Stage(this, episode(1))
        it.start(1)
        it.at(20 * minute)
        it.playback.pause(true)
        runCurrent()
        val told = it.server.told
        it.pass(3_600_000)
        it.say { load -> EngineEvent.Arrived(load) }
        assertEquals(told, it.server.told)
        // The server has closed it long ago. The person may have watched on elsewhere.
        it.close()
        assertEquals(told, it.server.told)
    }

    @Test
    fun aPlaceChosenDuringABreakIsWhereItGoesOn() = runTest {
        val it = Stage(this, episode(1))
        it.start(1)
        it.at(5 * minute)
        val answer = CompletableDeferred<Unit>()
        it.server.gate = answer
        it.end()
        assertTrue(it.state.waiting)
        it.playback.steer(10 * minute)
        it.playback.settle()
        runCurrent()
        assertEquals("load 10 at 900000 audio 1/1 subtitles none", it.engine.calls.last())
        answer.complete(Unit)
        runCurrent()
        assertEquals("load 10 at 900000 audio 1/1 subtitles none", it.engine.calls.last())
        assertEquals(1, it.engine.calls.count { call -> call.startsWith("load 10 at 9") })
    }

    @Test
    fun aJumpGivesTheSecondTryBack() = runTest {
        val it = Stage(this, episode(1))
        it.start(1)
        it.at(20 * minute)
        it.end()
        it.say { load -> EngineEvent.Arrived(load) }
        it.playback.steer(-18 * minute)
        it.playback.settle()
        it.say { load -> EngineEvent.Arrived(load) }
        it.at(10 * minute)
        it.end()
        assertEquals("load 10 at 600000 audio 1/1 subtitles none", it.engine.calls.last())
        assertNull(it.state.failure)
    }

    @Test
    fun aFileThatIsLongerThanItsPictureStillEnds() = runTest {
        val it = Stage(this, episode(1), episode(2))
        it.start(1)
        it.at(23 * minute)
        it.end()
        it.say { load -> EngineEvent.Arrived(load) }
        it.at(23 * minute + 40)
        it.end()
        assertEquals(2, it.state.detail?.id)
        // Halfway it is not taken for the end, however often it stops there.
        val other = Stage(this, episode(1), episode(2))
        other.start(1)
        other.at(12 * minute)
        other.end()
        other.say { load -> EngineEvent.Arrived(load) }
        other.at(12 * minute + 40)
        other.end()
        assertEquals(PlayProblem.STREAM, other.state.failure?.problem)
    }

    @Test
    fun anEndBeforeTheFirstPictureIsNeverTheEnd() = runTest {
        val it = Stage(this, episode(1, files = listOf(file(10, length = null))), episode(2))
        it.open(1)
        it.end()
        it.end()
        assertEquals(PlayProblem.STREAM, it.state.failure?.problem)
        assertEquals(1, it.state.detail?.id)
    }

    @Test
    fun aShorterVersionGoesOnNearItsEndAndNotAtItsStart() = runTest {
        val it = Stage(this, episode(1, files = listOf(file(10), file(11, length = 22 * minute).copy(label = "Cut"))))
        it.start(1)
        it.at(23 * minute)
        it.playback.version(11)
        runCurrent()
        assertEquals("load 11 at 1319000 audio 1/1 subtitles none", it.engine.calls.last())
    }

    @Test
    fun aTrackBesideTheVideoIsGivenByItsAddress() = runTest {
        val it = Stage(this, episode(1))
        it.start(1)
        it.playback.subtitles(SubtitlePick.Track(beside))
        runCurrent()
        assertEquals("subtitles 10+9", it.engine.calls.last())
        it.playback.subtitles(SubtitlePick.Off)
        runCurrent()
        assertEquals("subtitles none", it.engine.calls.last())
        assertEquals("off", it.server.remembered.last().second.subMode)
    }

    @Test
    fun theVersionChosenOnThisDevicePlaysFromTheSavedPlace() = runTest {
        val it = Stage(this, episode(1, files = listOf(file(10), file(11).copy(label = "720p")), at = 8 * minute))
        it.server.chosen[1] = 11
        it.open(1)
        assertEquals("load 11 at 480000 audio 1/1 subtitles none", it.engine.calls.last())
    }

    @Test
    fun aServerThatNeverAnsweredIsAskedTheSameAgain() = runTest {
        val it = Stage(this, episode(1, at = 8 * minute))
        it.server.failure = ApiError.NoAnswer()
        it.open(1, fromStart = true)
        assertEquals(PlayProblem.AWAY, it.state.failure?.problem)
        it.server.failure = null
        it.playback.retry()
        runCurrent()
        assertEquals("load 10 at 0 audio 1/1 subtitles none", it.engine.calls.last())
    }

    @Test
    fun aVersionThatIsPickedGoesOnFromTheSamePlace() = runTest {
        val it = Stage(this, episode(1, files = listOf(file(10), file(11).copy(label = "720p"))))
        it.start(1)
        it.at(3 * minute)
        it.playback.version(11)
        runCurrent()
        assertEquals("load 11 at 180000 audio 1/1 subtitles none", it.engine.calls.last())
        assertEquals("1 2 stopped 180000", it.server.told.last())
    }
}
