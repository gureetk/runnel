// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.media.AudioAttributes
import android.media.AudioFocusRequest
import android.media.AudioManager
import android.view.SurfaceHolder
import android.view.SurfaceView
import androidx.activity.compose.LocalActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.viewinterop.AndroidView
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import ca.gureet.runnel.core.*
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map

/** The player with the picture under it, for as long as its page is open. */
@Composable
internal fun PlayerRoute(flow: SignInFlow, page: Page.Player) {
    LaunchedEffect(page) {
        flow.player.start(page)
        flow.tellTvHome(page.dashboard.home, opened = true)
    }
    val playback = page.playback
    // The clock moves by the second, and what is buffered matters less. Drawing costs a weak TV more than that.
    val (start, calm) = remember(playback) {
        val exact = playback?.state ?: MutableStateFlow(PlayerState())
        exact.value to exact.map { it.copy(positionMs = it.positionMs / 1_000 * 1_000, bufferedMs = it.bufferedMs / 10_000 * 10_000) }
            .distinctUntilChanged()
    }
    val state by calm.collectAsState(start)
    val home = page.dashboard.home
    val leave = { flow.page = page.dashboard }
    LaunchedEffect(state.phase) {
        // Home finds out by itself what became of the sign-in. Until then it shows nothing of a copy that may be gone.
        if (state.phase == PlayPhase.SIGNED_OUT) page.dashboard.home = home.copy(libraries = emptyList(), rows = HomeRows())
        if (state.phase == PlayPhase.FINISHED || state.phase == PlayPhase.SIGNED_OUT) leave()
    }
    val runs = !state.paused && state.phase <= PlayPhase.PLAYING
    val view = LocalView.current
    DisposableEffect(runs) {
        view.keepScreenOn = runs
        onDispose { view.keepScreenOn = false }
    }
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    val activity = LocalActivity.current
    // Set while another app has the sound for a moment, and this one goes on after it.
    val lent = remember { mutableStateOf(false) }
    DisposableEffect(playback, lifecycle) {
        val observer = LifecycleEventObserver { _, event ->
            // A new activity for the same screen finds it playing.
            if (event == Lifecycle.Event.ON_START) page.behind = false
            if (event == Lifecycle.Event.ON_STOP && activity?.isChangingConfigurations != true) {
                lent.value = false
                page.behind = true
                playback?.pause(true)
                flow.home.left(home)
            }
        }
        lifecycle.addObserver(observer)
        onDispose { lifecycle.removeObserver(observer) }
    }
    Sound(runs && playback != null, lent, { playback?.state?.value?.paused == false && !page.behind }) { playback?.pause(it) }

    val following by produceState<Episode?>(null, state.next?.id) {
        val next = state.next
        val series = state.detail?.seriesId
        value = if (next == null || series == null) null
            else flow.home.itemPage(page.dashboard, series)?.episodes?.find { it.id == next.id }
    }
    val details = remember(playback) {
        val kept = flow.home.details(page.dashboard)
        object : Details by kept {
            override suspend fun choose(id: Long, fileId: Long) {
                playback?.version(fileId)
                kept.choose(id, fileId)
            }
        }
    }
    val actions = remember(playback) {
        object : PlayerActions {
            override fun pause(paused: Boolean) { playback?.pause(paused) }
            override fun steer(byMs: Long) { playback?.steer(byMs) }
            override fun settle() = playback?.settle() == true
            override fun audio(track: AudioTrack) { playback?.audio(track) }
            override fun subtitles(pick: SubtitlePick) { playback?.subtitles(pick) }
            override fun watch(watching: Watching) {
                flow.settings.choose(home, watching)
                playback?.look(watching.look)
            }
            override fun stay() { playback?.stay() }
            override fun next() { playback?.next() }
            override fun retry() { playback?.retry() }
            override fun playAsItIs() { playback?.playAsItIs() }
            override fun leave() = leave()
            override suspend fun stats() = playback?.stats() ?: EngineStats()
        }
    }
    Box(Modifier.fillMaxSize().background(Color.Black)) {
        flow.player.player.screen?.let { Picture(it, state.file?.video?.takeIf { (state.conversion?.maxHeight ?: Int.MAX_VALUE) > 1080 }) }
        PlayerScreen(home, state, page.place, flow.settings.watching(home), actions, details, following)
    }
}

@Composable
private fun Picture(screen: Screen, video: VideoTrack?) {
    var width by remember { mutableIntStateOf(0) }
    AndroidView({ context ->
        SurfaceView(context).apply {
            holder.addCallback(object : SurfaceHolder.Callback {
                override fun surfaceCreated(holder: SurfaceHolder) = screen.attach(holder.surface)
                override fun surfaceChanged(holder: SurfaceHolder, format: Int, width: Int, height: Int) = screen.resize(width, height)
                override fun surfaceDestroyed(holder: SurfaceHolder) = screen.detach()
            })
        }
    }, Modifier.fillMaxSize().onSizeChanged { width = it.width }) { view ->
        // Android draws a TV's apps at 1080p, also on a 4K screen. A larger picture gets all of it.
        val mode = view.display?.mode
        if (video != null && mode != null && width > 0 && video.width > width && mode.physicalWidth > width) {
            view.holder.setFixedSize(mode.physicalWidth, mode.physicalHeight)
        } else view.holder.setSizeFromLayout()
    }
}

/** Other sound stops this one, and this one stops other sound. It also stops when its headphones go. */
@Composable
private fun Sound(runs: Boolean, lent: MutableState<Boolean>, playing: () -> Boolean, pause: (Boolean) -> Unit) {
    val context = LocalContext.current.applicationContext
    val act by rememberUpdatedState(pause)
    val plays by rememberUpdatedState(playing)
    val request = remember {
        AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN)
            .setAudioAttributes(AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_MEDIA)
                .setContentType(AudioAttributes.CONTENT_TYPE_MOVIE).build())
            .setOnAudioFocusChangeListener { change ->
                when (change) {
                    AudioManager.AUDIOFOCUS_GAIN -> if (lent.value) {
                        lent.value = false
                        act(false)
                    }
                    AudioManager.AUDIOFOCUS_LOSS, AudioManager.AUDIOFOCUS_LOSS_TRANSIENT -> {
                        // What the person had paused stays so, and so does what is behind another app.
                        lent.value = change == AudioManager.AUDIOFOCUS_LOSS_TRANSIENT && (lent.value || plays())
                        act(true)
                    }
                }
            }.build()
    }
    val manager = remember { context.getSystemService(AudioManager::class.java) }
    LaunchedEffect(runs) {
        if (runs) {
            lent.value = false
            manager.requestAudioFocus(request)
        }
    }
    DisposableEffect(Unit) {
        val unplugged = object : BroadcastReceiver() {
            override fun onReceive(context: Context, intent: Intent) {
                lent.value = false
                act(true)
            }
        }
        context.registerReceiver(unplugged, IntentFilter(AudioManager.ACTION_AUDIO_BECOMING_NOISY))
        onDispose {
            context.unregisterReceiver(unplugged)
            manager.abandonAudioFocusRequest(request)
        }
    }
}
