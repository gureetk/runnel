// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

// Which tracks a playback starts on, and what a pick in the player stores. The rule is the
// same in every client (10-clients.md, section 3, item 5). Its cases are in
// internal/api/testdata/track_choice.json, which the tests read.

/** A track as the rule looks at it, whether it is heard or read. */
internal class Candidate(
    val lang: String?, val title: String?, val channels: Int? = null,
    val forced: Boolean = false, val comment: Boolean = false,
)

/** What a person chose. [forcedOnly] is set when they asked for forced subtitles only. */
internal class Wanted(
    val lang: String?, val title: String? = null, val channels: Int? = null,
    val forced: Boolean? = null, val forcedOnly: Boolean = false,
)

/** What a person can choose in the subtitle panel. */
sealed interface SubtitlePick {
    data object Off : SubtitlePick
    data object ForcedOnly : SubtitlePick
    data class Track(val track: SubtitleTrack) : SubtitlePick
}

// A track that names no language says null or "und", and the two are one (D94).
private fun named(lang: String?) = lang.orEmpty().takeIf { it != "und" }.orEmpty()
private fun fold(text: String?) = text.orEmpty().trim().lowercase()
private fun words(text: String) = text.split(Regex("[^\\p{L}\\p{N}]+")).filter { it.isNotEmpty() }.toSet()

/** The index of the track that the choice names, or null when it names none of them. */
internal fun chooseTrack(audio: Boolean, tracks: List<Candidate>, choice: Wanted): Int? {
    val recorded = !choice.title.isNullOrEmpty() || if (audio) choice.channels != null else choice.forced != null
    if (choice.lang.isNullOrEmpty() && !recorded) return null
    var left = tracks.indices.filter { named(tracks[it].lang) == named(choice.lang) && !tracks[it].comment }
    if (left.isEmpty()) return null

    fun narrow(fits: (Candidate) -> Boolean) {
        left = left.filter { fits(tracks[it]) }.ifEmpty { left }
    }
    val title = fold(choice.title)
    if (title.isNotEmpty()) {
        if (left.any { fold(tracks[it].title) == title }) narrow { fold(it.title) == title }
        else {
            val asked = words(title)
            fun shared(track: Candidate) = words(fold(track.title)).count { it in asked }
            val most = left.maxOf { shared(tracks[it]) }
            if (most > 0) narrow { shared(it) == most }
        }
    }
    if (!audio) narrow { it.forced == (choice.forced ?: choice.forcedOnly) }
    else if (choice.channels != null) narrow { it.channels == choice.channels }
    return left.first()
}

private fun AudioTrack.candidate() = Candidate(lang, title, channels, comment = comment)
private fun SubtitleTrack.candidate() = Candidate(lang, title, forced = forced, comment = comment)

private fun MediaFile.defaultAudio() =
    audio.firstOrNull { it.default && !it.comment } ?: audio.firstOrNull { !it.comment } ?: audio.firstOrNull()

// A level names a track by a language, or by what a track that names no language looked like.
private val TrackPrefs.namesAudio get() = !audio.isNullOrEmpty() || !audioTitle.isNullOrEmpty() || audioChannels != null
private val TrackPrefs.namesSubtitles get() = !subtitles.isNullOrEmpty() || !subTitle.isNullOrEmpty() || subForced != null

/** The audio a playback of this file starts on. [levels] are the person's choices, the most specific first (D110). */
fun MediaFile.startAudio(levels: List<TrackPrefs>): AudioTrack? {
    val tracks = audio.map { it.candidate() }
    return levels.firstNotNullOfOrNull { chooseTrack(true, tracks, Wanted(it.audio, it.audioTitle, it.audioChannels)) }
        ?.let { audio[it] } ?: defaultAudio()
}

/** What a playback starts on. [forcedOnly] says that a choice of forced subtitles alone decided it. */
data class StartSubtitles(val track: SubtitleTrack?, val forcedOnly: Boolean = false)

