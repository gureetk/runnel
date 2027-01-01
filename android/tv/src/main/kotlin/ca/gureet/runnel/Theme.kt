// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.Font
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Typography
import androidx.tv.material3.darkColorScheme
import androidx.tv.material3.lightColorScheme

enum class Colorway { Paper, Lagoon }

class Palette(private val lagoon: Boolean) {
    private fun tone(paper: Long, light: Long) = Color(if (lagoon) light else paper)

    val background = tone(0xff0c1a1d, 0xfff4f9fa)
    val surface0 = tone(0xff08151a, 0xffffffff)
    val surface1 = tone(0xff122023, 0xffeaf2f3)
    val surface2 = tone(0xff162629, 0xffe3edee)
    val surface3 = tone(0xff1d2f33, 0xffdae6e8)
    val surface4 = tone(0xff25393d, 0xffd1dfe1)
    val ink = tone(0xffeaf4f4, 0xff0b2b34)
    val muted = tone(0xff9cb5b8, 0xff4a6169)
    val outline = tone(0xff6f888c, 0xff6d8287)
    val divider = tone(0xff2b4044, 0xffc3d3d6)
    val primary = tone(0xffa6d6e1, 0xff2f6b7b)
    val onPrimary = tone(0xff0b3b48, 0xffffffff)
    val primaryContainer = tone(0xff1a5262, 0xffccebf1)
    val onPrimaryContainer = tone(0xffccebf1, 0xff062a33)
    val focus = tone(0xfff1e9d8, 0xff0b3b48)
    val onFocus = tone(0xff0c1a1d, 0xffffffff)
    val error = tone(0xffffb4a8, 0xffb3261e)
    val errorContainer = tone(0xff5c1a14, 0xffffdad4)
    val onErrorContainer = tone(0xffffdad4, 0xff410e0b)
    val warning = tone(0xfff2c46b, 0xff7a5200)
    val warningContainer = tone(0xff4a3510, 0xffffe3a8)
    val onWarningContainer = tone(0xffffe3a8, 0xff2b1c00)
    val scrim = Color(0xd90c1a1d)
    val inverse = tone(0xffeaf4f4, 0xff1d2f33)
    val onInverse = tone(0xff0b2b34, 0xffeaf4f4)
}

private val paper = Palette(false)
private val lagoon = Palette(true)
val LocalColors = staticCompositionLocalOf { paper }
val SafeArea = PaddingValues(horizontal = 48.dp, vertical = 27.dp)
val ControlShape = RoundedCornerShape(10.dp)
val DialogShape = RoundedCornerShape(16.dp)

private val figtree = FontFamily(
    Font(R.font.figtree_400),
    Font(R.font.figtree_500, FontWeight.Medium),
    Font(R.font.figtree_600, FontWeight.SemiBold),
)

private fun type(size: Int, height: Int, weight: FontWeight = FontWeight.Normal) =
    TextStyle(fontFamily = figtree, fontSize = size.sp, lineHeight = height.sp, fontWeight = weight)

val TvType = Typography(
    displayLarge = type(40, 48),
    headlineLarge = type(28, 36),
    titleLarge = type(24, 32, FontWeight.Medium),
    titleMedium = type(18, 24, FontWeight.Medium),
    titleSmall = type(16, 22, FontWeight.Medium),
    bodyLarge = type(16, 24),
    bodyMedium = type(14, 20),
    labelLarge = type(16, 20, FontWeight.SemiBold),
    labelMedium = type(13, 16, FontWeight.SemiBold),
)

val TextStyle.tabular get() = copy(fontFeatureSettings = "tnum")

@Composable
fun RunnelTheme(colorway: Colorway = Colorway.Paper, content: @Composable () -> Unit) {
    val light = colorway == Colorway.Lagoon
    val c = if (light) lagoon else paper
    val scheme = if (light) lightColorScheme() else darkColorScheme()
    CompositionLocalProvider(LocalColors provides c) {
        MaterialTheme(
            colorScheme = scheme.copy(
                primary = c.primary, onPrimary = c.onPrimary,
                primaryContainer = c.primaryContainer, onPrimaryContainer = c.onPrimaryContainer,
                background = c.background, onBackground = c.ink,
                surface = c.surface3, onSurface = c.ink,
                error = c.error, errorContainer = c.errorContainer, onErrorContainer = c.onErrorContainer,
            ),
            typography = TvType,
            content = content,
        )
    }
}
