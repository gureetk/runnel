// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.*
import androidx.compose.foundation.gestures.animateScrollBy
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.focus.*
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.key.*
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.layout.layout
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Icon
import androidx.tv.material3.Text
import ca.gureet.runnel.core.*
import kotlinx.coroutines.flow.first

internal enum class HomeRow(val label: Int?) {
    Picks(null), Continuing(R.string.continue_watching), Next(R.string.next_up),
    Recent(R.string.recently_added), Listed(R.string.my_list)
}

private data class Shelf(val kind: HomeRow, val cards: List<HomeCard>) {
    fun key(card: HomeCard) = "${kind.name}:${card.card.id}"
    /** Where a card is in the row, or -1. What ends a full row comes after the cards. */
    fun place(key: String?) = if (key == ALL_LISTED) cards.size else cards.indexOfFirst { key(it) == key }
}

/** The row and the place in it that had the focus last, and the card that has it now. */
private class Spot {
    var at: Pair<HomeRow, Int>? = null
    var held: String? = null
}

private const val TABS = "tabs"
private const val HOME = "home"
private const val AVATAR = "avatar"
private const val MORE = "libraries"
private const val RETRY = "retry"
private const val REBUILD = "rebuild"
private const val SEARCH = "search"
private const val LIST = "list"
private const val BODY = "body"
private const val ALL_LISTED = "see-all"
private const val LIBRARY = "library:"

/** A page opened from a card: an item's, a person's or a genre's. Pages stack, and each keeps its place. */
internal class OpenPage(val card: HomeCard? = null, val credit: Credit? = null, val genre: Genre? = null, atEpisode: Boolean = true) {
    val place = DetailPlace(card?.card?.id?.takeIf { atEpisode && card.card.type == ItemType.EPISODE })
}

/** Where a person is in Home. It outlives the screen, which goes while Settings is open. */
internal class HomePlace {
    /** The tab that is shown: Home, Search, My list or a library. */
    var section by mutableStateOf(HOME)
    /** The genre that a library was opened with from Search. */
    var genre by mutableStateOf<String?>(null)
    var more by mutableStateOf(false)
    val pages = mutableStateListOf<OpenPage>()
    var focused by mutableStateOf<String?>(null)
    var returnTo by mutableStateOf<String?>(null)
    var navigated by mutableStateOf(false)
    val last = mutableStateMapOf<HomeRow, String>()
    /** How far Home is scrolled, and each of its rows. */
    val scroll = LazyListState()
    val rowScrolls = HomeRow.entries.associateWith { LazyListState() }
    val search = SearchState()
    private var grid: Triple<String, String?, GridState>? = null

    /** Whether a row shows a card, or a part of it. The picks are all there as soon as their row is. */
    fun shows(row: HomeRow, key: String) =
        row == HomeRow.Picks || rowScrolls.getValue(row).layoutInfo.visibleItemsInfo.any { it.key == key }

    /** The grid of the open tab, with its place while the tab stays open. */
    fun grid(section: String, genre: String?, start: () -> GridQuery): GridState =
        grid?.takeIf { it.first == section && it.second == genre }?.third
            ?: GridState(start()).also { grid = Triple(section, genre, it) }
}

