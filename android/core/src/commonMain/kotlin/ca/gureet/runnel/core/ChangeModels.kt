// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlinx.serialization.ExperimentalSerializationApi
import kotlinx.serialization.KSerializer
import kotlinx.serialization.Required
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerializationException
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.PrimitiveSerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.longOrNull

/**
 * What `GET /changes` (04-api.md, section 5) sends, and what a local copy keeps of it.
 * Decoding ignores unknown fields and takes unfamiliar non-blank open-enum values as OTHER (D61),
 * while rejecting missing or null mandatory wire fields so malformed pages can never wipe a copy.
 */

/** The type of an item card (04-api.md, section 2.1). */
@Serializable(with = ItemTypeWire::class)
enum class ItemType(val wire: String) {
    MOVIE("movie"),
    SERIES("series"),
    SEASON("season"),
    EPISODE("episode"),
    COLLECTION("collection"),
    VIDEO("video"),
    OTHER("other");

    companion object {
        fun of(wire: String): ItemType {
            if (wire.isBlank()) throw SerializationException("Blank item type")
            return entries.firstOrNull { it.wire == wire } ?: OTHER
        }
    }
}

/** Reads the wire text itself so unfamiliar non-blank values map to OTHER while missing/null fail (D61). */
object ItemTypeWire : KSerializer<ItemType> {
    override val descriptor =
        PrimitiveSerialDescriptor("ca.gureet.runnel.core.ItemType", PrimitiveKind.STRING)

    override fun deserialize(decoder: Decoder): ItemType = ItemType.of(decoder.decodeString())

    override fun serialize(encoder: Encoder, value: ItemType) {
        encoder.encodeString(value.wire)
    }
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
        fun of(wire: String): SubMode {
            if (wire.isBlank()) throw SerializationException("Blank sub_mode")
            return entries.firstOrNull { it.wire == wire } ?: OTHER
        }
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
    @Required val key: String,
    @Required @SerialName("w") val widths: List<Int> = emptyList(),
    @SerialName("ar") val aspect: Double? = null,
    val color: String? = null,
)

/** The file that Play starts from, with what a client plays it by (2.1, 7.1). */
@Serializable
data class CardPlay(
    @Required @SerialName("file_id") val fileId: Long,
    val codec: String? = null,
    val profile: String? = null,
    @SerialName("bit_depth") val bitDepth: Int? = null,
    val hdr: String? = null,
    @Required val versions: Int = 1,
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
    @Required val id: Long,
    @Required val type: ItemType = ItemType.OTHER,
    @Required @SerialName("library_id") val libraryId: Long,
    @SerialName("root_id") val rootId: Long? = null,
    val folder: String? = null,
    @Required val title: String,
    @Required @SerialName("sort_title") val sortTitle: String = "",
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
    @Required val available: Boolean = true,
    val images: Map<String, CardImage> = emptyMap(),
    val play: CardPlay? = null,
    val counts: CardCounts? = null,
    @Required @SerialName("added_at") val addedAt: Long = 0,
    @Required val seq: Long,
)

/** The signed-in user's watch state of one item (2.1, 7.6). */
@Serializable
data class ChangedState(
    @Required @SerialName("item_id") val itemId: Long,
    @Required @SerialName("position_ms") val positionMs: Long = 0,
    @Required val played: Boolean = false,
    @Required @SerialName("play_count") val playCount: Int = 0,
    @SerialName("last_played_at") val lastPlayedAt: Long? = null,
    @SerialName("file_id") val fileId: Long? = null,
    @Required val seq: Long,
)

/** A series' track choices (7.8). A null `subMode` was reset and removes the row. */
@Serializable
data class ChangedPrefs(
    @Required @SerialName("series_id") val seriesId: Long,
    @SerialName("audio_lang") val audioLang: String? = null,
    @SerialName("audio_title") val audioTitle: String? = null,
    @SerialName("audio_channels") val audioChannels: Int? = null,
    @SerialName("sub_lang") val subLang: String? = null,
    @SerialName("sub_title") val subTitle: String? = null,
    @SerialName("sub_forced") val subForced: Boolean? = null,
    @Required @SerialName("sub_mode") val subMode: SubMode? = null,
    @Required val seq: Long,
)

/** My list (4.7). A null `listedAt` was taken off and removes the row. */
@Serializable
data class ChangedListing(
    @Required @SerialName("item_id") val itemId: Long,
    @Required @SerialName("listed_at") val listedAt: Long? = null,
    @Required val seq: Long,
)

/** A library folder, with whether its disk is there (4.1). */
@Serializable
data class LibraryRoot(
    @Required val id: Long,
    @Required val available: Boolean = true,
)

