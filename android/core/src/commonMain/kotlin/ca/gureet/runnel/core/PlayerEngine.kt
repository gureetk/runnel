// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlinx.coroutines.Deferred
import kotlinx.coroutines.channels.ReceiveChannel

/** An address on the server and what has to be sent to get it. The token goes in a header only (D62). */
class MediaSource(val url: String, val headers: Map<String, String> = emptyMap())

/**
 * What the engine opens. A stream that is made as it is sent is [piped]: it cannot seek but in what
 * is buffered, and its times are the file's own. [fonts] is a folder of fonts for its subtitles.
 */
class EngineFile(val source: MediaSource, val piped: Boolean = false, val fonts: String? = null)

/** A track as the engine finds it: inside what it plays, or in a file of its own. */
sealed interface EngineTrack {
    /** [order] counts the tracks of its kind in the file from 1. [index] is its place among all the file's streams, where it is known. */
    data class Inside(val order: Int, val index: Int?) : EngineTrack
    class Beside(val source: MediaSource, val title: String?, val lang: String?) : EngineTrack
}

/** How subtitles look (DS7): a factor of their size, how far up of the picture's height, and a box behind plain ones. */
data class SubtitleLook(val size: Double = 1.0, val lift: Double = 0.0, val box: Boolean = false)

/**
 * What the engine has to tell. Each names the load it is about, since the end of one file can
 * still be on its way when the next has been asked for.
 */
sealed interface EngineEvent {
    val load: Int

    /** The file is open and its tracks are known. */
    data class Loaded(override val load: Int) : EngineEvent
    /** It plays from where it was asked to, after a load or a seek, or stands there when it is paused. */
    data class Arrived(override val load: Int) : EngineEvent
    /** Nothing more comes. [failed] says that the engine saw an error, which it does not always. */
    data class Ended(override val load: Int, val failed: Boolean) : EngineEvent
    data class Position(override val load: Int, val ms: Long) : EngineEvent
    /** What is at hand reaches to [ms]. In a stream only [within] can be gone to. */
    data class Buffered(override val load: Int, val ms: Long, val within: LongRange? = null) : EngineEvent
    /** What it holds of a stream is not what is wanted: the place is out of its reach, or its screen went and came back. */
    data class Lost(override val load: Int) : EngineEvent
    data class Waiting(override val load: Int, val waiting: Boolean) : EngineEvent
}

data class EngineStats(
    val decoder: String? = null, val hardware: Boolean = false, val dropped: Long = 0,
    val width: Int? = null, val height: Int? = null, val bitRate: Long? = null,
)

/** What plays. The one that ships is libmpv ([MpvEngine]); tests have one of their own. No call waits for the engine. */
interface PlayerEngine {
    val events: ReceiveChannel<EngineEvent>

    /** Plays this in place of whatever plays, and gives the number its events carry. */
    fun load(file: EngineFile, atMs: Long, paused: Boolean, hardware: Boolean, audio: EngineTrack?, subtitles: EngineTrack?): Int
    fun pause(paused: Boolean)
    fun seek(ms: Long, exact: Boolean)
    fun audio(track: EngineTrack?)
    fun subtitles(track: EngineTrack?)
    fun look(look: SubtitleLook)
    /** What the engine says of what plays when its turn comes, before any call that follows this one. */
    fun stats(): Deferred<EngineStats>
    fun stop()
    fun release()
}
