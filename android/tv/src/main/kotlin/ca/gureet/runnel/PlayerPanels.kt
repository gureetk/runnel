// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.*
import androidx.compose.ui.*
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.input.key.*
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Icon
import androidx.tv.material3.Text
import ca.gureet.runnel.core.*

@Composable
internal fun PlayerPanels(state: PlayerState, place: PlayerPlace, watching: Watching, actions: PlayerActions, details: Details) {
    val file = state.file ?: return
    fun close() { place.panel = null }
    when (place.panel) {
        null -> Unit
        PlayerPanel.Audio -> SidePanel(stringResource(R.string.audio), ::close, toEdge = true) { first ->
            file.audio.forEach { track ->
                Track(audioTitle(track), audioDetail(track), track == state.audio,
                    if (track == state.audio || state.audio == null && track == file.audio.first()) Modifier.focusRequester(first) else Modifier) {
                    close()
                    actions.audio(track)
                }
            }
            Remembered(state.detail)
        }
        PlayerPanel.Subtitles -> SidePanel(stringResource(R.string.subtitles), ::close, toEdge = true) { first ->
            val chosen = when {
                state.forcedOnly -> SubtitlePick.ForcedOnly
                else -> state.subtitles?.let { SubtitlePick.Track(it) } ?: SubtitlePick.Off
            }
            @Composable
            fun row(pick: SubtitlePick, title: String, detail: String?) =
                Track(title, detail, pick == chosen, if (pick == chosen) Modifier.focusRequester(first) else Modifier) {
                    close()
                    actions.subtitles(pick)
                }
            row(SubtitlePick.Off, stringResource(R.string.subs_off_track), null)
            file.subtitles.forEach { row(SubtitlePick.Track(it), subtitleTitle(it), subtitleDetail(it)) }
            row(SubtitlePick.ForcedOnly, stringResource(R.string.forced_only), stringResource(R.string.forced_only_detail))
            TvListItem(stringResource(R.string.subtitle_look), R.drawable.ic_settings) {
                // Its settings are seen on the picture itself, which waits meanwhile.
                place.resume = !state.paused
                actions.pause(true)
                place.panel = PlayerPanel.Look
            }
            Remembered(state.detail)
        }
        PlayerPanel.Look -> SidePanel(stringResource(R.string.subtitle_look), {
            close()
            if (place.resume) actions.pause(false)
        }, toEdge = true, clear = true) { first ->
            SubtitlePreview(watching, 304.dp)
            LookRows(watching, { if (it == 0) Modifier.focusRequester(first) else Modifier }, actions::watch)
        }
        PlayerPanel.More -> SidePanel(stringResource(R.string.more), ::close) { first ->
            val several = (state.detail?.versions?.size ?: 0) > 1
            TvListItem(stringResource(if (several) R.string.versions else R.string.file_details),
                if (several) R.drawable.ic_versions else R.drawable.ic_info, Modifier.focusRequester(first)) { place.panel = PlayerPanel.Files }
            TvListItem(stringResource(if (place.stats) R.string.hide_stats else R.string.show_stats), R.drawable.ic_server, trail = null) {
                close()
                place.stats = !place.stats
            }
        }
        PlayerPanel.Files -> state.detail?.let { FileDetails(it.id, details, file.id, ::close) }
    }
}

@Composable
private fun Track(title: String, detail: String?, chosen: Boolean, modifier: Modifier, pick: () -> Unit) =
    TvListItem(title, null, modifier.semantics { selected = chosen }, detail, role = Role.RadioButton,
        lead = { Radio(chosen, it) }, trail = null, onClick = pick)

/** A season keeps the choice, and a film none (04-api.md, 7.8). A server from before the levels knows only series. */
@Composable
private fun Remembered(detail: ItemDetail?) {
    val series = detail?.seriesTitle ?: return
    val season = detail.season
    Text(when {
        detail.prefsFallback == null || season == null -> stringResource(R.string.remembered, series)
        season == 0 -> stringResource(R.string.remembered_specials, series)
        else -> stringResource(R.string.remembered_season, season, series)
    }, Modifier.padding(horizontal = 16.dp, vertical = 8.dp),
        color = LocalColors.current.muted, style = TvType.bodyMedium)
}

private fun join(vararg parts: String?) = parts.filterNot { it.isNullOrBlank() }.joinToString(" · ").ifEmpty { null }

