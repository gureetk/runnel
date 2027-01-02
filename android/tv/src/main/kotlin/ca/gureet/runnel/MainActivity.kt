// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.viewmodel.initializer
import androidx.lifecycle.viewmodel.viewModelFactory
import ca.gureet.runnel.core.Marks

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val app = applicationContext
        Chip.look()
        val settings = TvSettings(app.getSharedPreferences("settings", MODE_PRIVATE), Chip::decodes)
        val flow = signInFlow(settings, { libMpv(app) }, WatchNextRow(app)) { TvAccounts.open(app, it) }
        // An activity that is made again has been asked already.
        if (savedInstanceState == null) WatchNextRow.linkIn(app, intent)?.let(flow::play)
        addOnNewIntentListener { intent -> WatchNextRow.linkIn(app, intent)?.let(flow::play) }
        setContent { AppScreen(flow) }
    }
}

// Configuration changes retain the route in memory. A new process starts from the encrypted file.
internal fun ComponentActivity.signInFlow(
    settings: TvSettings = TvSettings(),
    makePlayer: () -> TvPlayer = { error("Nothing to play with") },
    tvHome: TvHome = object : TvHome {},
    marks: Marks = TraceMarks,
    open: suspend (Boolean) -> TvSession,
): SignInFlow =
    ViewModelProvider(this, viewModelFactory { initializer { SignInFlow(settings, makePlayer, tvHome, marks, open) } })[SignInFlow::class.java]
