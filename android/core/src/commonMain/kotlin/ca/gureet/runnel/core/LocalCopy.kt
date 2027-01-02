// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import androidx.sqlite.SQLiteConnection
import androidx.sqlite.SQLiteDriver
import androidx.sqlite.SQLiteStatement
import androidx.sqlite.driver.bundled.BundledSQLiteDriver
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext

/**
 * Classifies local copy database or filesystem failures without leaking raw paths,
 * SQLite diagnostics or credentials.
 */
enum class CopyStorageFailure {
    /** The copy database is damaged or not a valid SQLite file; an explicit rebuild can recover. */
    CORRUPT,
    /** Device storage is full; freeing space and retrying keeps the last committed checkpoint. */
    FULL,
    /** Another database or filesystem failure; retry without erasing the existing copy. */
    UNAVAILABLE,
}

/**
 * Raised when a person's local copy database cannot be opened, read, written, committed or cleared.
 * Distinct from [SignInStorageUnavailable] so a broken copy never causes credentials to be erased.
 */
class CopyStorageException(val kind: CopyStorageFailure) : RuntimeException(
    when (kind) {
        CopyStorageFailure.CORRUPT -> "Local copy database is damaged"
        CopyStorageFailure.FULL -> "Local copy storage is full"
        CopyStorageFailure.UNAVAILABLE -> "Local copy storage is unavailable"
    }
)

internal fun classifyCopyStorageFailure(error: Exception): CopyStorageException {
    if (error is CopyStorageException) return error
    val text = generateSequence<Throwable>(error) { it.cause }
        .mapNotNull { "${it::class.simpleName.orEmpty()} ${it.message.orEmpty()}" }
        .joinToString(" ")
        .lowercase()
    val kind = when {
        "error code: 13," in text || "error code: 13 " in text ||
            "database or disk is full" in text || "disk full" in text ||
            "no space left" in text || "sqlitefullexception" in text -> CopyStorageFailure.FULL
        "error code: 11," in text || "error code: 11 " in text ||
            "error code: 26," in text || "error code: 26 " in text ||
            "error code: 24," in text || "error code: 24 " in text ||
            "malformed" in text || "not a database" in text ||
            "corrupt" in text || "file is encrypted" in text -> CopyStorageFailure.CORRUPT
        else -> CopyStorageFailure.UNAVAILABLE
    }
    return CopyStorageException(kind)
}

/**
 * Where a person's local copies live: one database file per person (04-api.md, section 5).
 * A store sees user ids and file names only — never a token or a password, which have no
 * place in a copy. Blocking filesystem and SQLite work runs off the UI thread.
 */
interface LocalCopyStore {
    /** Opens the copy of one person, creating its file when it is not there yet. */
    suspend fun open(userId: Long): LocalCopy

    /** Whether the person's copy file is there, without opening or creating one (5). */
    suspend fun exists(userId: Long): Boolean

    /** User ids that currently have copy files (including stray side files) on disk. */
    suspend fun storedUserIds(): Set<Long> = emptySet()

    /**
     * Deletes the copy of one person, its file and any write-ahead, shared-memory or journal
     * file with it. Returns true when no files for that person remain on disk.
     */
    suspend fun remove(userId: Long): Boolean

    /** Deletes every copy this store keeps. Returns true when no copy files remain on disk. */
    suspend fun removeAll(): Boolean
}

/** What a copy holds for its tests: everything, so two copies can be compared whole. */
internal data class CopySnapshot(
    val meta: Map<String, String>,
    val libraries: List<LocalLibrary>,
    val items: List<StoredItem>,
    val state: List<ChangedState>,
    val list: List<ChangedListing>,
    val prefs: List<ChangedPrefs>,
)

/** An item as the copy keeps it, with the rows that hang off it. */
internal data class StoredItem(
    val card: ItemCard,
    val genres: List<String>,
    val images: Map<String, CardImage>,
)

private fun itemTypeOf(text: String): ItemType =
    ItemType.entries.firstOrNull { it.wire == text } ?: ItemType.OTHER

private fun libraryKindOf(text: String): LibraryKind =
    LibraryKind.entries.firstOrNull { it.name.lowercase() == text } ?: LibraryKind.OTHER

internal fun nullableLong(row: SQLiteStatement, column: Int): Long? =
    if (row.isNull(column)) null else row.getLong(column)

internal fun nullableInt(row: SQLiteStatement, column: Int): Int? =
    nullableLong(row, column)?.toInt()

internal fun nullableText(row: SQLiteStatement, column: Int): String? =
    if (row.isNull(column)) null else row.getText(column)

internal fun nullableDouble(row: SQLiteStatement, column: Int): Double? =
    if (row.isNull(column)) null else row.getDouble(column)

/**
 * One person's local copy of the library, in SQLite through `androidx.sqlite` (D107).
 * Entirely common code: a path and a driver are all it needs, so every target runs the
 * same SQL through the same engine (04-api.md, section 5).
 *
 * Foreign keys are not enforced: a `state`, `list` or `prefs` row may arrive before the
 * item it names, and a parent's deletion must not fail mid-sync. Rows that hang off an
 * item are removed with it, by explicit SQL.
 */