/** The subtitles a playback of this file starts on beside [playing]. Each level is asked in turn, and the first that answers ends it. */
fun MediaFile.startSubtitles(levels: List<TrackPrefs>, playing: AudioTrack?): StartSubtitles {
    val tracks = subtitles.map { it.candidate() }
    // The most specific level that names a track says what happens when none of them has one in this file.
    var decides: TrackPrefs? = null
    for ((place, level) in levels.withIndex()) {
        when (level.subMode) {
            "forced" -> if (level.subtitles.isNullOrEmpty() || tracks.any { named(it.lang) == named(level.subtitles) && !it.comment }) {
                return StartSubtitles(forcedSubtitles(level, playing), forcedOnly = true)
            }
            "on", "auto" -> {
                if (!level.namesSubtitles) continue
                if (level.subMode == "auto" && !otherLanguage(levels, place, playing)) return StartSubtitles(null)
                chooseTrack(false, tracks, Wanted(level.subtitles, level.subTitle, forced = level.subForced))
                    ?.let { return StartSubtitles(subtitles[it]) }
            }
            // Off, and a way of showing them that this app does not know (D61).
            else -> return StartSubtitles(null)
        }
        if (decides == null) decides = level
    }
    val last = decides ?: levels.lastOrNull() ?: return StartSubtitles(null)
    return when {
        last.subMode == "forced" -> StartSubtitles(null, forcedOnly = true)
        // Every level was skipped. What the person chose to hear counts all the same.
        decides == null && last.subMode == "auto" && !otherLanguage(levels, 0, playing) -> StartSubtitles(null)
        else -> StartSubtitles(subtitles.firstOrNull { it.default && !it.comment } ?: subtitles.firstOrNull { !it.forced && !it.comment })
    }
}

private fun MediaFile.forcedSubtitles(level: TrackPrefs, playing: AudioTrack?): SubtitleTrack? {
    val forced = subtitles.filter { it.forced }
    val lang = named(level.subtitles?.ifEmpty { null } ?: playing?.lang)
    val choice = Wanted(lang, level.subTitle, forced = true, forcedOnly = true)
    chooseTrack(false, forced.map { it.candidate() }, choice)?.let { return forced[it] }
    return if (level.subtitles.isNullOrEmpty() && lang.isEmpty()) forced.firstOrNull { it.default && !it.comment } else null
}

// The person's audio language is that of the first level from [place] down that names a track, or else
// of the first of all that does. Audio that names no language is not taken for another one. With no
// language chosen, another one is any track but the file's default.
private fun MediaFile.otherLanguage(levels: List<TrackPrefs>, place: Int, playing: AudioTrack?): Boolean {
    if (playing == null) return false
    val theirs = named((levels.drop(place).firstOrNull { it.namesAudio } ?: levels.firstOrNull { it.namesAudio })?.audio)
    return if (theirs.isEmpty()) playing != defaultAudio() else named(playing.lang).isNotEmpty() && named(playing.lang) != theirs
}

// The server takes 200 bytes. A longer title is left out of what is stored.
private fun kept(title: String?) = title?.takeIf { it.isNotEmpty() && it.encodeToByteArray().size <= 200 }

/** What to store for a picked track, or null for a commentary, which the next episode could never take. */
fun TrackPrefs.picking(track: AudioTrack): TrackPrefs? = if (track.comment) null else
    copy(audio = track.lang, audioTitle = kept(track.title), audioChannels = track.channels)

/**
 * Forced only keeps a language that [file] has. With another one the next level would be asked, which
 * may show full subtitles, and with none it is the language of the audio.
 */
fun TrackPrefs.picking(pick: SubtitlePick, file: MediaFile): TrackPrefs? = when (pick) {
    SubtitlePick.Off -> copy(subMode = "off")
    SubtitlePick.ForcedOnly ->
        if (!subtitles.isNullOrEmpty() && file.subtitles.any { named(it.lang) == named(subtitles) && !it.comment }) copy(subMode = "forced")
        else copy(subMode = "forced", subtitles = null, subTitle = null, subForced = null)
    is SubtitlePick.Track -> if (pick.track.comment) null else copy(subMode = "on",
        subtitles = pick.track.lang, subTitle = kept(pick.track.title), subForced = pick.track.forced)
}
