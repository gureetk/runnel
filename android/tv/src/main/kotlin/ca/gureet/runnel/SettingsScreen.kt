// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.*
import androidx.compose.foundation.gestures.animateScrollBy
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.*
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.key.*
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.*
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Text
import ca.gureet.runnel.core.*
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

internal enum class SettingsEntry(val label: Int?, val icon: Int) {
    Person(null, R.drawable.ic_person),
    Languages(R.string.languages, R.drawable.ic_audio),
    Subtitles(R.string.subtitle_look, R.drawable.ic_subtitles),
    Playback(R.string.playback, R.drawable.ic_play),
    Theme(R.string.theme, R.drawable.ic_theme),
    Device(R.string.let_in, R.drawable.ic_pair),
    Server(R.string.server, R.drawable.ic_server),
    About(R.string.about, R.drawable.ic_info),
}

internal enum class SettingsList { Audio, Mode, Subtitles, Source }

internal interface SettingsActions {
    fun switchPerson() {}
    fun addPerson() {}
    fun signOut() {}
    fun retry() {}
    fun choose(change: (TrackPrefs) -> TrackPrefs) {}
    fun choose(colorway: Colorway) {}
    fun choose(watching: Watching) {}
    fun choose(format: FormatSwitch, asItIs: Boolean) {}
    fun letIn() {}
    fun getAgain() {}
    fun otherServer() {}
    fun licences(heading: String?) {}
}

private const val SOURCE = "https://github.com/gureetk/runnel"

// ISO 639-2, as Matroska and the server write them. The web interface offers the same.
private val CODES = listOf("ara", "chi", "cze", "dan", "dut", "eng", "fin", "fre", "ger", "gre", "heb", "hin", "hun", "ind",
    "ita", "jpn", "kor", "nor", "pol", "por", "rum", "rus", "spa", "swe", "tha", "tur", "ukr", "vie")

/** The file's default, then the languages by name. One chosen elsewhere that is not listed stays. */
private fun codes(current: String?): List<String?> =
    listOf(null) + (CODES + listOfNotNull(current)).distinct().sortedBy { language(it) ?: it }

private fun List<*>.start(current: Any?) = indexOf(current).coerceAtLeast(0)

/**
 * The entries on the left, and the page of the one that has the focus on the right. The focus is in
 * one of the two: nothing in the other can take it, also when what had it goes away.
 */