/** A library in a page of /changes: what a card does not say about its library (4.1, 5). */
@Serializable
data class ChangedLibrary(
    @Required val id: Long,
    @Required val name: String,
    @Required val kind: LibraryKind = LibraryKind.OTHER,
    @Required @SerialName("new_on_home") val newOnHome: Boolean = true,
    @Required val roots: List<LibraryRoot> = emptyList(),
    @Required val seq: Long,
)

/** How many items a first sync will bring (5). */
@Serializable
data class SyncTotal(@Required val items: Int)

/** One page of `GET /changes` (5). */
@Serializable
data class ChangesPage(
    @Required @SerialName("instance_id") val instanceId: String,
    @Required val epoch: String,
    @Required val since: Long,
    @Required val upto: Long,
    @Required val latest: Long,
    @Required val reset: Boolean = false,
    val total: SyncTotal? = null,
    @Required val items: List<ItemCard> = emptyList(),
    @Required val state: List<ChangedState> = emptyList(),
    @Required val prefs: List<ChangedPrefs> = emptyList(),
    @Required val list: List<ChangedListing> = emptyList(),
    @Required val deleted: List<Long> = emptyList(),
    @Required val libraries: List<ChangedLibrary> = emptyList(),
    @Required @SerialName("library_ids") val libraryIds: List<Long> = emptyList(),
)

/** Strict JSON decoder for `/changes`: ignores unknown keys, never coerces null to defaults. */
@OptIn(ExperimentalSerializationApi::class)
internal val changesJson = Json {
    exceptionsWithDebugInfo = false
    ignoreUnknownKeys = true
    coerceInputValues = false
    explicitNulls = true
}

/**
 * Decodes and validates a complete `/changes` page against the wire contract before any copy
 * transaction opens. Distinguishes missing keys from explicit `null` and explicit `[]` (D61, 5).
 */
internal fun decodeChangesPage(text: String, expectedSince: Long? = null): ChangesPage {
    val root = try {
        changesJson.parseToJsonElement(text) as? JsonObject
    } catch (_: SerializationException) {
        null
    } ?: throw ApiError.InvalidResponse()

    fun requireBoolean(key: String): Boolean {
        val primitive = root[key] as? JsonPrimitive ?: throw ApiError.InvalidResponse()
        if (primitive.isString) throw ApiError.InvalidResponse()
        return primitive.booleanOrNull ?: throw ApiError.InvalidResponse()
    }

    fun requireLong(key: String): Long {
        val primitive = root[key] as? JsonPrimitive ?: throw ApiError.InvalidResponse()
        if (primitive.isString) throw ApiError.InvalidResponse()
        return primitive.longOrNull ?: throw ApiError.InvalidResponse()
    }

    fun requireString(key: String): String {
        val primitive = root[key] as? JsonPrimitive ?: throw ApiError.InvalidResponse()
        if (!primitive.isString) throw ApiError.InvalidResponse()
        return primitive.content
    }

    val reset = requireBoolean("reset")
    val instanceId = requireString("instance_id")
    val epoch = requireString("epoch")
    val latest = requireLong("latest")
    val libraryIdsElement = root["library_ids"] as? JsonArray ?: throw ApiError.InvalidResponse()
    val libraryIds = try {
        changesJson.decodeFromJsonElement<List<Long>>(libraryIdsElement)
    } catch (_: SerializationException) {
        throw ApiError.InvalidResponse()
    }

    val total = if ("total" in root) {
        val totalElement = root["total"]
        if (totalElement == null || totalElement is JsonNull || totalElement !is JsonObject) {
            throw ApiError.InvalidResponse()
        }
        try {
            changesJson.decodeFromJsonElement<SyncTotal>(totalElement)
        } catch (_: SerializationException) {
            throw ApiError.InvalidResponse()
        }
    } else {
        null
    }

    val page = if (reset) {
        // 04-api.md section 5: since=0 is never reset; a reset page carries no changes or total,
        // may omit since/upto and the empty arrays (minimal reset), and may carry since == upto > latest
        // when answering a restored server.
        if (expectedSince != null && expectedSince <= 0L) throw ApiError.InvalidResponse()
        if (total != null) throw ApiError.InvalidResponse()
        val hasSince = "since" in root
        val hasUpto = "upto" in root
        if (hasUpto && !hasSince) throw ApiError.InvalidResponse()
        val since = if (hasSince) {
            val supplied = requireLong("since")
            if (supplied <= 0L) throw ApiError.InvalidResponse()
            if (expectedSince != null && supplied != expectedSince) throw ApiError.InvalidResponse()
            supplied
        } else {
            expectedSince ?: 0L
        }
        val upto = if (hasUpto) {
            val supplied = requireLong("upto")
            if (supplied <= 0L || supplied != since) throw ApiError.InvalidResponse()
            supplied
        } else {
            since
        }
        for (arrayKey in listOf("items", "state", "prefs", "list", "deleted", "libraries")) {
            if (arrayKey in root) {
                val array = root[arrayKey] as? JsonArray ?: throw ApiError.InvalidResponse()
                if (array.isNotEmpty()) throw ApiError.InvalidResponse()
            }
        }
        ChangesPage(
            instanceId = instanceId,
            epoch = epoch,
            since = since,
            upto = upto,
            latest = latest,
            reset = true,
            total = null,
            libraryIds = libraryIds,
        )
    } else {
        for (requiredKey in listOf("since", "upto", "items", "state", "prefs", "list", "deleted", "libraries")) {
            val value = root[requiredKey]
            if (value == null || value is JsonNull) throw ApiError.InvalidResponse()
        }
        try {
            changesJson.decodeFromJsonElement<ChangesPage>(root)
        } catch (_: SerializationException) {
            throw ApiError.InvalidResponse()
        }
    }
    validateChangesPage(page, expectedSince)
    return page
}

