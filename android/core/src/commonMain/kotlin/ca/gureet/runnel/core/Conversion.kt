// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put

// Which files the device plays as they are, and what it asks the server to make of the others
// (04-api.md, sections 7.1, 7.3 and 7.5; 10-clients.md, section 3, item 16; D37, D77).

/** How video is coded, as far as a decoder's chip cares. */
data class VideoFormat(val codec: String, val bits: Int)

val VideoTrack.format get() = VideoFormat(codec, if (bitDepth > 8) bitDepth else 8)

/**
 * What this device plays. [chip] says whether its own decoder takes a format at a size.
 * [chosen] is the person's switch for the format, or null where they left it alone.
 */
class Decoding(
    private val chip: (VideoFormat, width: Int, height: Int) -> Boolean,
    private val chosen: (VideoFormat) -> Boolean? = { null },
) {
    fun hardware(format: VideoFormat) = chip(format, 1280, 720)

    /** What the chip decodes is on, and what would take the processor is off, until the person says otherwise. */
    fun asItIs(format: VideoFormat) = chosen(format) ?: hardware(format)

    fun hardware(video: VideoTrack) = video.ordinary && chip(video.format, video.width.orWide, video.height.orHigh)

    /** A picture too large for the chip is not one the person asked to have decoded in software. */
    fun plays(video: VideoTrack) = asItIs(video.format) && (hardware(video) || !hardware(video.format))

    // Chips take one way of sampling colour. The profile is where the others say that they are.
    private val VideoTrack.ordinary get() = profile.orEmpty().let { "4:2:2" !in it && "4:4:4" !in it && it != "Rext" }

    private val Int.orWide get() = if (this > 0) this else 1280
    private val Int.orHigh get() = if (this > 0) this else 720
}

/** What the server can encode (`transcode` of `GET /server`). Codecs the app does not know are never asked for. */
@Serializable
class Encoders(val video: List<String> = emptyList(), val depth10: List<String> = emptyList())

/** What a file is to be made into. [bits] is what comes of it, and [depth] what has to be asked for to get it. */
data class Conversion(val codec: String, val bits: Int = 8, val depth: Int? = null, val maxHeight: Int? = null)

// HEVC keeps ten bits and HDR, and every server that encodes at all makes H.264 quickly.
private val PREFERRED = listOf("hevc", "h264", "vp9", "av1")

/** What to ask for in place of this video. Null when the device plays it as it is, or the server makes nothing else of it. */
fun VideoTrack.conversion(decoding: Decoding, encoders: Encoders, refused: Set<String> = emptySet(), maxHeight: Int? = null): Conversion? {
    if (decoding.plays(this)) return null
    val source = format.bits
    val listed = PREFERRED.filter { it in encoders.video && it !in refused }
    fun made(codec: String, bits: Int): Conversion {
        // At the size that every chip with the codec has, where it does not take this one.
        val fitting = if (width > 0 && height > 0 && !decoding.hardware(copy(codec = codec, profile = null, bitDepth = bits)))
            minOf(1080, height, 1920 * height / width) else null
        val most = listOfNotNull(fitting, maxHeight).minOrNull()?.takeIf { height == 0 || it < height }
        // H.264 is made at 8 bits alone.
        return Conversion(codec, bits, if (source > 8 && bits == 8 && codec != "h264") 8 else null, most)
    }
    for (codec in listed) for (bits in listOf(10, 8)) {
        if (bits == 10 && (source <= 8 || codec !in encoders.depth10 || codec == "h264")) continue
        val format = VideoFormat(codec, bits)
        if (decoding.hardware(format) && decoding.asItIs(format)) return made(codec, bits)
    }
    // Nothing is known to suit. Everything decodes this one.
    return if ("h264" in listed) made("h264", 8) else null
}

/** One request for a stream, or for its warm-up. A ticket is for exactly the same request. */
data class StreamRequest(val conversion: Conversion, val startMs: Long, val exact: Boolean = false, val fonts: Boolean = false) {
    internal fun query(session: String?, ticket: String?) = buildList {
        add("v" to conversion.codec)
        conversion.depth?.let { add("depth" to it.toString()) }
        conversion.maxHeight?.let { add("max_h" to it.toString()) }
        add("start_ms" to startMs.toString())
        add("seek" to if (exact) "exact" else "key")
        add("fonts" to fonts.toString())
        session?.let { add("session" to it) }
        ticket?.let { add("ticket" to it) }
    }

    internal fun body(): JsonObject = buildJsonObject {
        put("mode", "transcode")
        put("v", conversion.codec)
        conversion.depth?.let { put("depth", it) }
        conversion.maxHeight?.let { put("max_h", it) }
        put("start_ms", startMs)
        put("seek", if (exact) "exact" else "key")
        // A warm-up never carries them (D67).
        put("fonts", false)
    }
}

/** The file as a converted stream has it: without the tracks inside that a stream cannot carry. */
val MediaFile.converted get() = copy(audio = audio.filter { it.externalId != null || it.inStream },
    subtitles = subtitles.filter { it.externalId != null || it.inStream })

/** The fonts that come with the file's styled subtitles. Other files can be attached too. */
val MediaFile.fonts get() = attachments.filter {
    it.mime.orEmpty().startsWith("font/") || "font" in it.mime.orEmpty() ||
        it.filename.orEmpty().substringAfterLast('.').lowercase() in setOf("ttf", "otf", "ttc", "woff", "woff2")
}

/** Gets an item ready to be played from where Play would start it. It is a guess, and refusing it costs nothing. */
suspend fun PlayServer.makeReady(id: Long, decoding: Decoding) {
    try {
        val detail = detail(id)
        val start = detail.start(chosen(id))?.takeIf { it.version.available } ?: return
        val file = start.version.files[start.part]
        val conversion = file.video?.conversion(decoding, encoders())
        // A warm-up is for who has the fonts, and the server fetches none while it starts one.
        if (conversion != null && file.fonts.isNotEmpty() && fonts(file, wait = true) == null) return
        prepare(file, conversion?.let { StreamRequest(it, start.atMs) }, start.atMs)
    } catch (_: ApiError) {
        // Play works without it.
    } finally {
        keep()
    }
}
