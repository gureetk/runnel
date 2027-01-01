// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerializationException

/** What `GET /items/{id}` adds to a card (04-api.md, sections 2.2 and 2.4). */
@Serializable
data class ItemDetail(
    val id: Long,
    val seq: Long,
    /** Films, episodes and home videos, in the order Play chooses from. */
    val files: List<MediaFile> = emptyList(),
    val credits: Credits? = null,
    val match: MatchState? = null,
    val type: ItemType = ItemType.OTHER,
    val title: String = "",
    @SerialName("series_id") val seriesId: Long? = null,
    @SerialName("series_title") val seriesTitle: String? = null,
    @SerialName("season_id") val seasonId: Long? = null,
    val season: Int? = null,
    val episode: Int? = null,
    @SerialName("episode_end") val episodeEnd: Int? = null,
    val absolute: Int? = null,
    val state: WatchState? = null,
    val play: CardPlay? = null,
    /** The tracks to start on: the most specific choice that the person has (7.8, D110). */
    val prefs: TrackPrefs? = null,
    /** Their choices at the levels behind it, in order. Null from a server without `prefs_levels`. */
    @SerialName("prefs_fallback") val prefsFallback: List<TrackPrefs>? = null,
    /** The episode after this one, in the series' order. */
    val next: NextEpisode? = null,
) {
    /** What the tracks are chosen by, the most specific first. */
    val levels: List<TrackPrefs> get() = listOfNotNull(prefs) + prefsFallback.orEmpty()

    /**
     * Where a pick made in this episode is kept: its season, which the server takes for the series too.
     * A server without the levels knows only series. A film keeps none.
     */
    val keepsPicks: Long? get() = if (type != ItemType.EPISODE) null else if (prefsFallback != null) seasonId else seriesId

    val versions: List<Version> get() = files.groupBy { it.label.orEmpty() }.map { (label, parts) -> Version(label, parts) }

    /**
     * What Play uses: the version that holds [chosen], unless its disk is away and another is
     * there. Without a choice it is the card's `play`: the first whose files are all there.
     */
    fun version(chosen: Long?): Version? {
        val all = versions
        val wanted = all.firstOrNull { version -> version.files.any { it.id == chosen } }
        return wanted?.takeIf { it.available } ?: all.firstOrNull { it.available } ?: wanted ?: all.firstOrNull()
    }
}

/** How far the person is, and in which file. */
@Serializable
data class WatchState(
    @SerialName("position_ms") val positionMs: Long = 0,
    val played: Boolean = false,
    @SerialName("file_id") val fileId: Long? = null,
)

@Serializable
data class NextEpisode(val id: Long, val title: String = "", val season: Int? = null, val episode: Int? = null)

/** An item's details as the copy has them. [current] is false when its card has moved since, or there are none. */
data class KeptDetail(val detail: ItemDetail?, val chosen: Long?, val current: Boolean)

/** One way to watch an item: a file, or the parts that make it up, in order. */
data class Version(val label: String, val files: List<MediaFile>) {
    val available get() = files.all { it.available }
    val runtimeMs get() = files.sumOf { it.durationMs ?: 0 }
}

@Serializable
data class MatchState(val state: String = "")

@Serializable
data class MediaFile(
    val id: Long,
    val label: String? = null,
    val part: Int = 1,
    val available: Boolean = true,
    val container: String = "",
    val size: Long = 0,
    val fingerprint: String? = null,
    @SerialName("duration_ms") val durationMs: Long? = null,
    @SerialName("bit_rate") val bitRate: Long? = null,
    val video: VideoTrack? = null,
    val audio: List<AudioTrack> = emptyList(),
    val subtitles: List<SubtitleTrack> = emptyList(),
    val chapters: List<Chapter> = emptyList(),
    val attachments: List<Attachment> = emptyList(),
)

@Serializable
data class VideoTrack(
    val codec: String = "",
    val profile: String? = null,
    val width: Int = 0,
    val height: Int = 0,
    @SerialName("bit_depth") val bitDepth: Int = 0,
    val fps: Double = 0.0,
    val hdr: String? = null,
    @SerialName("dv_profile") val dvProfile: Int? = null,
    @SerialName("dv_compat") val dvCompat: Int? = null,
) {
    /** A Dolby Vision picture that the server cannot convert (D117). */
    val unmapped get() = dvProfile == 5 || (dvProfile ?: 0) >= 10 && (dvCompat ?: 0) == 0
}

/** A track of the file itself has an [idx]. One in a file beside the video has an [externalId]. */
@Serializable
data class AudioTrack(
    val idx: Int? = null,
    @SerialName("external_id") val externalId: Long? = null,
    val codec: String? = null,
    val channels: Int? = null,
    val layout: String? = null,
    val lang: String? = null,
    val title: String? = null,
    val default: Boolean = false,
    /** People talking about the film over it. Never picked by itself. */
    val comment: Boolean = false,
    /** Whether a converted stream carries it. */
    @SerialName("in_transcode") val inStream: Boolean = true,
)

@Serializable
data class SubtitleTrack(
    val idx: Int? = null,
    @SerialName("external_id") val externalId: Long? = null,
    val codec: String? = null,
    val lang: String? = null,
    val title: String? = null,
    val default: Boolean = false,
    val forced: Boolean = false,
    @SerialName("hearing_impaired") val hearingImpaired: Boolean = false,
    val comment: Boolean = false,
    @SerialName("in_transcode") val inStream: Boolean = true,
)

/** A file inside the video, such as a font. */
@Serializable
data class Attachment(val idx: Int, val filename: String? = null, val mime: String? = null, val size: Long = 0)

@Serializable
data class Chapter(@SerialName("start_ms") val startMs: Long, val title: String? = null)

@Serializable
data class Credits(val cast: List<Credit> = emptyList(), val crew: List<Credit> = emptyList()) {
    /** The cast in billing order, then directing, then writing. */
    val row get() = cast + crew.sortedBy { listOf("Directing", "Writing").indexOf(it.department).let { i -> if (i < 0) 2 else i } }
}

@Serializable
data class Credit(
    @SerialName("person_id") val personId: Long,
    val name: String,
    val role: String = "",
    val department: String? = null,
    val episodes: Int? = null,
    val image: CardImage? = null,
)

/** Someone in a cast or a crew, and the titles here that credit them (04-api.md, sections 2.4 and 4.3). */
data class PersonPage(
    val id: Long,
    val name: String,
    val department: String,
    val image: CardImage?,
    val titles: List<PersonTitle>,
)

data class PersonTitle(val item: HomeCard, val role: String, val episodes: Int?)

/** What the copy keeps of a person: their facts and their titles' ids. The cards come from the copy. */
@Serializable
internal data class KeptPerson(
    val id: Long,
    val name: String,
    val department: String = "",
    val image: CardImage? = null,
    val titles: List<KeptTitle> = emptyList(),
)

@Serializable
internal data class KeptTitle(val id: Long, val role: String = "", val episodes: Int? = null)

@Serializable
internal class PersonAnswer(
    val id: Long, val name: String, val department: String = "", val image: CardImage? = null,
)

@Serializable
internal class TitlesAnswer(val items: List<TitleAnswer>)

@Serializable
internal class TitleAnswer(val id: Long, val credit: CreditAnswer? = null)

@Serializable
internal class CreditAnswer(val role: String = "", val episodes: Int? = null)

/** Kept text that no longer reads is fetched again, like text that was never kept. */
internal inline fun <reified T> keptOrNull(text: String): T? = try {
    json.decodeFromString<T>(text)
} catch (_: SerializationException) {
    null
}
