// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.media.MediaCodecInfo
import android.media.MediaCodecInfo.CodecProfileLevel
import android.media.MediaFormat
import ca.gureet.runnel.core.LibraryFormat
import ca.gureet.runnel.core.VideoFormat
import org.junit.Assert.assertEquals
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.shadows.MediaCodecInfoBuilder

@RunWith(RobolectricTestRunner::class)
class ChipTest {
    private fun decoder(name: String, type: String, hardware: Boolean, vararg profiles: Int): MediaCodecInfo =
        MediaCodecInfoBuilder.newBuilder().setName(name).setIsEncoder(false).setIsHardwareAccelerated(hardware)
            .setCapabilities(MediaCodecInfoBuilder.CodecCapabilitiesBuilder.newBuilder()
                .setMediaFormat(MediaFormat.createVideoFormat(type, 1920, 1080)).setColorFormats(intArrayOf(1))
                .setProfileLevels(profiles.map { CodecProfileLevel().apply { profile = it; level = CodecProfileLevel.HEVCMainTierLevel41 } }.toTypedArray())
                .build()).build()

    @Test
    fun onlyTheChipsOwnDecodersCountWithTheBitsTheyTake() {
        val chip = Decoders { arrayOf(
            decoder("OMX.example.hevc", "video/hevc", true, CodecProfileLevel.HEVCProfileMain, CodecProfileLevel.HEVCProfileMain10),
            decoder("OMX.example.avc", "video/avc", true, CodecProfileLevel.AVCProfileHigh),
            decoder("c2.android.av1.decoder", "video/av01", false, CodecProfileLevel.AV1ProfileMain8, CodecProfileLevel.AV1ProfileMain10),
        ) }
        fun takes(codec: String, bits: Int, width: Int = 1280, height: Int = 720) = chip.decodes(VideoFormat(codec, bits), width, height)
        assertEquals(listOf(true, true, false), listOf(8, 10, 12).map { takes("hevc", it) })
        assertEquals(listOf(true, false), listOf(8, 10).map { takes("h264", it) })
        assertEquals(listOf(false, false, false), listOf("av1", "vp9", "vc1").map { takes(it, 8) })
        // No size of an ordinary film is one that a decoder's blocks leave out.
        assertEquals(listOf(true, true, true), listOf(1920 to 1080, 1920 to 1038, 854 to 480).map { (w, h) -> takes("hevc", 10, w, h) })
        assertEquals(false, takes("hevc", 10, 16_384, 8_640))
    }

    @Test
    fun aListThatCannotBeReadIsAnEmptyOne() {
        assertEquals(false, Decoders { throw IllegalStateException("the service is gone") }.decodes(VideoFormat("h264", 8), 1280, 720))
    }

    @Test
    fun bitsThatTheChipTreatsDifferentlyHaveASwitchEach() {
        val switches = formatSwitches(listOf(LibraryFormat("hevc", 10), LibraryFormat("vp9", 8), LibraryFormat("vp9", 10))) { it == VideoFormat("hevc", 8) }
        assertEquals(listOf("h264 [8]", "hevc [8]", "hevc [10]", "av1 [8, 10]", "vp9 [8, 10]"), switches.map { "${it.codec} ${it.bits}" })
    }
}
