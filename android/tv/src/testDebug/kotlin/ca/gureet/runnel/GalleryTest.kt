// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.ui.input.key.Key
import androidx.compose.ui.test.*
import org.junit.Test

@OptIn(ExperimentalTestApi::class)
class GalleryTest : TvTest() {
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
}