@Composable
internal fun HomeScreen(
    home: Home,
    open: () -> Unit,
    tryAgain: () -> Unit = {},
    rebuildCopy: () -> Unit = {},
    restoreAvatar: Boolean = false,
    revision: Int = 0,
    synced: Int = 0,
    loadGrid: suspend (GridQuery, Int, Long?) -> GridPage? = { _, _, _ -> GridPage() },
    loadPage: suspend (HomeCard) -> ItemPage? = { ItemPage(it) },
    refresh: () -> Unit = {},
    details: Details = NoDetails,
    browse: Browse = NoBrowse,
    change: (PageChange) -> Unit = {},
    place: HomePlace = remember { HomePlace() },
) {
    val colors = LocalColors.current
    val syncs by rememberUpdatedState(synced)
    // A reference to a property is a new object each time. Kept, it is the same one to the cards that
    // capture it, and a card that is given nothing new is not composed again.
    var section by remember(place) { place::section }
    val libraryId = section.takeIf { it.startsWith(LIBRARY) }?.removePrefix(LIBRARY)?.toLongOrNull()
    var more by remember(place) { place::more }
    val pages = place.pages
    val browsing = pages.isEmpty()
    var focused by remember(place) { place::focused }
    var returnTo by remember(place) { place::returnTo }
    var navigated by remember(place) { place::navigated }
    val last = place.last
    val requesters = remember { mutableMapOf<String, FocusRequester>() }
    fun requester(key: String) = requesters.getOrPut(key) { FocusRequester() }
    fun show(page: OpenPage) {
        pages.add(page)
        refresh()
    }
    val actions = rememberCardActions(home, details, change) { card ->
        navigated = true
        returnTo = focused
        show(OpenPage(card.copy(card = card.card.copy(type = ItemType.SERIES))))
    }
    val shelves = remember(home.rows) { listOf(
        Shelf(HomeRow.Picks, home.rows.picks),
        Shelf(HomeRow.Continuing, home.rows.continuing),
        Shelf(HomeRow.Next, home.rows.nextUp),
        Shelf(HomeRow.Recent, home.rows.recent),
        Shelf(HomeRow.Listed, home.rows.listed),
    ).filter { it.cards.isNotEmpty() } }
    val collapsed = home.libraries.size > 6
    fun tab(id: Long) = if (collapsed) MORE else LIBRARY + id
    val selected = libraryId?.let(::tab) ?: section
    val tabs = listOf(SEARCH, HOME) + (if (collapsed) listOf(MORE) else home.libraries.map { tab(it.id) }) + LIST
    val tabKeys = tabs + AVATAR
    val banner = home.serverAway || home.copyFailure != null
    val bannerKeys = remember(banner, home.copyFailure != null) {
        if (banner) listOf(RETRY) + if (home.copyFailure != null) listOf(REBUILD) else emptyList() else emptyList()
    }
    val showing = if (section == HOME) shelves else emptyList()
    // A row of Home holds at most 20. The rest of My list is a press away.
    fun overflows(shelf: Shelf) = shelf.kind == HomeRow.Listed && shelf.cards.size >= 20
    fun target(shelf: Shelf): String = last[shelf.kind]?.takeIf { key -> shelf.cards.any { shelf.key(it) == key } }
        ?: shelf.key(shelf.cards.first())
    val start = showing.firstOrNull { it.kind == HomeRow.Continuing }
        ?: showing.firstOrNull { it.kind == HomeRow.Picks } ?: showing.firstOrNull()
    // A card can leave its row, as when its own menu marks it. Stay beside where it was.
    // Only what is composed next reads it, so it is no state: writing it composes nothing.
    val spot = remember(home.person.id, home.server.id) { Spot() }
    SideEffect {
        for (shelf in showing) {
            val index = shelf.cards.indexOfFirst { shelf.key(it) == focused }
            if (index >= 0) spot.at = shelf.kind to index
        }
    }
    val beside = if (focused == ALL_LISTED) showing.firstOrNull { it.kind == HomeRow.Listed }?.let { it.key(it.cards.last()) } else spot.at?.takeIf { focused?.startsWith("${it.first.name}:") == true }?.let { (kind, index) ->
        showing.firstOrNull { it.kind == kind }?.let { it.key(it.cards[minOf(index, it.cards.lastIndex)]) }
            ?: (showing.firstOrNull { it.kind > kind } ?: showing.lastOrNull())?.let { target(it) }
    }
    val default = if (restoreAvatar) AVATAR else start?.let { target(it) } ?: selected
    val library = home.libraries.firstOrNull { it.id == libraryId }
    var genre by remember(place) { place::genre }
    val listing = section == LIST
    val grid = place.grid(section, genre) {
        if (listing) GridQuery(listed = true, sort = LibrarySort.LISTED) else GridQuery(libraryId ?: 0L, genre = genre)
    }
    val search = place.search
    val searching = section == SEARCH
    val gridded = library != null || listing
    val gridKeys = grid.keys
    LaunchedEffect(gridded, grid, revision, grid.query, grid.request) {
        if (!gridded) return@LaunchedEffect
        val entering = grid.page == null
        val query = grid.query
        val request = grid.request
        val jump = grid.jump
        val anchor = grid.anchor
        // A read ahead may be about to bring the row.
        if (jump != null && grid.cached(jump, revision) == null) snapshotFlow { grid.readingAhead }.first { !it }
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
    // On its own, so that no key press restarts it. What is read while the focus goes on is added when it comes.
    LaunchedEffect(gridded, grid, revision, grid.query) {
        if (!gridded) return@LaunchedEffect
        val query = grid.query
        snapshotFlow { grid.ahead }.collect { at ->
            if (at == null) return@collect
            grid.readingAhead = true
            try {
                loadGrid(query, at, null)?.let { grid.extend(it, query, revision) }
            } finally {
                grid.readingAhead = false
            }
        }
    }
    val activeKeys = tabKeys + bannerKeys + gridKeys + (if (searching) listOf(BODY) else emptyList()) +
        showing.flatMap { shelf -> shelf.cards.map { shelf.key(it) } + if (overflows(shelf)) listOf(ALL_LISTED) else emptyList() }
    activeKeys.forEach { requester(it) }
    fun move(key: String) { requester(key).requestFocus() }
    val scroll = place.scroll
    // The cards that are composed now. Lazy rows compose what is in view and a little more, and only
    // such a card can take the focus.
    val composed = remember { mutableSetOf<String>() }
    fun there(shelf: Shelf, key: String) = key in composed && scroll.layoutInfo.visibleItemsInfo.any { it.key == shelf.kind } &&
        place.shows(shelf.kind, key)
    /** Gives a card the focus, and brings it into view first where it is not. */
    suspend fun reach(index: Int, key: String) {
        val shelf = shelves[index]
        // Lazy rows compose their cards as they are laid out, which comes after this on the first frame.
        if (composed.isEmpty()) withFrameNanos {}
        val row = place.rowScrolls.getValue(shelf.kind)
        if (!there(shelf, key)) {
            if (scroll.layoutInfo.visibleItemsInfo.none { it.key == shelf.kind }) scroll.scrollToItem(if (index == 0) 0 else index + 1)
            if (!place.shows(shelf.kind, key)) row.scrollToItem(shelf.place(key))
        }
        val held = spot.held == key
        if (key in composed) move(key)
        // A keyed card can move during sync without another focus event, and be cut off where it went.
        if (held) row.layoutInfo.visibleItemsInfo.find { it.key == key }?.let {
            val after = it.offset + it.size - row.layoutInfo.viewportEndOffset
            if (it.offset < 0) row.animateScrollBy(it.offset.toFloat()) else if (after > 0) row.animateScrollBy(after.toFloat())
        }
    }
    fun rowOf(key: String?) = showing.indexOfFirst { shelf -> shelf.cards.any { shelf.key(it) == key } || overflows(shelf) && key == ALL_LISTED }
    val focusedIndex = rowOf(focused)
    val focusedRow = showing.getOrNull(focusedIndex)?.kind
    val above = focused in tabKeys || focused in bannerKeys
    // Move the focused lower shelf's heading to the top, not just the last visible pixel of its card.
    // The tabs and the banner are at the very top.
    LaunchedEffect(focusedRow, focusedIndex, above, browsing, more, section) {
        if (!browsing || more || section != HOME) return@LaunchedEffect
        if (above) scroll.animateScrollToItem(0)
        else if (focusedRow in listOf(HomeRow.Next, HomeRow.Recent, HomeRow.Listed)) scroll.animateScrollToItem(focusedIndex + 1)
    }

    /** Down from the tabs or the banner. */
    fun intoRows(event: KeyEvent): Boolean {
        if (event.type != KeyEventType.KeyDown || event.key != Key.DirectionDown) return false
        val shelf = showing.firstOrNull() ?: return false
        val key = target(shelf)
        if (there(shelf, key)) move(key) else returnTo = key
        return true
    }

    // A held arrow can get ahead of a slow screen. From a row that is not in view yet, the next one is
    // brought there first.
    fun ahead(event: KeyEvent): Boolean {
        val step = when (event.key) { Key.DirectionUp -> -1; Key.DirectionDown -> 1; else -> return false }
        if (event.type != KeyEventType.KeyDown) return false
        val coming = rowOf(returnTo)
        val from = if (coming >= 0) coming else rowOf(focused)
        val next = showing.getOrNull(from + step)
        if (from < 0 || next == null || coming < 0 && scroll.layoutInfo.visibleItemsInfo.any { it.key == showing[from].kind }) return false
        returnTo = target(next)
        return true
    }

    // Reconcile a grant being withdrawn, a card going away, or a banner clearing during sync.
    // Android has given the focus to something else by the time the effect below runs.
    val gone = focused != null && focused !in activeKeys
    val pendingFocus = returnTo
    LaunchedEffect(activeKeys, browsing, more, section, restoreAvatar, returnTo, grid.panel) {
        // A local read can finish before this effect runs. Wait for its controls to be composed.
        if (pendingFocus != returnTo || gridKeys != grid.keys) return@LaunchedEffect
        if (libraryId != null && library == null) {
            section = HOME
            pages.clear()
            returnTo = HOME
            return@LaunchedEffect
        }
        if (more && !collapsed) more = false
        if (browsing && !more && grid.panel == null && (!gridded || gridKeys.isNotEmpty() || grid.page?.total == 0)) {
            val key = returnTo?.takeIf { it in activeKeys }
                ?: if (restoreAvatar) AVATAR
                else if (!navigated) default else focused?.takeIf { !gone && it in activeKeys } ?: beside ?: default
            val row = rowOf(key)
            if (row >= 0) reach(row, key) else move(key)
            returnTo = null
        }
        requesters.keys.retainAll(activeKeys.toSet())
    }

    BackHandler(!browsing || more || focused !in tabKeys || section != HOME) {
        navigated = true
        when {
            !browsing -> pages.removeAt(pages.lastIndex)
            more -> more = false
            focused !in tabKeys -> move(selected)
            section != HOME -> {
                section = HOME
                returnTo = HOME
                refresh()
            }
        }
    }

    // OK on a card of these two rows plays it. Elsewhere the title's page comes first, and gets it ready.
    val playing = showing.firstOrNull { it.kind == focusedRow && (it.kind == HomeRow.Continuing || it.kind == HomeRow.Next) }
        ?.let { shelf -> shelf.cards.find { shelf.key(it) == focused } }
    GetReady(details, playing?.card?.id?.takeIf { browsing && !more && playing.available && !home.serverAway })

    pages.lastOrNull()?.let { top ->
        key(top) {
            OpenedPage(home, top, revision, { syncs }, loadPage, details, ::show, { pages.remove(top) }, change, loadGrid) { id, name ->
                pages.clear()
                genre = name
                section = LIBRARY + id
                returnTo = null
                refresh()
            }
        }
        return
    }

    // The tabs and the banner stay composed when Home scrolls them away, so Back and Up always find them.
    val headHeight = remember { mutableIntStateOf(0) }
    UnderTabs(scroll.takeIf { showing.isNotEmpty() }, if (section == HOME) 16.dp else 6.dp, headHeight,
        Modifier.fillMaxSize().onPreviewKeyEvent { event -> if (event.type == KeyEventType.KeyDown) navigated = true; false }, head = {
        Row(Modifier.fillMaxWidth().height(44.dp), verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Brand(compact = true)
            Spacer(Modifier.width(8.dp))
            fun tabModifier(key: String): Modifier {
                val index = tabKeys.indexOf(key)
                val down = bannerKeys.firstOrNull() ?: gridKeys.firstOrNull() ?: BODY.takeIf { searching }
                return Modifier.focusRequester(requester(key)).focusProperties {
                    canFocus = true
                    left = tabKeys.getOrNull(index - 1)?.let { requester(it) } ?: FocusRequester.Cancel
                    right = tabKeys.getOrNull(index + 1)?.let { requester(it) } ?: FocusRequester.Cancel
                    this.down = down?.let { requester(it) } ?: FocusRequester.Cancel
                    up = FocusRequester.Cancel
                }.onFocusChanged { if (it.isFocused) focused = key }.then(if (down == null) Modifier.onPreviewKeyEvent(::intoRows) else Modifier)
            }
            Row(Modifier.weight(1f), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                for (key in tabs) {
                    val library = home.libraries.firstOrNull { tab(it.id) == key }
                    val label = when (key) {
                        HOME -> stringResource(R.string.home)
                        MORE -> stringResource(R.string.libraries)
                        SEARCH -> stringResource(R.string.search)
                        LIST -> stringResource(R.string.my_list)
                        else -> library?.name.orEmpty()
                    }
                    HomeTab(label, key == selected, tabModifier(key).weight(1f, fill = false)) {
                        navigated = true
                        when (key) {
                            MORE -> { returnTo = MORE; more = true }
                            else -> {
                                if (key == SEARCH) returnTo = BODY
                                genre = null
                                section = key
                                refresh()
                            }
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
                                down = (gridKeys.firstOrNull() ?: BODY.takeIf { searching })?.let { requester(it) } ?: FocusRequester.Cancel
                            }.onFocusChanged { if (it.isFocused) focused = key }
                                .then(if (showing.isNotEmpty()) Modifier.onPreviewKeyEvent(::intoRows) else Modifier),
                            kind = ButtonKind.Text,
                            contentColor = if (home.copyFailure != null) colors.onErrorContainer else colors.onWarningContainer,
                            onClick = if (key == RETRY) tryAgain else rebuildCopy)
                    }
                }
            }
        }
    }) {
        if (searching) {
            SearchContent(home, search, browse, revision, { syncs }, focused == BODY, requester(BODY), requester(bannerKeys.firstOrNull() ?: selected),
                { focused = BODY }, { actions.menu = it }, { found ->
                    returnTo = BODY
                    found.libraries.singleOrNull()?.let { id ->
                        genre = found.name
                        section = LIBRARY + id
                        returnTo = null
                        refresh()
                    } ?: show(OpenPage(genre = found))
                }) { entry ->
                    returnTo = BODY
                    show(OpenPage(entry))
                }
        } else if (gridded) {
            LibraryContent(home, library?.name ?: stringResource(R.string.my_list), grid, requester(bannerKeys.firstOrNull() ?: selected),
                ::requester, { focused = it }, { returnTo = it }, { actions.menu = it }, { entry ->
                    returnTo = grid.target
                    show(OpenPage(entry))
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
            LazyColumn(Modifier.fillMaxSize().onPreviewKeyEvent(::ahead), scroll, verticalArrangement = Arrangement.spacedBy(16.dp)) {
                item(TABS) { Spacer(Modifier.layout { _, _ -> layout(0, headHeight.intValue) {} }) }
                itemsIndexed(shelves, { _, shelf -> shelf.kind }, { _, shelf -> shelf.kind }) { index, shelf ->
                    // Up and Down go to the next row, and there to the card that had the focus last.
                    Column(Modifier.focusProperties {
                        onEnter = {
                            if (requestedFocusDirection == FocusDirection.Up || requestedFocusDirection == FocusDirection.Down) {
                                val key = target(shelf)
                                if (key in composed && place.shows(shelf.kind, key)) requester(key).requestFocus() else {
                                    cancelFocusChange()
                                    returnTo = key
                                }
                            }
                        }
                    }.focusGroup(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        shelf.kind.label?.let { Text(stringResource(it), color = colors.ink, style = TvType.titleMedium) }
                        fun FocusProperties.upAndDown() {
                            canFocus = true
                            if (index == 0) up = requester(bannerKeys.firstOrNull() ?: selected)
                            if (index == shelves.lastIndex) down = FocusRequester.Cancel
                        }
                        @Composable
                        fun Card(cardIndex: Int, entry: HomeCard, modifier: Modifier = Modifier) {
                            val key = shelf.key(entry)
                            DisposableEffect(key) {
                                composed += key
                                onDispose { composed -= key }
                            }
                            HomeTile(home, entry, shelf.kind,
                                modifier.focusRequester(requester(key)).focusProperties {
                                    upAndDown()
                                    if (cardIndex == 0) left = FocusRequester.Cancel
                                    if (cardIndex == shelf.cards.lastIndex && !overflows(shelf)) right = FocusRequester.Cancel
                                }.onFocusChanged {
                                    if (it.isFocused) {
                                        focused = key
                                        last[shelf.kind] = key
                                        spot.at = shelf.kind to cardIndex
                                        spot.held = key
                                    } else if (spot.held == key) spot.held = null
                                },
                                options = { actions.menu = entry },
                                open = {
                                    navigated = true
                                    returnTo = key
                                    // These two rows play at once. Leaving the player shows the title's page.
                                    val plays = (shelf.kind == HomeRow.Continuing || shelf.kind == HomeRow.Next) && entry.available
                                    if (plays && !home.serverAway) pages.add(OpenPage(entry, atEpisode = false))
                                    if (plays) actions.play(entry.card.id) else show(OpenPage(entry))
                                })
                        }
                        // The picks share the width, and nothing of them is out of view.
                        if (shelf.kind == HomeRow.Picks) Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                            shelf.cards.forEachIndexed { at, entry -> key(shelf.key(entry)) { Card(at, entry, Modifier.weight(1f)) } }
                            if (shelf.cards.size == 1) Spacer(Modifier.weight(1f))
                        } else LazyRow(Modifier.fillMaxWidth().heightIn(min = tallestCard(shelf)).onPreviewKeyEvent { event ->
                            if (event.type == KeyEventType.KeyDown && (event.key == Key.DirectionLeft || event.key == Key.DirectionRight)) {
                                place.rowScrolls.getValue(shelf.kind).catchUp(shelf.place(focused))
                            }
                            false
                        }, place.rowScrolls.getValue(shelf.kind),
                            horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                            itemsIndexed(shelf.cards, { _, entry -> shelf.key(entry) }) { at, entry -> Card(at, entry) }
                            if (overflows(shelf)) item(ALL_LISTED) {
                                DisposableEffect(Unit) {
                                    composed += ALL_LISTED
                                    onDispose { composed -= ALL_LISTED }
                                }
                                SeeAll(Modifier.focusRequester(requester(ALL_LISTED)).focusProperties {
                                    upAndDown()
                                    right = FocusRequester.Cancel
                                }.onFocusChanged { if (it.isFocused) focused = ALL_LISTED }) {
                                    navigated = true
                                    section = LIST
                                    refresh()
                                }
                            }
                        }
                    }
                }
            }
        }
    }
    CardPanels(actions)
    if (more) LibraryPanel(home.libraries, libraryId, dismiss = { more = false }, select = {
        returnTo = if (libraryId == it && genre == null) grid.target else null
        genre = null
        section = LIBRARY + it
        more = false
        refresh()
    })
}

/**
 * The head of Home above its content. Where the content scrolls, it begins with a space as tall as
 * the head, and the head goes up with that space.
 */
@Composable
private fun UnderTabs(scroll: LazyListState?, gap: Dp, headHeight: MutableIntState, modifier: Modifier,
    head: @Composable ColumnScope.() -> Unit, content: @Composable ColumnScope.() -> Unit) =
    Layout({
        Column(verticalArrangement = Arrangement.spacedBy(gap), content = head)
        Column(verticalArrangement = Arrangement.spacedBy(gap), content = content)
    }, if (scroll == null) modifier else modifier.clipToBounds()) { (top, rest), constraints ->
        val above = top.measure(constraints.copy(minHeight = 0))
        headHeight.intValue = above.height
        val start = if (scroll != null) 0 else above.height + gap.roundToPx()
        val below = rest.measure(Constraints.fixed(constraints.maxWidth, (constraints.maxHeight - start).coerceAtLeast(0)))
        layout(constraints.maxWidth, constraints.maxHeight) {
            below.place(0, start)
            val shown = scroll?.layoutInfo?.visibleItemsInfo?.firstOrNull()
            above.placeWithLayer(0, if (shown == null) 0 else if (shown.index == 0) shown.offset else -above.height)
        }
    }

/**
 * Brings a card that the row has not scrolled to yet to its edge, at once. A held arrow can get ahead
 * of a slow screen, and Compose then takes the focused card for the one beside it, and stays there.
 */
private fun LazyListState.catchUp(index: Int) {
    val cards = layoutInfo.visibleItemsInfo
    if (index < 0 || cards.isEmpty() || cards.any { it.index == index }) return
    // All cards of a row are as wide as each other.
    fun step(from: Int) = (index - from) * (cards.first().size + layoutInfo.mainAxisItemSpacing)
    dispatchRawDelta((if (index < cards.first().index) cards.first().offset + step(cards.first().index)
        else cards.last().offset + cards.last().size - layoutInfo.viewportEndOffset + step(cards.last().index)).toFloat())
}

/**
 * The height of the tallest card of a row of posters. A lazy row is as tall as the cards that it has
 * composed, and would push down what is below it when a longer title comes into view.
 */
@Composable
private fun tallestCard(shelf: Shelf): Dp {
    if (shelf.kind != HomeRow.Recent && shelf.kind != HomeRow.Listed) return 0.dp
    val measurer = rememberTextMeasurer(0)
    val density = LocalDensity.current
    return remember(shelf.cards, density) {
        with(density) {
            fun lines(text: String, style: TextStyle, most: Int) = measurer.measure(text, style, TextOverflow.Ellipsis, maxLines = most,
                constraints = Constraints(maxWidth = POSTER.roundToPx())).size.height
            val one = lines("1", TvType.bodyMedium, 1)
            val most = lines("1\n1", TvType.titleSmall, 2) + one
            var tallest = 0
            for (entry in shelf.cards) {
                if (tallest == most) break
                val second = !entry.available || entry.card.year != null
                tallest = maxOf(tallest, lines(entry.card.title, TvType.titleSmall, 2) + if (second) one else 0)
            }
            (POSTER * 1.5f).roundToPx().toDp() + 8.dp + tallest.toDp()
        }
    }
}

/** Asks the server now, and after each sync until it has answered. A sync that goes through says that it is there again. */
internal suspend fun untilAnswered(synced: () -> Int, ask: suspend () -> Boolean) {
    while (true) {
        val before = synced()
        if (ask()) return
        snapshotFlow(synced).first { it != before }
    }
}

/** Draws what the copy has at once, then asks the server for what is missing or out of date. */
@Composable
private fun OpenedPage(home: Home, top: OpenPage, revision: Int, synced: () -> Int, loadPage: suspend (HomeCard) -> ItemPage?,
    details: Details, show: (OpenPage) -> Unit, close: () -> Unit, change: (PageChange) -> Unit,
    loadGrid: suspend (GridQuery, Int, Long?) -> GridPage?, openLibrary: (Long, String) -> Unit) {
    val open = { card: HomeCard -> show(OpenPage(card)) }
    top.genre?.let { genre ->
        GenreScreen(home, genre, revision, top.place, details, loadGrid, open, openLibrary, close, change)
        return
    }
    top.credit?.let { credit ->
        var page by remember { mutableStateOf<PersonPage?>(null) }
        var asked by remember { mutableStateOf(false) }
        LaunchedEffect(revision) {
            page = details.person(credit.personId)
            untilAnswered(synced) {
                details.fetchPerson(credit.personId).also {
                    if (it) page = details.person(credit.personId)
                    asked = true
                }
            }
        }
        PersonScreen(home, credit, page, asked, top.place, details, open, change)
        return
    }
    // A change can take the card out of My list or the filtered grid without removing
    // the item. Resolve by id, independently of the opener's current window.
    val opener = top.card ?: return
    var page by remember { mutableStateOf<ItemPage?>(null) }
    val visible = home.libraries.any { it.id == opener.card.libraryId }
    LaunchedEffect(visible, revision) {
        page = if (visible) loadPage(opener) else null
        var stale: Collection<Long> = page?.stale ?: return@LaunchedEffect close()
        untilAnswered(synced) {
            stale = stale.filterNot { id -> details.fetch(id).also { if (it) page = loadPage(opener) ?: page } }
            stale.isEmpty()
        }
    }
    if (visible) page?.let {
        DetailScreen(home, it, null, top.place, details, open, { credit -> show(OpenPage(credit = credit)) }, change)
    }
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
    val initial = libraries.firstOrNull { it.id == selected } ?: libraries.firstOrNull()
    SidePanel(stringResource(R.string.libraries), dismiss, focus = Unit.takeIf { initial != null }) { first ->
        libraries.forEach { library ->
            TvListItem(library.name, R.drawable.ic_collection,
                if (library == initial) Modifier.focusRequester(first) else Modifier,
                pluralStringResource(R.plurals.library_items, library.items, library.items)) { select(library.id) }
        }
    }
}
