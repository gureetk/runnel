// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.view.View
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
class GalleryTest {
    @get:Rule val ui = createAndroidComposeRule<ComponentActivity>()

    private fun press(key: Key) {
        ui.onNode(isFocused()).performKeyInput { pressKey(key) }
        ui.waitForIdle()
    }

    @Test
    fun remoteReachesEachActionAndReturnsFromDialog() {
        ui.setContent { Gallery() }
        ui.onNodeWithText("Paper").assertIsFocused()
        press(Key.DirectionDown)
        ui.onNodeWithText("Meadow").assertIsFocused()
        press(Key.DirectionDown)
        ui.onNode(hasText("192.0.2.18") and isFocused()).assertExists()
        press(Key.DirectionCenter)
        ui.onNode(hasSetTextAction()).assertIsFocused()
        press(Key.DirectionDown)
        ui.onNodeWithText("Hide code").assertIsFocused()
        for (label in listOf("Reset", "Clear", "Remove")) {
            press(Key.DirectionRight)
            ui.onNodeWithText(label).assertIsFocused()
        }
        press(Key.DirectionCenter)
        ui.onNodeWithText("Cancel").assertIsFocused()
        ui.onNodeWithText("Cancel").performKeyInput { pressKey(Key.DirectionCenter) }
        ui.onNodeWithText("Remove").assertIsFocused()
    }

    @Test
    fun galleryInBothColorways() {
        ui.setContent { Gallery() }
        screenshot("paper")
        press(Key.DirectionCenter)
        ui.onNodeWithText("Lagoon").assertIsFocused()
        screenshot("lagoon")
    }

    private fun screenshot(name: String) {
        val bitmap = ui.runOnIdle {
            val root = ui.activity.findViewById<View>(android.R.id.content)!!
            Bitmap.createBitmap(root.width, root.height, Bitmap.Config.ARGB_8888).also {
                root.draw(Canvas(it))
            }
        }
        assertEquals(1920, bitmap.width)
        assertEquals(1080, bitmap.height)
        val actual = File("build/screenshots/$name.png")
        actual.parentFile!!.mkdirs()
        actual.outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        val golden = File("src/testDebug/screenshots/$name.png")
        if (System.getenv("RECORD_GALLERY") == "1") actual.copyTo(golden, overwrite = true)
        assertTrue("Compare $actual with $golden", bitmap.sameAs(BitmapFactory.decodeFile(golden.path)))
    }
}