class LocalCopy(
    path: String,
    val userId: Long,
    driver: SQLiteDriver = BundledSQLiteDriver(),
    private val ioDispatcher: CoroutineDispatcher = Dispatchers.IO,
) : AutoCloseable {

    private val mutex = Mutex()
    private var closed = false
    private val connection: SQLiteConnection = try {
        driver.open(path)
    } catch (e: CancellationException) {
        throw e
    } catch (e: Exception) {
        throw classifyCopyStorageFailure(e)
    }

    init {
        try {
            // A small cache suits a TV stick; WAL keeps a page's writes in one quick commit.
            for (pragma in PRAGMAS) exec(pragma)
            // copy_meta has to exist before the version in it can be read.
            exec("CREATE TABLE IF NOT EXISTS copy_meta(key TEXT PRIMARY KEY, value TEXT NOT NULL) WITHOUT ROWID")
            val version = meta("schema_version")
            val storedUser = meta("user_id")?.toLongOrNull()
            if (version != SCHEMA_VERSION || (storedUser != null && storedUser != userId)) {
                recreate()
            } else {
                // Added since version 1. An older copy gets them empty and keeps its rows.
                for (statement in KEPT_SCHEMA) exec(statement)
            }
        } catch (e: Throwable) {
            closeConnection()
            when (e) {
                is CancellationException -> throw e
                is CopyStorageException -> throw e
                is ApiError -> throw e
                is Exception -> throw classifyCopyStorageFailure(e)
                else -> throw e
            }
        }
    }

    /** The copy's meta and item count, as they stand now. */
    suspend fun state(): CopyState = onIo { readState() }

    /** Empties the copy, leaving it ready for a first page from `since` 0. */
    suspend fun reset(instanceId: String = ""): Unit = onIo {
        inTransaction {
            clearDataTables()
            setMeta("instance_id", instanceId)
            setMeta("epoch", "")
            setMeta("seq", "0")
            setMeta("completed", "0")
            setMeta("caught_up", "0")
            setMeta("library_ids", "")
            setMeta("needs_reconcile", "0")
            exec("DELETE FROM copy_meta WHERE key = 'sync_total'")
        }
    }

    /**
     * Applies one page of `/changes` in one transaction. If anything in the page fails, the
     * transaction is rolled back, so `seq` and `epoch` are never ahead of the rows (5).
     */
    suspend fun applyPage(page: ChangesPage): CopyState = apply(page).state

    /** [news] says whether the page changed anything that is kept, and not only how far the copy is. */
    internal class Applied(val state: CopyState, val news: Boolean)

    internal suspend fun apply(page: ChangesPage): Applied {
        if (page.reset) throw ApiError.InvalidResponse()
        validateChangesPage(page)
        return onIo {
            inTransaction {
                val existing = meta("instance_id")
                val existingSeq = meta("seq")?.toLongOrNull() ?: 0L
                if (!existing.isNullOrEmpty() && existing != page.instanceId) {
                    if (page.since != 0L) throw ApiError.InvalidResponse()
                    wipeForNewInstance()
                } else if (page.since != existingSeq) {
                    throw ApiError.InvalidResponse()
                }
                applyLibraries(page.libraries)
                applyItems(page.items)
                applyState(page.state)
                applyPrefs(page.prefs)
                applyList(page.list)
                applyDeleted(page.deleted)
                val access = meta("library_ids")
                val librariesRemoved = dropMissingLibraries(page)
                val picksGone = prunePicks()
                val news = librariesRemoved || picksGone || access != meta("library_ids") || page.libraries.isNotEmpty() ||
                    page.items.isNotEmpty() || page.state.isNotEmpty() || page.prefs.isNotEmpty() ||
                    page.list.isNotEmpty() || page.deleted.isNotEmpty()
                val caughtUp = page.upto == page.latest
                val hadPersonalOrRemoval =
                    page.state.isNotEmpty() || page.list.isNotEmpty() || page.prefs.isNotEmpty() || librariesRemoved
                if (caughtUp) {
                    if (hadPersonalOrRemoval || meta("needs_reconcile") != "0") {
                        reconcileUnmatchedPersonalRows()
                    }
                    setMeta("needs_reconcile", "0")
                } else if (hadPersonalOrRemoval) {
                    setMeta("needs_reconcile", "1")
                }
                val wasCompleted = meta("completed") == "1"
                setMeta("instance_id", page.instanceId)
                setMeta("user_id", userId.toString())
                setMeta("epoch", page.epoch)
                setMeta("seq", page.upto.toString())
                setMeta("completed", if (wasCompleted || caughtUp) "1" else "0")
                setMeta("caught_up", if (caughtUp) "1" else "0")
                if (page.since == 0L && page.total != null) {
                    setMeta("sync_total", page.total.items.toString())
                }
                Applied(readState(), news)
            }
        }
    }

    /**
     * The libraries of the copy, with their roots and the counts a client draws from its
     * own rows (4.1): items are films, series and home videos; unplayed counts films and
     * home videos not played, and series with a numbered episode outside the specials
     * not played.
     */
    suspend fun libraries(): List<LocalLibrary> = onIo { readLibraries() }

    internal suspend fun itemPage(instance: String, id: Long): ItemPage? = onIo {
        if (closed || meta("instance_id") != instance) return@onIo null
        val item = homeCard(id) ?: return@onIo null
        when (item.card.type) {
            ItemType.MOVIE -> {
                val collection = item.card.collectionId?.let { homeCard(it) }
                // A collection is shown while the library holds two of its films (D33).
                val films = collection?.let { films(it) }.orEmpty().takeIf { it.size > 1 }.orEmpty()
                ItemPage(item, collection = collection.takeIf { films.isNotEmpty() }, films = films, kept = kept(id))
            }
            ItemType.VIDEO -> ItemPage(item, kept = kept(id))
            ItemType.SERIES -> {
                val page = ItemPage(item, connection.episodes(item), kept = kept(id))
                page.copy(keptEpisode = page.resume?.let { kept(it.id) })
            }
            ItemType.COLLECTION -> ItemPage(item, films = films(item))
            else -> null
        }
    }

    // The order of the server's collection page: by date, those without one last.
    private fun films(collection: HomeCard): List<HomeCard> = connection.prepare("""
        SELECT i.id FROM items i WHERE i.collection_id = ? AND i.library_id = ? AND i.type = 'movie'
        ORDER BY COALESCE(i.date, CASE WHEN i.year IS NOT NULL THEN printf('%04d', i.year) END) IS NULL,
            COALESCE(i.date, CASE WHEN i.year IS NOT NULL THEN printf('%04d', i.year) END), i.sort_title, i.id
    """).use {
        it.bindLong(1, collection.card.id)
        it.bindLong(2, collection.card.libraryId)
        buildList { while (it.step()) add(it.getLong(0)) }
    }.let(::cardsInOrder)

    /** What is kept of an item's details. Null when the copy no longer has the item. */
    internal suspend fun detail(instance: String, id: Long): KeptDetail? = onIo {
        if (closed || meta("instance_id") != instance) null else kept(id)
    }

    private fun kept(id: Long): KeptDetail? = connection.prepare("""
        SELECT i.seq, d.seq, d.body, v.file_id,
            EXISTS (SELECT 1 FROM library_roots r WHERE r.library_id = i.library_id AND r.available = 0) FROM items i
        LEFT JOIN item_details d ON d.item_id = i.id LEFT JOIN version_choice v ON v.item_id = i.id
        WHERE i.id = ?
    """).use {
        it.bindLong(1, id)
        if (!it.step()) return@use null
        val detail = nullableText(it, 2)?.let { body -> keptOrNull<ItemDetail>(body) }
        // A disk that goes or comes back changes what the files say without moving the item's seq.
        // While one is away, or was when this was kept, the answer is shown and asked for again.
        KeptDetail(detail, nullableLong(it, 3), current = detail != null && it.getLong(1) >= it.getLong(0) &&
            it.getLong(4) == 0L && detail.files.all { file -> file.available })
    }

    /** An answer for an item that has left the copy since is dropped. Returns whether it was kept. */
    internal suspend fun saveDetail(instance: String, detail: ItemDetail, body: String): Boolean = onIo {
        if (closed || meta("instance_id") != instance) return@onIo false
        connection.prepare("""INSERT INTO item_details(item_id, seq, body)
            SELECT id, ?2, ?3 FROM items WHERE id = ?1
            ON CONFLICT(item_id) DO UPDATE SET seq = excluded.seq, body = excluded.body
            WHERE excluded.seq >= item_details.seq""").use {
            it.bindLong(1, detail.id)
            it.bindLong(2, detail.seq)
            it.bindText(3, body)
            it.step()
        }
        queryLong("SELECT changes()") == 1L
    }

    /** Which file Play uses on this TV. It is not part of what the server knows of the person. */
    internal suspend fun chooseVersion(instance: String, id: Long, fileId: Long): Unit = onIo {
        if (closed || meta("instance_id") != instance) return@onIo
        connection.prepare("""INSERT INTO version_choice(item_id, file_id) SELECT id, ?2 FROM items WHERE id = ?1
            ON CONFLICT(item_id) DO UPDATE SET file_id = excluded.file_id""").use {
            it.bindLong(1, id)
            it.bindLong(2, fileId)
            it.step()
        }
    }

    internal suspend fun person(instance: String, id: Long): PersonPage? = onIo {
        if (closed || meta("instance_id") != instance) return@onIo null
        val body = connection.prepare("SELECT body FROM people WHERE person_id = ?").use {
            it.bindLong(1, id)
            if (it.step()) it.getText(0) else null
        } ?: return@onIo null
        val person = keptOrNull<KeptPerson>(body) ?: return@onIo null
        val cards = homeCards(person.titles.map { it.id })
        PersonPage(person.id, person.name, person.department, person.image,
            person.titles.mapNotNull { title -> cards[title.id]?.let { PersonTitle(it, title.role, title.episodes) } })
    }

    internal suspend fun savePerson(instance: String, person: KeptPerson): Unit = onIo {
        if (closed || meta("instance_id") != instance) return@onIo
        connection.prepare("INSERT OR REPLACE INTO people(person_id, body) VALUES(?, ?)").use {
            it.bindLong(1, person.id)
            it.bindText(2, json.encodeToString(person))
            it.step()
        }
    }

    internal suspend fun grid(instance: String, query: GridQuery, index: Int, anchor: Long?): GridPage = onIo {
        if (closed) throw CopyStorageException(CopyStorageFailure.UNAVAILABLE)
        if (meta("instance_id") != instance) GridPage()
        else connection.grid(query, index, anchor, ::cardsInOrder)
    }

    internal suspend fun genres(instance: String): List<Genre> = onIo {
        if (closed || meta("instance_id") != instance) emptyList() else connection.genres()
    }

    /** Today's cards of these items, in this order, without those the copy does not have. */
    internal suspend fun cards(instance: String, ids: List<Long>): List<HomeCard> {
        val asked = currentCoroutineContext()
        return onIo {
            // The next letter of a search waits for the copy. Nobody wants this answer then.
            asked.ensureActive()
            if (closed || meta("instance_id") != instance) emptyList() else cardsInOrder(ids)
        }
    }

    /** Bounded Home rows. [recentSince] is the start of the day 30 days ago, in milliseconds. */
    suspend fun homeRows(recentSince: Long): HomeRows = onIo {
        val rows = listOf(
            pickIds().map { it to null },
            homeQuery("""
                SELECT i.id, NULL FROM item_state s JOIN items i ON i.id = s.item_id
                WHERE s.played = 0 AND s.position_ms > 0
                ORDER BY s.last_played_at DESC, i.id DESC LIMIT 20
            """),
            homeQuery("""
                $NEXT_UP
                SELECT id, NULL FROM nx ORDER BY t DESC, id DESC LIMIT 20
            """),
            homeQuery("""
                WITH libs(id) AS (SELECT id FROM libraries WHERE new_on_home = 1),
                r(id, t, n) AS (
                    SELECT id, added_at, NULL FROM items WHERE type IN ('movie', 'video')
                        AND added_at > ?1 AND library_id IN (SELECT id FROM libs)
                    UNION ALL
                    SELECT series_id, MAX(added_at), COUNT(*) FROM items WHERE type = 'episode'
                        AND added_at > ?1 AND library_id IN (SELECT id FROM libs) GROUP BY series_id
                ), top(id, t, n) AS (SELECT id, t, n FROM r ORDER BY t DESC, id DESC LIMIT 20)
                SELECT i.id, top.n FROM top JOIN items i ON i.id = top.id ORDER BY top.t DESC, i.id DESC
            """, recentSince),
            homeQuery("""
                SELECT i.id, NULL FROM item_list l JOIN items i ON i.id = l.item_id
                WHERE i.type IN ('movie', 'series', 'video')
                ORDER BY l.listed_at DESC, i.sort_title, i.id LIMIT 20
            """),
        )
        val cards = homeCards(rows.flatten().map { it.first })
        val (picks, continuing, nextUp, recent, listed) = rows.map { row ->
            row.mapNotNull { (id, new) -> cards[id]?.let { if (new == null) it else it.copy(newEpisodes = new) } }
        }
        HomeRows(picks = picks, continuing = continuing, nextUp = nextUp, recent = recent, listed = listed)
    }

    /** What the TV's own home screen shows of Continue watching and Next up: the last watched first, and a series once. */
    suspend fun watchNext(): List<WatchNext> = onIo {
        val rows = connection.prepare("""
            $NEXT_UP
            SELECT id, t FROM nx UNION ALL
            SELECT item_id, last_played_at FROM item_state WHERE played = 0 AND position_ms > 0
            ORDER BY 2 DESC, 1 DESC
        """).use { rows -> buildList { while (rows.step()) add(rows.getLong(0) to nullableLong(rows, 1)) } }
        // The row takes films and episodes. Android asks apps to leave out everything else.
        val shown = rows.asSequence().chunked(20).flatMap { some ->
            val cards = homeCards(some.map { it.first })
            some.mapNotNull { (id, at) -> cards[id]?.let { it to at } }
        }.filter { (it) -> it.available && (it.card.type == ItemType.MOVIE || it.card.type == ItemType.EPISODE) }
            .distinctBy { (it) -> it.card.seriesId ?: it.card.id }.take(10).toList()
        val series = homeCards(shown.mapNotNull { (it) -> it.card.seriesId.takeIf { _ -> it.card.wide == null } })
        shown.map { (it, at) -> WatchNext(it, it.card.wide ?: series[it.card.seriesId]?.card?.images?.get("backdrop"), at ?: 0) }
    }

    private val ItemCard.wide get() = if (type == ItemType.EPISODE) images["thumb"] else images["backdrop"]

    /** Store only ids, never the network cards. An empty successful answer clears the row. Returns whether Home has other picks now. */
    suspend fun savePicks(ids: List<Long>): Boolean = onIo {
        val before = pickIds()
        setMeta("home_picks", ids.distinct().take(HOME_PICKS).joinToString(","))
        prunePicks()
        pickIds() != before
    }

    private fun pickIds(): List<Long> =
        meta("home_picks").orEmpty().split(',').mapNotNull { it.toLongOrNull() }.take(HOME_PICKS)

    /** Returns whether a pick went. */
    private fun prunePicks(): Boolean {
        val ids = pickIds()
        val kept = ids.filter { id ->
            connection.prepare("SELECT 1 FROM items WHERE id = ? AND type IN ('movie', 'series')").use {
                it.bindLong(1, id)
                it.step()
            }
        }
        if (ids != kept) setMeta("home_picks", kept.joinToString(","))
        return ids != kept
    }

    /** The ids a row of Home shows, each with its new episodes where the row counts them. */
    private fun homeQuery(sql: String, since: Long? = null): List<Pair<Long, Int?>> =
        connection.prepare(sql).use { rows ->
            if (since != null) rows.bindLong(1, since)
            buildList { while (rows.step()) add(rows.getLong(0) to nullableInt(rows, 1)) }
        }

    private fun homeCard(id: Long): HomeCard? = homeCards(listOf(id))[id]

    /** The cards of all these items by id. However many they are, the copy is asked the same few times. */
    private fun homeCards(ids: Collection<Long>): Map<Long, HomeCard> {
        if (ids.isEmpty()) return emptyMap()
        val cards = readItems(ids).map { it.card }
        // Seasons and episodes share their series' folder (API 2.1).
        val away = connection.prepare("""
            SELECT i.id FROM items i JOIN library_roots r ON r.id = i.root_id ${among("i.id", cards.map { it.seriesId ?: it.id })} AND r.available = 0
        """).use { buildSet { while (it.step()) add(it.getLong(0)) } }
        val states = readStates(ids).associateBy { it.itemId }
        val listings = readListings(ids).associateBy { it.itemId }
        val series = cards.filter { it.type == ItemType.SERIES }.map { it.id }
        val episodes = HashMap<Long, Pair<Int, Int>>()
        if (series.isNotEmpty()) connection.prepare("""
            SELECT e.series_id, COUNT(*) FILTER (WHERE s.played IS NOT 1 AND e.season > 0 AND e.episode IS NOT NULL),
                COUNT(*) FILTER (WHERE s.played IS NOT 1)
            FROM items e LEFT JOIN item_state s ON s.item_id = e.id
            ${among("e.series_id", series)} AND e.type = 'episode' GROUP BY e.series_id
        """).use { while (it.step()) episodes[it.getLong(0)] = it.getLong(1).toInt() to it.getLong(2).toInt() }
        return cards.associate { card ->
            val counts = episodes[card.id]
            card.id to HomeCard(card, states[card.id], listings[card.id]?.listedAt,
                available = card.available && (card.seriesId ?: card.id) !in away,
                unplayed = if (card.type == ItemType.SERIES) counts?.first ?: 0 else null, left = counts?.second)
        }
    }

    private fun cardsInOrder(ids: List<Long>): List<HomeCard> = homeCards(ids).let { cards -> ids.mapNotNull { cards[it] } }

    /** Closes the underlying SQLite connection off the caller's thread. */
    suspend fun closeCopy() = mutex.withLock {
        withContext(NonCancellable + ioDispatcher) {
            closeConnection()
        }
    }

    override fun close() {
        closeConnection()
    }

    /** Everything the copy holds. Tests only: a screen reads what it shows. */
    internal suspend fun snapshot(): CopySnapshot = onIo {
        CopySnapshot(
            meta = readMeta(),
            libraries = readLibraries(),
            items = readItems(),
            state = readStates(),
            list = readListings(),
            prefs = readPrefs(),
        )
    }

    private suspend fun <T> onIo(block: () -> T): T = mutex.withLock {
        withContext(ioDispatcher) {
            try {
                block()
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiError) {
                throw e
            } catch (e: CopyStorageException) {
                throw e
            } catch (e: Exception) {
                throw classifyCopyStorageFailure(e)
            }
        }
    }

    private fun closeConnection() {
        if (closed) return
        closed = true
        try {
            connection.close()
        } catch (_: Throwable) {
        }
    }

    // ---- schema ----

    private fun recreate() {
        inTransaction {
            for (table in ALL_TABLES) exec("DROP TABLE IF EXISTS $table")
            for (statement in SCHEMA + KEPT_SCHEMA) exec(statement)
            setMeta("schema_version", SCHEMA_VERSION)
            setMeta("user_id", userId.toString())
            setMeta("library_ids", "")
            setMeta("needs_reconcile", "0")
        }
    }

    // ---- reading ----

    private fun readState(): CopyState {
        val total = meta("sync_total")?.toIntOrNull()
        val count = queryLong("SELECT COUNT(*) FROM items") ?: 0L
        val completed = meta("completed") == "1"
        val caughtUp = meta("caught_up")?.let { it == "1" } ?: completed
        return CopyState(
            instanceId = meta("instance_id") ?: "",
            userId = meta("user_id")?.toLongOrNull() ?: userId,
            epoch = meta("epoch") ?: "",
            seq = meta("seq")?.toLongOrNull() ?: 0L,
            completed = completed,
            totalItems = total,
            itemCount = count.toInt(),
            caughtUp = caughtUp,
        )
    }

    private fun readMeta(): Map<String, String> {
        val values = LinkedHashMap<String, String>()
        connection.prepare("SELECT key, value FROM copy_meta").use { rows ->
            while (rows.step()) values[rows.getText(0)] = rows.getText(1)
        }
        return values
    }

    private fun readLibraries(): List<LocalLibrary> {
        val items = HashMap<Long, Int>()
        connection
            .prepare("SELECT library_id, COUNT(*) FROM items WHERE type IN ('movie', 'series', 'video') GROUP BY library_id")
            .use { rows -> while (rows.step()) items[rows.getLong(0)] = rows.getLong(1).toInt() }
        val unplayed = HashMap<Long, Int>()
        connection.prepare(UNPLAYED_SQL).use { rows ->
            while (rows.step()) unplayed[rows.getLong(0)] = rows.getLong(1).toInt()
        }
        val libraries = ArrayList<LocalLibrary>()
        connection.prepare("SELECT id, name, kind, new_on_home FROM libraries ORDER BY id").use { rows ->
            while (rows.step()) {
                val id = rows.getLong(0)
                val roots = ArrayList<LibraryRoot>()
                connection.prepare("SELECT id, available FROM library_roots WHERE library_id = ? ORDER BY id").use {
                    rootsQuery ->
                    rootsQuery.bindLong(1, id)
                    while (rootsQuery.step()) {
                        roots.add(LibraryRoot(rootsQuery.getLong(0), rootsQuery.getLong(1) == 1L))
                    }
                }
                libraries.add(
                    LocalLibrary(
                        id = id,
                        name = rows.getText(1),
                        kind = libraryKindOf(rows.getText(2)),
                        newOnHome = rows.getLong(3) == 1L,
                        items = items[id] ?: 0,
                        unplayed = unplayed[id] ?: 0,
                        roots = roots,
                    )
                )
            }
        }
        return libraries
    }

    // Numbers, so they go into the text. The number of values that can be bound has a limit.
    private fun among(column: String, ids: Collection<Long>?) =
        if (ids == null) "" else "WHERE $column IN (${ids.distinct().joinToString(",")})"

    /** These items, or all of them, with one statement each for the rows, the genres and the images. */
    private fun readItems(ids: Collection<Long>? = null): List<StoredItem> {
        val theirs = among("item_id", ids)
        val genresOf = HashMap<Long, MutableList<String>>()
        connection.prepare("SELECT item_id, genre FROM item_genres $theirs ORDER BY item_id, genre").use { rows ->
            while (rows.step()) genresOf.getOrPut(rows.getLong(0), ::ArrayList).add(rows.getText(1))
        }
        val imagesOf = HashMap<Long, MutableMap<String, CardImage>>()
        connection.prepare("SELECT item_id, kind, image_key, widths, aspect, color FROM item_images $theirs ORDER BY item_id, kind").use { rows ->
            while (rows.step()) imagesOf.getOrPut(rows.getLong(0), ::LinkedHashMap)[rows.getText(1)] = CardImage(
                key = rows.getText(2),
                widths = rows.getText(3).split(',').filter { it.isNotEmpty() }.map { it.toInt() },
                aspect = nullableDouble(rows, 4),
                color = nullableText(rows, 5),
            )
        }
        val items = ArrayList<StoredItem>()
        connection.prepare("SELECT * FROM items ${among("id", ids)} ORDER BY id").use { rows ->
            while (rows.step()) {
                val id = rows.getLong(0)
                val genres = genresOf[id].orEmpty()
                val images = imagesOf[id].orEmpty()
                items.add(
                    StoredItem(
                        card = ItemCard(
                            id = id,
                            type = itemTypeOf(rows.getText(1)),
                            libraryId = rows.getLong(2),
                            rootId = nullableLong(rows, 3),
                            folder = nullableText(rows, 4),
                            title = rows.getText(5),
                            sortTitle = rows.getText(6),
                            overview = nullableText(rows, 7),
                            year = nullableInt(rows, 8),
                            date = nullableText(rows, 9),
                            runtimeMs = nullableLong(rows, 10),
                            rating = nullableDouble(rows, 11),
                            contentRating = nullableText(rows, 12),
                            genres = genres,
                            collectionId = nullableLong(rows, 13),
                            seriesId = nullableLong(rows, 14),
                            seasonId = nullableLong(rows, 15),
                            seriesTitle = nullableText(rows, 16),
                            season = nullableInt(rows, 17),
                            episode = nullableInt(rows, 18),
                            episodeOrder = nullableDouble(rows, 19),
                            episodeEnd = nullableInt(rows, 20),
                            absolute = nullableInt(rows, 21),
                            available = rows.getLong(22) == 1L,
                            images = images,
                            play = if (rows.isNull(23)) {
                                null
                            } else {
                                CardPlay(
                                    fileId = rows.getLong(23),
                                    codec = nullableText(rows, 24),
                                    profile = nullableText(rows, 25),
                                    bitDepth = nullableInt(rows, 26),
                                    hdr = nullableText(rows, 27),
                                    versions = nullableInt(rows, 28) ?: 1,
                                )
                            },
                            counts = if (rows.isNull(29) && rows.isNull(30) && rows.isNull(31)) {
                                null
                            } else {
                                CardCounts(
                                    episodes = nullableInt(rows, 29),
                                    seasons = nullableInt(rows, 30),
                                    films = nullableInt(rows, 31),
                                )
                            },
                            addedAt = rows.getLong(32),
                            seq = rows.getLong(33),
                        ),
                        genres = genres,
                        images = images,
                    )
                )
            }
        }
        return items
    }

    private fun readStates(ids: Collection<Long>? = null): List<ChangedState> {
        val states = ArrayList<ChangedState>()
        connection
            .prepare("SELECT item_id, position_ms, played, play_count, last_played_at, file_id, seq FROM item_state ${among("item_id", ids)} ORDER BY item_id")
            .use { rows ->
                while (rows.step()) {
                    states.add(
                        ChangedState(
                            itemId = rows.getLong(0),
                            positionMs = rows.getLong(1),
                            played = rows.getLong(2) == 1L,
                            playCount = rows.getLong(3).toInt(),
                            lastPlayedAt = nullableLong(rows, 4),
                            fileId = nullableLong(rows, 5),
                            seq = rows.getLong(6),
                        )
                    )
                }
            }
        return states
    }

    private fun readListings(ids: Collection<Long>? = null): List<ChangedListing> {
        val listings = ArrayList<ChangedListing>()
        connection.prepare("SELECT item_id, listed_at, seq FROM item_list ${among("item_id", ids)} ORDER BY item_id").use { rows ->
            while (rows.step()) {
                listings.add(
                    ChangedListing(
                        itemId = rows.getLong(0),
                        listedAt = nullableLong(rows, 1),
                        seq = rows.getLong(2),
                    )
                )
            }
        }
        return listings
    }

    private fun readPrefs(): List<ChangedPrefs> {
        val prefs = ArrayList<ChangedPrefs>()
        connection
            .prepare(
                "SELECT series_id, audio_lang, audio_title, audio_channels, sub_lang, sub_title, " +
                    "sub_forced, sub_mode, seq FROM series_prefs ORDER BY series_id"
            )
            .use { rows ->
                while (rows.step()) {
                    prefs.add(
                        ChangedPrefs(
                            seriesId = rows.getLong(0),
                            audioLang = nullableText(rows, 1),
                            audioTitle = nullableText(rows, 2),
                            audioChannels = nullableInt(rows, 3),
                            subLang = nullableText(rows, 4),
                            subTitle = nullableText(rows, 5),
                            subForced = nullableLong(rows, 6)?.let { it == 1L },
                            subMode = SubMode.of(rows.getText(7)),
                            seq = rows.getLong(8),
                        )
                    )
                }
            }
        return prefs
    }

    // ---- writing ----

    private fun clearDataTables() {
        for (table in DATA_TABLES) exec("DELETE FROM $table")
        exec("DELETE FROM copy_meta WHERE key = 'home_picks'")
    }

    private fun wipeForNewInstance() {
        clearDataTables()
        setMeta("completed", "0")
        setMeta("caught_up", "0")
        setMeta("library_ids", "")
        setMeta("needs_reconcile", "0")
        exec("DELETE FROM copy_meta WHERE key = 'sync_total'")
    }

    private fun ensureRowSeqNotNewer(selectSeq: SQLiteStatement, id: Long, incomingSeq: Long) {
        selectSeq.reset()
        selectSeq.bindLong(1, id)
        if (selectSeq.step() && selectSeq.getLong(0) > incomingSeq) {
            throw ApiError.InvalidResponse()
        }
    }

    private fun applyLibraries(libraries: List<ChangedLibrary>) {
        if (libraries.isEmpty()) return
        val selectSeq = connection.prepare("SELECT seq FROM libraries WHERE id = ?")
        val upsert = connection.prepare(LIBRARY_UPSERT)
        val removeRoots = connection.prepare("DELETE FROM library_roots WHERE library_id = ?")
        val addRoot = connection.prepare("INSERT INTO library_roots(id, library_id, available) VALUES(?, ?, ?)")
        try {
            for (library in libraries) {
                ensureRowSeqNotNewer(selectSeq, library.id, library.seq)
                upsert.reset()
                upsert.bindLong(1, library.id)
                upsert.bindText(2, library.name)
                upsert.bindText(3, library.kind.wire)
                upsert.bindLong(4, if (library.newOnHome) 1L else 0L)
                upsert.bindLong(5, library.seq)
                upsert.step()
                removeRoots.reset()
                removeRoots.bindLong(1, library.id)
                removeRoots.step()
                for (root in library.roots) {
                    addRoot.reset()
                    addRoot.bindLong(1, root.id)
                    addRoot.bindLong(2, library.id)
                    addRoot.bindLong(3, if (root.available) 1L else 0L)
                    addRoot.step()
                }
            }
        } finally {
            selectSeq.close()
            upsert.close()
            removeRoots.close()
            addRoot.close()
        }
    }

    private fun applyItems(items: List<ItemCard>) {
        if (items.isEmpty()) return
        val selectSeq = connection.prepare("SELECT seq FROM items WHERE id = ?")
        val upsert = connection.prepare(ITEM_UPSERT)
        val removeGenres = connection.prepare("DELETE FROM item_genres WHERE item_id = ?")
        val removeImages = connection.prepare("DELETE FROM item_images WHERE item_id = ?")
        val addGenre = connection.prepare("INSERT INTO item_genres(item_id, genre) VALUES(?, ?)")
        val addImage = connection
            .prepare("INSERT INTO item_images(item_id, kind, image_key, widths, aspect, color) VALUES(?, ?, ?, ?, ?, ?)")
        try {
            for (item in items) {
                ensureRowSeqNotNewer(selectSeq, item.id, item.seq)
                upsert.reset()
                bindItem(upsert, item)
                upsert.step()
                removeGenres.reset()
                removeGenres.bindLong(1, item.id)
                removeGenres.step()
                removeImages.reset()
                removeImages.bindLong(1, item.id)
                removeImages.step()
                for (genre in item.genres) {
                    addGenre.reset()
                    addGenre.bindLong(1, item.id)
                    addGenre.bindText(2, genre)
                    addGenre.step()
                }
                for ((kind, image) in item.images) {
                    addImage.reset()
                    addImage.bindLong(1, item.id)
                    addImage.bindText(2, kind)
                    addImage.bindText(3, image.key)
                    addImage.bindText(4, image.widths.joinToString(","))
                    if (image.aspect == null) addImage.bindNull(5) else addImage.bindDouble(5, image.aspect)
                    if (image.color == null) addImage.bindNull(6) else addImage.bindText(6, image.color)
                    addImage.step()
                }
            }
        } finally {
            selectSeq.close()
            upsert.close()
            removeGenres.close()
            removeImages.close()
            addGenre.close()
            addImage.close()
        }
    }

    private fun applyState(states: List<ChangedState>) {
        if (states.isEmpty()) return
        val selectSeq = connection.prepare("SELECT seq FROM item_state WHERE item_id = ?")
        val upsert = connection.prepare(STATE_UPSERT)
        try {
            for (state in states) {
                ensureRowSeqNotNewer(selectSeq, state.itemId, state.seq)
                upsert.reset()
                upsert.bindLong(1, state.itemId)
                upsert.bindLong(2, state.positionMs)
                upsert.bindLong(3, if (state.played) 1L else 0L)
                upsert.bindLong(4, state.playCount.toLong())
                if (state.lastPlayedAt == null) upsert.bindNull(5) else upsert.bindLong(5, state.lastPlayedAt)
                if (state.fileId == null) upsert.bindNull(6) else upsert.bindLong(6, state.fileId)
                upsert.bindLong(7, state.seq)
                upsert.step()
            }
        } finally {
            selectSeq.close()
            upsert.close()
        }
    }

    private fun applyPrefs(prefs: List<ChangedPrefs>) {
        if (prefs.isEmpty()) return
        val selectSeq = connection.prepare("SELECT seq FROM series_prefs WHERE series_id = ?")
        val upsert = connection.prepare(PREFS_UPSERT)
        val remove = connection.prepare("DELETE FROM series_prefs WHERE series_id = ?")
        try {
            for (pref in prefs) {
                ensureRowSeqNotNewer(selectSeq, pref.seriesId, pref.seq)
                if (pref.subMode == null) {
                    // A reset (7.8): the row goes, whatever its other choices say.
                    remove.reset()
                    remove.bindLong(1, pref.seriesId)
                    remove.step()
                } else {
                    upsert.reset()
                    upsert.bindLong(1, pref.seriesId)
                    if (pref.audioLang == null) upsert.bindNull(2) else upsert.bindText(2, pref.audioLang)
                    if (pref.audioTitle == null) upsert.bindNull(3) else upsert.bindText(3, pref.audioTitle)
                    if (pref.audioChannels == null) upsert.bindNull(4) else upsert.bindLong(4, pref.audioChannels.toLong())
                    if (pref.subLang == null) upsert.bindNull(5) else upsert.bindText(5, pref.subLang)
                    if (pref.subTitle == null) upsert.bindNull(6) else upsert.bindText(6, pref.subTitle)
                    if (pref.subForced == null) {
                        upsert.bindNull(7)
                    } else {
                        upsert.bindLong(7, if (pref.subForced) 1L else 0L)
                    }
                    upsert.bindText(8, pref.subMode.wire)
                    upsert.bindLong(9, pref.seq)
                    upsert.step()
                }
            }
        } finally {
            selectSeq.close()
            upsert.close()
            remove.close()
        }
    }

    private fun applyList(listings: List<ChangedListing>) {
        if (listings.isEmpty()) return
        val selectSeq = connection.prepare("SELECT seq FROM item_list WHERE item_id = ?")
        val upsert = connection.prepare(LIST_UPSERT)
        val remove = connection.prepare("DELETE FROM item_list WHERE item_id = ?")
        try {
            for (listing in listings) {
                ensureRowSeqNotNewer(selectSeq, listing.itemId, listing.seq)
                if (listing.listedAt == null) {
                    remove.reset()
                    remove.bindLong(1, listing.itemId)
                    remove.step()
                } else {
                    upsert.reset()
                    upsert.bindLong(1, listing.itemId)
                    upsert.bindLong(2, listing.listedAt)
                    upsert.bindLong(3, listing.seq)
                    upsert.step()
                }
            }
        } finally {
            selectSeq.close()
            upsert.close()
            remove.close()
        }
    }

    private fun applyDeleted(ids: List<Long>) {
        if (ids.isEmpty()) return
        // One id per binding: however long the list, it never meets SQLite's expression limit.
        for ((table, column) in DELETED_TABLES) {
            connection.prepare("DELETE FROM $table WHERE $column = ?").use { statement ->
                for (id in ids) {
                    statement.reset()
                    statement.bindLong(1, id)
                    statement.step()
                }
            }
        }
    }

    /**
     * Drops every library the person no longer may see (D99, 5), tracking the authoritative
     * `library_ids` set transactionally so unchanged pages perform no whole-copy scans, and
     * targeting actual removals by indexed `library_id = ?` lookups.
     */
    private fun dropMissingLibraries(page: ChangesPage): Boolean {
        val kept = page.libraryIds.distinct().sorted()
        val keptSet = kept.toHashSet()
        val keptEncoded = kept.joinToString(",")
        val previousEncoded = meta("library_ids")
        if (keptSet.isEmpty()) {
            val hadData = previousEncoded != "" ||
                page.items.isNotEmpty() || page.libraries.isNotEmpty() ||
                page.state.isNotEmpty() || page.list.isNotEmpty() || page.prefs.isNotEmpty()
            if (hadData) clearDataTables()
            setMeta("library_ids", "")
            return hadData
        }
        val strayOnPage = page.items.any { it.libraryId !in keptSet } || page.libraries.any { it.id !in keptSet }
        if (previousEncoded != null && previousEncoded == keptEncoded && !strayOnPage) {
            return false
        }
        val removed = LinkedHashSet<Long>()
        if (previousEncoded != null) {
            for (part in previousEncoded.split(',')) {
                val id = part.toLongOrNull() ?: continue
                if (id !in keptSet) removed.add(id)
            }
        } else {
            collectStoredLibraryIdsOutside(keptSet, removed)
        }
        if (strayOnPage) {
            for (item in page.items) if (item.libraryId !in keptSet) removed.add(item.libraryId)
            for (library in page.libraries) if (library.id !in keptSet) removed.add(library.id)
        }
        for (libraryId in removed) {
            dropLibrary(libraryId)
        }
        // A person may be known only from a library that is hidden now. Their page is asked for again.
        if (removed.isNotEmpty()) exec("DELETE FROM people")
        setMeta("library_ids", keptEncoded)
        return removed.isNotEmpty()
    }

    private fun collectStoredLibraryIdsOutside(kept: Set<Long>, out: MutableSet<Long>) {
        for (sql in listOf(
            "SELECT id FROM libraries",
            "SELECT DISTINCT library_id FROM library_roots",
            "SELECT DISTINCT library_id FROM items",
        )) {
            connection.prepare(sql).use { rows ->
                while (rows.step()) {
                    val id = rows.getLong(0)
                    if (id !in kept) out.add(id)
                }
            }
        }
    }

    private fun dropLibrary(libraryId: Long) {
        for (sql in DROP_LIBRARY_SQL) {
            connection.prepare(sql).use { statement ->
                statement.bindLong(1, libraryId)
                statement.step()
            }
        }
    }

    /**
     * Removes personal rows whose item or series never arrived by the end of a caught-up sync
     * (e.g. a library deleted while paging, which writes no individual tombstones).
     */
    private fun reconcileUnmatchedPersonalRows() {
        exec("DELETE FROM item_state WHERE NOT EXISTS (SELECT 1 FROM items WHERE items.id = item_state.item_id)")
        exec("DELETE FROM item_list WHERE NOT EXISTS (SELECT 1 FROM items WHERE items.id = item_list.item_id)")
        exec("DELETE FROM series_prefs WHERE NOT EXISTS (SELECT 1 FROM items WHERE items.id = series_prefs.series_id)")
    }

    // Bind parameters are one-based; the columns read back are zero-based.
    private fun bindItem(statement: SQLiteStatement, item: ItemCard) {
        statement.bindLong(1, item.id)
        statement.bindText(2, item.type.wire)
        statement.bindLong(3, item.libraryId)
        if (item.rootId == null) statement.bindNull(4) else statement.bindLong(4, item.rootId)
        if (item.folder == null) statement.bindNull(5) else statement.bindText(5, item.folder)
        statement.bindText(6, item.title)
        statement.bindText(7, item.sortTitle)
        if (item.overview == null) statement.bindNull(8) else statement.bindText(8, item.overview)
        if (item.year == null) statement.bindNull(9) else statement.bindLong(9, item.year.toLong())
        if (item.date == null) statement.bindNull(10) else statement.bindText(10, item.date)
        if (item.runtimeMs == null) statement.bindNull(11) else statement.bindLong(11, item.runtimeMs)
        if (item.rating == null) statement.bindNull(12) else statement.bindDouble(12, item.rating)
        if (item.contentRating == null) statement.bindNull(13) else statement.bindText(13, item.contentRating)
        if (item.collectionId == null) statement.bindNull(14) else statement.bindLong(14, item.collectionId)
        if (item.seriesId == null) statement.bindNull(15) else statement.bindLong(15, item.seriesId)
        if (item.seasonId == null) statement.bindNull(16) else statement.bindLong(16, item.seasonId)
        if (item.seriesTitle == null) statement.bindNull(17) else statement.bindText(17, item.seriesTitle)
        if (item.season == null) statement.bindNull(18) else statement.bindLong(18, item.season.toLong())
        if (item.episode == null) statement.bindNull(19) else statement.bindLong(19, item.episode.toLong())
        if (item.episodeOrder == null) statement.bindNull(20) else statement.bindDouble(20, item.episodeOrder)
        if (item.episodeEnd == null) statement.bindNull(21) else statement.bindLong(21, item.episodeEnd.toLong())
        if (item.absolute == null) statement.bindNull(22) else statement.bindLong(22, item.absolute.toLong())
        statement.bindLong(23, if (item.available) 1L else 0L)
        if (item.play == null) {
            for (column in 24..29) statement.bindNull(column)
        } else {
            statement.bindLong(24, item.play.fileId)
            if (item.play.codec == null) statement.bindNull(25) else statement.bindText(25, item.play.codec)
            if (item.play.profile == null) statement.bindNull(26) else statement.bindText(26, item.play.profile)
            if (item.play.bitDepth == null) statement.bindNull(27) else statement.bindLong(27, item.play.bitDepth.toLong())
            if (item.play.hdr == null) statement.bindNull(28) else statement.bindText(28, item.play.hdr)
            statement.bindLong(29, item.play.versions.toLong())
        }
        if (item.counts == null) {
            for (column in 30..32) statement.bindNull(column)
        } else {
            if (item.counts.episodes == null) statement.bindNull(30) else statement.bindLong(30, item.counts.episodes.toLong())
            if (item.counts.seasons == null) statement.bindNull(31) else statement.bindLong(31, item.counts.seasons.toLong())
            if (item.counts.films == null) statement.bindNull(32) else statement.bindLong(32, item.counts.films.toLong())
        }
        statement.bindLong(33, item.addedAt)
        statement.bindLong(34, item.seq)
    }

    // ---- helpers ----

    private fun <T> inTransaction(block: () -> T): T {
        exec("BEGIN IMMEDIATE")
        try {
            val result = block()
            exec("COMMIT")
            return result
        } catch (failure: Throwable) {
            // The page is not applied in part: back out, whatever went wrong.
            try {
                exec("ROLLBACK")
            } catch (_: Throwable) {
                // The transaction may already be gone; the next one opens cleanly.
            }
            throw failure
        }
    }

    private fun exec(sql: String) {
        connection.prepare(sql).use { it.step() }
    }

    private fun queryLong(sql: String): Long? =
        connection.prepare(sql).use { if (it.step()) it.getLong(0) else null }

    private fun meta(key: String): String? =
        connection.prepare("SELECT value FROM copy_meta WHERE key = ?").use { statement ->
            statement.bindText(1, key)
            if (statement.step() && !statement.isNull(0)) statement.getText(0) else null
        }

    private fun setMeta(key: String, value: String) {
        connection
            .prepare("INSERT INTO copy_meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value")
            .use { statement ->
                statement.bindText(1, key)
                statement.bindText(2, value)
                statement.step()
            }
    }

    private companion object {
        const val SCHEMA_VERSION = "1"

        val ALL_TABLES = listOf(
            "copy_meta", "libraries", "library_roots", "items", "item_genres", "item_images",
            "item_state", "item_list", "series_prefs", "item_details", "version_choice", "people",
        )
        // What is kept by id goes with the rest: another epoch may give an id to something else (5).
        val DATA_TABLES = ALL_TABLES - "copy_meta"

        // What this TV fetched or was told beside the feed. Nothing here is the feed's to compare.
        val KEPT_SCHEMA = listOf(
            "CREATE TABLE IF NOT EXISTS item_details(item_id INTEGER PRIMARY KEY, seq INTEGER NOT NULL, body TEXT NOT NULL)",
            "CREATE TABLE IF NOT EXISTS version_choice(item_id INTEGER PRIMARY KEY, file_id INTEGER NOT NULL)",
            "CREATE TABLE IF NOT EXISTS people(person_id INTEGER PRIMARY KEY, body TEXT NOT NULL)",
            "CREATE INDEX IF NOT EXISTS items_collection ON items(collection_id) WHERE collection_id IS NOT NULL",
            // Home asks for each type. With the date alone SQLite reads every film of the library instead.
            "CREATE INDEX IF NOT EXISTS items_added ON items(type, added_at)",
        )

        val SCHEMA = listOf(
            "CREATE TABLE IF NOT EXISTS copy_meta(key TEXT PRIMARY KEY, value TEXT NOT NULL) WITHOUT ROWID",
            """CREATE TABLE IF NOT EXISTS libraries(
                id INTEGER PRIMARY KEY, name TEXT NOT NULL, kind TEXT NOT NULL,
                new_on_home INTEGER NOT NULL, seq INTEGER NOT NULL)""",
            "CREATE TABLE IF NOT EXISTS library_roots(id INTEGER PRIMARY KEY, library_id INTEGER NOT NULL, available INTEGER NOT NULL)",
            "CREATE INDEX IF NOT EXISTS library_roots_library ON library_roots(library_id, id)",
            """CREATE TABLE IF NOT EXISTS items(
                id INTEGER PRIMARY KEY, type TEXT NOT NULL, library_id INTEGER NOT NULL, root_id INTEGER,
                folder TEXT, title TEXT NOT NULL, sort_title TEXT NOT NULL, overview TEXT, year INTEGER, date TEXT,
                runtime_ms INTEGER, rating REAL, content_rating TEXT, collection_id INTEGER, series_id INTEGER,
                season_id INTEGER, series_title TEXT, season INTEGER, episode INTEGER, episode_order REAL,
                episode_end INTEGER, absolute_number INTEGER, available INTEGER NOT NULL, play_file_id INTEGER,
                play_codec TEXT, play_profile TEXT, play_bit_depth INTEGER, play_hdr TEXT, play_versions INTEGER,
                counts_episodes INTEGER, counts_seasons INTEGER, counts_films INTEGER, added_at INTEGER NOT NULL,
                seq INTEGER NOT NULL)""",
            "CREATE INDEX IF NOT EXISTS items_library_type_sort ON items(library_id, type, sort_title, id)",
            "CREATE INDEX IF NOT EXISTS items_series ON items(series_id, type, season, episode)",
            "CREATE INDEX IF NOT EXISTS items_season ON items(season_id)",
            "CREATE TABLE IF NOT EXISTS item_genres(item_id INTEGER NOT NULL, genre TEXT NOT NULL, PRIMARY KEY (item_id, genre)) WITHOUT ROWID",
            "CREATE TABLE IF NOT EXISTS item_images(item_id INTEGER NOT NULL, kind TEXT NOT NULL, image_key TEXT NOT NULL, widths TEXT NOT NULL, aspect REAL, color TEXT, PRIMARY KEY (item_id, kind)) WITHOUT ROWID",
            "CREATE TABLE IF NOT EXISTS item_state(item_id INTEGER PRIMARY KEY, position_ms INTEGER NOT NULL, played INTEGER NOT NULL, play_count INTEGER NOT NULL, last_played_at INTEGER, file_id INTEGER, seq INTEGER NOT NULL)",
            "CREATE TABLE IF NOT EXISTS item_list(item_id INTEGER PRIMARY KEY, listed_at INTEGER NOT NULL, seq INTEGER NOT NULL)",
            "CREATE TABLE IF NOT EXISTS series_prefs(series_id INTEGER PRIMARY KEY, audio_lang TEXT, audio_title TEXT, audio_channels INTEGER, sub_lang TEXT, sub_title TEXT, sub_forced INTEGER, sub_mode TEXT NOT NULL, seq INTEGER NOT NULL)",
        )

        // One MB of page cache keeps a TV stick comfortable; WAL keeps a sync's writes quick.
        val PRAGMAS = listOf(
            "PRAGMA journal_mode = WAL",
            "PRAGMA synchronous = NORMAL",
            "PRAGMA busy_timeout = 5000",
            "PRAGMA cache_size = -1000",
        )

        // What an id in `deleted` takes with it: the item and every row that hangs off it (5).
        val DELETED_TABLES = listOf(
            "items" to "id",
            "item_genres" to "item_id",
            "item_images" to "item_id",
            "item_state" to "item_id",
            "item_list" to "item_id",
            "series_prefs" to "series_id",
            "item_details" to "item_id",
            "version_choice" to "item_id",
        )

        // Indexed removal for one dropped library id (items_library_type_sort and PK lookups).
        val DROP_LIBRARY_SQL = listOf(
            "DELETE FROM item_genres WHERE item_id IN (SELECT id FROM items WHERE library_id = ?)",
            "DELETE FROM item_images WHERE item_id IN (SELECT id FROM items WHERE library_id = ?)",
            "DELETE FROM item_state WHERE item_id IN (SELECT id FROM items WHERE library_id = ?)",
            "DELETE FROM item_list WHERE item_id IN (SELECT id FROM items WHERE library_id = ?)",
            "DELETE FROM series_prefs WHERE series_id IN (SELECT id FROM items WHERE library_id = ?)",
            "DELETE FROM item_details WHERE item_id IN (SELECT id FROM items WHERE library_id = ?)",
            "DELETE FROM version_choice WHERE item_id IN (SELECT id FROM items WHERE library_id = ?)",
            "DELETE FROM items WHERE library_id = ?",
            "DELETE FROM library_roots WHERE library_id = ?",
            "DELETE FROM libraries WHERE id = ?",
        )

        val LIBRARY_UPSERT = """
            INSERT INTO libraries(id, name, kind, new_on_home, seq) VALUES(?, ?, ?, ?, ?)
            ON CONFLICT(id) DO UPDATE SET name = excluded.name, kind = excluded.kind,
              new_on_home = excluded.new_on_home, seq = excluded.seq
        """.trimIndent()

        val ITEM_UPSERT = """
            INSERT INTO items(id, type, library_id, root_id, folder, title, sort_title, overview, year, date,
              runtime_ms, rating, content_rating, collection_id, series_id, season_id, series_title, season,
              episode, episode_order, episode_end, absolute_number, available, play_file_id, play_codec,
              play_profile, play_bit_depth, play_hdr, play_versions, counts_episodes, counts_seasons,
              counts_films, added_at, seq)
            VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
            ON CONFLICT(id) DO UPDATE SET
              type = excluded.type, library_id = excluded.library_id, root_id = excluded.root_id,
              folder = excluded.folder, title = excluded.title, sort_title = excluded.sort_title,
              overview = excluded.overview, year = excluded.year, date = excluded.date,
              runtime_ms = excluded.runtime_ms, rating = excluded.rating,
              content_rating = excluded.content_rating, collection_id = excluded.collection_id,
              series_id = excluded.series_id, season_id = excluded.season_id,
              series_title = excluded.series_title, season = excluded.season, episode = excluded.episode,
              episode_order = excluded.episode_order, episode_end = excluded.episode_end,
              absolute_number = excluded.absolute_number, available = excluded.available,
              play_file_id = excluded.play_file_id, play_codec = excluded.play_codec,
              play_profile = excluded.play_profile, play_bit_depth = excluded.play_bit_depth,
              play_hdr = excluded.play_hdr, play_versions = excluded.play_versions,
              counts_episodes = excluded.counts_episodes, counts_seasons = excluded.counts_seasons,
              counts_films = excluded.counts_films, added_at = excluded.added_at, seq = excluded.seq
        """.trimIndent()

        val STATE_UPSERT = """
            INSERT INTO item_state(item_id, position_ms, played, play_count, last_played_at, file_id, seq)
            VALUES(?, ?, ?, ?, ?, ?, ?)
            ON CONFLICT(item_id) DO UPDATE SET position_ms = excluded.position_ms, played = excluded.played,
              play_count = excluded.play_count, last_played_at = excluded.last_played_at,
              file_id = excluded.file_id, seq = excluded.seq
        """.trimIndent()

        val LIST_UPSERT = """
            INSERT INTO item_list(item_id, listed_at, seq) VALUES(?, ?, ?)
            ON CONFLICT(item_id) DO UPDATE SET listed_at = excluded.listed_at, seq = excluded.seq
        """.trimIndent()

        val PREFS_UPSERT = """
            INSERT INTO series_prefs(series_id, audio_lang, audio_title, audio_channels, sub_lang, sub_title,
              sub_forced, sub_mode, seq) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
            ON CONFLICT(series_id) DO UPDATE SET audio_lang = excluded.audio_lang,
              audio_title = excluded.audio_title, audio_channels = excluded.audio_channels,
              sub_lang = excluded.sub_lang, sub_title = excluded.sub_title,
              sub_forced = excluded.sub_forced, sub_mode = excluded.sub_mode, seq = excluded.seq
        """.trimIndent()

        // A series counts as unplayed while it holds a numbered episode outside the specials
        // that is not played (4.1, D51).
        val UNPLAYED_SQL = """
            SELECT i.library_id, COUNT(*) FROM items i
            WHERE $UNPLAYED
            GROUP BY i.library_id
        """.trimIndent()
    }
}