internal fun validateChangesPage(page: ChangesPage, expectedSince: Long? = null) {
    if (page.instanceId.isBlank() || page.epoch.isBlank()) throw ApiError.InvalidResponse()
    if (page.since < 0L || page.upto < 0L || page.latest < 0L) throw ApiError.InvalidResponse()
    if (page.total != null && page.total.items < 0) throw ApiError.InvalidResponse()
    if (page.reset) {
        if (expectedSince != null && (expectedSince <= 0L || page.since != expectedSince)) {
            throw ApiError.InvalidResponse()
        }
        if (page.upto != page.since || page.total != null) throw ApiError.InvalidResponse()
        if (page.items.isNotEmpty() || page.state.isNotEmpty() || page.prefs.isNotEmpty() ||
            page.list.isNotEmpty() || page.deleted.isNotEmpty() || page.libraries.isNotEmpty()
        ) {
            throw ApiError.InvalidResponse()
        }
        return
    }
    if (expectedSince != null && page.since != expectedSince) throw ApiError.InvalidResponse()
    if (page.upto < page.since || page.upto > page.latest) throw ApiError.InvalidResponse()
    if (page.upto == page.since && page.deleted.isNotEmpty()) throw ApiError.InvalidResponse()

    val itemIds = HashSet<Long>(page.items.size)
    val referencedSeries = HashSet<Long>()
    val referencedSeasons = HashSet<Long>()
    var hasFutureParent = false
    for (item in page.items) {
        if (!itemIds.add(item.id)) throw ApiError.InvalidResponse()
        if (item.seq <= page.since || item.seq > page.latest) throw ApiError.InvalidResponse()
        if (item.play != null && item.play.versions < 0) throw ApiError.InvalidResponse()
        for ((kind, image) in item.images) {
            if (kind.isBlank() || image.key.isBlank()) throw ApiError.InvalidResponse()
        }
        if (item.seq <= page.upto) {
            item.seriesId?.let { referencedSeries.add(it) }
            item.seasonId?.let { referencedSeasons.add(it) }
        } else {
            hasFutureParent = true
        }
    }
    if (hasFutureParent) {
        if (page.upto == page.since) throw ApiError.InvalidResponse()
        for (item in page.items) {
            if (item.seq <= page.upto) continue
            val allowedContextualParent = when (item.type) {
                ItemType.SERIES -> item.id in referencedSeries
                ItemType.SEASON -> item.id in referencedSeasons
                // D61 forward-compat: unfamiliar item types may be contextual parents for unknown child fields.
                ItemType.OTHER -> true
                ItemType.MOVIE, ItemType.EPISODE, ItemType.VIDEO, ItemType.COLLECTION -> false
            }
            if (!allowedContextualParent) throw ApiError.InvalidResponse()
        }
    }

    val stateIds = HashSet<Long>(page.state.size)
    for (state in page.state) {
        if (!stateIds.add(state.itemId)) throw ApiError.InvalidResponse()
        if (state.positionMs < 0L || state.playCount < 0) throw ApiError.InvalidResponse()
        if (state.seq <= page.since || state.seq > page.upto) throw ApiError.InvalidResponse()
    }

    val prefIds = HashSet<Long>(page.prefs.size)
    for (pref in page.prefs) {
        if (!prefIds.add(pref.seriesId)) throw ApiError.InvalidResponse()
        if (pref.seq <= page.since || pref.seq > page.upto) throw ApiError.InvalidResponse()
    }

    val listIds = HashSet<Long>(page.list.size)
    for (listing in page.list) {
        if (!listIds.add(listing.itemId)) throw ApiError.InvalidResponse()
        if (listing.seq <= page.since || listing.seq > page.upto) throw ApiError.InvalidResponse()
    }

    val libraryIds = HashSet<Long>(page.libraries.size)
    for (library in page.libraries) {
        if (!libraryIds.add(library.id)) throw ApiError.InvalidResponse()
        if (library.seq <= page.since || library.seq > page.upto) throw ApiError.InvalidResponse()
    }
}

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
    val caughtUp: Boolean = completed,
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
