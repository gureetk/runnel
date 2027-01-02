// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.annotation.SuppressLint
import android.content.Context
import android.system.Os
import android.view.Surface
import ca.gureet.runnel.core.Mpv
import ca.gureet.runnel.core.MpvEngine
import ca.gureet.runnel.core.MpvListener
import ca.gureet.runnel.core.PlayerEngine
import dev.jdtech.mpv.MPVLib
import java.io.File
import java.security.KeyStore
import java.security.interfaces.ECPublicKey
import java.security.interfaces.RSAPublicKey
import java.util.Base64
import java.util.concurrent.locks.ReentrantReadWriteLock
import kotlin.concurrent.read
import kotlin.concurrent.write
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow

/** Where the engine draws. Called on the main thread. [detach] returns once nothing draws there any more. */
internal interface Screen {
    fun attach(surface: Surface)
    fun resize(width: Int, height: Int)
    fun detach()
}

/** What plays, and the screen it draws on. Tests have neither. */
internal class TvPlayer(val engine: PlayerEngine, val screen: Screen? = null)

internal fun libMpv(context: Context): TvPlayer {
    val mpv = LibMpv(context.applicationContext)
    val options = mapOf(
        // Plain scaling and no dithering: the cheapest sticks have weak graphics chips.
        "profile" to "fast",
        // mpv draws the picture and the subtitles together. The chip's decoder hands its frames to it.
        "vo" to "null", "gpu-context" to "android", "opengl-es" to "yes", "hwdec" to "mediacodec", "hwdec-codecs" to "all",
        "ao" to "audiotrack,opensles",
        "sub-fonts-dir" to mpv.fonts.path, "sub-font" to "Figtree SemiBold",
        // 5% of the picture's height, with an outline of 8% of that (DS7). mpv counts at a height of 720.
        "sub-font-size" to "36", "sub-border-size" to "2.9", "sub-shadow-offset" to "0", "sub-margin-y" to "36",
        "sub-margin-x" to "102",
        "tls-verify" to "yes", "tls-ca-file" to mpv.certificates.path,
    )
    @OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)
    return TvPlayer(MpvEngine(mpv, Dispatchers.IO.limitedParallelism(1), options, mpv.drawable, TraceMarks), mpv)
}

/** The app's own font in a folder, where the player looks for the fonts of subtitles. */
internal fun ownFont(context: Context): File {
    val font = File(context.filesDir, "player-fonts/figtree_600.ttf")
    if (font.exists()) return font
    font.parentFile?.mkdirs()
    val part = File.createTempFile("font", null, context.cacheDir)
    @SuppressLint("ResourceType") // A font is a file like a raw resource, and opens like one.
    context.resources.openRawResource(R.font.figtree_600).use { from -> part.outputStream().use { from.copyTo(it) } }
    part.renameTo(font)
    return font
}

/** libmpv through the JNI classes of its release (D100). */
private class LibMpv(private val context: Context) : Mpv, Screen {
    val fonts = File(context.filesDir, "player-fonts")
    val certificates = File(context.cacheDir, "certificates.pem")

    // Keeps the library from being closed under a call. One call does not wait for another, which
    // can be waiting for the network. mpv's own thread takes no part: closing waits for it to end.
    private val lock = ReentrantReadWriteLock()
    @Volatile private var lib: MPVLib? = null
    @Volatile private var mpvThread: Thread? = null
    private var surface: Surface? = null
    private var screens = 0
    val drawable = MutableStateFlow(0)

    override fun start(options: Map<String, String>, listener: MpvListener): Boolean = try {
        prepareFiles()
        val lib = MPVLib.create(context)
        if (lib == null) false else {
            // Verbose lines can name the addresses it opens.
            lib.requestLogMessages("warn")
            for ((name, value) in options) lib.setOptionString(name, value)
            lib.addObserver(Observer(listener))
            lib.init()
            lib.observeProperty("time-pos", MPVLib.MpvFormat.MPV_FORMAT_DOUBLE)
            lib.observeProperty("demuxer-cache-time", MPVLib.MpvFormat.MPV_FORMAT_DOUBLE)
            lib.observeProperty("paused-for-cache", MPVLib.MpvFormat.MPV_FORMAT_FLAG)
            synchronized(drawable) {
                this.lib = lib
                surface?.let { lib.draw(it) }
            }
            true
        }
    } catch (_: LinkageError) {
        false
    } catch (_: Exception) {
        // The files that it needs can find the disk full.
        false
    }

