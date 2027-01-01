// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.runtime.Composable
import androidx.compose.ui.res.stringResource
import ca.gureet.runnel.core.Episode
import ca.gureet.runnel.core.ItemPage
import ca.gureet.runnel.core.ItemType
import java.time.LocalDate
import java.time.format.DateTimeFormatter
import java.time.format.DateTimeParseException
import java.util.Locale

@Composable
internal fun episodeNumber(season: Int?, number: Int?, end: Int?, absolute: Int?): String? {
    val start = when {
        absolute != null -> stringResource(R.string.absolute_episode, absolute)
        number == null || season == null -> return null
        season == 0 -> stringResource(R.string.special, number)
        else -> stringResource(R.string.episode_number, season, number)
    }
    if (end == null || number == null) return start
    // A matched running count keeps its absolute start, but both endpoints are season-relative.
    return when {
        absolute != null -> stringResource(R.string.number_range, start, absolute + (end - number))
        season == 0 -> stringResource(R.string.number_range, start, end)
        else -> stringResource(R.string.episode_range, start, end)
    }
}

@Composable
internal fun Episode.label() = episodeNumber(season, number, end, absolute)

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
internal fun remaining(runtime: Long, position: Long): String {
    val minutes = ((runtime - position).coerceAtLeast(0) + 59_999) / 60_000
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

internal val ItemPage.playable get() = if (item.card.type == ItemType.SERIES) resume?.available == true else item.available

@Composable
internal fun ItemPage.actionLabel(): String {
    if (!playable) return stringResource(R.string.not_available)
    val episode = resume
    val position = episode?.positionMs ?: item.state?.positionMs ?: 0L
    val runtime = if (episode != null) episode.runtimeMs else item.card.runtimeMs
    val label = when {
        episode == null -> stringResource(if (position > 0) R.string.resume else R.string.play)
        position == 0L && episode.played -> stringResource(R.string.play_start)
        else -> stringResource(R.string.play_episode, episode.label() ?: episode.title)
    }
    return if (position > 0 && runtime != null) "$label · ${remaining(runtime, position)}" else label
}
