// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.content.SharedPreferences
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import ca.gureet.runnel.core.SubtitleLook

private const val THEME = "theme"

internal enum class SubtitleSize(val label: Int, val factor: Double) {
    Smaller(R.string.size_smaller, 0.85), Default(R.string.size_default, 1.0),
    Larger(R.string.size_larger, 1.2), Largest(R.string.size_largest, 1.45),
}

internal enum class SubtitlePosition(val label: Int, val lift: Double) {
    Bottom(R.string.position_bottom, 0.0), Higher(R.string.position_higher, 0.05), Highest(R.string.position_highest, 0.1),
}

/** How a person wants to watch on this TV. */
internal data class Watching(
    val size: SubtitleSize = SubtitleSize.Default,
    val position: SubtitlePosition = SubtitlePosition.Bottom,
    val box: Boolean = false,
    val nextByItself: Boolean = true,
) {
    val look get() = SubtitleLook(size.factor, position.lift, box)
}

/** What is chosen for this TV, whoever watches. Without a [store] it lasts as long as the app. */
internal class TvSettings(private val store: SharedPreferences? = null) {
    var colorway by mutableStateOf(
        Colorway.entries.firstOrNull { it.name == store?.getString(THEME, null) } ?: Colorway.Paper)
        private set

    fun choose(colorway: Colorway) {
        this.colorway = colorway
        store?.edit()?.putString(THEME, colorway.name)?.apply()
    }

    private val watching = mutableStateMapOf<String, Watching>()
    // Another server can have a person with the same number.
    private fun key(home: Home) = "watching-${home.server.id}-${home.person.id}"

    fun watching(home: Home): Watching = watching[key(home)] ?: read(key(home))

    fun choose(home: Home, watching: Watching) {
        this.watching[key(home)] = watching
        with(watching) { store?.edit()?.putString(key(home), "$size $position $box $nextByItself")?.apply() }
    }

    private fun read(key: String): Watching {
        val kept = store?.getString(key, null).orEmpty().split(' ')
        return Watching(
            SubtitleSize.entries.firstOrNull { it.name == kept.getOrNull(0) } ?: SubtitleSize.Default,
            SubtitlePosition.entries.firstOrNull { it.name == kept.getOrNull(1) } ?: SubtitlePosition.Bottom,
            kept.getOrNull(2) == "true", kept.getOrNull(3) != "false",
        )
    }
}
