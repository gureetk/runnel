// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import ca.gureet.runnel.core.CardImage
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class ArtworkTest {
    @Test
    fun choosesTheStoredWidthAndOnlyAcceptsImageKeys() {
        val address = "http://192.0.2.10:8610"
        val key = "0123456789abcdef0123456789abcdef"
        val image = CardImage(key, listOf(1200, 320, 640))
        assertEquals("$address/api/v1/img/$key/320", artworkUrl(address, image, 264))
        assertEquals("$address/api/v1/img/$key/640", artworkUrl(address, image, 440))
        assertEquals("$address/api/v1/img/$key/1200", artworkUrl(address, image, 1800))
        assertNull(artworkUrl(address, image.copy(key = "../server"), 320))
        assertNull(artworkUrl(address, image.copy(widths = emptyList()), 320))
    }
}
