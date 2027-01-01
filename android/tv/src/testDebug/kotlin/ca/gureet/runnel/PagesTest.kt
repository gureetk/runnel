// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.view.KeyEvent
import androidx.compose.runtime.*
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.*
import ca.gureet.runnel.core.*
import kotlinx.coroutines.CompletableDeferred
import org.junit.Assert.*
import org.junit.Test

/** The pages behind a card, the card's menu and File details, driven with the remote's keys. */
@OptIn(ExperimentalTestApi::class)
class PagesTest : TvTest() {
    private val person = User(1, "Iris", false)
    private fun image(color: String) = CardImage("placeholder", listOf(300), color = color)
    private fun film(id: Long, title: String, year: Int, color: String, position: Long = 0) = HomeCard(
        ItemCard(id, ItemType.MOVIE, 1, title = title, year = year, runtimeMs = 6_240_000, rating = 7.4,
            contentRating = "12", genres = listOf("Drama", "Adventure"), collectionId = 9,
            overview = "Two sisters repair a broken observatory on a northern island and race the autumn storms to see a comet their late father charted.",
            images = mapOf("backdrop" to image(color), "poster" to image(color)), seq = id),
        ChangedState(id, position, seq = id))
    private val comets = film(1, "Paper Comets", 2019, "#1f2556", 1_980_000)
    private val second = film(2, "Paper Comets: Perihelion", 2023, "#853e55")
    private val kettle = film(3, "Kettle Island", 2021, "#245e6c")
    private val collection = HomeCard(ItemCard(9, ItemType.COLLECTION, 1, title = "Paper Comets collection",
        overview = "Two films about the Strand sisters and the comet their father charted.", seq = 9))
    private val episodes = (1..3).map {
        Episode(30L + it, 40, 1, it, listOf("Salt Letters", "The Quiet Morning", "Low Water")[it - 1],
            runtimeMs = 1_440_000, thumb = image("#5e746a"), positionMs = if (it == 2) 480_000 else 0, played = it == 1)
    }
    private val lantern = HomeCard(ItemCard(20, ItemType.SERIES, 1, title = "Harbor Lantern", year = 2021,
        genres = listOf("Drama"), counts = CardCounts(3, 1), images = mapOf("poster" to image("#3f5064")), seq = 20), unplayed = 2)
    private fun next(episode: Episode) = episode.asCard(lantern).let {
        it.copy(card = it.card.copy(images = mapOf("thumb" to episode.thumb!!)))
    }

    private fun media(id: Long, label: String? = null, height: Int = 1080, subtitles: Int = 2) = MediaFile(id, label,
        container = "matroska", size = 2_400_000_000, durationMs = 6_724_000, bitRate = 2_900_000,
        video = VideoTrack("h264", "High", height * 16 / 9, height, 8, 23.976),
        audio = listOf(AudioTrack(1, channels = 6, codec = "eac3", lang = "eng", default = true),
            AudioTrack(2, channels = 2, codec = "aac", lang = "jpn")),
        subtitles = List(subtitles) { SubtitleTrack(3 + it, codec = "subrip", lang = "eng",
            title = if (it == 0) "Full" else null, default = it == 0, hearingImpaired = it == 1) },
        chapters = List(14) { Chapter(it * 480_000L) })
    private val cast = listOf("Maren Ostrova" to "Ida", "Joss Adebayo-Lind" to "Wren", "Tobiah Quell" to "Father",
        "Sunniva Brekke" to "Harbourmaster").mapIndexed { i, (name, role) ->
        Credit(501L + i, name, role, image = image(listOf("#6b7f99", "#8c6a55", "#5f7f74", "#7d6a86")[i]))
    }
    private val credits = Credits(cast, listOf(Credit(601, "Anouk Pellerin", "Writer", "Writing", image = image("#54627a")),
        Credit(600, "Lise Varnholt", "Director", "Directing")))

