// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.text.format.DateFormat
import android.view.accessibility.AccessibilityManager
import androidx.activity.compose.BackHandler
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.*
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.*
import androidx.compose.ui.*
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.focus.*
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.key.*
import androidx.compose.ui.layout.layout
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Icon
import androidx.tv.material3.Text
import ca.gureet.runnel.core.*
import java.util.Date
import kotlin.math.roundToInt
import kotlinx.coroutines.delay

internal enum class PlayerPanel { Audio, Subtitles, Look, More, Files }

/** What has the focus, or is about to get it. */
internal enum class PlayerSpot { Picture, Play, Seek, Button, Offer, Failure }

/** What is open over the picture. It outlives the activity, as the playback does. */
internal class PlayerPlace {
    var controls by mutableStateOf(false)
    var spot by mutableStateOf(PlayerSpot.Picture)
    var panel by mutableStateOf<PlayerPanel?>(null)
    var stats by mutableStateOf(false)
    /** The button of the row that last had the focus, apart from play. */
    var button by mutableIntStateOf(R.string.audio)
    /** Play goes on when the panel that paused it closes. */
    var resume = false
}

internal interface PlayerActions {
    fun pause(paused: Boolean) {}
    fun steer(byMs: Long) {}
    fun settle(): Boolean = false
    fun audio(track: AudioTrack) {}
    fun subtitles(pick: SubtitlePick) {}
    fun watch(watching: Watching) {}
    fun stay() {}
    fun next() {}
    fun retry() {}
    fun playAsItIs() {}
    fun leave() {}
    suspend fun stats(): EngineStats = EngineStats()
}

private val OnImage = Color.White
private val OnImageMuted = Color(0xffd5e1e3)
private val Played = Color(0xff8fdde9)
private const val IDLE_MS = 4_000L
private const val STEP_MS = 10_000L

