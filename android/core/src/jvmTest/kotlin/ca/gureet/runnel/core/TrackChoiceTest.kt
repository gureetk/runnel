// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import java.io.File
import kotlin.test.*
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerialName

/** The cases that every client and the server hold to (10-clients.md, section 3, item 5). */
class TrackChoiceTest {
    @Serializable
    private class Cases(val cases: List<Case>, val levels: List<LevelCase>)
    @Serializable
    private class LevelCase(val name: String, val audio: List<AudioTrack>, val subtitles: List<SubtitleTrack>,
        val levels: List<TrackPrefs>, @SerialName("want_audio") val wantAudio: Int?, @SerialName("want_subtitle") val wantSubtitle: Int?)
    @Serializable
    private class Case(val name: String, val kind: String, val tracks: List<Track>, val choice: Choice, val want: Int? = null)
    @Serializable
    private class Track(val lang: String? = null, val title: String? = null, val channels: Int? = null,
        val forced: Boolean = false, val comment: Boolean = false)
    @Serializable
    private class Choice(val lang: String? = null, val title: String? = null, val channels: Int? = null,
        val forced: Boolean? = null, @SerialName("forced_only") val forcedOnly: Boolean = false)

    private fun shared() = json.decodeFromString<Cases>(generateSequence(File("").absoluteFile) { it.parentFile }
        .map { File(it, "internal/api/testdata/track_choice.json") }.first { it.exists() }.readText())

    @Test
    fun theSharedCasesOfTheLevels() {
        val cases = shared().levels
        assertTrue(cases.size > 40)
        for (case in cases) {
            val file = MediaFile(1, audio = case.audio.mapIndexed { i, track -> track.copy(idx = i) },
                subtitles = case.subtitles.mapIndexed { i, track -> track.copy(idx = i) })
            val audio = file.startAudio(case.levels)
            assertEquals(case.wantAudio to case.wantSubtitle, audio?.idx to file.startSubtitles(case.levels, audio).track?.idx, case.name)
        }
    }

    @Test
    fun theSharedCases() {
        val cases = shared().cases
        assertTrue(cases.size > 10)
        for (case in cases) assertEquals(case.want, chooseTrack(case.kind == "audio",
            case.tracks.map { Candidate(it.lang, it.title, it.channels, it.forced, it.comment) },
            case.choice.let { Wanted(it.lang, it.title, it.channels, it.forced, it.forcedOnly) }), case.name)
    }

    private val japanese = AudioTrack(1, lang = "jpn", channels = 2, default = true)
    private val english = AudioTrack(2, lang = "eng", channels = 6)
    private val talk = AudioTrack(3, lang = "eng", channels = 2, title = "Commentary", comment = true)
    private val full = SubtitleTrack(4, lang = "eng", title = "Full", default = true)
    private val signs = SubtitleTrack(5, lang = "eng", title = "Signs & Songs", forced = true)
    private val file = MediaFile(1, audio = listOf(japanese, english, talk), subtitles = listOf(full, signs))

    @Test
    fun whatShowsAtTheStart() {
        fun start(prefs: TrackPrefs?) = listOfNotNull(prefs).let { levels ->
            file.startAudio(levels).let { it to file.startSubtitles(levels, it).track } }
        assertEquals(japanese to null, start(null))
        assertEquals(japanese to null, start(TrackPrefs(subMode = "off")))
        assertEquals(japanese to null, start(TrackPrefs(subMode = "karaoke")))
        assertEquals(japanese to full, start(TrackPrefs(subMode = "on")))
        assertEquals(english to null, start(TrackPrefs("eng", "eng", "auto")))
        assertEquals(english to signs, start(TrackPrefs("eng", null, "forced")))
        // The file has no German, so its own audio plays, which is then in another language.
        assertEquals(japanese to full, start(TrackPrefs("deu", "eng", "auto")))
        assertEquals(japanese to null, start(TrackPrefs("deu", "deu", "forced")))
    }

    @Test
    fun forcedOnlyIsWhatDecided() {
        val general = TrackPrefs("eng", "eng", "on")
        fun start(vararg levels: TrackPrefs) = file.startSubtitles(levels.toList(), english)
        assertEquals(StartSubtitles(signs, forcedOnly = true), start(TrackPrefs("eng", null, "forced"), general))
        // The file has no German, so the next level is asked. With none behind it, there are no subtitles.
        assertEquals(StartSubtitles(full), start(TrackPrefs("eng", "deu", "forced"), general))
        assertEquals(StartSubtitles(null, forcedOnly = true), start(TrackPrefs("eng", "deu", "forced")))
        assertEquals(StartSubtitles(null), start())
    }

    @Test
    fun whatAPickStores() {
        val now = TrackPrefs("jpn", "eng", "auto", "FLAC", 2, "Full", false)
        assertEquals(TrackPrefs("eng", "eng", "auto", null, 6, "Full", false), now.picking(english))
        assertNull(now.picking(talk))
        assertEquals(now.copy(subMode = "off"), now.picking(SubtitlePick.Off, file))
        assertEquals(now.copy(subMode = "forced"), now.picking(SubtitlePick.ForcedOnly, file))
        // A language that the file lacks would have the next level asked. The audio's is shown instead.
        assertEquals(TrackPrefs("jpn", null, "forced", "FLAC", 2), now.copy(subtitles = "deu").picking(SubtitlePick.ForcedOnly, file))
        assertEquals(now.copy(subMode = "on", subTitle = "Signs & Songs", subForced = true), now.picking(SubtitlePick.Track(signs), file))
        assertNull(now.picking(SubtitlePick.Track(full.copy(title = "é".repeat(101))), file)?.subTitle)
    }
}