    /** A server that answers from [answers] and [people], and the copy that keeps what it said. */
    private inner class Kept : Details {
        val answers = mutableMapOf(
            1L to ItemDetail(1, 1, listOf(media(70)), credits, MatchState("matched")),
            20L to ItemDetail(20, 20, credits = Credits(cast.map { it.copy(episodes = 12) })),
            32L to ItemDetail(32, 32, listOf(media(80, height = 720, subtitles = 0))),
            33L to ItemDetail(33, 33, listOf(media(81))),
        )
        val people = mutableMapOf(501L to PersonPage(501, "Maren Ostrova", "Acting", cast[0].image, listOf(
            PersonTitle(kettle, "Marit", null), PersonTitle(comets, "Ida", null), PersonTitle(lantern, "Edda", 12))))
        val kept = mutableStateMapOf<Long, ItemDetail>()
        val keptPeople = mutableMapOf<Long, PersonPage>()
        val chosen = mutableStateMapOf<Long, Long>()
        val asked = mutableListOf<Long>()
        var gate: CompletableDeferred<Unit>? = null
        var revision by mutableIntStateOf(0)
        override suspend fun of(id: Long) = KeptDetail(kept[id], chosen[id], id in kept)
        override suspend fun person(id: Long) = keptPeople[id]
        override suspend fun fetch(id: Long): Boolean {
            asked.add(id)
            gate?.await()
            kept[id] = answers[id] ?: return false
            return true
        }
        override suspend fun fetchPerson(id: Long): Boolean {
            gate?.await()
            keptPeople[id] = people[id] ?: return false
            return true
        }
        override suspend fun choose(id: Long, fileId: Long) { chosen[id] = fileId; revision++ }

        suspend fun page(card: HomeCard): ItemPage? {
            val films = listOf(comets, second)
            return when (val id = card.card.seriesId ?: card.card.id) {
                1L, 2L -> ItemPage(films[id.toInt() - 1], collection = collection, films = films, kept = of(id))
                9L -> ItemPage(collection, films = films)
                20L -> ItemPage(lantern, episodes, kept = of(20), keptEpisode = of(32))
                else -> ItemPage(card, kept = of(id))
            }
        }
    }

    private val details = Kept()
    private val changes = mutableListOf<PageChange>()
    private var home by mutableStateOf(Home(person, listOf(person), "TV",
        Destination("Juniper", "http://192.0.2.10:8610", "1", "one"),
        listOf(LocalLibrary(1, "Stories", LibraryKind.MIXED, true, 4, 1, emptyList())),
        rows = HomeRows(continuing = listOf(comets), nextUp = listOf(next(episodes[2])), recent = listOf(lantern, kettle))))

    private fun start(theme: Colorway = Colorway.Paper) {
        ui.setContent { RunnelTheme(theme) { Frame(true) {
            HomeScreen(home, open = {}, revision = details.revision, loadPage = details::page, details = details,
                change = { changes.add(it) })
        } } }
        ui.waitForIdle()
    }

    private fun ok() = press(Key.DirectionCenter)
    private fun right() = press(Key.DirectionRight)
    private fun left() = press(Key.DirectionLeft)
    private fun down() = press(Key.DirectionDown)
    private fun up() = press(Key.DirectionUp)
    private fun back() {
        ui.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
        ui.waitForIdle()
    }
    // The page behind a panel keeps its focus. The panel's own is the one that counts.
    private fun focused(text: String) = ui.onAllNodes(isFocused()).onLast().assertTextContains(text).assertIsDisplayed()
    private fun named(text: String) = ui.onNodeWithContentDescription(text).assertIsFocused()
    private fun panel(title: String) = ui.onNode(SemanticsMatcher.expectValue(SemanticsProperties.PaneTitle, title)).assertExists()

    /** Keys go to the window on top, as Android sends them, and not to the card the press began on. */
    private fun tap(code: Int) {
        sendKey(KeyEvent.ACTION_DOWN, code)
        sendKey(KeyEvent.ACTION_UP, code)
        ui.waitForIdle()
    }