// For each series, the episode after the one that was last seen to its end, and when that was.
private const val NEXT_UP = """WITH last_played AS (
    SELECT e.series_id, e.season AS s, e.episode AS n, us.last_played_at AS t,
        ROW_NUMBER() OVER (PARTITION BY e.series_id ORDER BY
            us.last_played_at DESC, e.season DESC, e.episode DESC) AS r
    FROM item_state us JOIN items e ON e.id = us.item_id
    WHERE us.played = 1 AND e.type = 'episode' AND e.season > 0
        AND e.episode IS NOT NULL
), after(id, t) AS (
    SELECT (SELECT c.id FROM items c WHERE c.series_id = lp.series_id
        AND c.type = 'episode' AND c.season > 0 AND c.episode IS NOT NULL
        AND (c.season, c.episode) > (lp.s, lp.n)
        AND NOT EXISTS (SELECT 1 FROM item_state u
            WHERE u.item_id = c.id AND u.played = 1)
        ORDER BY c.season, c.episode, COALESCE(c.absolute_number, 0), c.id
        LIMIT 1), lp.t FROM last_played lp WHERE lp.r = 1
), nx(id, t) AS (
    SELECT id, t FROM after WHERE id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM item_state u WHERE u.item_id = after.id AND u.position_ms > 0
    )
)"""
