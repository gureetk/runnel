// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.*
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.relocation.BringIntoViewRequester
import androidx.compose.foundation.relocation.bringIntoViewRequester
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.*
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.input.key.type
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.tv.material3.Icon
import androidx.tv.material3.Text
import ca.gureet.runnel.core.*
import kotlin.math.roundToInt

internal enum class HomeRow(val label: Int?) {
    Picks(null), Continuing(R.string.continue_watching), Next(R.string.next_up),
    Recent(R.string.recently_added), Listed(R.string.my_list)
}

private data class Shelf(val kind: HomeRow, val cards: List<HomeCard>) {
    fun key(card: HomeCard) = "${kind.name}:${card.card.id}"
}

private const val HOME = "home"
private const val AVATAR = "avatar"
private const val MORE = "libraries"
private const val RETRY = "retry"
private const val REBUILD = "rebuild"

@Composable
internal fun HomeScreen(
    home: Home,
    open: () -> Unit,
    tryAgain: () -> Unit = {},
    rebuildCopy: () -> Unit = {},
    restoreAvatar: Boolean = false,
    revision: Int = 0,
    loadGrid: suspend (GridQuery, Int, Long?) -> GridPage? = { _, _, _ -> GridPage() },
    loadPage: suspend (HomeCard) -> ItemPage? = { ItemPage(it) },
    refresh: () -> Unit = {},
    change: (PageChange) -> Unit = {},
) {
    val colors = LocalColors.current
    var libraryId by rememberSaveable { mutableStateOf<Long?>(null) }
    var more by rememberSaveable { mutableStateOf(false) }
    var detail by remember(home.person.id, home.server.id) { mutableStateOf<HomeCard?>(null) }
    var focused by rememberSaveable { mutableStateOf<String?>(null) }
    var returnTo by rememberSaveable { mutableStateOf<String?>(null) }
    var navigated by rememberSaveable { mutableStateOf(false) }
    val last = remember { mutableStateMapOf<HomeRow, String>() }
    val requesters = remember { mutableMapOf<String, FocusRequester>() }
    fun requester(key: String) = requesters.getOrPut(key) { FocusRequester() }
    val shelves = listOf(
        Shelf(HomeRow.Picks, home.rows.picks),
        Shelf(HomeRow.Continuing, home.rows.continuing),
        Shelf(HomeRow.Next, home.rows.nextUp),
        Shelf(HomeRow.Recent, home.rows.recent),
        Shelf(HomeRow.Listed, home.rows.listed),
    ).filter { it.cards.isNotEmpty() }
    val collapsed = home.libraries.size > 6
    fun tab(id: Long?) = if (id == null) HOME else if (collapsed) MORE else "library:$id"
    val selected = tab(libraryId)
    val tabs = listOf(HOME) + if (collapsed) listOf(MORE) else home.libraries.map { tab(it.id) }
    val tabKeys = tabs + AVATAR
    val banner = home.serverAway || home.copyFailure != null
    val bannerKeys = if (banner) listOf(RETRY) + if (home.copyFailure != null) listOf(REBUILD) else emptyList() else emptyList()
    val showing = if (libraryId == null) shelves else emptyList()
    fun target(shelf: Shelf): String = last[shelf.kind]?.takeIf { key -> shelf.cards.any { shelf.key(it) == key } }
        ?: shelf.key(shelf.cards.first())
    val start = showing.firstOrNull { it.kind == HomeRow.Continuing }
        ?: showing.firstOrNull { it.kind == HomeRow.Picks } ?: showing.firstOrNull()
    val default = if (restoreAvatar) AVATAR else start?.let { target(it) } ?: selected
    val library = home.libraries.firstOrNull { it.id == libraryId }
    val grid = remember(home.person.id, home.server.id, libraryId) { GridState(libraryId ?: 0L) }
    val gridKeys = grid.keys
    LaunchedEffect(library, revision, grid.query, grid.request) {
        if (library == null) return@LaunchedEffect
        val entering = grid.page == null
        val query = grid.query
        val request = grid.request
        val jump = grid.jump
        val anchor = grid.anchor
        val result = jump?.let { grid.cached(it, revision) }
            ?: loadGrid(query, jump ?: grid.place, if (jump == null) anchor else null)
        // A filter or a move chosen during the read has its own read coming. This one is out of date.
        if (grid.query != query || grid.request != request) return@LaunchedEffect
        if (result == null) {
            grid.jump = null
            return@LaunchedEffect
        }
        if (jump == null && grid.anchor != anchor) {
            // The focus moved during the read. Read again around it instead of pulling it back.
            grid.request++
            return@LaunchedEffect
        }
        grid.update(result, revision)
        if ((entering && !restoreAvatar || focused?.startsWith("poster:") == true || jump != null) && !more) {
            returnTo = grid.target ?: selected
        }
    }
    val activeKeys = tabKeys + bannerKeys + gridKeys + showing.flatMap { shelf -> shelf.cards.map { shelf.key(it) } }
    activeKeys.forEach { requester(it) }
    fun move(key: String) { requester(key).requestFocus() }
    val columnScroll = rememberScrollState()
    val rowScrolls = HomeRow.entries.associateWith { rememberScrollState() }
    val rowTops = remember { mutableStateMapOf<HomeRow, Int>() }
    var homeTop by remember { mutableIntStateOf(0) }
    val focusedRow = showing.firstOrNull { shelf -> shelf.cards.any { shelf.key(it) == focused } }?.kind
    // Move the focused lower shelf's heading to the top, not just the last visible pixel of its card.
    LaunchedEffect(focusedRow, detail, more, focusedRow?.let { rowTops[it] }) {
        if (detail == null && !more && focusedRow in listOf(HomeRow.Next, HomeRow.Recent, HomeRow.Listed)) {
            val top = focusedRow?.let { rowTops[it] } ?: return@LaunchedEffect
            columnScroll.animateScrollTo(top.coerceIn(0, columnScroll.maxValue))
        }
    }

    // Reconcile a grant being withdrawn, a card going away, or a banner clearing during sync.
    val pendingFocus = returnTo
    LaunchedEffect(activeKeys, detail, more, libraryId, restoreAvatar, returnTo, grid.panel) {
        // A local read can finish before this effect runs. Wait for its controls to be composed.
        if (pendingFocus != returnTo || gridKeys != grid.keys) return@LaunchedEffect
        if (libraryId != null && library == null) {
            libraryId = null
            detail = null
            returnTo = HOME
            return@LaunchedEffect
        }
        if (more && !collapsed) more = false
        if (detail == null && !more && grid.panel == null && (library == null || gridKeys.isNotEmpty() || grid.page?.total == 0)) {
            val key = returnTo?.takeIf { it in activeKeys }
                ?: if (restoreAvatar) AVATAR
                else if (!navigated) default else focused?.takeIf { it in activeKeys } ?: default
            move(key)
            returnTo = null
        }
        requesters.keys.retainAll(activeKeys.toSet())
    }

    BackHandler(detail != null || more || focused !in tabKeys || libraryId != null) {
        navigated = true
        when {
            detail != null -> detail = null
            more -> more = false
            focused !in tabKeys -> move(selected)
            libraryId != null -> {
                libraryId = null
                returnTo = HOME
                refresh()
            }
        }
    }

    detail?.let { opener ->
        // A change can take the card out of My list or the filtered grid without removing
        // the item. Resolve by id, independently of the opener's current window.
        var page by remember(opener) { mutableStateOf<ItemPage?>(null) }
        val visible = home.libraries.any { it.id == opener.card.libraryId }
        LaunchedEffect(opener, visible, revision) {
            page = if (visible) loadPage(opener) else null
            if (page == null) detail = null
        }
        if (visible) page?.let {
            DetailScreen(home, it, opener.card.id.takeIf { opener.card.type == ItemType.EPISODE }, change)
        }
        return
    }

    Column(Modifier.fillMaxSize()
        .onPreviewKeyEvent { event -> if (event.type == KeyEventType.KeyDown) navigated = true; false }
        .onGloballyPositioned { homeTop = it.positionInRoot().y.roundToInt() }
        .then(if (library == null) Modifier.verticalScroll(columnScroll) else Modifier),
        verticalArrangement = Arrangement.spacedBy(if (library == null) 16.dp else 6.dp)) {
        Row(Modifier.fillMaxWidth().height(44.dp), verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Brand(compact = true)
            Spacer(Modifier.width(8.dp))
            fun tabModifier(key: String): Modifier {
                val index = tabKeys.indexOf(key)
                val down = bannerKeys.firstOrNull() ?: gridKeys.firstOrNull() ?: showing.firstOrNull()?.let { target(it) }
                return Modifier.focusRequester(requester(key)).focusProperties {
                    canFocus = true
                    left = tabKeys.getOrNull(index - 1)?.let { requester(it) } ?: FocusRequester.Cancel
                    right = tabKeys.getOrNull(index + 1)?.let { requester(it) } ?: FocusRequester.Cancel
                    this.down = down?.let { requester(it) } ?: FocusRequester.Cancel
                    up = FocusRequester.Cancel
                }.onFocusChanged { if (it.isFocused) focused = key }
            }
            Row(Modifier.weight(1f), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                for (key in tabs) {
                    val library = home.libraries.firstOrNull { tab(it.id) == key }
                    val label = when (key) {
                        HOME -> stringResource(R.string.home)
                        MORE -> stringResource(R.string.libraries)
                        else -> library?.name.orEmpty()
                    }
                    HomeTab(label, key == selected, tabModifier(key).weight(1f, fill = false)) {
                        navigated = true
                        when (key) {
                            HOME -> { libraryId = null; refresh() }
                            MORE -> { returnTo = MORE; more = true }
                            else -> { libraryId = library?.id; refresh() }
                        }
                    }
                }
            }
            var avatarFocus by remember { mutableStateOf(false) }
            val label = stringResource(R.string.person_action, home.person.name)
            Box(tabModifier(AVATAR).onFocusChanged { avatarFocus = it.isFocused }.semantics { contentDescription = label }
                .clickable(interactionSource = remember { MutableInteractionSource() }, indication = null,
                    role = Role.Button, onClick = { navigated = true; focused = AVATAR; returnTo = AVATAR; open() })) {
                Avatar(home.person, 28, avatarFocus)
            }
        }

        if (banner) {
            val message = when (home.copyFailure) {
                CopyStorageFailure.FULL -> stringResource(R.string.copy_banner_full)
                null -> stringResource(R.string.server_away)
                else -> stringResource(R.string.copy_banner_unavailable)
            }
            Banner(message, error = home.copyFailure != null, icon = R.drawable.ic_cloud_off) {
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    for (key in bannerKeys) {
                        TvButton(stringResource(if (key == RETRY) R.string.try_again else R.string.rebuild_copy),
                            Modifier.focusRequester(requester(key)).focusProperties {
                                up = requester(selected)
                                down = gridKeys.firstOrNull()?.let { requester(it) } ?: showing.firstOrNull()?.let { requester(target(it)) } ?: FocusRequester.Cancel
                            }.onFocusChanged { if (it.isFocused) focused = key },
                            kind = ButtonKind.Text,
                            contentColor = if (home.copyFailure != null) colors.onErrorContainer else colors.onWarningContainer,
                            onClick = if (key == RETRY) tryAgain else rebuildCopy)
                    }
                }
            }
        }

        if (library != null) {
            LibraryContent(home, library, grid, requester(bannerKeys.firstOrNull() ?: selected),
                ::requester, { focused = it }, { returnTo = it }, { entry ->
                    returnTo = grid.target
                    detail = entry
                    refresh()
                })
        } else if (shelves.isEmpty()) {
            Column(Modifier.fillMaxWidth().height(180.dp), horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.Center) {
                Icon(painterResource(R.drawable.ic_launcher_foreground), null, Modifier.size(64.dp), tint = colors.primary)
                if (home.libraries.all { it.items == 0 }) {
                    Headline(stringResource(R.string.nothing_here))
                    Note(stringResource(R.string.empty_home_help, home.server.address))
                } else {
                    Headline(stringResource(R.string.choose_library))
                }
            }
        } else {
            for ((index, shelf) in shelves.withIndex()) {
                Column(Modifier.onGloballyPositioned {
                    rowTops[shelf.kind] = it.positionInRoot().y.roundToInt() + columnScroll.value - homeTop
                }, verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    shelf.kind.label?.let { Text(stringResource(it), color = colors.ink, style = TvType.titleMedium) }
                    Row(Modifier.fillMaxWidth().horizontalScroll(rowScrolls.getValue(shelf.kind)),
                        horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                        for ((cardIndex, entry) in shelf.cards.withIndex()) {
                            val key = shelf.key(entry)
                            androidx.compose.runtime.key(key) {
                                val up = shelves.getOrNull(index - 1)?.let { target(it) } ?: bannerKeys.firstOrNull() ?: selected
                                val down = shelves.getOrNull(index + 1)?.let { target(it) }
                                val visibility = remember { BringIntoViewRequester() }
                                // A keyed card can move during sync without another focus event.
                                LaunchedEffect(cardIndex) {
                                    if (focused == key) visibility.bringIntoView()
                                }
                                HomeTile(home, entry, shelf.kind,
                                    Modifier.bringIntoViewRequester(visibility).focusRequester(requester(key)).focusProperties {
                                        canFocus = true
                                        this.up = requester(up)
                                        this.down = down?.let { requester(it) } ?: FocusRequester.Cancel
                                        left = shelf.cards.getOrNull(cardIndex - 1)?.let { requester(shelf.key(it)) }
                                            ?: FocusRequester.Cancel
                                        right = shelf.cards.getOrNull(cardIndex + 1)?.let { requester(shelf.key(it)) }
                                            ?: FocusRequester.Cancel
                                    }.onFocusChanged {
                                        if (it.isFocused) {
                                            focused = key
                                            last[shelf.kind] = key
                                        }
                                    },
                                    open = { navigated = true; returnTo = key; detail = entry; refresh() })
                            }
                        }
                    }
                }
            }
        }
    }
    if (more) LibraryPanel(home.libraries, libraryId, dismiss = { more = false }, select = {
        returnTo = if (libraryId == it) grid.target else null
        libraryId = it
        more = false
        refresh()
    })
}

