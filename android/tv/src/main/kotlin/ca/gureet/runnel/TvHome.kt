// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.content.BroadcastReceiver
import android.content.ContentProvider
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.content.SharedPreferences
import android.graphics.Bitmap
import android.media.tv.TvContract
import android.media.tv.TvContract.WatchNextPrograms
import android.net.Uri
import android.os.ParcelFileDescriptor
import ca.gureet.runnel.core.CardImage
import ca.gureet.runnel.core.ItemType
import ca.gureet.runnel.core.WatchNext
import coil3.request.ImageRequest
import coil3.request.SuccessResult
import coil3.request.allowHardware
import coil3.toBitmap
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileNotFoundException
import java.util.UUID
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext

/** What an entry of the TV's own home screen opens: an item, for the person whose place it is. */
internal data class Link(val server: String, val person: Long, val item: Long) {
    val id get() = "$server/$person/$item"

    /** Any app can start the activity, so the link proves with [key] that it is from the row. It names this app, so that no other is asked. */
    fun intent(context: Context, key: String): Intent = Intent(Intent.ACTION_VIEW, Uri.Builder().scheme("runnel").authority("play")
        .appendPath(server).appendPath("$person").appendPath("$item").appendQueryParameter("key", key).build())
        .setClass(context, MainActivity::class.java)

    companion object {
        fun of(intent: Intent?, key: String): Link? {
            val uri = intent?.data?.takeIf { intent.action == Intent.ACTION_VIEW && it.scheme == "runnel" && it.authority == "play" &&
                it.getQueryParameter("key") == key }
            val (server, person, item) = uri?.pathSegments?.takeIf { it.size == 3 } ?: return null
            return Link(server, person.toLongOrNull() ?: return null, item.toLongOrNull() ?: return null)
        }
    }
}

/** The system's Continue watching row, as far as it is this app's (TV2). */
internal interface TvHome {
    /** Counts the times that something was cleared. */
    val cleared: Int get() = 0

    /** Shows these and nothing else of Runnel, unless something was [cleared] since they were read. */
    suspend fun show(home: Home, entries: List<WatchNext>, cleared: Int) = Unit

    /** Takes out what is of anyone but these [people] of the [server]. */
    suspend fun only(server: String?, people: List<Long>) = Unit
}

/**
 * Android's table of the row holds the truth of what is in it. An entry that has not changed is
 * left alone. One that the person took out stays out, until they watch something more of it.
 */
