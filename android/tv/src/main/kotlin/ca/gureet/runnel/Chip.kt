// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.media.MediaCodecInfo
import android.media.MediaCodecInfo.CodecProfileLevel
import android.media.MediaCodecList
import android.os.Build
import ca.gureet.runnel.core.LibraryFormat
import ca.gureet.runnel.core.VideoFormat
import kotlin.concurrent.thread

// The formats that libmpv hands to Android's decoders, and the profiles of ten bits that each has.
private val TYPES = mapOf(
    "h264" to ("video/avc" to setOf(CodecProfileLevel.AVCProfileHigh10)),
    "hevc" to ("video/hevc" to setOf(CodecProfileLevel.HEVCProfileMain10, CodecProfileLevel.HEVCProfileMain10HDR10,
        CodecProfileLevel.HEVCProfileMain10HDR10Plus)),
    "av1" to ("video/av01" to setOf(CodecProfileLevel.AV1ProfileMain10, CodecProfileLevel.AV1ProfileMain10HDR10,
        CodecProfileLevel.AV1ProfileMain10HDR10Plus)),
    "vp9" to ("video/x-vnd.on2.vp9" to setOf(CodecProfileLevel.VP9Profile2, CodecProfileLevel.VP9Profile2HDR,
        CodecProfileLevel.VP9Profile2HDR10Plus)),
    "vp8" to ("video/x-vnd.on2.vp8" to emptySet()),
    "mpeg2video" to ("video/mpeg2" to emptySet()),
)

/** What this TV's chip decodes, as Android tells it. Android's own software decoders do not count. */
internal open class Decoders(private val list: () -> Array<MediaCodecInfo>) {
    private class Decoder(val codec: String, val bits: Int, val sizes: MediaCodecInfo.VideoCapabilities)

    private val decoders by lazy {
        // What a maker's list says wrong is a decoder less, and not an app that closes.
        fun <T> orNull(ask: () -> T): T? = try { ask() } catch (_: RuntimeException) { null }
        orNull(list).orEmpty().filter { !it.isEncoder && it.onChip }.flatMap { decoder ->
            TYPES.flatMap { (codec, known) ->
                val (type, tenBits) = known
                val able = orNull {
                    decoder.supportedTypes.firstOrNull { it.equals(type, ignoreCase = true) }?.let(decoder::getCapabilitiesForType)
                }
                val sizes = able?.videoCapabilities ?: return@flatMap emptyList()
                listOfNotNull(8, 10.takeIf { able.profileLevels.any { it.profile in tenBits } }).map { Decoder(codec, it, sizes) }
            }
        }
    }

    private val MediaCodecInfo.onChip get() = if (Build.VERSION.SDK_INT >= 29) isHardwareAccelerated
        else listOf("omx.google.", "c2.android.", "c2.google.").none { name.lowercase().startsWith(it) }

    /** Reads the list ahead of its use, since that takes a moment. */
    fun look() {
        thread(name = "chip") { decoders }
    }

    fun decodes(format: VideoFormat, width: Int, height: Int) = decoders.any {
        it.codec == format.codec && it.bits == format.bits && it.sizes.take(width, height)
    }

    // A decoder works in blocks, and a picture that does not fill its last ones is no larger than they are.
    private fun MediaCodecInfo.VideoCapabilities.take(width: Int, height: Int): Boolean {
        fun whole(size: Int, block: Int, least: Int) = maxOf((size + block - 1) / block * block, least)
        return isSizeSupported(width, height) || isSizeSupported(whole(width, widthAlignment, supportedWidths.lower), whole(height, heightAlignment, supportedHeights.lower))
    }
}

internal object Chip : Decoders({ MediaCodecList(MediaCodecList.REGULAR_CODECS).codecInfos })

/** A switch in Settings: one way of coding video, or two that the chip treats alike. */
internal data class FormatSwitch(val codec: String, val bits: List<Int>) {
    val formats get() = bits.map { VideoFormat(codec, it) }
}

/** A switch for each format that a library is likely to hold, and then for what else this one has. */
internal fun formatSwitches(held: List<LibraryFormat>, onChip: (VideoFormat) -> Boolean): List<FormatSwitch> {
    val common = listOf(FormatSwitch("h264", listOf(8)), FormatSwitch("hevc", listOf(8, 10)), FormatSwitch("av1", listOf(8, 10)))
    val known = common.flatMap { it.formats }
    val others = held.map { VideoFormat(it.codec, if (it.bitDepth > 8) it.bitDepth else 8) }.distinct().filter { it !in known }
        .groupBy { it.codec }.map { (codec, formats) -> FormatSwitch(codec, formats.map { it.bits }.sorted()) }.sortedBy { it.codec }
    return (common + others).flatMap { both ->
        if (both.formats.map(onChip).distinct().size == 1) listOf(both) else both.bits.map { FormatSwitch(both.codec, listOf(it)) }
    }
}