@Composable
private fun HomeTab(label: String, selected: Boolean, modifier: Modifier, click: () -> Unit) {
    val c = LocalColors.current
    var focused by remember { mutableStateOf(false) }
    Box(modifier.height(40.dp).onFocusChanged { focused = it.isFocused }.semantics { this.selected = selected }
        .clip(CircleShape).background(if (focused) c.focus else if (selected) c.primaryContainer else Color.Transparent)
        .clickable(interactionSource = remember { MutableInteractionSource() }, indication = null,
            role = Role.Tab, onClick = click).padding(horizontal = 14.dp), contentAlignment = Alignment.Center) {
        Text(label, color = if (focused) c.onFocus else if (selected) c.onPrimaryContainer else c.ink,
            style = TvType.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

@Composable
private fun LibraryPanel(libraries: List<LocalLibrary>, selected: Long?, dismiss: () -> Unit, select: (Long) -> Unit) {
    val c = LocalColors.current
    Dialog(dismiss, DialogProperties(usePlatformDefaultWidth = false)) {
        val first = remember { FocusRequester() }
        val initial = libraries.firstOrNull { it.id == selected } ?: libraries.firstOrNull()
        Box(Modifier.fillMaxSize().background(c.scrim).dismissOnBack(dismiss), contentAlignment = Alignment.CenterEnd) {
            Column(Modifier.width(400.dp).fillMaxHeight().background(c.surface2)
                .padding(SafeArea).verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Headline(stringResource(R.string.libraries))
                libraries.forEach { library ->
                    TvListItem(library.name, R.drawable.ic_collection,
                        if (library == initial) Modifier.focusRequester(first) else Modifier,
                        pluralStringResource(R.plurals.library_items, library.items, library.items)) { select(library.id) }
                }
            }
        }
        LaunchedEffect(Unit) { if (initial != null) first.requestFocus() }
    }
}

@Composable
internal fun HomeTile(home: Home, entry: HomeCard, kind: HomeRow, modifier: Modifier, open: () -> Unit) {
    val c = LocalColors.current
    val item = entry.card
    val hero = kind == HomeRow.Picks
    val wide = kind == HomeRow.Continuing || kind == HomeRow.Next
    val width = when { hero -> 520.dp; wide -> 220.dp; else -> 132.dp }
    val height = when { hero -> 180.dp; wide -> 124.dp; else -> 198.dp }
    val image = when {
        hero -> item.images["backdrop"]
        wide -> item.images["thumb"] ?: item.images["backdrop"]
        else -> item.images["poster"] ?: item.images["thumb"]
    }
    val title = if (wide) item.seriesTitle ?: item.title else item.title
    val subtitle = if (wide) wideSubtitle(entry, kind) else item.year?.toString().orEmpty()
    var focused by remember { mutableStateOf(false) }
    Column(modifier.width(width).onFocusChanged { focused = it.isFocused }
        .clickable(interactionSource = remember { MutableInteractionSource() }, indication = null,
            role = Role.Button, onClick = open).semantics(mergeDescendants = true) {}) {
        Box(Modifier.fillMaxWidth().height(height)) {
            Artwork(home, image, width, Modifier.fillMaxSize())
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
            if (kind == HomeRow.Continuing) {
                val runtime = item.runtimeMs ?: 0
                val progress = if (runtime > 0) ((entry.state?.positionMs ?: 0).toFloat() / runtime).coerceIn(0f, 1f) else 0f
                Box(Modifier.align(Alignment.BottomCenter).padding(8.dp).fillMaxWidth().height(3.dp)
                    .background(Color(0x9908151a), CircleShape)) {
                    Box(Modifier.fillMaxWidth(progress).fillMaxHeight().background(Color(0xff8fdde9), CircleShape))
                }
            }
            val newCount = entry.newEpisodes ?: 0
            if (newCount > 0) {
                Text(pluralStringResource(R.plurals.new_episodes, newCount, newCount),
                    Modifier.align(Alignment.TopEnd).padding(8.dp).background(c.primaryContainer, CircleShape).padding(6.dp),
                    color = c.onPrimaryContainer, style = TvType.labelMedium)
            }
            if (!entry.available) {
                Icon(painterResource(R.drawable.ic_disk_off), stringResource(R.string.unavailable),
                    Modifier.align(Alignment.TopStart).padding(8.dp).size(24.dp).background(c.warningContainer, CircleShape),
                    tint = c.onWarningContainer)
            }
            if (focused) Box(Modifier.fillMaxSize().border(4.dp, c.focus, ControlShape))
        }
        if (!hero) {
            Text(title, Modifier.padding(top = 8.dp), color = c.ink, style = TvType.titleSmall,
                maxLines = 2, overflow = TextOverflow.Ellipsis)
            if (subtitle.isNotEmpty()) Text(subtitle, color = c.muted, style = TvType.bodyMedium,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
    }
}

@Composable
private fun wideSubtitle(entry: HomeCard, kind: HomeRow): String {
    val item = entry.card
    val prefix = if (item.type == ItemType.EPISODE) {
        episodeNumber(item.season, item.episode, item.episodeEnd, item.absolute) ?: item.title
    } else stringResource(if (item.type == ItemType.VIDEO) R.string.video_kind else R.string.film_kind)
    if (kind == HomeRow.Next) return if (prefix == item.title) prefix else "$prefix · ${item.title}"
    val runtime = item.runtimeMs ?: return prefix
    return "$prefix · ${remaining(runtime, entry.state?.positionMs ?: 0L)}"
}
