// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import java.io.File
import kotlin.test.*
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerialName

/** The cases that every client and the server hold to (10-clients.md, section 3, item 5). */
class TrackChoiceTest {
    @Serializable
    private class Cases(val cases: List<Case>)
    @Serializable
    private class Case(val name: String, val kind: String, val tracks: List<Track>, val choice: Choice, val want: Int? = null)
    @Serializable
    private class Track(val lang: String? = null, val title: String? = null, val channels: Int? = null,
        val forced: Boolean = false, val comment: Boolean = false)
    @Serializable
    private class Choice(val lang: String? = null, val title: String? = null, val channels: Int? = null,
        val forced: Boolean? = null, @SerialName("forced_only") val forcedOnly: Boolean = false)

    @Test
    fun theSharedCases() {
        val file = generateSequence(File("").absoluteFile) { it.parentFile }
            .map { File(it, "internal/api/testdata/track_choice.json") }.first { it.exists() }
        val cases = json.decodeFromString<Cases>(file.readText()).cases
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
        fun start(prefs: TrackPrefs?) = file.startAudio(prefs).let { it to file.startSubtitles(prefs, it) }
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
    fun whatAPickStores() {
        val now = TrackPrefs("jpn", "eng", "auto", "FLAC", 2, "Full", false)
        assertEquals(TrackPrefs("eng", "eng", "auto", null, 6, "Full", false), now.picking(english))
        assertNull(now.picking(talk))
        assertEquals(now.copy(subMode = "off"), now.picking(SubtitlePick.Off))
        assertEquals(now.copy(subMode = "forced"), now.picking(SubtitlePick.ForcedOnly))
        assertEquals(now.copy(subMode = "on", subTitle = "Signs & Songs", subForced = true), now.picking(SubtitlePick.Track(signs)))
        assertNull(now.picking(SubtitlePick.Track(full.copy(title = "é".repeat(101))))?.subTitle)
    }
}