@Composable
private fun audioTitle(track: AudioTrack) = join(language(track.lang) ?: stringResource(R.string.unknown_language),
    if (track.comment) stringResource(R.string.commentary) else channels(track.channels, track.layout)).orEmpty()

@Composable
private fun audioDetail(track: AudioTrack) = join(track.title, if (track.comment) channels(track.channels, track.layout) else null,
    if (track.default) stringResource(R.string.default_track) else null)

@Composable
private fun subtitleTitle(track: SubtitleTrack) = join(language(track.lang) ?: stringResource(R.string.unknown_language),
    if (track.forced) stringResource(R.string.forced) else null, if (track.hearingImpaired) stringResource(R.string.sdh) else null,
    if (track.comment) stringResource(R.string.commentary) else null).orEmpty()

@Composable
private fun subtitleDetail(track: SubtitleTrack) = join(track.title, if (track.default) stringResource(R.string.default_track) else null)

/** Size, position and box. Left and Right change a value where it stands, and OK takes the next one. */
@Composable
internal fun LookRows(watching: Watching, place: @Composable (Int) -> Modifier, change: (Watching) -> Unit) {
    @Composable
    fun <T> value(index: Int, title: Int, values: List<T>, current: T, label: (T) -> Int, set: (T) -> Unit) {
        val at = values.indexOf(current)
        val name = stringResource(label(current))
        TvListItem(stringResource(title), null, place(index).semantics { stateDescription = name }.onPreviewKeyEvent { event ->
            val step = when (event.key) { Key.DirectionLeft -> -1; Key.DirectionRight -> 1; else -> return@onPreviewKeyEvent false }
            if (event.type == KeyEventType.KeyDown && event.nativeKeyEvent.repeatCount == 0) values.getOrNull(at + step)?.let(set)
            true
        }, trail = { ink ->
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                Icon(painterResource(R.drawable.ic_chev_left), null, Modifier.size(20.dp), tint = ink.copy(alpha = if (at > 0) 1f else 0.3f))
                Text(name, color = ink, style = TvType.titleSmall)
                Icon(painterResource(R.drawable.ic_chev_right), null, Modifier.size(20.dp), tint = ink.copy(alpha = if (at < values.lastIndex) 1f else 0.3f))
            }
        }) { set(values[(at + 1) % values.size]) }
    }
    value(0, R.string.sub_size, SubtitleSize.entries, watching.size, { it.label }) { change(watching.copy(size = it)) }
    value(1, R.string.sub_position, SubtitlePosition.entries, watching.position, { it.label }) { change(watching.copy(position = it)) }
    TvSwitch(stringResource(R.string.sub_box), stringResource(R.string.sub_box_detail), watching.box, place(2)) {
        change(watching.copy(box = !watching.box))
    }
}

/** Two lines as plain subtitles will look, on a picture of the same shape as the screen. */
@Composable
internal fun SubtitlePreview(watching: Watching, width: Dp) {
    val height = width * 9 / 16
    val size = height * (0.05f * watching.size.factor.toFloat())
    val up = height * (0.05f + watching.position.lift.toFloat())
    val lines = stringResource(R.string.sub_sample)
    Box(Modifier.size(width, height).clip(ControlShape).background(Brush.verticalGradient(
        0f to Color(0xff2a4c63), 0.55f to Color(0xffc98d5f), 0.56f to Color(0xff24505c), 1f to Color(0xff0d2b33)))
        .clearAndSetSemantics { contentDescription = lines }, contentAlignment = Alignment.BottomCenter) {
        Column(Modifier.padding(bottom = up), horizontalAlignment = Alignment.CenterHorizontally) {
            with(LocalDensity.current) {
                val style = TvType.bodyLarge.copy(fontWeight = FontWeight.SemiBold, fontSize = size.toSp(), lineHeight = (size * 1.25f).toSp(),
                    textAlign = TextAlign.Center, color = Color.White)
                for (line in lines.split('\n')) Box(if (watching.box) Modifier.background(Color.Black.copy(alpha = 0.75f),
                    RoundedCornerShape(size * 0.15f)).padding(horizontal = size * 0.25f) else Modifier) {
                    if (!watching.box) Text(line, style = style.copy(color = Color.Black,
                        drawStyle = Stroke((size * 0.16f).toPx(), join = StrokeJoin.Round)))
                    Text(line, style = style)
                }
            }
        }
    }
}
