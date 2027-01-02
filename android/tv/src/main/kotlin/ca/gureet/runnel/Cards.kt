// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.foundation.*
import androidx.compose.foundation.gestures.BringIntoViewSpec
import androidx.compose.foundation.gestures.LocalBringIntoViewSpec
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.*
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.key.*
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.res.*
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Icon
import androidx.tv.material3.Text
import ca.gureet.runnel.core.*

/** OK opens. Holding OK, or the remote's menu key, asks for the card's options. */
@Composable
internal fun Modifier.card(open: () -> Unit, options: (() -> Unit)?): Modifier {
    val source = remember { MutableInteractionSource() }
    if (options == null) return clickable(source, null, role = Role.Button, onClick = open)
    val manager = LocalFocusManager.current
    val self = remember { FocusRequester() }
    // Repeats and the release can still come here while the panel's window opens. They belong to
    // the press that opened it, and must not start another or open the card.
    var spent by remember { mutableStateOf(false) }
    val hold = {
        spent = true
        // The release goes to the panel. End the card's press so it can be held again after Back.
        manager.clearFocus()
        self.requestFocus()
        options()
    }
    return focusRequester(self).onPreviewKeyEvent {
        if (it.key == Key.DirectionCenter || it.key == Key.Enter || it.key == Key.NumPadEnter) {
            val late = spent
            if (it.type == KeyEventType.KeyUp || it.nativeKeyEvent.repeatCount == 0) spent = false
            return@onPreviewKeyEvent late && (it.type == KeyEventType.KeyUp || it.nativeKeyEvent.repeatCount > 0)
        }
        if (it.key != Key.Menu) return@onPreviewKeyEvent false
        if (it.type == KeyEventType.KeyDown && it.nativeKeyEvent.repeatCount == 0) options()
        true
    }.combinedClickable(source, null, role = Role.Button, onLongClickLabel = stringResource(R.string.card_options),
        onLongClick = hold, onClick = open)
}

internal val POSTER = 132.dp

