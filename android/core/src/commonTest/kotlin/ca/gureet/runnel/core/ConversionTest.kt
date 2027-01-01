// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlin.test.Test
import kotlin.test.assertEquals

class ConversionTest {
    private val av1 = VideoTrack("av1", "Main", 1920, 1080, 10)
    private val all = Encoders(listOf("hevc", "h264", "vp9", "av1"), listOf("hevc", "vp9", "av1"))
    /** A chip that takes these, up to a height. */
    private fun chip(vararg formats: String, most: Int = 2160, chosen: Map<VideoFormat, Boolean> = emptyMap()) =
        Decoding({ format, _, height -> "${format.codec}${format.bits}" in formats && height <= most }, chosen::get)

    @Test
    fun aFileTheChipDecodesPlaysAsItIs() {
        assertEquals(null, av1.conversion(chip("av110", "h2648"), all))
        assertEquals(null, VideoTrack("h264", "High", 1920, 1080, 8).conversion(chip("h2648"), all))
        // The codec alone does not say it: ten bits, and other samplings of colour, are beyond most chips.
        assertEquals(Conversion("h264"), VideoTrack("h264", "High 10", 1920, 1080, 10).conversion(chip("h2648"), all))
        assertEquals(Conversion("h264"), VideoTrack("h264", "High 4:4:4 Predictive", 1920, 1080, 8).conversion(chip("h2648"), all))
    }

    @Test
    fun theFirstCodecThatTheChipDecodesAndTheServerMakesIsAskedFor() {
        assertEquals(Conversion("hevc", 10), av1.conversion(chip("hevc8", "hevc10", "h2648"), all))
        assertEquals(Conversion("hevc", 8, depth = 8), av1.conversion(chip("hevc8", "h2648"), all))
        // The server makes no HEVC of ten bits.
        assertEquals(Conversion("hevc", 8, depth = 8), av1.conversion(chip("hevc8", "hevc10"), Encoders(listOf("hevc", "h264"))))
        assertEquals(Conversion("h264"), av1.conversion(chip("hevc8", "hevc10", "h2648"), Encoders(listOf("h264"))))
        assertEquals(Conversion("h264"), av1.conversion(chip("hevc10", "h2648"), all, refused = setOf("hevc")))
        assertEquals(Conversion("vp9", 10), av1.conversion(chip("vp910"), Encoders(listOf("vp9"), listOf("vp9"))))
        // Nothing is known of the chip.
        assertEquals(Conversion("h264"), av1.conversion(chip(), all))
    }

    @Test
    fun aServerThatMakesNothingLeavesTheFileAsItIs() {
        assertEquals(null, av1.conversion(chip("h2648"), Encoders()))
        assertEquals(null, av1.conversion(chip("h2648"), Encoders(listOf("vvc"))))
        assertEquals(null, av1.conversion(chip("h2648"), all, refused = setOf("hevc", "h264", "vp9", "av1")))
    }

    @Test
    fun thePersonsSwitchesDecide() {
        val ten = VideoFormat("av1", 10)
        assertEquals(null, av1.conversion(chip("h2648", chosen = mapOf(ten to true)), all))
        assertEquals(Conversion("h264"), av1.conversion(chip("av110", "h2648", chosen = mapOf(ten to false)), all))
        // What is turned off is not asked for either.
        assertEquals(Conversion("h264"), av1.conversion(chip("hevc10", "h2648", chosen = mapOf(VideoFormat("hevc", 10) to false)), all))
    }

    @Test
    fun aPictureTooLargeForTheChipIsMadeSmaller() {
        val large = av1.copy(width = 3840, height = 1600)
        assertEquals(Conversion("h264", maxHeight = 800), large.conversion(chip("h2648", most = 1080), all))
        assertEquals(Conversion("hevc", 10), large.conversion(chip("hevc10"), all))
        // The same codec, and only the size is too much. Turning it on does not ask for software.
        val film = VideoTrack("hevc", "Main 10", 3840, 2160, 10)
        val small = chip("hevc10", most = 1080, chosen = mapOf(VideoFormat("hevc", 10) to true))
        assertEquals(Conversion("hevc", 10, maxHeight = 1080), film.conversion(small, all))
        assertEquals(Conversion("hevc", 10, maxHeight = 720), film.conversion(small, all, maxHeight = 720))
    }
}
