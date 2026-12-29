// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.content.Context
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.produceState
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import dev.jdtech.mpv.MPVLib
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

@Composable
internal fun engineVersion(): String {
    val context = LocalContext.current.applicationContext
    val unavailable = stringResource(R.string.mpv_unavailable)
    val version by produceState(stringResource(R.string.mpv_loading), context) {
        value = withContext(Dispatchers.IO) { mpvVersion(context) } ?: unavailable
    }
    return version
}

// Only probe the engine. Never attach a surface or load media.
private fun mpvVersion(context: Context): String? {
    return try {
        val engine = MPVLib.create(context) ?: return null
        try {
            engine.init()
            engine.getPropertyString("mpv-version")?.takeIf { it.isNotBlank() }
        } finally {
            engine.destroy()
        }
    } catch (_: LinkageError) {
        null
    } catch (_: Exception) {
        null
    }
}
