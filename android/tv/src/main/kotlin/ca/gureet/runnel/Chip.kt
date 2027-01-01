// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.media.MediaCodecInfo
import android.media.MediaCodecInfo.CodecProfileLevel
import android.media.MediaCodecList
import android.os.Build
import ca.gureet.runnel.core.LibraryFormat
import ca.gureet.runnel.core.VideoFormat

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
internal object Chip {
    private val decoders by lazy { MediaCodecList(MediaCodecList.REGULAR_CODECS).codecInfos.filter { !it.isEncoder && it.onChip } }

    private val MediaCodecInfo.onChip get() = if (Build.VERSION.SDK_INT >= 29) isHardwareAccelerated
        else listOf("omx.google.", "c2.android.", "c2.google.").none { name.lowercase().startsWith(it) }

    fun decodes(format: VideoFormat, width: Int, height: Int): Boolean {
        val (type, tenBits) = TYPES[format.codec] ?: return false
        if (format.bits !in setOf(8, 10)) return false
        return decoders.any { decoder ->
            if (decoder.supportedTypes.none { it.equals(type, ignoreCase = true) }) return@any false
            val able = decoder.getCapabilitiesForType(type)
            (format.bits == 8 || able.profileLevels.any { it.profile in tenBits }) &&
                able.videoCapabilities?.isSizeSupported(width, height) == true
        }
    }
}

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