internal class WatchNextRow(private val context: Context,
    private val picture: suspend (Home, CardImage) -> Bitmap? = { home, image -> artwork(context, home, image) }) : TvHome {
    companion object {
        // One process, one row. Whoever holds it asks nothing of the sign-ins, whose own lock can be held by a sign-out.
        private val lock = Mutex()
        @Volatile private var clears = 0
        private val COLUMNS = arrayOf(WatchNextPrograms._ID, WatchNextPrograms.COLUMN_INTERNAL_PROVIDER_ID,
            WatchNextPrograms.COLUMN_LAST_ENGAGEMENT_TIME_UTC_MILLIS, WatchNextPrograms.COLUMN_BROWSABLE,
            WatchNextPrograms.COLUMN_INTERNAL_PROVIDER_FLAG1)
        private const val REMOVED = "removed"

        private fun store(context: Context) = context.getSharedPreferences("tv-home", Context.MODE_PRIVATE)

        /** What an entry opens. The list of recent apps sends again what the app was once started with, and that is no longer an ask. */
        fun linkIn(context: Context, intent: Intent?): Link? =
            if (intent == null || intent.flags and Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY != 0) null else Link.of(intent, secret(context))

        // Nobody but the system is told of it: it is in the links and in the names of the pictures.
        private fun secret(context: Context): String = synchronized(lock) {
            val store = store(context)
            store.getString("secret", null) ?: UUID.randomUUID().toString().also { store.edit().putString("secret", it).apply() }
        }

        /** Nobody is to read here what someone watched whose copy is gone. Without a [person] it is everyone's. */
        suspend fun clear(context: Context, person: Long? = null) = withContext(Dispatchers.IO) {
            lock.withLock {
                clears++
                val rows = quietly { rows(context) }.orEmpty().filter { person == null || it.entry.split('/').getOrNull(1) == "$person" }
                for (row in rows) quietly { context.contentResolver.delete(row.uri, null, null) }
                if (rows.isNotEmpty() || person == null) pictures(context).deleteRecursively()
                if (person == null) store(context).edit().clear().apply()
            }
        }

        /** The person took an entry out of the row, and Android leaves the rest of it to the app. */
        suspend fun remove(context: Context, program: Long) = withContext(Dispatchers.IO) {
            lock.withLock {
                quietly { rows(context) }?.find { it.id == program }?.let { row ->
                    store(context).keepOut(row)
                    quietly { context.contentResolver.delete(row.uri, null, null) }
                }
            }
        }

        // An app sees its own entries alone, and may not ask for a part of them.
        private fun rows(context: Context) =
            context.contentResolver.query(WatchNextPrograms.CONTENT_URI, COLUMNS, null, null, null)?.use { c ->
                buildList { while (c.moveToNext()) add(Row(c.getLong(0), c.getString(1).orEmpty(), c.getLong(2), c.getInt(3) != 0, c.getInt(4))) }
            }

        private fun SharedPreferences.removed() = getString(REMOVED, null).orEmpty().split(' ').filter { it.isNotEmpty() }

        private fun SharedPreferences.keepOut(row: Row) =
            edit().putString(REMOVED, (removed() + "${row.entry}@${row.at}").distinct().takeLast(50).joinToString(" ")).apply()

        // Some TVs have no such row, and some refuse. Runnel works without it.
        private inline fun <T> quietly(work: () -> T): T? = try {
            work()
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            null
        }
    }

    /** [entry] names what it is of, and [says] sums up the rest of it. */
    private class Row(val id: Long, val entry: String, val at: Long, val shown: Boolean, val says: Int) {
        val uri: Uri get() = TvContract.buildWatchNextProgramUri(id)
    }

    override val cleared get() = clears

    // A sign-out clears the row with the copy. This is for what that missed, as when the app's data was cleared from outside.
    override suspend fun only(server: String?, people: List<Long>) = withContext(Dispatchers.IO) {
        lock.withLock {
            val theirs = people.map { "$server/$it/" }
            fun gone(entry: String) = theirs.none(entry::startsWith)
            for (row in quietly { rows(context) }.orEmpty()) if (gone(row.entry)) quietly { context.contentResolver.delete(row.uri, null, null) }
            val store = store(context)
            val out = store.removed()
            if (out.any(::gone)) store.edit().putString(REMOVED, out.filterNot(::gone).joinToString(" ")).apply()
        }
    }

    override suspend fun show(home: Home, entries: List<WatchNext>, cleared: Int) = withContext(Dispatchers.IO) {
        // A server that is away can take its time over these.
        val drawn = coroutineScope {
            entries.mapNotNull { it.image }.distinct().filter { fileOf(it)?.exists() == false }
                .map { image -> async { quietly { picture(home, image) }?.let { image to jpeg(it) } } }.awaitAll().filterNotNull().toMap()
        }
        lock.withLock { if (clears == cleared) quietly { write(home, entries, drawn) } }
        Unit
    }

    private fun write(home: Home, entries: List<WatchNext>, drawn: Map<CardImage, ByteArray>) {
        val resolver = context.contentResolver
        val store = store(context)
        val rows = rows(context) ?: return
        for (row in rows) if (!row.shown) store.keepOut(row)
        val out = store.removed().toSet()
        val wanted = entries.associateBy { Link(home.server.id, home.person.id, it.card.card.id).id }.filter { (id, entry) -> "$id@${entry.at}" !in out }
        val kept = rows.filter { it.shown && it.entry in wanted }.associateBy { it.entry }
        for (row in rows) if (kept[row.entry] !== row) resolver.delete(row.uri, null, null)
        for ((id, entry) in wanted) {
            val art = entry.image?.let { image ->
                fileOf(image)?.also { file ->
                    val bytes = drawn[image]
                    if (!file.exists() && bytes != null) {
                        file.parentFile?.mkdirs()
                        file.resolveSibling("part").apply { writeBytes(bytes) }.renameTo(file)
                    }
                }?.takeIf { it.exists() }
            }
            val values = values(home, entry, art?.let(::uriOf))
            val says = values.keySet().sorted().map(values::get).hashCode()
            values.put(WatchNextPrograms.COLUMN_INTERNAL_PROVIDER_FLAG1, says)
            val row = kept[id]
            if (row == null) resolver.insert(WatchNextPrograms.CONTENT_URI, values)
            else if (row.says != says) resolver.update(row.uri, values, null, null)
        }
        val named = wanted.values.mapNotNull { entry -> entry.image?.let { fileOf(it)?.name } }
        pictures(context).listFiles().orEmpty().filter { it.name !in named }.forEach { it.delete() }
    }

    private fun values(home: Home, entry: WatchNext, art: Uri?) = ContentValues().apply {
        val card = entry.card.card
        val position = entry.card.state?.positionMs ?: 0
        val episode = card.type == ItemType.EPISODE
        val link = Link(home.server.id, home.person.id, card.id)
        put(WatchNextPrograms.COLUMN_INTERNAL_PROVIDER_ID, link.id)
        put(WatchNextPrograms.COLUMN_TYPE, if (episode) WatchNextPrograms.TYPE_TV_EPISODE else WatchNextPrograms.TYPE_MOVIE)
        put(WatchNextPrograms.COLUMN_WATCH_NEXT_TYPE,
            if (position > 0) WatchNextPrograms.WATCH_NEXT_TYPE_CONTINUE else WatchNextPrograms.WATCH_NEXT_TYPE_NEXT)
        put(WatchNextPrograms.COLUMN_LAST_ENGAGEMENT_TIME_UTC_MILLIS, entry.at)
        put(WatchNextPrograms.COLUMN_TITLE, card.seriesTitle?.takeIf { episode } ?: card.title)
        // The system draws "S1 E5" from the numbers, with the title beside it.
        put(WatchNextPrograms.COLUMN_EPISODE_TITLE, card.title.takeIf { episode })
        put(WatchNextPrograms.COLUMN_SEASON_DISPLAY_NUMBER, card.season?.toString()?.takeIf { episode })
        put(WatchNextPrograms.COLUMN_EPISODE_DISPLAY_NUMBER, card.episode?.toString()?.takeIf { episode })
        put(WatchNextPrograms.COLUMN_LAST_PLAYBACK_POSITION_MILLIS, position)
        put(WatchNextPrograms.COLUMN_DURATION_MILLIS, card.runtimeMs)
        put(WatchNextPrograms.COLUMN_POSTER_ART_URI, art?.toString())
        put(WatchNextPrograms.COLUMN_POSTER_ART_ASPECT_RATIO, WatchNextPrograms.ASPECT_RATIO_16_9)
        put(WatchNextPrograms.COLUMN_INTENT_URI, link.intent(context, secret(context)).toUri(Intent.URI_INTENT_SCHEME))
    }

    private fun fileOf(image: CardImage) =
        if (image.key.matches(Regex("[0-9a-fA-F]{32}"))) pictures(context).resolve("${secret(context)}-${image.key}.jpg") else null

    /** The launcher may open no plain http address, so the app hands it the picture. */
    private fun uriOf(file: File): Uri =
        Uri.Builder().scheme("content").authority("${context.packageName}.pictures").appendPath(file.name).build()

    private fun jpeg(drawn: Bitmap) = ByteArrayOutputStream().also { drawn.compress(Bitmap.CompressFormat.JPEG, 88, it) }.toByteArray()
}