@Composable
internal fun HomeTile(home: Home, entry: HomeCard, kind: HomeRow, modifier: Modifier,
    options: (() -> Unit)? = null, subtitle: String? = null, posterWidth: Dp = POSTER, load: Boolean = true, open: () -> Unit) {
    val c = LocalColors.current
    val item = entry.card
    val hero = kind == HomeRow.Picks
    val wide = kind == HomeRow.Continuing || kind == HomeRow.Next
    val width = when { hero -> 425.dp; wide -> 220.dp; else -> posterWidth }
    val height = when { hero -> 180.dp; wide -> 124.dp; else -> posterWidth * 1.5f }
    val image = when {
        hero -> item.images["backdrop"]
        wide -> item.images["thumb"] ?: item.images["backdrop"]
        else -> item.images["poster"] ?: item.images["thumb"]
    }
    val title = if (wide) item.seriesTitle ?: item.title else item.title
    val second = when {
        !entry.available -> stringResource(R.string.not_available)
        subtitle != null -> subtitle
        wide -> wideSubtitle(entry, kind)
        else -> item.year?.toString().orEmpty()
    }
    var focused by remember { mutableStateOf(false) }
    Column(modifier.width(width).onFocusChanged { focused = it.isFocused }.card(open, options)
        .semantics(mergeDescendants = true) {}) {
        Box(Modifier.fillMaxWidth().height(height)) {
            if (image == null && !hero) NoArtwork(title, Modifier.fillMaxSize())
            else Artwork(home, image, width, Modifier.fillMaxSize().alpha(if (entry.available) 1f else 0.4f), load)
            if (hero) {
                Box(Modifier.fillMaxSize().clip(ControlShape).background(
                    Brush.horizontalGradient(listOf(Color(0xe608151a), Color(0x4408151a), Color.Transparent))))
                Column(Modifier.align(Alignment.CenterStart).width(300.dp).padding(20.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text(title, color = Color.White, style = TvType.titleLarge, maxLines = 2, overflow = TextOverflow.Ellipsis)
                    val metadata = listOfNotNull(item.year?.toString(), item.genres.firstOrNull()).joinToString(" · ")
                    if (metadata.isNotEmpty()) Text(metadata, color = Color.White, style = TvType.bodyMedium)
                    item.overview?.takeIf { it.isNotBlank() }?.let {
                        Text(it, color = Color.White, style = TvType.bodyMedium, maxLines = 2, overflow = TextOverflow.Ellipsis)
                    }
                }
            }
            val runtime = item.runtimeMs ?: 0
            val position = entry.state?.positionMs ?: 0
            if (kind == HomeRow.Continuing || !hero && !wide && position > 0 && runtime > 0) {
                ArtworkProgress(if (runtime > 0) position.toFloat() / runtime else 0f, Modifier.align(Alignment.BottomCenter))
            }
            CardBadge(entry, kind, Modifier.align(Alignment.TopEnd).padding(8.dp))
            if (focused) Box(Modifier.fillMaxSize().border(4.dp, c.focus, ControlShape))
        }
        if (!hero) {
            Text(title, Modifier.padding(top = 8.dp), color = c.ink, style = TvType.titleSmall,
                maxLines = if (wide) 1 else 2, overflow = TextOverflow.Ellipsis)
            val spoken = if (wide && entry.available && subtitle == null) wideSubtitle(entry, kind, spoken = true) else second
            if (second.isNotEmpty()) Text(second, Modifier.semantics { if (spoken != second) contentDescription = spoken }, color = c.muted, style = TvType.bodyMedium,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
    }
}

@Composable
private fun wideSubtitle(entry: HomeCard, kind: HomeRow, spoken: Boolean = false): String {
    val item = entry.card
    val prefix = if (item.type == ItemType.EPISODE) {
        episodeNumber(item.season, item.episode, item.episodeEnd, item.absolute, spoken) ?: item.title
    } else stringResource(if (item.type == ItemType.VIDEO) R.string.video_kind else R.string.film_kind)
    if (kind == HomeRow.Next) return if (prefix == item.title) prefix else "$prefix · ${item.title}"
    val runtime = item.runtimeMs ?: return prefix
    return "$prefix · ${remaining(runtime, entry.state?.positionMs ?: 0L, spoken)}"
}

/** The title in place of artwork. The card says it again below, so a screen reader skips it here. */
@Composable
internal fun NoArtwork(title: String, modifier: Modifier, large: Boolean = false) {
    val c = LocalColors.current
    Box(modifier.background(c.surface3, ControlShape).padding(if (large) 20.dp else 12.dp)
        .clearAndSetSemantics {}, contentAlignment = Alignment.Center) {
        Text(title, color = c.muted, style = if (large) TvType.titleLarge else TvType.bodyMedium,
            textAlign = TextAlign.Center, overflow = TextOverflow.Ellipsis)
    }
}

@Composable
internal fun ArtworkProgress(progress: Float, modifier: Modifier) {
    Box(modifier.padding(8.dp).fillMaxWidth().height(4.dp).background(Color(0x8c06161a), CircleShape)) {
        Box(Modifier.fillMaxWidth(progress.coerceIn(0f, 1f)).fillMaxHeight().background(Color(0xff8fdde9), CircleShape))
    }
}

/** One badge a card: away, then new episodes, then how many are left, then played. */
@Composable
private fun CardBadge(entry: HomeCard, kind: HomeRow, modifier: Modifier) {
    val new = entry.newEpisodes ?: 0
    val left = entry.unplayed ?: 0
    val wide = kind == HomeRow.Continuing || kind == HomeRow.Next
    when {
        !entry.available -> IconBadge(R.drawable.ic_disk_off, R.string.unavailable, modifier, away = true)
        new > 0 -> TextBadge(pluralStringResource(R.plurals.new_episodes, new, new), null, modifier)
        kind == HomeRow.Picks || wide -> Unit
        left > 0 -> TextBadge(left.toString(), pluralStringResource(R.plurals.unplayed_count, left, left), modifier)
        entry.played || entry.card.type == ItemType.SERIES && entry.unplayed == 0 && entry.left != null ->
            IconBadge(R.drawable.ic_check, R.string.played, modifier)
    }
}

@Composable
internal fun IconBadge(icon: Int, label: Int, modifier: Modifier, away: Boolean = false) {
    val c = LocalColors.current
    Icon(painterResource(icon), stringResource(label),
        modifier.size(20.dp).background(if (away) c.surface4 else c.primary, CircleShape).padding(3.dp),
        tint = if (away) c.ink else c.onPrimary)
}

@Composable
private fun TextBadge(text: String, spoken: String?, modifier: Modifier) {
    val c = LocalColors.current
    Box(modifier.heightIn(min = 20.dp).widthIn(min = 20.dp).background(c.primary, CircleShape).padding(horizontal = 7.dp, vertical = 2.dp)
        .then(if (spoken == null) Modifier else Modifier.clearAndSetSemantics { contentDescription = spoken }),
        contentAlignment = Alignment.Center) {
        Text(text, color = c.onPrimary, style = TvType.labelMedium)
    }
}

@Composable
internal fun PersonCard(home: Home, credit: Credit, modifier: Modifier, open: () -> Unit) {
    val c = LocalColors.current
    var focused by remember { mutableStateOf(false) }
    Column(modifier.width(104.dp).onFocusChanged { focused = it.isFocused }.card(open, null)
        .semantics(mergeDescendants = true) {}) {
        Box(Modifier.fillMaxWidth().height(139.dp)) {
            Photo(home, credit.image, Modifier.fillMaxSize())
            if (focused) Box(Modifier.fillMaxSize().border(4.dp, c.focus, ControlShape))
        }
        Text(credit.name, Modifier.padding(top = 8.dp), color = c.ink, style = TvType.bodyMedium.copy(fontWeight = FontWeight.Medium),
            maxLines = 1, overflow = TextOverflow.Ellipsis)
        Text(credit.role, color = c.muted, style = TvType.bodyMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

@Composable
internal fun Photo(home: Home, image: CardImage?, modifier: Modifier) {
    val c = LocalColors.current
    if (image != null) Artwork(home, image, 180.dp, modifier)
    else Box(modifier.background(c.surface3, ControlShape), contentAlignment = Alignment.Center) {
        Icon(painterResource(R.drawable.ic_person), null, Modifier.fillMaxWidth(0.4f).aspectRatio(1f), tint = c.muted)
    }
}

@Composable
internal fun SeeAll(modifier: Modifier, open: () -> Unit) {
    val c = LocalColors.current
    var focused by remember { mutableStateOf(false) }
    Column(modifier.size(POSTER, 198.dp).onFocusChanged { focused = it.isFocused }.card(open, null)
        .background(c.surface3, ControlShape).then(if (focused) Modifier.border(4.dp, c.focus, ControlShape) else Modifier),
        verticalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterVertically),
        horizontalAlignment = Alignment.CenterHorizontally) {
        Icon(painterResource(R.drawable.ic_chev_right), null, Modifier.size(24.dp), tint = c.ink)
        Text(stringResource(R.string.see_all), color = c.ink, style = TvType.titleSmall)
    }
}

// The focused card stays at the row's start until the row ends.
internal val RowStart = object : BringIntoViewSpec {
    override fun calculateScrollDistance(offset: Float, size: Float, containerSize: Float) = offset
}

/**
 * A heading and a row of cards. Only the [active] row of a page takes the focus, at the card
 * that [at] names, or at the one in its place when it is gone. Left and right never leave the row.
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
internal fun <T> CardRow(heading: String, cards: List<T>, key: (Int, T) -> String, active: Boolean, at: String?,
    moved: (String) -> Unit, modifier: Modifier = Modifier, card: @Composable (Int, T, Modifier) -> Unit) {
    val keys = cards.mapIndexed(key)
    var place by remember { mutableIntStateOf(0) }
    val found = keys.indexOf(at)
    val index = if (found >= 0) found else place.coerceIn(0, maxOf(0, keys.lastIndex))
    val current = keys.getOrNull(index)
    SideEffect { place = index }
    val list = rememberLazyListState(index)
    var held by remember { mutableStateOf<String?>(null) }
    // The row composes its cards late. Read at the time, this lets none of them take a focus that leaves the row.
    val on by rememberUpdatedState(active)
    LaunchedEffect(active, current) {
        // A card out of view is not composed, so it cannot ask for the focus until the row shows it.
        if (active && current != null && current != held && list.layoutInfo.visibleItemsInfo.none { it.key == current }) list.scrollToItem(index)
    }
    Column(modifier, verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Text(heading, Modifier.semantics { heading() }, color = LocalColors.current.ink, style = TvType.titleMedium)
        CompositionLocalProvider(LocalBringIntoViewSpec provides RowStart) {
            LazyRow(state = list, horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                itemsIndexed(cards, key) { index, entry ->
                    val own = keys[index]
                    val focus = remember { FocusRequester() }
                    val wanted = active && own == current
                    // The row composes its cards as it lays them out, so each asks for the focus itself.
                    LaunchedEffect(wanted) { if (wanted) focus.requestFocus() }
                    card(index, entry, Modifier.focusRequester(focus).focusProperties {
                        canFocus = on
                        if (index == 0) left = FocusRequester.Cancel
                        if (index == cards.lastIndex) right = FocusRequester.Cancel
                    }.onFocusChanged {
                        if (it.isFocused && on) {
                            held = own
                            moved(own)
                        } else if (held == own) held = null
                    })
                }
            }
        }
    }
}
