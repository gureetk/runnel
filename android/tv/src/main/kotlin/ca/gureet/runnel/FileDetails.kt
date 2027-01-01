// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.foundation.*
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.focus.*
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Text
import ca.gureet.runnel.core.*
import java.util.Locale

private val CODECS = mapOf(
    "h264" to "H.264", "hevc" to "HEVC", "av1" to "AV1", "vp9" to "VP9", "vp8" to "VP8", "mpeg2video" to "MPEG-2",
    "mpeg4" to "MPEG-4", "vc1" to "VC-1", "aac" to "AAC", "ac3" to "Dolby Digital", "eac3" to "Dolby Digital Plus",
    "truehd" to "Dolby TrueHD", "dts" to "DTS", "flac" to "FLAC", "opus" to "Opus", "mp3" to "MP3", "vorbis" to "Vorbis",
    "pcm_s16le" to "PCM", "pcm_s24le" to "PCM", "alac" to "ALAC", "ass" to "ASS", "ssa" to "SSA", "subrip" to "SRT",
    "srt" to "SRT", "hdmv_pgs_subtitle" to "PGS", "dvd_subtitle" to "VobSub", "webvtt" to "WebVTT",
)
private val CONTAINERS = mapOf("matroska" to "Matroska", "mp4" to "MP4", "mov" to "QuickTime", "avi" to "AVI",
    "mpegts" to "MPEG-TS", "webm" to "WebM")
private val RANGES = mapOf("hdr10" to "HDR10", "hdr10plus" to "HDR10+", "dv" to "Dolby Vision", "hlg" to "HLG")

// Files carry ISO 639-2 codes. A few languages have a second, bibliographic one.
private val LANGUAGES by lazy {
    val names = Locale.getISOLanguages().associateBy { Locale.forLanguageTag(it).isO3Language }
    names + mapOf("fre" to "fr", "ger" to "de", "chi" to "zh", "dut" to "nl", "gre" to "el", "cze" to "cs", "rum" to "ro",
        "slo" to "sk", "ice" to "is", "may" to "ms", "per" to "fa", "alb" to "sq", "arm" to "hy", "baq" to "eu",
        "bur" to "my", "geo" to "ka", "mac" to "mk", "tib" to "bo", "wel" to "cy")
}

internal fun language(code: String?): String? {
    if (code.isNullOrEmpty() || code == "und") return null
    val short = code.takeIf { it.length == 2 } ?: LANGUAGES[code.lowercase()] ?: return code.uppercase()
    return Locale.forLanguageTag(short).getDisplayLanguage(Locale.ENGLISH).ifEmpty { code }
}

private fun codec(name: String) = CODECS[name] ?: name.uppercase()

/** A format by name, with its bits where they are more than the usual eight. */
@Composable
internal fun formatName(codec: String, bits: Int) = if (bits <= 8) codec(codec) else stringResource(R.string.format_bits, codec(codec), bits)

/** A picture goes by its height, except that a wide one is cut: 1920 × 800 is 1080p. */
private fun VideoTrack.resolution() = when {
    width >= 3200 || height >= 2000 -> "4K"
    width >= 1800 || height >= 1000 -> "1080p"
    width >= 1200 || height >= 700 -> "720p"
    else -> "${height}p"
}

private fun VideoTrack.range() = if (hdr == null) "SDR" else RANGES[hdr] ?: hdr!!.uppercase()

@Composable
internal fun channels(count: Int?, layout: String?): String? = when (count) {
    null, 0 -> null
    1 -> stringResource(R.string.mono)
    2 -> stringResource(R.string.stereo)
    6 -> "5.1"
    8 -> "7.1"
    else -> layout ?: pluralStringResource(R.plurals.channel_count, count, count)
}

/** The facts of the file that Play would start, in the order the design gives them. */
@Composable
internal fun chips(detail: ItemDetail, chosen: Long?): List<String> {
    val file = detail.version(chosen)?.files?.first() ?: return emptyList()
    val sound = file.audio.firstOrNull { it.default } ?: file.audio.firstOrNull()
    val versions = detail.versions.size
    return listOfNotNull(file.video?.resolution(), file.video?.let { codec(it.codec) }, file.video?.range(),
        sound?.let { channels(it.channels, it.layout) },
        if (file.subtitles.isEmpty()) null else stringResource(R.string.subtitles),
        if (versions < 2) null else pluralStringResource(R.plurals.version_count, versions, versions))
}