/** What lies over the picture, and what the remote does there (the keys are those of the design, section 15). */
@Composable
internal fun PlayerScreen(
    home: Home, state: PlayerState, place: PlayerPlace, watching: Watching, actions: PlayerActions,
    details: Details = NoDetails, following: Episode? = null, now: () -> Long = System::currentTimeMillis,
) {
    val reader = screenReader()
    val picture = remember { FocusRequester() }
    val play = remember { FocusRequester() }
    val seek = remember { FocusRequester() }
    val button = remember { FocusRequester() }
    val offer = remember { FocusRequester() }
    val failure = remember { FocusRequester() }
    var touched by remember { mutableIntStateOf(0) }
    val failed = state.phase == PlayPhase.FAILED
    val offers = state.offersNext

    fun show(spot: PlayerSpot) {
        place.controls = true
        place.spot = spot
    }
    // Between two files there is nothing to choose from. The buttons stay, so that the focus does.
    val latest = remember { arrayOf(state) }
    if (state.file != null) latest[0] = state
    val buttons = latest[0].buttons()
    // By the time an effect runs, what had the focus can be gone and Android have given it to something else.
    val before = place.spot
    LaunchedEffect(buttons) { if (before == PlayerSpot.Button && place.button !in buttons) place.spot = PlayerSpot.Play }
    LaunchedEffect(state.file == null) { if (state.file == null) place.panel = null }

    fun hide() {
        place.controls = false
        place.spot = if (offers) PlayerSpot.Offer else PlayerSpot.Picture
    }

    // The offer takes the focus as it comes, but not from someone who is looking for a place.
    LaunchedEffect(offers) {
        if (offers && before != PlayerSpot.Seek) place.spot = PlayerSpot.Offer
        else if (!offers && before == PlayerSpot.Offer) place.spot = if (place.controls) PlayerSpot.Play else PlayerSpot.Picture
    }
    LaunchedEffect(failed) {
        if (failed) {
            place.panel = null
            place.spot = PlayerSpot.Failure
        } else if (before == PlayerSpot.Failure) hide()
    }
    LaunchedEffect(place.spot, place.controls, place.panel == null) {
        if (place.panel == null) when (place.spot) {
            PlayerSpot.Picture -> picture
            PlayerSpot.Play -> play
            PlayerSpot.Seek -> seek
            PlayerSpot.Button -> button
            PlayerSpot.Offer -> offer
            PlayerSpot.Failure -> failure
        }.requestFocus()
    }
    // Whatever paused it, a still picture says so and offers to go on.
    LaunchedEffect(state.paused, state.phase) {
        if (state.paused && state.phase == PlayPhase.PLAYING && !place.controls) {
            place.controls = true
            if (!offers) place.spot = PlayerSpot.Play
        }
    }
    // With a screen reader the arrows look for something to speak of, and there has to be something.
    LaunchedEffect(reader) { if (reader && !place.controls) show(PlayerSpot.Play) }
    LaunchedEffect(place.controls, touched, state.paused, state.phase, place.panel, reader, offers) {
        if (place.controls && !state.paused && state.phase == PlayPhase.PLAYING && place.panel == null && !reader) {
            delay(IDLE_MS)
            hide()
        }
    }
    BackHandler { if (place.controls && !failed) hide() else actions.leave() }

    val hidden = { !place.controls && place.spot == PlayerSpot.Picture }
    fun steer(event: KeyEvent, by: Long) {
        val repeat = event.nativeKeyEvent.repeatCount
        if (event.type != KeyEventType.KeyDown || repeat % 2 != 0 || failed) return
        if (place.panel == null && place.spot != PlayerSpot.Seek) show(PlayerSpot.Seek)
        // Held, it goes through the whole of any length in about the same time.
        val step = if (repeat < 10) STEP_MS else maxOf(STEP_MS, (state.lengthMs ?: 0) / 120)
        actions.steer(if (repeat == 0) by else if (by < 0) -step else step)
    }
    fun toggle(event: KeyEvent, paused: Boolean) {
        if (event.type != KeyEventType.KeyDown || event.nativeKeyEvent.repeatCount > 0 || failed) return
        val show = hidden()
        actions.pause(paused)
        if (show) show(PlayerSpot.Play)
    }
    // The remote's own keys for playing. None is left for another app to take, also where it does nothing here.
    fun media(event: KeyEvent): Boolean {
        when (event.key) {
            Key.MediaPlayPause -> toggle(event, !state.paused)
            Key.MediaPlay -> toggle(event, false)
            Key.MediaPause -> toggle(event, true)
            Key.MediaRewind -> steer(event, -STEP_MS)
            Key.MediaFastForward -> steer(event, 3 * STEP_MS)
            Key.MediaNext -> if (event.type == KeyEventType.KeyDown && event.nativeKeyEvent.repeatCount == 0) actions.next()
            else -> return false
        }
        return true
    }
    // A press of OK counts where it began. What takes the focus under a finger that is still down is not pressed.
    var pressed by remember { mutableStateOf(false) }
    fun key(event: KeyEvent): Boolean {
        val down = event.type == KeyEventType.KeyDown
        if (down) touched++
        if (media(event)) return true
        when (event.key) {
            Key.DirectionCenter, Key.Enter, Key.NumPadEnter -> {
                if (!down) return !pressed.also { pressed = false }
                if (event.nativeKeyEvent.repeatCount > 0) return true
                if (!failed && hidden()) toggle(event, !state.paused)
                else if (!failed && place.spot == PlayerSpot.Seek) { if (!actions.settle()) actions.pause(!state.paused) }
                else {
                    pressed = true
                    return false
                }
            }
            Key.DirectionLeft -> if (hidden() || place.spot == PlayerSpot.Seek) steer(event, -STEP_MS) else return false
            Key.DirectionRight -> if (hidden() || place.spot == PlayerSpot.Seek) steer(event, STEP_MS) else return false
            Key.DirectionUp, Key.DirectionDown -> when {
                hidden() -> if (down) show(PlayerSpot.Play)
                place.spot == PlayerSpot.Offer && !place.controls -> if (down) show(PlayerSpot.Seek)
                else -> return false
            }
            else -> return false
        }
        return true
    }

    Box(Modifier.fillMaxSize().onPreviewKeyEvent(::key)) {
        // Nothing to see and nothing to say: it holds the focus while the controls are away.
        val label = stringResource(R.string.player)
        Box(Modifier.fillMaxSize().focusRequester(picture).focusProperties { canFocus = !place.controls && !offers && !failed }
            .onFocusChanged { if (it.isFocused) place.spot = PlayerSpot.Picture }.focusable().semantics { contentDescription = label })
        val shown = place.controls && !failed
        val fade by animateFloatAsState(if (shown) 1f else 0f, tween(200))
        val opening = state.phase == PlayPhase.OPENING
        if (opening && fade < 1f) Title(state, now)
        if (shown || fade > 0f) Box(Modifier.align(Alignment.BottomCenter).fillMaxWidth().fillMaxHeight(0.48f).graphicsLayer { alpha = fade }
            .background(Brush.verticalGradient(listOf(Color.Transparent, Color.Black.copy(alpha = 0.78f)))))
        // Below the controls, since the bubble over the bar can reach into it.
        if (offers && !failed) UpNext(home, state, following, watching.nextByItself, offer, place, actions,
            Modifier.align(Alignment.BottomEnd).padding(end = 48.dp, bottom = 165.dp))
        if (shown || fade > 0f) Box(Modifier.fillMaxSize().graphicsLayer { alpha = fade }) {
            Title(state, now)
            Controls(state, buttons, place, play, seek, button, offer.takeIf { offers }, actions) { place.panel = it }
        }
        if (!failed) {
            val waiting = state.waiting && state.phase == PlayPhase.PLAYING
            // A wait that is over before it is noticed is not worth a word.
            val late by produceState(false, opening, waiting) {
                value = false
                if (opening || waiting) {
                    delay(500)
                    value = true
                }
            }
            if (late && !offers) Pill(stringResource(if (opening) R.string.starting else R.string.buffering),
                Modifier.align(Alignment.BottomEnd).padding(end = 48.dp, bottom = 165.dp))
            if (place.stats) Stats(state, actions, Modifier.align(Alignment.TopEnd).padding(end = 48.dp, top = 75.dp))
        }
        state.failure?.takeIf { failed }?.let { Failed(state.detail?.type, state.startedMs != null, it, failure, actions) }
    }
    CompositionLocalProvider(LocalPanelKeys provides ::media) { PlayerPanels(state, place, watching, actions, details) }
}