private fun pictures(context: Context) = context.filesDir.resolve("tv-home")

private suspend fun artwork(context: Context, home: Home, image: CardImage): Bitmap? {
    val url = artworkUrl(home.server.address, image, 640) ?: return null
    val request = ImageRequest.Builder(context).data(url).size(640, 360).allowHardware(false).build()
    return (artworkLoader(context).execute(request) as? SuccessResult)?.image?.toBitmap()
}

/** Hears that the person took something out of the row. */
class RowReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val program = intent.getLongExtra(TvContract.EXTRA_WATCH_NEXT_PROGRAM_ID, -1)
        if (intent.action != TvContract.ACTION_WATCH_NEXT_PROGRAM_BROWSABLE_DISABLED || program < 0) return
        val answer = goAsync()
        CoroutineScope(Dispatchers.IO).launch {
            try {
                WatchNextRow.remove(context.applicationContext, program)
            } finally {
                answer.finish()
            }
        }
    }
}

/** Gives the launcher the pictures of the row, and nothing else. */
class Pictures : ContentProvider() {
    override fun onCreate() = true
    override fun getType(uri: Uri) = "image/jpeg"
    override fun openFile(uri: Uri, mode: String): ParcelFileDescriptor {
        val name = uri.lastPathSegment.orEmpty()
        val file = pictures(context!!).resolve(name)
        if (mode != "r" || !name.matches(Regex("[0-9a-zA-Z-]+\\.jpg")) || !file.isFile) throw FileNotFoundException()
        return ParcelFileDescriptor.open(file, ParcelFileDescriptor.MODE_READ_ONLY)
    }
    override fun query(uri: Uri, projection: Array<String>?, selection: String?, args: Array<String>?, order: String?) = null
    override fun insert(uri: Uri, values: ContentValues?) = null
    override fun update(uri: Uri, values: ContentValues?, selection: String?, args: Array<String>?) = 0
    override fun delete(uri: Uri, selection: String?, args: Array<String>?) = 0
}
