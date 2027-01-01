// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

/** Where a playback starts: one of a version's parts, and the place within it. */
data class PlayStart(val version: Version, val part: Int, val atMs: Long)

/** How much of the item comes before a part. */
fun Version.partStart(part: Int): Long = files.take(part).sumOf { it.durationMs ?: 0 }

/** The item's length, or null when the length of one of its files is not known. */
val Version.lengthMs: Long? get() = if (files.any { it.durationMs == null }) null else runtimeMs

/** The part that holds a place in the item. A place at or past the end is the item's start (10-clients.md, 3.4). */
fun Version.locate(itemMs: Long): PlayStart {
    var at = itemMs.coerceAtLeast(0)
    for ((i, file) in files.withIndex()) {
        // A part whose length is not known holds the rest.
        val length = file.durationMs ?: return PlayStart(this, i, at)
        if (at < length) return PlayStart(this, i, at)
        at -= length
    }
    return PlayStart(this, 0, 0)
}

/**
 * What Play starts: the version chosen on this TV, or the one that the position was saved
 * from, or the card's own, and the saved place in it. Null when the item has no file.
 */
fun ItemDetail.start(chosen: Long? = null, fromStart: Boolean = false, atMs: Long? = null): PlayStart? {
    val saved = state?.takeIf { it.positionMs > 0 && !fromStart }
    fun holding(id: Long?) = versions.firstOrNull { version -> version.files.any { it.id == id } }
    val version = listOf(chosen, saved?.fileId, play?.fileId).firstNotNullOfOrNull { id -> holding(id)?.takeIf { it.available } }
        ?: version(null) ?: return null
    // Another version can be shorter than the place that it is asked to go on from.
    val at = atMs?.let { at -> version.lengthMs?.let { minOf(at, maxOf(0, it - 1_000)) } ?: at }
    return version.locate(at ?: saved?.positionMs ?: 0)
}

/** Chapters over the whole item, each part's after the ones before it. */
val Version.chapters: List<Chapter> get() = files.flatMapIndexed { part, file ->
    file.chapters.map { it.copy(startMs = it.startMs + partStart(part)) }
}

private const val LAST_SECONDS_MS = 30_000L

/**
 * From where the next episode is offered: a chapter named as the credits in the last quarter,
 * or else the last 30 seconds. Null for something too short to be an episode.
 */
fun Version.creditsMs(): Long? {
    val length = lengthMs?.takeIf { it >= 2 * LAST_SECONDS_MS } ?: return null
    val credits = chapters.firstOrNull { chapter ->
        val words = chapter.title.orEmpty().lowercase()
        chapter.startMs >= length * 3 / 4 && chapter.startMs < length &&
            ("credit" in words || words.trim() in setOf("outro", "ending"))
    }
    return minOf(credits?.startMs ?: Long.MAX_VALUE, length - LAST_SECONDS_MS)
}