@Composable
private fun screenReader(): Boolean {
    val manager = LocalContext.current.getSystemService(AccessibilityManager::class.java)
    return produceState(manager?.isTouchExplorationEnabled == true) {
        val listener = AccessibilityManager.TouchExplorationStateChangeListener { value = it }
        manager?.addTouchExplorationStateChangeListener(listener)
        awaitDispose { manager?.removeTouchExplorationStateChangeListener(listener) }
    }.value
}

@Composable
private fun Title(state: PlayerState, now: () -> Long) {
    val context = LocalContext.current
    Box(Modifier.fillMaxWidth().fillMaxHeight(0.4f)
        .background(Brush.verticalGradient(listOf(Color.Black.copy(alpha = 0.7f), Color.Transparent))).padding(horizontal = 48.dp)) {
        val detail = state.detail ?: return
        val episode = detail.type == ItemType.EPISODE
        Column(Modifier.padding(top = 27.dp).widthIn(max = 640.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(detail.seriesTitle?.takeIf { episode } ?: detail.title, color = OnImage, style = TvType.titleLarge,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (episode) Text(listOfNotNull(episodeNumber(detail.season, detail.episode, detail.episodeEnd, detail.absolute),
                detail.title).joinToString(" · "), color = OnImageMuted, style = TvType.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        // While it is paused the end moves on with the clock.
        val minute by produceState(0) { while (true) { delay(10_000); value++ } }
        val ends = remember(minute, state.leftMs?.div(1_000)) { state.leftMs?.let { DateFormat.getTimeFormat(context).format(Date(now() + it)) } }
        if (ends != null) Text(stringResource(R.string.ends_at, ends), Modifier.align(Alignment.TopEnd).padding(top = 31.dp),
            color = OnImageMuted, style = TvType.bodyMedium.tabular)
    }
}

private fun PlayerState.buttons() = listOfNotNull(R.string.back_ten, R.string.forward_thirty,
    R.string.audio.takeIf { (file?.audio?.size ?: 0) > 1 }, R.string.subtitles.takeIf { file != null },
    R.string.next_episode.takeIf { next != null }, R.string.more)

@Composable
private fun BoxScope.Controls(state: PlayerState, buttons: List<Int>, place: PlayerPlace, play: FocusRequester, seek: FocusRequester,
    button: FocusRequester, offer: FocusRequester?, actions: PlayerActions, open: (PlayerPanel) -> Unit) {
    SeekBar(state, place, actions, Modifier.align(Alignment.BottomCenter).padding(start = 48.dp, end = 48.dp, bottom = 115.dp)
        .focusRequester(seek).focusProperties {
            canFocus = place.controls
            down = play
            up = offer ?: FocusRequester.Cancel
        }.onFocusChanged { if (it.isFocused) place.spot = PlayerSpot.Seek })
    Row(Modifier.align(Alignment.BottomCenter).fillMaxWidth().padding(start = 48.dp, end = 48.dp, bottom = 85.dp),
        horizontalArrangement = Arrangement.SpaceBetween) {
        val style = TvType.bodyLarge.tabular
        Text(clock(state.placeMs), color = OnImage, style = style)
        state.leftMs?.let { Text(stringResource(R.string.time_left, clock(it)), color = OnImage, style = style) }
    }
    @Composable
    fun control(label: Int, icon: Int, main: Boolean = false, on: Boolean = false, press: () -> Unit) {
        val first = label == R.string.play
        PlayerButton(stringResource(if (first && !state.paused) R.string.pause else label), icon, main, on,
            Modifier.then(if (first) Modifier.focusRequester(play) else if (place.button == label) Modifier.focusRequester(button) else Modifier)
                .focusProperties { canFocus = place.controls; up = seek }
                .onFocusChanged {
                    if (!it.isFocused) return@onFocusChanged
                    if (!first) place.button = label
                    place.spot = if (first) PlayerSpot.Play else PlayerSpot.Button
                }, press)
    }
    Row(Modifier.align(Alignment.BottomCenter).fillMaxWidth().padding(start = 48.dp, end = 48.dp, bottom = 27.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
        control(R.string.play, if (state.paused) R.drawable.ic_play else R.drawable.ic_pause, main = true) { actions.pause(!state.paused) }
        control(R.string.back_ten, R.drawable.ic_rewind) { actions.steer(-STEP_MS) }
        control(R.string.forward_thirty, R.drawable.ic_forward) { actions.steer(3 * STEP_MS) }
        Spacer(Modifier.weight(1f))
        if (R.string.audio in buttons) control(R.string.audio, R.drawable.ic_audio) { open(PlayerPanel.Audio) }
        if (R.string.subtitles in buttons) control(R.string.subtitles, R.drawable.ic_subtitles, on = state.subtitles != null) { open(PlayerPanel.Subtitles) }
        if (R.string.next_episode in buttons) control(R.string.next_episode, R.drawable.ic_next) { actions.next() }
        control(R.string.more, R.drawable.ic_more) { open(PlayerPanel.More) }
    }
}

@Composable
private fun PlayerButton(label: String, icon: Int, main: Boolean, on: Boolean, modifier: Modifier, press: () -> Unit) {
    val c = LocalColors.current
    var focused by remember { mutableStateOf(false) }
    val fill = if (focused) c.focus else if (main) Color.White.copy(alpha = 0.16f) else Color.Transparent
    Box(modifier.size(if (main) 56.dp else 48.dp).onFocusChanged { focused = it.isFocused }.background(fill, CircleShape)
        .semantics { if (on) selected = true }
        .clickable(remember { MutableInteractionSource() }, null, role = Role.Button, onClick = press), contentAlignment = Alignment.Center) {
        Icon(painterResource(icon), label, Modifier.size(24.dp), tint = if (focused) c.onFocus else OnImage)
        if (on) Box(Modifier.align(Alignment.BottomCenter).padding(bottom = 5.dp).size(12.dp, 2.5.dp)
            .background(if (focused) c.onFocus else Played, CircleShape))
    }
}

@Composable
private fun SeekBar(state: PlayerState, place: PlayerPlace, actions: PlayerActions, modifier: Modifier) {
    val c = LocalColors.current
    val focused = place.controls && place.spot == PlayerSpot.Seek
    val length = state.lengthMs?.takeIf { it > 0 }
    fun share(ms: Long) = if (length == null) 0f else (ms.toFloat() / length).coerceIn(0f, 1f)
    val chapters = remember(state.version) { state.version?.chapters.orEmpty() }
    val at = share(state.placeMs)
    val label = stringResource(R.string.position)
    // While it only plays, a screen reader need not hear of every second.
    val said = if (state.targetMs == null) state.placeMs / 10_000 * 10_000 else state.placeMs
    val spoken = stringResource(R.string.position_spoken, clock(said), clock(length ?: state.placeMs))
    Box(modifier.fillMaxWidth()) {
        if (focused) {
            val number = chapters.indexOfLast { it.startMs <= state.placeMs }
            Column(Modifier.layout { measurable, constraints ->
                // Above the thumb, and within the bar at its ends.
                val bubble = measurable.measure(constraints.copy(minWidth = 0))
                layout(constraints.maxWidth, 0) {
                    bubble.place((constraints.maxWidth * at - bubble.width / 2f).roundToInt()
                        .coerceIn(0, maxOf(0, constraints.maxWidth - bubble.width)), -bubble.height - 14.dp.roundToPx())
                }
            }.background(c.surface0, ControlShape).padding(horizontal = 14.dp, vertical = 8.dp).clearAndSetSemantics {},
                horizontalAlignment = Alignment.CenterHorizontally) {
                Text(clock(state.placeMs), color = c.ink, style = TvType.titleSmall.tabular)
                if (number >= 0) Text(chapters[number].title?.takeIf { it.isNotBlank() }?.let { stringResource(R.string.chapter_title, number + 1, it) }
                    ?: stringResource(R.string.chapter_number, number + 1), color = c.muted, style = TvType.bodyMedium, maxLines = 1,
                    overflow = TextOverflow.Ellipsis)
            }
        }
        Box(Modifier.fillMaxWidth().height(6.dp).semantics {
            contentDescription = label
            stateDescription = spoken
            if (length != null) {
                progressBarRangeInfo = ProgressBarRangeInfo(said.toFloat(), 0f..length.toFloat())
                setProgress { to ->
                    actions.steer(to.toLong() - state.placeMs)
                    true
                }
            }
        }.focusable().drawBehind {
            val thick = (if (focused) 6.dp else 4.dp).toPx()
            val top = (size.height - thick) / 2
            fun bar(to: Float, color: Color) = drawRoundRect(color, Offset(0f, top), Size(size.width * to, thick), CornerRadius(thick / 2))
            bar(1f, Color.White.copy(alpha = 0.3f))
            bar(share(state.bufferedMs).coerceAtLeast(at), Color.White.copy(alpha = 0.5f))
            bar(at, Played)
            for (chapter in chapters) if (chapter.startMs > 0) {
                drawRect(Color.Black.copy(alpha = 0.65f), Offset(size.width * share(chapter.startMs) - 0.75.dp.toPx(), top), Size(1.5.dp.toPx(), thick))
            }
            val center = Offset(size.width * at, size.height / 2)
            drawCircle(Played, (if (focused) 10.dp else 6.dp).toPx(), center)
            if (focused) drawCircle(c.focus, 11.5.dp.toPx(), center, style = Stroke(3.dp.toPx()))
        })
    }
}

@Composable
private fun Pill(text: String, modifier: Modifier) {
    val c = LocalColors.current
    Row(modifier.background(c.surface0, CircleShape).padding(horizontal = 18.dp, vertical = 10.dp)
        .semantics { liveRegion = LiveRegionMode.Polite }, horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalAlignment = Alignment.CenterVertically) {
        ProgressRing(0.25f)
        Text(text, color = c.ink, style = TvType.bodyLarge)
    }
}

@Composable
private fun UpNext(home: Home, state: PlayerState, following: Episode?, byItself: Boolean, first: FocusRequester,
    place: PlayerPlace, actions: PlayerActions, modifier: Modifier) {
    val c = LocalColors.current
    val next = state.next ?: return
    val episode = following?.takeIf { it.id == next.id }
    val heading = stringResource(R.string.up_next)
    Row(modifier.width(440.dp).background(c.surface0, DialogShape).padding(16.dp).semantics { paneTitle = heading },
        horizontalArrangement = Arrangement.spacedBy(16.dp)) {
        Artwork(home, episode?.thumb, 150.dp, Modifier.size(150.dp, 84.dp))
        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Text(heading, color = c.muted, style = TvType.labelMedium)
            val number = episode?.label() ?: episodeNumber(next.season, next.episode, null, null)
            Text(listOfNotNull(number, next.title.ifEmpty { null }).joinToString(" · "), color = c.ink, style = TvType.titleSmall,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
            val left = ((state.leftMs ?: 0) + 999) / 1_000
            if (byItself) Text(stringResource(R.string.starts_in,
                if (left < 60) stringResource(R.string.seconds, left) else clock(left * 1_000)), color = c.muted, style = TvType.bodyMedium.tabular)
            Row(Modifier.padding(top = 4.dp).onFocusChanged { if (it.hasFocus) place.spot = PlayerSpot.Offer }
                .focusProperties { canFocus = true }, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                TvButton(stringResource(R.string.play_now), Modifier.focusRequester(first), icon = R.drawable.ic_play) { actions.next() }
                TvButton(stringResource(R.string.hide_offer), kind = ButtonKind.Tonal) { actions.stay() }
            }
        }
    }
}

@Composable
private fun Stats(state: PlayerState, actions: PlayerActions, modifier: Modifier) {
    val c = LocalColors.current
    val stats by produceState(EngineStats()) { while (true) { value = actions.stats(); delay(1_000) } }
    val rows = buildList {
        val made = state.conversion
        add(stringResource(R.string.stats_playing) to if (made == null) stringResource(R.string.stats_as_is)
            else stringResource(R.string.stats_converted, formatName(made.codec, made.bits)))
        stats.decoder?.let { add(stringResource(R.string.stats_decoder) to
            stringResource(if (stats.hardware) R.string.stats_hardware else R.string.stats_software, it)) }
        val width = stats.width
        val height = stats.height
        if (width != null && height != null) add(stringResource(R.string.resolution) to "$width × $height")
        add(stringResource(R.string.stats_dropped) to stats.dropped.toString())
        state.startedMs?.let { add(stringResource(R.string.stats_started) to stringResource(R.string.milliseconds, it)) }
        stats.bitRate?.let { add(stringResource(R.string.bit_rate) to stringResource(R.string.megabits, "%.1f".format(java.util.Locale.ROOT, it / 1e6))) }
    }
    Column(modifier.background(c.surface1.copy(alpha = 0.94f), ControlShape).padding(horizontal = 20.dp, vertical = 16.dp),
        verticalArrangement = Arrangement.spacedBy(2.dp)) {
        for ((label, value) in rows) Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(label, Modifier.width(150.dp), color = c.muted, style = TvType.bodyMedium)
            Text(value, color = c.ink, style = TvType.bodyMedium.tabular)
        }
    }
}

@Composable
private fun Failed(type: ItemType?, started: Boolean, failure: PlayFailure, first: FocusRequester, actions: PlayerActions) {
    val c = LocalColors.current
    val title = stringResource(when (type) {
        ItemType.EPISODE -> R.string.no_episode
        ItemType.MOVIE -> R.string.no_film
        else -> R.string.no_video
    })
    Box(Modifier.fillMaxSize().background(c.scrim), contentAlignment = Alignment.Center) {
        Column(Modifier.width(480.dp).background(c.surface3, DialogShape).padding(32.dp).semantics { paneTitle = title },
            verticalArrangement = Arrangement.spacedBy(16.dp)) {
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
                Icon(painterResource(R.drawable.ic_warning), null, Modifier.size(28.dp), tint = c.warning)
                Text(title, color = c.ink, style = TvType.titleLarge)
            }
            Text(stringResource(when (failure.problem) {
                PlayProblem.AWAY -> R.string.play_away
                PlayProblem.DISK -> R.string.play_disk
                PlayProblem.GONE -> R.string.play_gone
                PlayProblem.STREAM -> if (started) R.string.play_stream else R.string.play_unopened
                PlayProblem.BUSY -> if (failure.reason in setOf("memory", "behind", "cpu")) R.string.play_full else R.string.play_busy
                PlayProblem.DOLBY -> R.string.play_dolby
                PlayProblem.SERVER -> R.string.play_server
            }), color = c.ink, style = TvType.bodyLarge)
            for (holder in failure.holders.take(3)) Text(holder.sentence(), color = c.ink, style = TvType.bodyLarge)
            if (failure.asItIs) Text(stringResource(R.string.as_it_is_detail), color = c.muted, style = TvType.bodyMedium)
            TvButton(stringResource(R.string.try_again), Modifier.fillMaxWidth().focusRequester(first), onClick = actions::retry)
            if (failure.asItIs) TvButton(stringResource(R.string.play_as_it_is), Modifier.fillMaxWidth(), ButtonKind.Tonal, onClick = actions::playAsItIs)
            TvButton(stringResource(R.string.leave_player), Modifier.fillMaxWidth(), ButtonKind.Tonal, onClick = actions::leave)
            failure.code?.let { Text(it, color = c.muted, style = TvType.bodyMedium.tabular) }
        }
    }
}

/** Who is watching and where, never what. One who takes nothing for so long has paused, and the next try may get the place. */
@Composable
private fun SlotHolder.sentence() = stringResource(if (stalledMs >= 45_000) R.string.holder_paused else R.string.holder,
    user ?: stringResource(R.string.someone), device ?: stringResource(R.string.another_device))
