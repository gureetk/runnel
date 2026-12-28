// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlin.test.Test
import kotlin.test.assertEquals

class ClientIdentityTest {
    @Test
    fun signInAndRequestIdentifyTheSameBuild() {
        val tv = ClientIdentity("runnel-androidtv", "1.2.3", "android-tv")
        assertEquals("runnel-androidtv/1.2.3", tv.client)
        assertEquals("runnel-androidtv/1.2.3 (android-tv)", tv.header)
    }
}
