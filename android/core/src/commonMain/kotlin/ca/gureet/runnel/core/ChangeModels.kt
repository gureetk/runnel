// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.PrimitiveSerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder

/**
 * What `GET /changes` (04-api.md, section 5) sends, and what a local copy keeps of it.
 * The `json` configuration ignores unknown fields and takes an unknown value of an open
 * enum as its OTHER entry (D61).
 */

/** The type of an item card (04-api.md, section 2.1). */
@Serializable
enum class ItemType(val wire: String) {
    @SerialName("movie") MOVIE("movie"),
    @SerialName("series") SERIES("series"),
    @SerialName("season") SEASON("season"),
    @SerialName("episode") EPISODE("episode"),
    @SerialName("collection") COLLECTION("collection"),
    @SerialName("video") VIDEO("video"),
    @SerialName("other") OTHER("other"),
}

/**
 * How a series picks its subtitles (04-api.md, section 7.8). A value the server sends that
 * this client does not know is taken as OTHER, and never as null: null on `sub_mode` means
 * the choice was reset, so a newer server's word must not erase a person's choice (D61).
 */
@Serializable(with = SubModeWire::class)
enum class SubMode(val wire: String) {
    OFF("off"),
    FORCED("forced"),
    AUTO("auto"),
    ON("on"),
    OTHER("other");

    companion object {
        fun of(wire: String): SubMode = entries.firstOrNull { it.wire == wire } ?: OTHER
    }
}

/** Reads the wire text itself, so an unknown value reaches OTHER and null stays null (D61). */
object SubModeWire : KSerializer<SubMode> {
    override val descriptor =
        PrimitiveSerialDescriptor("ca.gureet.runnel.core.SubMode", PrimitiveKind.STRING)

    override fun deserialize(decoder: Decoder): SubMode = SubMode.of(decoder.decodeString())

    override fun serialize(encoder: Encoder, value: SubMode) {
        encoder.encodeString(value.wire)
    }
}

/** One kind of picture on a card, by the image key the server keeps (2.1). */
@Serializable
data class CardImage(
    val key: String,
    @SerialName("w") val widths: List<Int> = emptyList(),
    @SerialName("ar") val aspect: Double? = null,
    val color: String? = null,
)

/** The file that Play starts from, with what a client plays it by (2.1, 7.1). */
@Serializable
data class CardPlay(
    @SerialName("file_id") val fileId: Long,
    val codec: String? = null,
    val profile: String? = null,
    @SerialName("bit_depth") val bitDepth: Int? = null,
    val hdr: String? = null,
    val versions: Int = 1,
)

/** What a series, a season or a collection counts on its card (2.1). */
@Serializable
data class CardCounts(
    val episodes: Int? = null,
    val seasons: Int? = null,
    val films: Int? = null,
)

/**
 * The short form of an item (2.1), without the parts that belong to a user: the copy holds
 * those in its own tables, from the `state` and `list` rows of a page.
 */
@Serializable
data class ItemCard(
    val id: Long,
    val type: ItemType = ItemType.OTHER,
    @SerialName("library_id") val libraryId: Long,
    @SerialName("root_id") val rootId: Long? = null,
    val folder: String? = null,
    val title: String,
    @SerialName("sort_title") val sortTitle: String = "",
    val overview: String? = null,
    val year: Int? = null,
    val date: String? = null,
    @SerialName("runtime_ms") val runtimeMs: Long? = null,
    val rating: Double? = null,
    @SerialName("content_rating") val contentRating: String? = null,
    val genres: List<String> = emptyList(),
    @SerialName("collection_id") val collectionId: Long? = null,
    @SerialName("series_id") val seriesId: Long? = null,
    @SerialName("season_id") val seasonId: Long? = null,
    @SerialName("series_title") val seriesTitle: String? = null,
    val season: Int? = null,
    val episode: Int? = null,
    @SerialName("episode_order") val episodeOrder: Double? = null,
    @SerialName("episode_end") val episodeEnd: Int? = null,
    val absolute: Int? = null,
    val available: Boolean = true,
    val images: Map<String, CardImage> = emptyMap(),
    val play: CardPlay? = null,
    val counts: CardCounts? = null,
    @SerialName("added_at") val addedAt: Long = 0,
    val seq: Long,
)

/** The signed-in user's watch state of one item (2.1, 7.6). */
@Serializable
data class ChangedState(
    @SerialName("item_id") val itemId: Long,
    @SerialName("position_ms") val positionMs: Long = 0,
    val played: Boolean = false,
    @SerialName("play_count") val playCount: Int = 0,
    @SerialName("last_played_at") val lastPlayedAt: Long? = null,
    @SerialName("file_id") val fileId: Long? = null,
    val seq: Long,
)

/** A series' track choices (7.8). A null `subMode` was reset and removes the row. */
@Serializable
data class ChangedPrefs(
    @SerialName("series_id") val seriesId: Long,
    @SerialName("audio_lang") val audioLang: String? = null,
    @SerialName("audio_title") val audioTitle: String? = null,
    @SerialName("audio_channels") val audioChannels: Int? = null,
    @SerialName("sub_lang") val subLang: String? = null,
    @SerialName("sub_title") val subTitle: String? = null,
    @SerialName("sub_forced") val subForced: Boolean? = null,
    @SerialName("sub_mode") val subMode: SubMode? = null,
    val seq: Long,
)

/** My list (4.7). A null `listedAt` was taken off and removes the row. */
@Serializable
data class ChangedListing(
    @SerialName("item_id") val itemId: Long,
    @SerialName("listed_at") val listedAt: Long? = null,
    val seq: Long,
)

/** A library folder, with whether its disk is there (4.1). */
@Serializable
data class LibraryRoot(
    val id: Long,
    val available: Boolean = true,
)

/** A library in a page of /changes: what a card does not say about its library (4.1, 5). */
@Serializable
data class ChangedLibrary(
    val id: Long,
    val name: String,
    val kind: LibraryKind = LibraryKind.OTHER,
    @SerialName("new_on_home") val newOnHome: Boolean = true,
    val roots: List<LibraryRoot> = emptyList(),
    val seq: Long,
)

/** How many items a first sync will bring (5). */
@Serializable
data class SyncTotal(val items: Int)

/** One page of `GET /changes` (5). */
@Serializable
data class ChangesPage(
    @SerialName("instance_id") val instanceId: String,
    val epoch: String,
    val since: Long,
    val upto: Long,
    val latest: Long,
    val reset: Boolean = false,
    val total: SyncTotal? = null,
    val items: List<ItemCard> = emptyList(),
    val state: List<ChangedState> = emptyList(),
    val prefs: List<ChangedPrefs> = emptyList(),
    val list: List<ChangedListing> = emptyList(),
    val deleted: List<Long> = emptyList(),
    val libraries: List<ChangedLibrary> = emptyList(),
    @SerialName("library_ids") val libraryIds: List<Long> = emptyList(),
)

/** Where a person's copy stands (5): its meta and how many items it holds. */
@Serializable
data class CopyState(
    val instanceId: String,
    val userId: Long,
    val epoch: String,
    val seq: Long,
    val completed: Boolean,
    val totalItems: Int?,
    val itemCount: Int,
)

/** A library as a copy counts it: its items and unplayed from its own rows (4.1). */
@Serializable
data class LocalLibrary(
    val id: Long,
    val name: String,
    val kind: LibraryKind,
    val newOnHome: Boolean,
    val items: Int,
    val unplayed: Int,
    val roots: List<LibraryRoot>,
)
