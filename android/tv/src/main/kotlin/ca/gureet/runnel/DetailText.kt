// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.runtime.Composable
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import ca.gureet.runnel.core.Episode
import ca.gureet.runnel.core.ItemPage
import ca.gureet.runnel.core.ItemType
import java.time.LocalDate
import java.time.format.DateTimeFormatter
import java.time.format.DateTimeParseException
import java.util.Locale

/** "S1 E5", or for a screen reader "season 1 episode 5". */
@Composable
internal fun episodeNumber(season: Int?, number: Int?, end: Int?, absolute: Int?, spoken: Boolean = false): String? {
    val start = when {
        absolute != null -> stringResource(if (spoken) R.string.absolute_spoken else R.string.absolute_episode, absolute)
        number == null || season == null -> return null
        season == 0 -> stringResource(R.string.special, number)
        else -> stringResource(if (spoken) R.string.episode_spoken else R.string.episode_number, season, number)
    }
    if (end == null || number == null) return start
    // A matched running count keeps its absolute start, but both endpoints are season-relative.
    return when {
        spoken -> stringResource(R.string.range_spoken, start, if (absolute != null) absolute + (end - number) else end)
        absolute != null -> stringResource(R.string.number_range, start, absolute + (end - number))
        season == 0 -> stringResource(R.string.number_range, start, end)
        else -> stringResource(R.string.episode_range, start, end)
    }
}

@Composable
internal fun Episode.label(spoken: Boolean = false) = episodeNumber(season, number, end, absolute, spoken)

@Composable
internal fun Episode.heading(): String {
    val prefix = when {
        absolute != null || season == 0 -> label()
        number == null -> null
        end != null -> "$number–$end"
        else -> number.toString()
    }
    return if (prefix == null) title else stringResource(R.string.episode_title, prefix, title)
}

@Composable
internal fun duration(runtime: Long): String {
    val minutes = (runtime + 59_999) / 60_000
    return if (minutes >= 60) stringResource(R.string.hours, minutes / 60, minutes % 60)
        else stringResource(R.string.minutes, minutes)
}

@Composable
internal fun remaining(runtime: Long, position: Long, spoken: Boolean = false): String {
    val minutes = ((runtime - position).coerceAtLeast(0) + 59_999) / 60_000
    if (spoken) {
        val count = (minutes % 60).toInt()
        val left = pluralStringResource(R.plurals.minutes_left_spoken, count, count)
        val hours = (minutes / 60).toInt()
        return if (hours == 0) left else pluralStringResource(R.plurals.hours_spoken, hours, hours) + " " + left
    }
    return if (minutes >= 60) stringResource(R.string.hours_left, minutes / 60, minutes % 60)
        else stringResource(R.string.minutes_left, minutes)
}

private val dayFormat = DateTimeFormatter.ofPattern("d MMM yyyy", Locale.ENGLISH)

@Composable
internal fun Episode.meta(): String = listOfNotNull(
    runtimeMs?.let { duration(it) },
    date?.let { try { LocalDate.parse(it).format(dayFormat) } catch (_: DateTimeParseException) { null } },
    runtimeMs?.takeIf { positionMs > 0 }?.let { remaining(it, positionMs) },
).joinToString(" · ")

// What the main button starts: an episode, a film of the collection, or the item itself.
private val ItemPage.first get() = nextFilm ?: films.firstOrNull()

internal val ItemPage.playable get() = when (item.card.type) {
    ItemType.SERIES -> resume?.available == true
    ItemType.COLLECTION -> first?.available == true
    else -> item.available
}

/** What the main button plays, and from the start when all of it has been seen. */
internal val ItemPage.playTarget: Pair<Long, Boolean>? get() = when (item.card.type) {
    ItemType.SERIES -> resume?.let { it.id to it.played }
    ItemType.COLLECTION -> first?.let { it.card.id to it.played }
    else -> item.card.id to false
}

/** The line under the title, without the rating. */
@Composable
internal fun ItemPage.meta(): List<String> {
    val card = item.card
    if (card.type == ItemType.COLLECTION) {
        val years = films.mapNotNull { it.card.year }
        val started = films.count { !it.played && (it.state?.positionMs ?: 0) > 0 }
        return listOfNotNull(pluralStringResource(R.plurals.film_count, films.size, films.size),
            years.minOrNull()?.let { from -> years.max().let { to -> if (from == to) "$from" else "$from–$to" } },
            if (started == 0) null else stringResource(R.string.in_progress, started))
    }
    return listOfNotNull(card.year?.toString(), card.runtimeMs?.takeUnless { card.type == ItemType.SERIES }?.let { duration(it) },
        card.counts?.seasons?.takeIf { it > 0 }?.let { pluralStringResource(R.plurals.season_count, it, it) },
        card.counts?.episodes?.takeIf { it > 0 }?.let { pluralStringResource(R.plurals.episode_count, it, it) },
        card.contentRating)
}

@Composable
internal fun ItemPage.actionLabel(spoken: Boolean = false): String {
    if (!playable) return stringResource(R.string.not_available)
    val film = if (item.card.type == ItemType.COLLECTION) first else null
    val episode = resume
    val position = episode?.positionMs ?: (film ?: item).state?.positionMs ?: 0L
    val runtime = if (episode != null) episode.runtimeMs else (film ?: item).card.runtimeMs
    val label = when {
        film != null -> if (film.played) return stringResource(R.string.play_start)
            else stringResource(if (position > 0) R.string.resume_film else R.string.play_episode, film.card.title)
        episode == null -> stringResource(if (position > 0) R.string.resume else R.string.play)
        position == 0L && episode.played -> stringResource(R.string.play_start)
        else -> stringResource(R.string.play_episode, episode.label(spoken) ?: episode.title)
    }
    return if (position > 0 && runtime != null) "$label · ${remaining(runtime, position, spoken)}" else label
}
