// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.os.SystemClock
import android.view.KeyEvent
import android.view.View
import android.view.inspector.WindowInspector
import androidx.activity.ComponentActivity
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.v2.createAndroidComposeRule
import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

@OptIn(ExperimentalTestApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "en-rUS-w960dp-h540dp-land-television-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
abstract class TvTest {
    @get:Rule val ui = createAndroidComposeRule<ComponentActivity>()

    protected fun press(key: Key) {
        ui.onNode(isFocused()).performKeyInput { pressKey(key) }
        ui.waitForIdle()
    }

    // Android sends a key to the window that has focus now, even when the press began in another one.
    protected fun sendKey(action: Int, code: Int, repeat: Int = 0) {
        ui.runOnUiThread {
            val now = SystemClock.uptimeMillis()
            WindowInspector.getGlobalWindowViews().last { it.isShown }
                .dispatchKeyEvent(KeyEvent(now, now, action, code, repeat))
        }
    }

    protected fun screenshot(name: String): Bitmap {
        val bitmap = ui.runOnIdle {
            val root = ui.activity.findViewById<View>(android.R.id.content)!!
            Bitmap.createBitmap(root.width, root.height, Bitmap.Config.ARGB_8888).also {
                val canvas = Canvas(it)
                root.draw(canvas)
                // A panel or confirmation lives in its own Android window.
                for (window in android.view.inspector.WindowInspector.getGlobalWindowViews()) {
                    if (window != root.rootView && window.isShown) window.draw(canvas)
                }
            }
        }
        assertEquals(1920, bitmap.width)
        assertEquals(1080, bitmap.height)
        val actual = File("build/screenshots/$name.png")
        actual.parentFile!!.mkdirs()
        actual.outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        val golden = File("src/testDebug/screenshots/$name.png")
        if (System.getenv("RECORD_GALLERY") == "1") actual.copyTo(golden, overwrite = true)
        assertTrue("Missing $golden", golden.isFile)
        val expected = BitmapFactory.decodeFile(golden.path)
        assertTrue("Compare $actual with $golden", bitmap.sameAs(expected))
        expected.recycle()
        return bitmap
    }
}
