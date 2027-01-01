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
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsNode
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.v2.createAndroidComposeRule
import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.ExternalResource
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

@OptIn(ExperimentalTestApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "en-rUS-w960dp-h540dp-land-television-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
abstract class TvTest {
    @get:Rule(order = 0) val ui = createAndroidComposeRule<ComponentActivity>()
    @get:Rule(order = 1) val remote = object : ExternalResource() {
        override fun before() = ui.runOnUiThread { leaveTouchMode() }
    }

    // A TV with a remote is never in touch mode: Android then gives the focus to another view as
    // soon as it is lost. Robolectric starts every window in touch mode, and sends no key through
    // the code that leaves it.
    private fun leaveTouchMode() {
        for (window in WindowInspector.getGlobalWindowViews()) {
            if (!window.isInTouchMode) continue
            val root = View::class.java.getMethod("getViewRootImpl").invoke(window) ?: continue
            root.javaClass.getDeclaredMethod("ensureTouchModeLocally", Boolean::class.javaPrimitiveType)
                .apply { isAccessible = true }.invoke(root, false)
        }
    }

    protected fun press(key: Key) {
        ui.onNode(isFocused()).performKeyInput { pressKey(key) }
        ui.waitForIdle()
    }

    // Android sends a key to the window that has focus now, even when the press began in another one.
    protected fun sendKey(action: Int, code: Int, repeat: Int = 0) {
        ui.runOnUiThread {
            val now = SystemClock.uptimeMillis()
            leaveTouchMode()
            WindowInspector.getGlobalWindowViews().last { it.isShown }
                .dispatchKeyEvent(KeyEvent(now, now, action, code, repeat))
        }
    }

    /** What a screen reader needs of every screen: a name for all that takes the focus, and a title for a panel. */
    private fun assertSpoken(name: String) {
        fun List<SemanticsNode>.within(): Sequence<SemanticsNode> = asSequence().flatMap { sequenceOf(it) + it.children.within() }
        for (node in ui.onAllNodes(SemanticsMatcher.keyIsDefined(SemanticsActions.RequestFocus)).fetchSemanticsNodes()) {
            val spoken = listOf(node).within().any {
                (it.config.getOrNull(SemanticsProperties.ContentDescription).orEmpty() +
                    it.config.getOrNull(SemanticsProperties.Text).orEmpty().map { text -> text.text }).any(String::isNotBlank)
            }
            assertTrue("$name: nothing to say at ${node.boundsInRoot}", spoken)
        }
        val windows = WindowInspector.getGlobalWindowViews().count { it.isShown }
        val titles = ui.onAllNodes(SemanticsMatcher.keyIsDefined(SemanticsProperties.PaneTitle)).fetchSemanticsNodes().size
        assertTrue("$name: a panel opens without its title", titles >= windows - 1)
    }

    protected fun screenshot(name: String): Bitmap {
        assertSpoken(name)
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