/** One control, however many facts it shows. */
@Composable
internal fun InfoChips(facts: List<String>, modifier: Modifier, open: () -> Unit) {
    val c = LocalColors.current
    var focused by remember { mutableStateOf(false) }
    val label = stringResource(R.string.facts_label, facts.joinToString(", "))
    Row(modifier.onFocusChanged { focused = it.isFocused }.drawBehind {
        if (!focused) return@drawBehind
        // Drawn around the row, so nothing moves when it takes the focus.
        val line = 4.dp.toPx()
        val out = 8.dp.toPx() - line / 2
        drawRoundRect(c.focus, Offset(-out, -out), Size(size.width + 2 * out, size.height + 2 * out),
            CornerRadius(16.dp.toPx()), Stroke(line))
    }.clickable(remember { MutableInteractionSource() }, null, role = Role.Button, onClick = open)
        .clearAndSetSemantics {
            contentDescription = label
            role = Role.Button
            onClick { open(); true }
        }, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        facts.forEach {
            Text(it, Modifier.background(c.surface3, RoundedCornerShape(6.dp)).padding(horizontal = 8.dp, vertical = 4.dp),
                color = c.ink, style = TvType.labelMedium, maxLines = 1)
        }
    }
}

private class Section(val heading: String, val rows: List<Pair<String, String>>)

@Composable
private fun sections(file: MediaFile): List<Section> = buildList {
    file.video?.let { video ->
        val depth = if (video.bitDepth > 0) stringResource(R.string.bit_depth, video.bitDepth) else null
        add(Section(stringResource(R.string.video_heading), buildList {
            add(stringResource(R.string.resolution) to "${video.width} × ${video.height}")
            add(stringResource(R.string.codec) to listOfNotNull(
                listOfNotNull(codec(video.codec), video.profile).joinToString(" "), depth).joinToString(", "))
            add(stringResource(R.string.range) to video.range())
            if (video.fps > 0) add(stringResource(R.string.frame_rate) to
                stringResource(R.string.fps, "%.3f".format(Locale.ROOT, video.fps).trimEnd('0').trimEnd('.')))
        }))
    }
    val unknown = stringResource(R.string.unknown_language)
    val default = stringResource(R.string.default_track)
    val beside = stringResource(R.string.external_file)
    fun lines(tracks: List<List<String?>>, label: (Int) -> String) =
        tracks.mapIndexed { i, parts -> label(i + 1) to parts.filterNot { it.isNullOrEmpty() }.joinToString(" · ") }
    val numbers = List(maxOf(file.audio.size, file.subtitles.size)) { stringResource(R.string.track_number, it + 1) }
    val audio = file.audio.map {
        listOf(language(it.lang) ?: unknown, it.title, it.codec?.let(::codec), channels(it.channels, it.layout),
            default.takeIf { _ -> it.default }, beside.takeIf { _ -> it.externalId != null })
    }
    val sdh = stringResource(R.string.sdh)
    val forced = stringResource(R.string.forced)
    val subtitles = file.subtitles.map {
        listOf(language(it.lang) ?: unknown, it.title, it.codec?.let(::codec), forced.takeIf { _ -> it.forced },
            sdh.takeIf { _ -> it.hearingImpaired }, default.takeIf { _ -> it.default }, beside.takeIf { _ -> it.externalId != null })
    }
    if (audio.isNotEmpty()) add(Section(stringResource(R.string.audio_heading), lines(audio) { numbers[it - 1] }))
    if (subtitles.isNotEmpty()) add(Section(stringResource(R.string.subtitles), lines(subtitles) { numbers[it - 1] }))
    add(Section(stringResource(R.string.file_heading), buildList {
        add(stringResource(R.string.container) to (CONTAINERS[file.container] ?: file.container))
        if (file.size > 0) add(stringResource(R.string.size) to size(file.size))
        file.durationMs?.let { add(stringResource(R.string.duration) to clock(it)) }
        file.bitRate?.let { add(stringResource(R.string.bit_rate) to
            stringResource(R.string.megabits, "%.1f".format(Locale.ROOT, it / 1e6))) }
        if (file.chapters.isNotEmpty()) add(stringResource(R.string.chapters) to file.chapters.size.toString())
    }))
}

private fun size(bytes: Long) = when {
    bytes >= 1_000_000_000 -> "%.1f GB".format(Locale.ROOT, bytes / 1e9)
    bytes >= 1_000_000 -> "${(bytes + 500_000) / 1_000_000} MB"
    else -> "${maxOf(1, (bytes + 500) / 1000)} kB"
}

internal fun clock(ms: Long): String {
    val seconds = (ms + 500) / 1000
    val rest = "%02d:%02d".format(Locale.ROOT, seconds / 60 % 60, seconds % 60)
    return if (seconds >= 3600) "${seconds / 3600}:$rest" else rest.removePrefix("0")
}