    private fun holdOk(opens: String) {
        sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_CENTER)
        ui.mainClock.advanceTimeBy(1200)
        ui.waitForIdle()
        panel(opens)
        for (repeat in 1..3) sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_CENTER, repeat)
        sendKey(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_DPAD_CENTER)
        ui.waitForIdle()
    }

    @Test
    fun holdingOkOnACardOpensItsMenuAndOnlyAFreshPressActs() {
        start()
        focused("Paper Comets")
        holdOk("Paper Comets")
        assertEquals("the held key chose something", emptyList<PageChange>(), changes)
        focused("Add to My list")
        tap(KeyEvent.KEYCODE_BACK)
        focused("Paper Comets")
        holdOk("Paper Comets")
        tap(KeyEvent.KEYCODE_DPAD_CENTER)
        assertEquals(listOf(PageChange(1, ItemChange.LIST, true)), changes)
        focused("Paper Comets")
        ui.onNodeWithText("Cast and crew").assertDoesNotExist()
    }

    @Test
    fun repeatsThatReachTheCardAsItsMenuOpensNeitherOpenItNorTheMenuAgain() {
        start()
        // The window of the panel takes the keys only once Android has made it.
        fun toCard(action: Int, repeat: Int = 0) = ui.runOnUiThread {
            val now = android.os.SystemClock.uptimeMillis()
            ui.activity.window.decorView.dispatchKeyEvent(KeyEvent(now, now, action, KeyEvent.KEYCODE_DPAD_CENTER, repeat))
        }
        toCard(KeyEvent.ACTION_DOWN)
        ui.mainClock.advanceTimeBy(1200)
        panel("Paper Comets")
        toCard(KeyEvent.ACTION_DOWN, 1)
        toCard(KeyEvent.ACTION_UP)
        ui.waitForIdle()
        ui.onNodeWithText("Home").assertExists()
        tap(KeyEvent.KEYCODE_BACK)
        // This time the release goes to the panel, and the card hears nothing more.
        toCard(KeyEvent.ACTION_DOWN)
        ui.mainClock.advanceTimeBy(1200)
        toCard(KeyEvent.ACTION_DOWN, 1)
        sendKey(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_DPAD_CENTER)
        tap(KeyEvent.KEYCODE_BACK)
        ui.mainClock.advanceTimeBy(3000)
        ui.waitForIdle()
        ui.onNodeWithText("Add to My list").assertDoesNotExist()
        // A fresh press works as ever.
        tap(KeyEvent.KEYCODE_DPAD_CENTER)
        focused("Resume · 1 h 11 min left")
    }

    @Test
    fun aCardThatItsMenuTakesOffARowLeavesTheFocusBesideIt() {
        val listed = (1L..4L).map { film(60 + it, "Listed $it", 2020, "#245e6c").copy(listedAt = it) }
        home = home.copy(rows = home.rows.copy(listed = listed))
        start()
        repeat(3) { down() }
        repeat(2) { right() }
        focused("Listed 3")
        ui.runOnIdle { home = home.copy(rows = home.rows.copy(listed = listed - listed[2])) }
        focused("Listed 4")
        ui.runOnIdle { home = home.copy(rows = home.rows.copy(listed = listed.take(2))) }
        focused("Listed 2")
        ui.runOnIdle { home = home.copy(rows = home.rows.copy(listed = emptyList())) }
        focused("Harbor Lantern")
        up()
        focused("S1 E3 · Low Water")
        ui.runOnIdle { home = home.copy(rows = home.rows.copy(nextUp = emptyList())) }
        focused("Harbor Lantern")
        up()
        focused("Paper Comets")
    }

    @Test
    fun aRowKeepsTheFocusWhenItsCardsChangeUnderIt() {
        val many = List(20) { Credit(700L + it, "Player $it", "Role $it") }
        details.answers[1] = ItemDetail(1, 1, listOf(media(70)), Credits(many))
        start()
        ok()
        down()
        repeat(12) { right() }
        focused("Player 12")
        fun answer(cast: List<Credit>) {
            ui.runOnIdle { details.kept[1] = details.answers[1]!!.copy(credits = Credits(cast)); details.revision++ }
            ui.waitForIdle()
        }
        answer(many.drop(1))
        focused("Player 12")
        answer(many.drop(1) - many[12])
        focused("Player 13")
        // Far shorter: the row has to come back into view first.
        answer(many.take(3))
        focused("Player 2")
        down()
        focused("1 · 2019")
    }

    @Test
    fun aVersionsButtonThatGoesGivesTheFocusToTheMainButton() {
        details.answers[1] = ItemDetail(1, 1, listOf(media(70), media(71, "Festival cut")))
        start()
        ok()
        repeat(4) { right() }
        named("Versions")
        ui.runOnIdle { details.kept[1] = ItemDetail(1, 1, listOf(media(70))); details.revision++ }
        ui.waitForIdle()
        focused("Resume · 1 h 11 min left")
    }

    @Test
    fun theMenuKeyOpensTheMenuOfEveryKindOfCard() {
        home = home.copy(rows = home.rows.copy(picks = listOf(kettle)))
        start()
        focused("Paper Comets")
        up()
        focused("Kettle Island")
        tap(KeyEvent.KEYCODE_MENU)
        panel("Kettle Island")
        tap(KeyEvent.KEYCODE_BACK)
        down()
        down()
        focused("Harbor Lantern")
        tap(KeyEvent.KEYCODE_MENU)
        panel("Low Water")
        ui.onNodeWithText("Add to My list").assertDoesNotExist()
        focused("Play")
        tap(KeyEvent.KEYCODE_DPAD_DOWN)
        focused("Mark as played")
        tap(KeyEvent.KEYCODE_DPAD_DOWN)
        focused("Go to series")
        tap(KeyEvent.KEYCODE_DPAD_CENTER)
        focused("Play S1 E2 · 16 min left")
        back()
        focused("Harbor Lantern")
        // A series asks before it marks every episode, and has no file of its own.
        down()
        focused("Harbor Lantern")
        tap(KeyEvent.KEYCODE_MENU)
        panel("Harbor Lantern")
        ui.onNodeWithText("File details").assertDoesNotExist()
        tap(KeyEvent.KEYCODE_DPAD_DOWN)
        focused("Mark the series as played")
        tap(KeyEvent.KEYCODE_DPAD_CENTER)
        assertEquals(emptyList<PageChange>(), changes)
        focused("Cancel")
        tap(KeyEvent.KEYCODE_DPAD_DOWN)
        tap(KeyEvent.KEYCODE_DPAD_CENTER)
        assertEquals(listOf(PageChange(20, ItemChange.PLAYED, true)), changes)
        // With the server away the menu says why nothing happens.
        ui.runOnIdle { home = home.copy(serverAway = true) }
        tap(KeyEvent.KEYCODE_MENU)
        tap(KeyEvent.KEYCODE_DPAD_CENTER)
        focused("OK")
        assertEquals(1, changes.size)
    }

    @Test
    fun aCardInTheLibraryGridKeepsItsPlaceBehindItsMenu() {
        val films = (1L..12L).map { film(it, "Film $it", 2020, "#245e6c") }
        ui.setContent { RunnelTheme { Frame(true) {
            HomeScreen(home, open = {}, loadGrid = { _, index, _ -> GridPage(12, 0, index, films) }, details = details,
                change = { changes.add(it) })
        } } }
        up()
        up()
        ui.onNodeWithText("Home").assertIsFocused()
        right()
        ok()
        focused("Film 1")
        right()
        down()
        focused("Film 8")
        holdOk("Film 8")
        assertEquals(emptyList<PageChange>(), changes)
        tap(KeyEvent.KEYCODE_DPAD_DOWN)
        tap(KeyEvent.KEYCODE_DPAD_CENTER)
        assertEquals(listOf(PageChange(8, ItemChange.PLAYED, true)), changes)
        focused("Film 8")
    }

    @Test
    fun detailsTakeTheirPlacesWithoutMovingAnything() {
        details.gate = CompletableDeferred()
        start()
        ok()
        focused("Resume · 1 h 11 min left")
        val before = ui.onNode(isFocused()).fetchSemanticsNode().boundsInRoot
        ui.onNodeWithText("Cast and crew").assertDoesNotExist()
        up()
        focused("Resume · 1 h 11 min left")
        down()
        // The films of the collection are in the copy. The cast is not here yet.
        focused("Paper Comets")
        up()
        ui.runOnIdle { details.gate!!.complete(Unit) }
        ui.onNodeWithText("Cast and crew").assertIsDisplayed()
        focused("Resume · 1 h 11 min left")
        assertEquals(before, ui.onNode(isFocused()).fetchSemanticsNode().boundsInRoot)
        up()
        named("File details: 1080p, H.264, SDR, 5.1, Subtitles")
        up()
        named("File details: 1080p, H.264, SDR, 5.1, Subtitles")
        down()
        focused("Resume · 1 h 11 min left")
        // Kept answers are there at once the next time.
        back()
        details.asked.clear()
        details.gate = CompletableDeferred()
        ok()
        ui.onNodeWithText("Cast and crew").assertIsDisplayed()
        // A disk that goes takes the facts with it while they have the focus.
        up()
        ui.runOnIdle { details.answers.remove(1); details.kept.remove(1); details.revision++ }
        ui.waitForIdle()
        focused("Resume · 1 h 11 min left")
    }

    @Test
    fun backWalksThroughThePagesToTheCardThatOpenedEach() {
        start()
        ok()
        down()
        focused("Maren Ostrova")
        left()
        focused("Maren Ostrova")
        repeat(4) { right() }
        // Cast first, then directing, then writing.
        focused("Lise Varnholt")
        right()
        focused("Anouk Pellerin")
        right()
        focused("Anouk Pellerin")
        repeat(5) { left() }
        ok()
        ui.onNodeWithText("Acting · 3 titles in this library").assertIsDisplayed()
        focused("Kettle Island")
        right()
        right()
        focused("Edda · 12 episodes")
        left()
        focused("Ida")
        ok()
        focused("Resume · 1 h 11 min left")
        down()
        down()
        focused("1 · 2019")
        right()
        focused("2 · 2023")
        right()
        ui.onNodeWithText("See all").assertIsFocused()
        right()
        ui.onNodeWithText("See all").assertIsFocused()
        ok()
        ui.onNodeWithText("2 films").assertIsDisplayed()
        focused("Resume Paper Comets · 1 h 11 min left")
        down()
        focused("1 · 2019")
        right()
        ok()
        focused("Play")
        back()
        focused("2 · 2023")
        back()
        ui.onNodeWithText("See all").assertIsFocused()
        back()
        focused("Ida")
        back()
        focused("Maren Ostrova")
        up()
        focused("Resume · 1 h 11 min left")
        back()
        focused("Paper Comets")
        ui.onNodeWithText("Home").assertExists()
    }

    @Test
    fun aFilmOfItsOwnCollectionGoesBackUpItsPage() {
        start()
        ok()
        repeat(2) { down() }
        focused("1 · 2019")
        ok()
        focused("Resume · 1 h 11 min left")
        back()
        focused("Paper Comets")
        ui.onNodeWithText("Home").assertExists()
    }

    @Test
    fun aCollectionIsMarkedOnlyAfterAQuestion() {
        start()
        ok()
        repeat(2) { down() }
        repeat(2) { right() }
        ok()
        focused("Resume Paper Comets · 1 h 11 min left")
        right()
        named("Mark the collection as played")
        ok()
        assertEquals(emptyList<PageChange>(), changes)
        ui.onNodeWithText("This changes every film in Paper Comets collection.").assertIsDisplayed()
        tap(KeyEvent.KEYCODE_DPAD_DOWN)
        tap(KeyEvent.KEYCODE_DPAD_CENTER)
        assertEquals(listOf(PageChange(9, ItemChange.PLAYED, true)), changes)
        named("Mark the collection as played")
    }

    @Test
    fun aSeriesHasItsCastAfterTheLastEpisode() {
        start()
        down()
        down()
        focused("Harbor Lantern")
        ok()
        focused("Play S1 E2 · 16 min left")
        assertEquals("the chips are of the episode Play starts", setOf(20L, 32L), details.asked.toSet())
        up()
        named("File details: 720p, H.264, SDR, 5.1")
        down()
        down()
        focused("Season 1 · 2 unwatched")
        down()
        focused("2. The Quiet Morning")
        down()
        focused("3. Low Water")
        down()
        focused("Maren Ostrova")
        right()
        up()
        focused("3. Low Water")
        holdOk("Low Water")
        assertEquals(emptyList<PageChange>(), changes)
        repeat(2) { tap(KeyEvent.KEYCODE_DPAD_DOWN) }
        focused("File details")
        tap(KeyEvent.KEYCODE_DPAD_CENTER)
        panel("File details")
        focused("1920 × 1080")
        tap(KeyEvent.KEYCODE_BACK)
        focused("3. Low Water")
        down()
        focused("Joss Adebayo-Lind")
    }

    @Test
    fun fileDetailsReadOnAndChooseTheVersionThatPlays() {
        details.answers[1] = ItemDetail(1, 1, listOf(media(70, subtitles = 20), media(71, "Festival cut", height = 2160)), credits)
        start()
        ok()
        up()
        named("File details: 1080p, H.264, SDR, 5.1, Subtitles, 2 versions")
        down()
        repeat(4) { right() }
        named("Versions")
        ok()
        panel("File details")
        focused("Version 1")
        for (block in listOf("Festival cut", "Resolution", "English · Dolby Digital Plus · 5.1 · Default",
            "English · Full · SRT · Default", "Track 9", "Track 17", "Matroska")) {
            tap(KeyEvent.KEYCODE_DPAD_DOWN)
            focused(block)
        }
        tap(KeyEvent.KEYCODE_DPAD_DOWN)
        focused("1:52:04")
        repeat(6) { tap(KeyEvent.KEYCODE_DPAD_UP) }
        focused("Festival cut")
        tap(KeyEvent.KEYCODE_DPAD_CENTER)
        focused("Festival cut").assertIsSelected()
        ui.onNodeWithText("3840 × 2160").assertExists()
        tap(KeyEvent.KEYCODE_BACK)
        named("Versions")
        assertEquals(71L, details.chosen[1])
        up()
        named("File details: 4K, H.264, SDR, 5.1, Subtitles, 2 versions")
    }

    @Test
    fun fileDetailsSayWhenThereIsNothingToShowAndFillInWhenThereIs() {
        details.gate = CompletableDeferred()
        start()
        tap(KeyEvent.KEYCODE_MENU)
        repeat(2) { tap(KeyEvent.KEYCODE_DPAD_DOWN) }
        tap(KeyEvent.KEYCODE_DPAD_CENTER)
        focused("Getting the file’s details…")
        ui.runOnIdle { details.gate!!.complete(Unit) }
        focused("1920 × 1080")
        tap(KeyEvent.KEYCODE_BACK)
        ui.runOnIdle { details.kept.clear(); details.answers.clear() }
        tap(KeyEvent.KEYCODE_MENU)
        repeat(2) { tap(KeyEvent.KEYCODE_DPAD_DOWN) }
        tap(KeyEvent.KEYCODE_DPAD_CENTER)
        focused("The file’s details could not be loaded.")
        tap(KeyEvent.KEYCODE_BACK)
        focused("Paper Comets")
    }

    @Test
    fun aPersonWithoutAnAnswerKeepsTheNameAndBackStillWorks() {
        details.people.clear()
        start()
        ok()
        down()
        ok()
        ui.onNodeWithText("Maren Ostrova").assertIsDisplayed()
        ui.onNodeWithText("Their titles will show here when the server answers.").assertIsDisplayed()
        // The next sync asks again.
        ui.runOnIdle {
            details.people[501] = PersonPage(501, "Maren Ostrova", "Acting", null, listOf(PersonTitle(kettle, "Marit", null)))
            details.revision++
        }
        focused("Marit")
        ui.onNodeWithText("Acting · 1 title in this library").assertIsDisplayed()
        tap(KeyEvent.KEYCODE_BACK)
        focused("Maren Ostrova")
    }

    @Test fun paper() = pages(Colorway.Paper)
    @Test fun lagoon() = pages(Colorway.Lagoon)

    private fun pages(theme: Colorway) {
        details.answers[1] = details.answers[1]!!.copy(files = listOf(media(70), media(71, "Festival cut", 2160)))
        val bare = HomeCard(ItemCard(50, ItemType.MOVIE, 1, title = "ninefold bay extended", runtimeMs = 8_040_000, seq = 50))
        val owl = film(51, "Owl Hour", 2017, "#4a3a66").let { it.copy(available = false) }
        details.answers[50] = ItemDetail(50, 50, listOf(media(90)), match = MatchState("unmatched"))
        details.answers[51] = ItemDetail(51, 51, listOf(media(91).copy(available = false)), match = MatchState("matched"))
        home = home.copy(rows = home.rows.copy(recent = listOf(lantern, kettle.copy(state = ChangedState(3, played = true, seq = 3)),
            bare, owl)))
        start(theme)
        fun shot(name: String) = screenshot("${theme.name.lowercase()}-page-$name").recycle()
        ok()
        shot("film")
        up()
        shot("film-facts")
        ok()
        shot("file-versions")
        repeat(2) { tap(KeyEvent.KEYCODE_DPAD_DOWN) }
        shot("file-details")
        tap(KeyEvent.KEYCODE_BACK)
        down()
        down()
        shot("film-cast")
        ok()
        shot("person")
        back()
        down()
        right()
        shot("film-collection")
        right()
        ok()
        shot("collection")
        down()
        shot("collection-films")
        repeat(2) { back() }
        down()
        down()
        focused("Harbor Lantern")
        shot("badges")
        repeat(2) { right() }
        ok()
        focused("Play")
        shot("no-details")
        back()
        right()
        tap(KeyEvent.KEYCODE_MENU)
        shot("menu")
        repeat(2) { tap(KeyEvent.KEYCODE_DPAD_DOWN) }
        tap(KeyEvent.KEYCODE_DPAD_CENTER)
        shot("file-away")
        tap(KeyEvent.KEYCODE_BACK)
        ok()
        focused("Not available")
        shot("away")
    }
}
