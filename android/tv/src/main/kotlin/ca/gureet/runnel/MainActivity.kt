// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.viewmodel.initializer
import androidx.lifecycle.viewmodel.viewModelFactory
import ca.gureet.runnel.core.SignIns

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val app = applicationContext
        val flow = signInFlow { TvAccounts.open(app, it) }
        setContent { AppScreen(flow) }
    }
}

// Configuration changes retain the route in memory. A new process starts from the encrypted file.
internal fun ComponentActivity.signInFlow(open: suspend (Boolean) -> SignIns): SignInFlow =
    ViewModelProvider(this, viewModelFactory { initializer { SignInFlow(open) } })[SignInFlow::class.java]