/** Everything known about an item's files. Choosing a version sets what Play uses on this TV. [playing] is one that plays now. */
@Composable
internal fun FileDetails(id: Long, details: Details, playing: Long? = null, dismiss: () -> Unit) {
    var kept by remember { mutableStateOf<KeptDetail?>(null) }
    var asked by remember { mutableStateOf(false) }
    var choice by remember { mutableStateOf<Long?>(null) }
    LaunchedEffect(id) {
        kept = details.of(id)
        if (kept?.current != true && details.fetch(id)) kept = details.of(id)
        asked = true
    }
    LaunchedEffect(choice) { choice?.let { details.choose(id, it) } }
    SidePanel(stringResource(R.string.file_details), dismiss, toEdge = true,
        header = { PanelTitle(stringResource(R.string.file_details)) }) { first ->
        val detail = kept?.detail
        val version = detail?.version(choice ?: playing ?: kept?.chosen)
        if (detail == null || version == null) {
            FactBlock(Modifier.focusRequester(first)) {
                Text(stringResource(if (asked) R.string.no_facts else R.string.getting_facts),
                    color = LocalColors.current.ink, style = TvType.bodyLarge)
            }
            return@SidePanel
        }
        if (!version.available) Banner(stringResource(R.string.file_away), icon = R.drawable.ic_disk_off)
        val several = detail.versions.size > 1
        if (several) {
            Heading(stringResource(R.string.version_heading))
            detail.versions.forEachIndexed { i, entry ->
                val selected = entry == version
                VersionItem(entry, i + 1, selected, if (selected) Modifier.focusRequester(first) else Modifier) {
                    choice = entry.files.first().id
                }
            }
        }
        version.files.forEachIndexed { part, file ->
            if (version.files.size > 1) Heading(stringResource(R.string.part_number, part + 1))
            sections(file).forEachIndexed { index, section ->
                // A screenful at a time, so that Down reads on through a long list of tracks.
                section.rows.chunked(8).forEachIndexed { piece, rows ->
                    val start = !several && part == 0 && index == 0 && piece == 0
                    FactBlock(if (start) Modifier.focusRequester(first) else Modifier) {
                        if (piece == 0) Text(section.heading, color = LocalColors.current.muted, style = TvType.titleSmall)
                        rows.forEach { (label, value) -> Fact(label, value) }
                    }
                }
            }
        }
        // The first block replaces the line that held the focus while the answer was on its way.
        LaunchedEffect(Unit) { first.requestFocus() }
    }
}

@Composable
private fun Heading(text: String) = Text(text, Modifier.padding(start = 12.dp, top = 8.dp).semantics { heading() },
    color = LocalColors.current.muted, style = TvType.titleSmall)

@Composable
private fun Fact(label: String, value: String) = Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
    val c = LocalColors.current
    Text(label, Modifier.width(96.dp), color = c.muted, style = TvType.bodyMedium)
    Text(value, Modifier.weight(1f), color = c.ink, style = TvType.bodyMedium.tabular)
}

/** Text to read rather than press. It takes the focus so that Down can scroll to it. */
@Composable
private fun FactBlock(modifier: Modifier, content: @Composable ColumnScope.() -> Unit) {
    val c = LocalColors.current
    var focused by remember { mutableStateOf(false) }
    Column(modifier.fillMaxWidth().onFocusChanged { focused = it.isFocused }
        .then(if (focused) Modifier.border(4.dp, c.focus, ControlShape) else Modifier)
        .focusProperties { canFocus = true }.focusable().semantics(mergeDescendants = true) {}.padding(12.dp),
        verticalArrangement = Arrangement.spacedBy(6.dp), content = content)
}

@Composable
private fun VersionItem(version: Version, number: Int, selected: Boolean, modifier: Modifier, choose: () -> Unit) {
    val c = LocalColors.current
    var focused by remember { mutableStateOf(false) }
    val ink = if (focused) c.onFocus else c.ink
    val parts = version.files.size
    val about = listOfNotNull(version.files.first().video?.resolution(),
        version.runtimeMs.takeIf { it > 0 }?.let { duration(it) },
        if (parts < 2) null else pluralStringResource(R.plurals.part_count, parts, parts))
    Row(modifier.fillMaxWidth().heightIn(min = 56.dp).onFocusChanged { focused = it.isFocused }
        .focusProperties { canFocus = true }.background(if (focused) c.focus else c.surface2, ControlShape)
        .clickable(remember { MutableInteractionSource() }, null, role = Role.RadioButton, onClick = choose)
        .semantics { this.selected = selected }.padding(horizontal = 16.dp, vertical = 6.dp),
        horizontalArrangement = Arrangement.spacedBy(16.dp), verticalAlignment = Alignment.CenterVertically) {
        Box(Modifier.size(20.dp).border(2.dp, ink, CircleShape).padding(5.dp)) {
            if (selected) Box(Modifier.fillMaxSize().background(ink, CircleShape))
        }
        Column {
            Text(version.label.ifEmpty { stringResource(R.string.version_number, number) }, color = ink,
                style = TvType.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(about.joinToString(" · "), color = if (focused) c.onFocus else c.muted, style = TvType.bodyMedium)
        }
    }
}
