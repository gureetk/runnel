// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.content.SharedPreferences
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue

private const val THEME = "theme"

/** What is chosen for this TV, whoever watches. Without a [store] it lasts as long as the app. */
internal class TvSettings(private val store: SharedPreferences? = null) {
    var colorway by mutableStateOf(
        Colorway.entries.firstOrNull { it.name == store?.getString(THEME, null) } ?: Colorway.Paper)
        private set

    fun choose(colorway: Colorway) {
        this.colorway = colorway
        store?.edit()?.putString(THEME, colorway.name)?.apply()
    }
}
