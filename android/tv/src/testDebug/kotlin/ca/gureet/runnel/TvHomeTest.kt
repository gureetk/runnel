// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.content.ContentProvider
import android.content.ContentUris
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.database.MatrixCursor
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.media.tv.TvContract
import android.media.tv.TvContract.WatchNextPrograms
import android.net.Uri
import androidx.test.platform.app.InstrumentationRegistry
import ca.gureet.runnel.core.*
import java.io.FileNotFoundException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import org.junit.After
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowContentResolver

/** Runnel's part of the Watch Next row, over a stand-in for Android's own table of it. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class TvHomeTest {
    private val context: Context = InstrumentationRegistry.getInstrumentation().targetContext
    private val table = Table()
    private val drawn = mutableListOf<String>()
    private val row = WatchNextRow(context) { _, image ->
        drawn += image.key
        Bitmap.createBitmap(64, 36, Bitmap.Config.ARGB_8888)
    }
    private val home = home(1)
    private val backdrop = CardImage("a".repeat(32), listOf(640))
    private val film = entry(ItemCard(7, ItemType.MOVIE, 1, title = "Amber", seq = 1, runtimeMs = 1_200_000), 600_000, 50)
    private val episode = entry(ItemCard(9, ItemType.EPISODE, 2, title = "The Quiet Morning", seq = 1, seriesId = 8, seriesTitle = "Harbor",
        season = 1, episode = 5), 0, 40)

    private fun home(person: Long) = Home(User(person, "Iris", false), emptyList(), "TV",
        Destination("Juniper", "http://192.0.2.10:8080", "1", "alpha"), emptyList())
    private fun entry(card: ItemCard, position: Long, at: Long) =
        WatchNext(HomeCard(card, ChangedState(card.id, position, false, 0, at, null, 1)), backdrop, at)
    private fun show(vararg entries: WatchNext, on: Home = home) = runBlocking { row.show(on, entries.toList(), row.cleared) }

    /** Keeps what the app writes, and lets it ask for what Android's own lets it ask for. */
    internal class Table : ContentProvider() {
        val rows = sortedMapOf<Long, ContentValues>()
        var writes = 0
        var away = false
        override fun onCreate() = true
        override fun getType(uri: Uri) = null
        override fun query(uri: Uri, projection: Array<String>?, selection: String?, args: Array<String>?, order: String?) =
            MatrixCursor(projection!!).apply {
                if (away) throw SecurityException("No such row here")
                require(selection == null)
                for ((id, values) in rows) addRow(projection.map { if (it == WatchNextPrograms._ID) id else values[it] })
            }
        override fun insert(uri: Uri, values: ContentValues?): Uri {
            val id = ++writes + 100L
            rows[id] = ContentValues(values).apply { put(WatchNextPrograms.COLUMN_BROWSABLE, 1) }
            return ContentUris.withAppendedId(uri, id)
        }
        override fun update(uri: Uri, values: ContentValues?, selection: String?, args: Array<String>?): Int {
            writes++
            rows.getValue(ContentUris.parseId(uri)).putAll(values!!)
            return 1
        }
        override fun delete(uri: Uri, selection: String?, args: Array<String>?): Int {
            writes++
            return if (rows.remove(ContentUris.parseId(uri)) == null) 0 else 1
        }
        fun titles() = rows.values.map { it.getAsString(WatchNextPrograms.COLUMN_EPISODE_TITLE) ?: it.getAsString(WatchNextPrograms.COLUMN_TITLE) }
    }

    init {
        ShadowContentResolver.registerProviderInternal(TvContract.AUTHORITY, table)
    }

    @After
    fun clear() = runBlocking { WatchNextRow.clear(context) }

    @Test
    fun anEntrySaysWhatTheRowDrawsAndWhatItOpens() {
        show(film, episode)
        val (first, second) = table.rows.values.toList()
        fun ContentValues.says(vararg columns: String) = columns.map { get(it) }
        val told = arrayOf(WatchNextPrograms.COLUMN_TYPE, WatchNextPrograms.COLUMN_WATCH_NEXT_TYPE, WatchNextPrograms.COLUMN_TITLE,
            WatchNextPrograms.COLUMN_EPISODE_TITLE, WatchNextPrograms.COLUMN_SEASON_DISPLAY_NUMBER, WatchNextPrograms.COLUMN_EPISODE_DISPLAY_NUMBER,
            WatchNextPrograms.COLUMN_LAST_PLAYBACK_POSITION_MILLIS, WatchNextPrograms.COLUMN_DURATION_MILLIS,
            WatchNextPrograms.COLUMN_LAST_ENGAGEMENT_TIME_UTC_MILLIS)
        assertEquals(listOf(WatchNextPrograms.TYPE_MOVIE, WatchNextPrograms.WATCH_NEXT_TYPE_CONTINUE, "Amber", null, null, null,
            600_000L, 1_200_000L, 50L), first.says(*told))
        assertEquals(listOf(WatchNextPrograms.TYPE_TV_EPISODE, WatchNextPrograms.WATCH_NEXT_TYPE_NEXT, "Harbor", "The Quiet Morning", "1", "5",
            0L, null, 40L), second.says(*told))
        val intent = Intent.parseUri(first.getAsString(WatchNextPrograms.COLUMN_INTENT_URI), Intent.URI_INTENT_SCHEME)
        assertEquals(Link("alpha", 1, 7), WatchNextRow.linkIn(context, intent))
        assertEquals(MainActivity::class.java.name, intent.component?.className)
        // Android 13 and later let another app start only what the manifest declares.
        val found = context.packageManager.queryIntentActivities(Intent(intent).setComponent(null).setPackage(context.packageName), 0)
        assertEquals(listOf(MainActivity::class.java.name), found.map { it.activityInfo.name })
        // The list of recent apps sends it again, long after. And any app can send one of its own.
        assertNull(WatchNextRow.linkIn(context, Intent(intent).addFlags(Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY)))
        assertNull(WatchNextRow.linkIn(context, Link("alpha", 1, 7).intent(context, "a guess")))
    }

    @Test
    fun theLauncherReadsThePictureFromTheAppAndNothingElse() {
        show(film)
        val uri = Uri.parse(table.rows.values.single().getAsString(WatchNextPrograms.COLUMN_POSTER_ART_URI))
        val pictures = Robolectric.setupContentProvider(Pictures::class.java, uri.authority!!)
        assertEquals(64, pictures.openFile(uri, "r").use { BitmapFactory.decodeFileDescriptor(it.fileDescriptor).width })
        val salt = uri.lastPathSegment!!
        for (name in listOf("a".repeat(32) + ".jpg", "../shared_prefs/tv-home.xml", "..", "part", ""))
            assertThrows(name, FileNotFoundException::class.java) { pictures.openFile(uri.buildUpon().path("").appendPath(name).build(), "r") }
        assertThrows(FileNotFoundException::class.java) { pictures.openFile(uri, "w") }
        // It is gone with the last entry that shows it.
        show(film, episode)
        assertEquals("one picture for both", 1, drawn.size)
        show()
        assertThrows(salt, FileNotFoundException::class.java) { pictures.openFile(uri, "r") }
    }

    @Test
    fun onlyWhatChangedIsWritten() {
        show(film, episode)
        val ids = table.rows.keys.toList()
        show(film, episode)
        assertEquals(2, table.writes)
        show(film.copy(card = film.card.copy(state = film.card.state!!.copy(positionMs = 700_000)), at = 60), episode)
        assertEquals(3, table.writes)
        assertEquals(ids, table.rows.keys.toList())
        assertEquals(700_000L, table.rows.getValue(ids[0]).get(WatchNextPrograms.COLUMN_LAST_PLAYBACK_POSITION_MILLIS))
        show(episode)
        assertEquals(listOf("The Quiet Morning"), table.titles())
        // Another person's entries take the place of these.
        show(film, on = home(2))
        assertEquals(listOf("Amber"), table.titles())
        assertEquals("alpha/2/7", table.rows.values.single().get(WatchNextPrograms.COLUMN_INTERNAL_PROVIDER_ID))
    }

    @Test
    fun whatThePersonTookOutComesBackOnlyOnceTheyWatchMoreOfIt() {
        show(film, episode)
        val (first, second) = table.rows.keys.toList()
        // Android hides one, and tells the app of it, or does not.
        table.rows.getValue(first).put(WatchNextPrograms.COLUMN_BROWSABLE, 0)
        val told = Intent(TvContract.ACTION_WATCH_NEXT_PROGRAM_BROWSABLE_DISABLED).putExtra(TvContract.EXTRA_WATCH_NEXT_PROGRAM_ID, first)
        runBlocking { WatchNextRow.remove(context, told.getLongExtra(TvContract.EXTRA_WATCH_NEXT_PROGRAM_ID, -1)) }
        assertEquals(listOf("The Quiet Morning"), table.titles())
        table.rows.getValue(second).put(WatchNextPrograms.COLUMN_BROWSABLE, 0)
        show(film, episode)
        assertEquals(emptyList<String>(), table.titles())
        show(film, episode)
        assertEquals(emptyList<String>(), table.titles())
        // Somebody else signing out does not bring them back either.
        runBlocking { WatchNextRow.clear(context, 2) }
        show(film, episode)
        assertEquals(emptyList<String>(), table.titles())
        // Nor does a copy that is fetched again.
        runBlocking { WatchNextRow.clear(context, 1) }
        show(film, episode)
        assertEquals(emptyList<String>(), table.titles())
        show(film.copy(at = 90), episode)
        assertEquals(listOf("Amber"), table.titles())
        show(film.copy(at = 90), entry(episode.card.card.copy(id = 10, title = "High Water"), 0, 95))
        assertEquals(listOf("Amber", "High Water"), table.titles())
    }

    @Test
    fun whatWasOnItsWayWhenSomeoneSignedOutIsNotShown() = runBlocking {
        show(film)
        WatchNextRow.clear(context, 2)
        assertEquals("another person's sign-out leaves it", listOf("Amber"), table.titles())
        val began = CompletableDeferred<Unit>()
        val goOn = CompletableDeferred<Unit>()
        val slow = WatchNextRow(context) { _, _ ->
            began.complete(Unit)
            goOn.await()
            null
        }
        val showing = launch { slow.show(home, listOf(film.copy(image = CardImage("b".repeat(32), listOf(640)))), slow.cleared) }
        began.await()
        // It does not wait for the picture.
        WatchNextRow.clear(context, 1)
        goOn.complete(Unit)
        showing.join()
        assertEquals(emptyList<String>(), table.titles())
        assertFalse(context.filesDir.resolve("tv-home").exists())
    }

    @Test
    fun whatIsLeftOfSomeoneWhoIsNotSignedInGoesAtTheNextStart() = runBlocking {
        show(film, episode)
        row.only("alpha", listOf(1, 2))
        assertEquals(2, table.rows.size)
        for ((server, people) in listOf("alpha" to listOf(2L), "beta" to listOf(1L), null to emptyList())) {
            show(film)
            row.only(server, people)
            assertEquals(emptyList<String>(), table.titles())
        }
    }

    @Test
    fun aTvWithoutTheRowIsLeftAlone() = runBlocking {
        table.away = true
        show(film)
        WatchNextRow.remove(context, 1)
        WatchNextRow.clear(context)
        assertEquals(0, table.writes)
        ShadowContentResolver.reset()
        show(film)
    }

    @Test
    fun aLinkNamesAServerAPersonAndAnItem() {
        fun of(uri: String, action: String = Intent.ACTION_VIEW) = Link.of(Intent(action, Uri.parse("$uri?key=k")), "k")
        assertEquals(Link("alpha", 1, 7), of("runnel://play/alpha/1/7"))
        for (bad in listOf("runnel://play/alpha/1", "runnel://play/alpha/1/x", "runnel://play/alpha//7", "runnel://other/alpha/1/7",
            "https://play/alpha/1/7", "runnel:play")) assertNull(bad, of(bad))
        assertNull(of("runnel://play/alpha/1/7", Intent.ACTION_MAIN))
        assertNull(Link.of(Intent(Intent.ACTION_VIEW, Uri.parse("runnel://play/alpha/1/7")), "k"))
        assertNull(Link.of(Intent(Intent.ACTION_MAIN), "k"))
        assertNull(Link.of(null, "k"))
    }
}
