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
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.*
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
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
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

/** The row and the place in it that had the focus last. */
private class Spot {
    var at: Pair<HomeRow, Int>? = null
}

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
    val search = SearchState()
    private var grid: Triple<String, String?, GridState>? = null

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
    loadGrid: suspend (GridQuery, Int, Long?) -> GridPage? = { _, _, _ -> GridPage() },
    loadPage: suspend (HomeCard) -> ItemPage? = { ItemPage(it) },
    refresh: () -> Unit = {},
    details: Details = NoDetails,
    browse: Browse = NoBrowse,
    change: (PageChange) -> Unit = {},
    place: HomePlace = remember { HomePlace() },
) {
    val colors = LocalColors.current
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
    val activeKeys = tabKeys + bannerKeys + gridKeys + (if (searching) listOf(BODY) else emptyList()) +
        showing.flatMap { shelf -> shelf.cards.map { shelf.key(it) } + if (overflows(shelf)) listOf(ALL_LISTED) else emptyList() }
    activeKeys.forEach { requester(it) }
    fun move(key: String) { requester(key).requestFocus() }
    val columnScroll = rememberScrollState()
    val rowScrolls = HomeRow.entries.associateWith { rememberScrollState() }
    val rowTops = remember { mutableStateMapOf<HomeRow, Int>() }
    var homeTop by remember { mutableIntStateOf(0) }
    val focusedRow = showing.firstOrNull { shelf -> shelf.cards.any { shelf.key(it) == focused } || overflows(shelf) && focused == ALL_LISTED }?.kind
    // Move the focused lower shelf's heading to the top, not just the last visible pixel of its card.
    LaunchedEffect(focusedRow, browsing, more, focusedRow?.let { rowTops[it] }) {
        if (browsing && !more && focusedRow in listOf(HomeRow.Next, HomeRow.Recent, HomeRow.Listed)) {
            val top = focusedRow?.let { rowTops[it] } ?: return@LaunchedEffect
            columnScroll.animateScrollTo(top.coerceIn(0, columnScroll.maxValue))
        }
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
            move(key)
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
            OpenedPage(home, top, revision, loadPage, details, ::show, { pages.remove(top) }, change, loadGrid) { id, name ->
                pages.clear()
                genre = name
                section = LIBRARY + id
                returnTo = null
                refresh()
            }
        }
        return
    }

    Column(Modifier.fillMaxSize()
        .onPreviewKeyEvent { event -> if (event.type == KeyEventType.KeyDown) navigated = true; false }
        .onGloballyPositioned { homeTop = it.positionInRoot().y.roundToInt() }
        .then(if (section == HOME) Modifier.verticalScroll(columnScroll) else Modifier),
        verticalArrangement = Arrangement.spacedBy(if (section == HOME) 16.dp else 6.dp)) {
        Row(Modifier.fillMaxWidth().height(44.dp), verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Brand(compact = true)
            Spacer(Modifier.width(8.dp))
            fun tabModifier(key: String): Modifier {
                val index = tabKeys.indexOf(key)
                val down = bannerKeys.firstOrNull() ?: gridKeys.firstOrNull() ?: BODY.takeIf { searching } ?: showing.firstOrNull()?.let { target(it) }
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
                                down = (gridKeys.firstOrNull() ?: BODY.takeIf { searching })?.let { requester(it) } ?: showing.firstOrNull()?.let { requester(target(it)) } ?: FocusRequester.Cancel
                            }.onFocusChanged { if (it.isFocused) focused = key },
                            kind = ButtonKind.Text,
                            contentColor = if (home.copyFailure != null) colors.onErrorContainer else colors.onWarningContainer,
                            onClick = if (key == RETRY) tryAgain else rebuildCopy)
                    }
                }
            }
        }

        if (searching) {
            SearchContent(home, search, browse, revision, focused == BODY, requester(BODY), requester(bannerKeys.firstOrNull() ?: selected),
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
            for ((index, shelf) in shelves.withIndex()) {
                Column(Modifier.onGloballyPositioned {
                    rowTops[shelf.kind] = it.positionInRoot().y.roundToInt() + columnScroll.value - homeTop
                }, verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    shelf.kind.label?.let { Text(stringResource(it), color = colors.ink, style = TvType.titleMedium) }
                    // The picks share the width, and nothing of them is out of view.
                    val picks = shelf.kind == HomeRow.Picks
                    Row(Modifier.fillMaxWidth().then(if (picks) Modifier else Modifier.horizontalScroll(rowScrolls.getValue(shelf.kind))),
                        horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                        for ((cardIndex, entry) in shelf.cards.withIndex()) {
                            val key = shelf.key(entry)
                            androidx.compose.runtime.key(key) {
                                val visibility = remember { BringIntoViewRequester() }
                                // A keyed card can move during sync without another focus event.
                                LaunchedEffect(cardIndex) {
                                    if (focused == key) visibility.bringIntoView()
                                }
                                HomeTile(home, entry, shelf.kind,
                                    (if (picks) Modifier.weight(1f) else Modifier).bringIntoViewRequester(visibility).focusRequester(requester(key)).focusProperties {
                                        canFocus = true
                                        // Where the other rows were left is read here. Reading it above would compose
                                        // this card again each time that one of theirs takes the focus.
                                        up = requester(shelves.getOrNull(index - 1)?.let { target(it) } ?: bannerKeys.firstOrNull() ?: selected)
                                        down = shelves.getOrNull(index + 1)?.let { requester(target(it)) } ?: FocusRequester.Cancel
                                        left = shelf.cards.getOrNull(cardIndex - 1)?.let { requester(shelf.key(it)) }
                                            ?: FocusRequester.Cancel
                                        right = shelf.cards.getOrNull(cardIndex + 1)?.let { requester(shelf.key(it)) }
                                            ?: requester(ALL_LISTED).takeIf { overflows(shelf) } ?: FocusRequester.Cancel
                                    }.onFocusChanged {
                                        if (it.isFocused) {
                                            focused = key
                                            last[shelf.kind] = key
                                            spot.at = shelf.kind to cardIndex
                                        }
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
                        }
                        if (picks && shelf.cards.size == 1) Spacer(Modifier.weight(1f))
                        if (overflows(shelf)) SeeAll(Modifier.focusRequester(requester(ALL_LISTED)).focusProperties {
                            canFocus = true
                            up = requester(shelves.getOrNull(index - 1)?.let { target(it) } ?: bannerKeys.firstOrNull() ?: selected)
                            down = FocusRequester.Cancel
                            left = requester(shelf.key(shelf.cards.last()))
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
    CardPanels(actions)
    if (more) LibraryPanel(home.libraries, libraryId, dismiss = { more = false }, select = {
        returnTo = if (libraryId == it && genre == null) grid.target else null
        genre = null
        section = LIBRARY + it
        more = false
        refresh()
    })
}

/** Draws what the copy has at once, then asks the server for what is missing or out of date. */
@Composable
private fun OpenedPage(home: Home, top: OpenPage, revision: Int, loadPage: suspend (HomeCard) -> ItemPage?,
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
            if (details.fetchPerson(credit.personId)) page = details.person(credit.personId)
            asked = true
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
        val stale = page?.stale ?: return@LaunchedEffect close()
        for (id in stale) if (details.fetch(id)) page = loadPage(opener) ?: page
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
