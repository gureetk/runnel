// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlin.test.*
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.runTest

/** Remembers what it is told, and answers with what the test sets. */
private class FakeMpv : Mpv {
    lateinit var listener: MpvListener
    val values = mutableMapOf<String, String>()
    val commands = mutableListOf<String>()
    override fun start(options: Map<String, String>, listener: MpvListener) = true.also { this.listener = listener }
    override fun command(vararg args: String) {
        commands += args.joinToString(" ")
        args.lastOrNull { it.startsWith("force-media-title=") }?.let { values["force-media-title"] = it.substringAfter('=') }
    }
    override fun set(name: String, value: String) { values[name] = value }
    override fun get(name: String) = values[name]
    override fun close() = Unit
}

@OptIn(ExperimentalCoroutinesApi::class)
class MpvEngineTest {
    private val mpv = FakeMpv()
    private val screen = MutableStateFlow(1)
    private fun TestScope.engine() = MpvEngine(mpv, UnconfinedTestDispatcher(testScheduler), screen = screen)
    private fun MpvEngine.heard() = generateSequence { events.tryReceive().getOrNull() }.toList()
    private fun MpvEngine.open(url: String, piped: Boolean) =
        load(EngineFile(MediaSource(url), piped), 5_000, false, true, EngineTrack.Inside(1, null), null)

    @Test
    fun aRefusalIsHeardAlsoWhenItCameBeforeItsTitleWasRead() = runTest {
        val engine = engine()
        val load = engine.open("a", piped = true)
        mpv.values["force-media-title"] = ""
        mpv.listener.fileStarted()
        mpv.listener.fileEnded(failed = true)
        assertEquals(listOf<EngineEvent>(EngineEvent.Ended(load, true)), engine.heard())
        engine.release()
    }

    @Test
    fun aStreamIsNotTrustedOnAnotherScreenAndAFileIs() = runTest {
        val engine = engine()
        val stream = engine.open("a", piped = true)
        assertEquals("none" to "no", mpv.values["start"] to mpv.values["rebase-start-time"])
        mpv.listener.fileStarted()
        screen.value = 0
        mpv.listener.changed("time-pos", 9.0)
        mpv.listener.playbackRestarted()
        assertEquals(emptyList(), engine.heard())
        screen.value = 2
        mpv.listener.changed("time-pos", 12.0)
        assertEquals(listOf<EngineEvent>(EngineEvent.Lost(stream)), engine.heard())
        // The next load is drawn on the new screen from the start, and a file finds its place by itself.
        val file = engine.open("b", piped = false)
        assertEquals("5.000" to "yes", mpv.values["start"] to mpv.values["rebase-start-time"])
        mpv.listener.fileStarted()
        screen.value = 3
        mpv.listener.changed("time-pos", 5.0)
        assertEquals(listOf<EngineEvent>(EngineEvent.Position(file, 5_000)), engine.heard())
        engine.release()
    }

    @Test
    fun aStreamIsOnlySoughtInWhatIsHeld() = runTest {
        val engine = engine()
        val load = engine.open("a", piped = true)
        mpv.listener.fileStarted()
        mpv.values["demuxer-cache-state"] = """{"seekable-ranges":[{"start":5.0,"end":9.5}]}"""
        mpv.listener.changed("demuxer-cache-time", 11.0)
        assertEquals(listOf<EngineEvent>(EngineEvent.Buffered(load, 11_000, 5_000L..9_500L)), engine.heard())
        engine.seek(9_000, exact = true)
        assertEquals("seek 9.000 absolute+exact", mpv.commands.last())
        engine.seek(10_000, exact = true)
        assertEquals("seek 9.000 absolute+exact", mpv.commands.last())
        mpv.values["demuxer-cache-state"] = """{"seekable-ranges":[]}"""
        engine.seek(9_000, exact = false)
        assertEquals(listOf<EngineEvent>(EngineEvent.Lost(load), EngineEvent.Lost(load)), engine.heard())
        engine.release()
    }
}
