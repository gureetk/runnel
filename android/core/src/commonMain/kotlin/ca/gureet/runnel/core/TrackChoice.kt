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

/** The audio a playback of this file starts on. */
fun MediaFile.startAudio(prefs: TrackPrefs?): AudioTrack? {
    val choice = prefs?.let { Wanted(it.audio, it.audioTitle, it.audioChannels) }
    return choice?.let { chooseTrack(true, audio.map { it.candidate() }, it) }?.let { audio[it] } ?: defaultAudio()
}

/** The subtitles a playback of this file starts on beside [playing], or null for none. */
fun MediaFile.startSubtitles(prefs: TrackPrefs?, playing: AudioTrack?): SubtitleTrack? {
    when (prefs?.subMode) {
        "forced" -> return forcedSubtitles(prefs, playing)
        "on" -> Unit
        "auto" -> if (!otherLanguage(prefs, playing)) return null
        // Off, and a way of showing them that this app does not know (D61).
        else -> return null
    }
    val choice = Wanted(prefs.subtitles, prefs.subTitle, forced = prefs.subForced)
    return chooseTrack(false, subtitles.map { it.candidate() }, choice)?.let { subtitles[it] }
        ?: subtitles.firstOrNull { it.default && !it.comment } ?: subtitles.firstOrNull { !it.forced && !it.comment }
}

private fun MediaFile.forcedSubtitles(prefs: TrackPrefs, playing: AudioTrack?): SubtitleTrack? {
    val forced = subtitles.filter { it.forced }
    val lang = prefs.subtitles ?: playing?.lang
    val choice = Wanted(lang, prefs.subTitle, forced = true, forcedOnly = true)
    chooseTrack(false, forced.map { it.candidate() }, choice)?.let { return forced[it] }
    return if (lang == null) forced.firstOrNull { it.default && !it.comment } else null
}

// Audio that names no language is not taken for another one. With no language chosen, another
// one is any track but the file's default.
private fun MediaFile.otherLanguage(prefs: TrackPrefs, playing: AudioTrack?): Boolean = when {
    playing == null -> false
    named(prefs.audio).isNotEmpty() -> named(playing.lang).isNotEmpty() && named(playing.lang) != named(prefs.audio)
    else -> playing != defaultAudio()
}

// The server takes 200 bytes. A longer title is left out of what is stored.
private fun kept(title: String?) = title?.takeIf { it.isNotEmpty() && it.encodeToByteArray().size <= 200 }

/** What to store for a picked track, or null for a commentary, which the next episode could never take. */
fun TrackPrefs.picking(track: AudioTrack): TrackPrefs? = if (track.comment) null else
    copy(audio = track.lang, audioTitle = kept(track.title), audioChannels = track.channels)

fun TrackPrefs.picking(pick: SubtitlePick): TrackPrefs? = when (pick) {
    SubtitlePick.Off -> copy(subMode = "off")
    SubtitlePick.ForcedOnly -> copy(subMode = "forced")
    is SubtitlePick.Track -> if (pick.track.comment) null else copy(subMode = "on",
        subtitles = pick.track.lang, subTitle = kept(pick.track.title), subForced = pick.track.forced)
}