@Composable
internal fun SettingsScreen(page: Page.Settings, home: Home, colorway: Colorway, time: Double?, engine: String?,
    actions: SettingsActions, watching: Watching = Watching(), decoding: Decoding = Decoding({ _, _, _ -> true })) {
    val c = LocalColors.current
    val entries = remember { SettingsEntry.entries.associateWith { FocusRequester() } }
    val rows = remember { mutableMapOf<Int, FocusRequester>() }
    fun row(index: Int) = rows.getOrPut(index) { FocusRequester() }
    val prefs = page.prefs
    val open = page.open

    // Where the focus goes when the page on the right changes. Android may have moved it by then.
    val target = page.row
    LaunchedEffect(open, prefs == null, page.away, page.entry) { if (page.inside) row(target).requestFocus() }
    LaunchedEffect(Unit) { if (!page.inside) entries.getValue(page.entry).requestFocus() }

    fun enter() {
        // There is nothing to enter until the server has answered.
        if (page.entry == SettingsEntry.Languages && page.prefs == null && !page.away) return
        page.row = if (page.entry == SettingsEntry.Theme) colorway.ordinal else 0
        page.inside = true
        row(page.row).requestFocus()
    }
    fun show(list: SettingsList, start: Int) {
        page.open = list
        page.row = start
    }
    fun leave() {
        when (page.open) {
            null -> {
                page.inside = false
                entries.getValue(page.entry).requestFocus()
            }
            else -> {
                page.row = when (page.open) {
                    SettingsList.Mode -> 1
                    SettingsList.Subtitles -> 2
                    else -> 0
                }
                page.open = null
            }
        }
    }
    BackHandler(page.inside) { leave() }

    Box(Modifier.offset(y = 9.dp)) { Headline(stringResource(R.string.settings)) }
    Column(Modifier.offset(x = (-16).dp, y = 73.dp).width(300.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        for (entry in SettingsEntry.entries) {
            val chosen = entry == page.entry
            TvListItem(entry.label?.let { stringResource(it) } ?: home.person.name, entry.icon,
                Modifier.focusRequester(entries.getValue(entry)).onPreviewKeyEvent {
                    if (it.key != Key.DirectionRight) return@onPreviewKeyEvent false
                    if (it.type == KeyEventType.KeyDown) enter()
                    true
                }.focusProperties { canFocus = !page.inside }
                    .onFocusChanged { if (it.isFocused) page.entry = entry }
                    .semantics { selected = chosen },
                selected = chosen && page.inside, trail = null) { enter() }
        }
    }
    Box(Modifier.offset(x = 302.dp, y = (-27).dp).width(1.dp).requiredHeight(540.dp).background(c.divider))

    @Composable
    fun here(index: Int) = Modifier.focusRequester(row(index)).focusProperties { canFocus = page.inside }
        .onFocusChanged { if (it.isFocused) page.row = index }

    @Composable
    fun item(index: Int, title: String, detail: String? = null, icon: Int? = null, chosen: Boolean? = null,
        act: () -> Unit) {
        val here = here(index)
        if (chosen == null && page.entry == SettingsEntry.Server) TvListItem(title, icon, here, detail, trail = null, onClick = act)
        else if (chosen == null) TvListItem(title, icon, here, detail, onClick = act)
        else TvListItem(title, icon, here.semantics { selected = chosen }, detail, role = Role.RadioButton,
            trail = { Radio(chosen, it) }, onClick = act)
    }

    Box(Modifier.offset(x = 342.dp, y = 73.dp).width(522.dp).height(413.dp)) {
        key(page.entry, open) {
            Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).onPreviewKeyEvent {
                // Two settings of the subtitles take Left for themselves.
                if (it.key != Key.DirectionLeft || page.entry == SettingsEntry.Subtitles && page.row < 2) return@onPreviewKeyEvent false
                if (it.type == KeyEventType.KeyDown && it.nativeKeyEvent.repeatCount == 0) leave()
                true
            }, verticalArrangement = Arrangement.spacedBy(4.dp)) {
                when (page.entry) {
                    SettingsEntry.Person -> {
                        val others = home.people.filter { it.id != home.person.id }
                        var next = 0
                        if (others.isNotEmpty()) item(next++, stringResource(R.string.switch_person), alsoHere(others),
                            R.drawable.ic_person, act = actions::switchPerson)
                        item(next++, stringResource(R.string.add_one), null, R.drawable.ic_plus, act = actions::addPerson)
                        item(next, stringResource(R.string.sign_out_person, home.person.name), null, R.drawable.ic_signout,
                            act = actions::signOut)
                    }
                    SettingsEntry.Languages -> when {
                        prefs != null -> Languages(prefs, open, ::item, ::show) {
                            leave()
                            if (it(prefs) != prefs) actions.choose(it)
                        }
                        page.away -> {
                            Banner(stringResource(R.string.languages_away), icon = R.drawable.ic_cloud_off)
                            item(0, stringResource(if (page.loading) R.string.wait else R.string.try_again), null, R.drawable.ic_refresh,
                                act = actions::retry)
                        }
                        else -> Note(stringResource(R.string.wait), Modifier.padding(start = 16.dp, top = 12.dp))
                    }
                    SettingsEntry.Subtitles -> {
                        Box(Modifier.padding(bottom = 8.dp)) { SubtitlePreview(watching, 400.dp) }
                        LookRows(watching, ::here, actions::choose)
                    }
                    SettingsEntry.Playback -> {
                        TvSwitch(stringResource(R.string.next_by_itself), stringResource(R.string.next_by_itself_detail),
                            watching.nextByItself, here(0)) { actions.choose(watching.copy(nextByItself = !watching.nextByItself)) }
                        Text(stringResource(R.string.as_it_is), Modifier.padding(start = 16.dp, top = 12.dp, bottom = 4.dp), color = c.muted,
                            style = TvType.labelMedium)
                        val switches = formatSwitches(page.formats, decoding::hardware)
                        switches.forEachIndexed { index, format ->
                            val asItIs = decoding.asItIs(format.formats.first())
                            val name = when {
                                format.bits.size > 1 -> stringResource(R.string.format_both, formatName(format.codec, 8))
                                format.bits.single() == 8 && switches.count { it.codec == format.codec } > 1 ->
                                    stringResource(R.string.format_bits, formatName(format.codec, 8), 8)
                                else -> formatName(format.codec, format.bits.single())
                            }
                            TvSwitch(name, stringResource(if (decoding.hardware(format.formats.first())) R.string.on_chip else R.string.in_software),
                                asItIs, here(index + 1)) { actions.choose(format, !asItIs) }
                        }
                        Note(stringResource(if (page.encodes == false) R.string.as_it_is_only else R.string.as_it_is_note),
                            Modifier.padding(start = 16.dp, top = 12.dp, end = 16.dp, bottom = 12.dp))
                    }
                    SettingsEntry.Theme -> Colorway.entries.forEach {
                        val (name, detail) = when (it) {
                            Colorway.Paper -> R.string.paper to R.string.paper_detail
                            Colorway.Lagoon -> R.string.lagoon to R.string.lagoon_detail
                        }
                        item(it.ordinal, stringResource(name), stringResource(detail), chosen = it == colorway) { actions.choose(it) }
                    }
                    SettingsEntry.Device -> {
                        Note(stringResource(R.string.let_in_help), Modifier.padding(start = 16.dp, top = 12.dp, end = 16.dp, bottom = 12.dp))
                        item(0, stringResource(R.string.enter_code), null, R.drawable.ic_keyboard, act = actions::letIn)
                    }
                    SettingsEntry.Server -> ServerPage(home.server, time) { index, title, detail, icon ->
                        item(index, title, detail, icon, act = if (index == 0) actions::getAgain else actions::otherServer)
                    }
                    SettingsEntry.About -> if (open == SettingsList.Source) {
                        Row(Modifier.padding(start = 16.dp), horizontalArrangement = Arrangement.spacedBy(28.dp)) {
                            Column(Modifier.width(300.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                                Text(stringResource(R.string.source_body), color = c.ink, style = TvType.bodyLarge)
                                Note(stringResource(R.string.source_address, SOURCE.removePrefix("https://")))
                            }
                            Qr(SOURCE, Modifier.size(150.dp))
                        }
                        Spacer(Modifier.height(8.dp))
                        item(0, stringResource(R.string.read_licence)) { actions.licences("GNU General Public License") }
                    } else {
                        About(home.server, engine)
                        item(0, stringResource(R.string.source), stringResource(R.string.source_detail)) { show(SettingsList.Source, 0) }
                        item(1, stringResource(R.string.open_source), stringResource(R.string.open_source_detail)) { actions.licences(null) }
                        Column(Modifier.padding(start = 16.dp, top = 12.dp, end = 16.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            Text(stringResource(R.string.tmdb), color = c.muted, style = TvType.bodyMedium)
                            Text(stringResource(R.string.tmdb_source), color = c.muted, style = TvType.bodyMedium)
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun Radio(chosen: Boolean, ink: Color) {
    Box(Modifier.size(20.dp).border(2.dp, ink, CircleShape).padding(5.dp)) {
        if (chosen) Box(Modifier.fillMaxSize().background(ink, CircleShape))
    }
}

private val MODES = mapOf("off" to R.string.subs_off, "forced" to R.string.subs_forced, "auto" to R.string.subs_auto,
    "on" to R.string.subs_on)

@Composable
private fun Languages(prefs: TrackPrefs, open: SettingsList?,
    item: @Composable (Int, String, String?, Int?, Boolean?, () -> Unit) -> Unit,
    show: (SettingsList, Int) -> Unit, choose: ((TrackPrefs) -> TrackPrefs) -> Unit) {
    val c = LocalColors.current
    @Composable
    fun title(text: Int) = Text(stringResource(text), Modifier.padding(start = 16.dp, bottom = 4.dp).semantics { heading() },
        color = c.muted, style = TvType.labelMedium)
    val auto = prefs.audio.let { audio ->
        if (audio == null) stringResource(R.string.subs_auto_default)
        else stringResource(R.string.subs_auto_detail, languageOrDefault(audio))
    }
    when (open) {
        SettingsList.Audio -> {
            title(R.string.audio_language)
            codes(prefs.audio).forEachIndexed { index, code ->
                item(index, languageOrDefault(code), null, null, code == prefs.audio) { choose { it.withAudio(code) } }
            }
        }
        SettingsList.Subtitles -> {
            title(R.string.subtitle_language)
            codes(prefs.subtitles).forEachIndexed { index, code ->
                item(index, languageOrDefault(code), null, null, code == prefs.subtitles) { choose { it.withSubtitles(code) } }
            }
        }
        SettingsList.Mode -> {
            title(R.string.show_subtitles)
            SUB_MODES.forEachIndexed { index, mode ->
                item(index, stringResource(MODES.getValue(mode)), when (mode) {
                    "forced" -> stringResource(R.string.subs_forced_detail)
                    "auto" -> auto
                    else -> null
                }, null, mode == prefs.subMode) { choose { it.copy(subMode = mode) } }
            }
        }
        else -> {
            title(R.string.everything_watched)
            item(0, stringResource(R.string.audio_language),
                if (prefs.audio == null) stringResource(R.string.file_default)
                else stringResource(R.string.when_it_has, languageOrDefault(prefs.audio)), null, null) {
                show(SettingsList.Audio, codes(prefs.audio).start(prefs.audio))
            }
            item(1, stringResource(R.string.show_subtitles), when (prefs.subMode) {
                "forced" -> stringResource(R.string.subs_forced_detail)
                "auto" -> auto
                else -> stringResource(MODES[prefs.subMode] ?: R.string.subs_other)
            }, null, null) { show(SettingsList.Mode, SUB_MODES.start(prefs.subMode)) }
            item(2, stringResource(R.string.subtitle_language), languageOrDefault(prefs.subtitles), null, null) {
                show(SettingsList.Subtitles, codes(prefs.subtitles).start(prefs.subtitles))
            }
            Text(stringResource(R.string.languages_note), Modifier.padding(start = 16.dp, top = 12.dp, end = 16.dp),
                color = c.muted, style = TvType.bodyMedium)
        }
    }
}

@Composable
private fun ServerPage(server: Destination, time: Double?, item: @Composable (Int, String, String?, Int) -> Unit) {
    val c = LocalColors.current
    val address = server.address.removePrefix("http://")
    Row(horizontalArrangement = Arrangement.spacedBy(24.dp)) {
        Column(Modifier.width(344.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Column(Modifier.padding(start = 16.dp, top = 4.dp, bottom = 12.dp).semantics(mergeDescendants = true) {},
                verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(server.name, color = c.ink, style = TvType.titleSmall)
                Text(stringResource(R.string.server_detail, address, server.version), color = c.muted,
                    style = TvType.bodyMedium.tabular)
                // The line is there from the start, so that nothing moves when the time is known.
                Text(time?.let { stringResource(R.string.answers_in, it) }.orEmpty(), color = c.muted,
                    style = TvType.bodyMedium.tabular)
            }
            item(0, stringResource(R.string.get_again), stringResource(R.string.get_again_detail), R.drawable.ic_refresh)
            item(1, stringResource(R.string.other_server), stringResource(R.string.other_server_detail), R.drawable.ic_server)
            Text(stringResource(R.string.web_interface, address), Modifier.padding(start = 16.dp, top = 12.dp, end = 16.dp),
                color = c.muted, style = TvType.bodyMedium)
        }
        Qr(server.address, Modifier.size(150.dp))
    }
}

@Composable
private fun About(server: Destination, engine: String?) {
    val c = LocalColors.current
    Column(Modifier.padding(start = 16.dp, bottom = 12.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Brand()
        Spacer(Modifier.height(4.dp))
        Text(stringResource(R.string.app_version, BuildConfig.VERSION_NAME), color = c.ink, style = TvType.bodyLarge.tabular)
        Text(stringResource(R.string.connected_to, server.name, server.version, server.address.removePrefix("http://")),
            color = c.muted, style = TvType.bodyMedium.tabular)
        if (engine != null) Text(engine, color = c.muted, style = TvType.bodyMedium.tabular)
    }
}

/** The licences of what the app is built with, in full. Up and Down move most of a screen. */
@Composable
internal fun LicencesScreen(heading: String?) {
    val context = LocalContext.current
    val text by produceState<List<String>?>(null) {
        value = withContext(Dispatchers.IO) {
            context.resources.openRawResource(R.raw.licences).use { it.readBytes().decodeToString() }.trim().split("\n\n")
        }
    }
    Column(verticalArrangement = Arrangement.spacedBy(16.dp)) {
        Headline(stringResource(R.string.open_source))
        text?.let { LicenceText(it, heading) }
    }
}

@Composable
private fun LicenceText(paragraphs: List<String>, heading: String?) {
    val c = LocalColors.current
    val first = remember { FocusRequester() }
    val scope = rememberCoroutineScope()
    val start = if (heading == null) 0 else paragraphs.indexOfFirst { it.startsWith("== $heading") }.coerceAtLeast(0)
    val list = rememberLazyListState(start)
    LazyColumn(Modifier.fillMaxSize().focusRequester(first).onPreviewKeyEvent {
        val down = it.key == Key.DirectionDown
        if (!down && it.key != Key.DirectionUp) return@onPreviewKeyEvent false
        if (it.type == KeyEventType.KeyDown) {
            val by = list.layoutInfo.viewportSize.height * if (down) 0.8f else -0.8f
            // Held, it must not start an animation that the next repeat starts again.
            if (it.nativeKeyEvent.repeatCount == 0) scope.launch { list.animateScrollBy(by) } else list.dispatchRawDelta(by)
        }
        true
    }.focusable(), list, verticalArrangement = Arrangement.spacedBy(10.dp)) {
        items(paragraphs) { text ->
            if (text.startsWith("== ")) Text(text.removePrefix("== "), Modifier.padding(top = 12.dp).semantics { heading() },
                color = c.ink, style = TvType.titleMedium)
            else Text(text, color = c.muted, style = TvType.bodyMedium)
        }
    }
    LaunchedEffect(Unit) { first.requestFocus() }
}

@Composable
internal fun ToastPill(text: String) {
    val c = LocalColors.current
    Box(Modifier.fillMaxSize().padding(bottom = 27.dp), contentAlignment = Alignment.BottomCenter) {
        Text(text, Modifier.background(c.inverse, CircleShape).padding(horizontal = 24.dp, vertical = 12.dp)
            .semantics { liveRegion = LiveRegionMode.Polite }, color = c.onInverse, style = TvType.bodyMedium)
    }
}