    private fun prepareFiles() {
        ownFont(context)
        // Where the system's fonts, for letters that ours lacks, are remembered between starts.
        Os.setenv("XDG_CACHE_HOME", context.cacheDir.path, true)
    }

    // FFmpeg reads the authorities it trusts from one file. Android has them in its key store.
    private val trusted by lazy {
        val store = KeyStore.getInstance("AndroidCAStore").apply { load(null) }
        certificates.bufferedWriter().use { out ->
            for (alias in store.aliases()) {
                val certificate = store.getCertificate(alias)
                // FFmpeg refuses them all for one that its mbedTLS cannot read.
                val key = certificate.publicKey
                if (key !is RSAPublicKey && (key as? ECPublicKey)?.params?.order?.bitLength() !in setOf(256, 384, 521)) continue
                val body = Base64.getMimeEncoder(64, "\n".toByteArray()).encodeToString(certificate.encoded)
                out.write("-----BEGIN CERTIFICATE-----\n$body\n-----END CERTIFICATE-----\n")
            }
        }
    }

    private inline fun <T> use(block: (MPVLib) -> T): T? =
        if (Thread.currentThread() === mpvThread) lib?.let(block) else lock.read { lib?.let(block) }

    override fun command(vararg args: String) {
        if (args.any { it.startsWith("https://") }) trusted
        use { it.command(arrayOf(*args)) }
    }
    override fun set(name: String, value: String) {
        use { it.setPropertyString(name, value) }
    }
    override fun get(name: String): String? = use { it.getPropertyString(name) }

    override fun close() {
        lock.write {
            lib?.destroy()
            lib = null
        }
    }

    // The order is mpv-android's: a surface is there before the output that draws on it, and after it.
    private fun MPVLib.draw(on: Surface) {
        attachSurface(on)
        setOptionString("force-window", "yes")
        setPropertyString("vo", "gpu")
        drawable.value = ++screens
    }

    override fun attach(surface: Surface) = synchronized(drawable) {
        this.surface = surface
        use { it.draw(surface) }
        Unit
    }

    override fun resize(width: Int, height: Int) {
        use { it.setPropertyString("android-surface-size", "${width}x$height") }
    }

    override fun detach() = synchronized(drawable) {
        drawable.value = 0
        surface = null
        use {
            it.setPropertyString("vo", "null")
            it.setOptionString("force-window", "no")
            it.detachSurface()
        }
        Unit
    }

    private inner class Observer(private val to: MpvListener) : MPVLib.EventObserver {
        override fun event(eventId: Int) = when (eventId) {
            MPVLib.MpvEvent.MPV_EVENT_START_FILE -> {
                mpvThread = Thread.currentThread()
                to.fileStarted()
            }
            MPVLib.MpvEvent.MPV_EVENT_FILE_LOADED -> to.fileLoaded()
            MPVLib.MpvEvent.MPV_EVENT_PLAYBACK_RESTART -> to.playbackRestarted()
            else -> Unit
        }
        override fun eventEndFile(reason: Int, error: Int) = when (reason) {
            MPVLib.MpvEndFileReason.MPV_END_FILE_REASON_EOF -> to.fileEnded(false)
            MPVLib.MpvEndFileReason.MPV_END_FILE_REASON_ERROR -> to.fileEnded(true)
            else -> Unit
        }
        override fun eventProperty(property: String, value: Double) = to.changed(property, value)
        override fun eventProperty(property: String, value: Boolean) = to.changed(property, if (value) 1.0 else 0.0)
    }
}
