// Material 3 theme following the system light/dark setting, in Burrow's
// violet (ui/js/icons.js, BURROW_COLOR). Dynamic colour is off so that the
// users' own colours stay legible against a neutral surface.
package io.github.lopezec007.burrow.ui.theme

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.ColorScheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color

private val LightScheme: ColorScheme = lightColorScheme(
    primary = Color(0xFF6A4FA3),
    onPrimary = Color.White,
    primaryContainer = Color(0xFFEADDFF),
    onPrimaryContainer = Color(0xFF24104F),
    secondary = Color(0xFF625B71),
    onSecondary = Color.White,
    secondaryContainer = Color(0xFFE8DEF8),
    onSecondaryContainer = Color(0xFF1E192B),
    background = Color(0xFFF9FAFB),
    onBackground = Color(0xFF111827),
    surface = Color(0xFFFFFFFF),
    onSurface = Color(0xFF111827),
    surfaceVariant = Color(0xFFEEF0F3),
    onSurfaceVariant = Color(0xFF4B5563),
    surfaceContainer = Color(0xFFF1F2F5),
    surfaceContainerHigh = Color(0xFFECEDF1),
    surfaceContainerHighest = Color(0xFFE6E8EC),
    surfaceContainerLow = Color(0xFFF5F6F8),
    outline = Color(0xFF9CA3AF),
    outlineVariant = Color(0xFFD5D9E0),
    error = Color(0xFFB3261E),
    errorContainer = Color(0xFFF9DEDC),
    onErrorContainer = Color(0xFF410E0B),
)

private val DarkScheme: ColorScheme = darkColorScheme(
    primary = Color(0xFFCFBCFF),
    onPrimary = Color(0xFF381E72),
    primaryContainer = Color(0xFF50378A),
    onPrimaryContainer = Color(0xFFEADDFF),
    secondary = Color(0xFFCCC2DC),
    onSecondary = Color(0xFF332D41),
    secondaryContainer = Color(0xFF4A4458),
    onSecondaryContainer = Color(0xFFE8DEF8),
    background = Color(0xFF0F1115),
    onBackground = Color(0xFFE5E7EB),
    surface = Color(0xFF16191F),
    onSurface = Color(0xFFE5E7EB),
    surfaceVariant = Color(0xFF262A33),
    onSurfaceVariant = Color(0xFFB4BAC6),
    surfaceContainer = Color(0xFF1C2027),
    surfaceContainerHigh = Color(0xFF232730),
    surfaceContainerHighest = Color(0xFF2B303A),
    surfaceContainerLow = Color(0xFF191C22),
    outline = Color(0xFF6B7280),
    outlineVariant = Color(0xFF363B46),
    error = Color(0xFFF2B8B5),
    errorContainer = Color(0xFF8C1D18),
    onErrorContainer = Color(0xFFF9DEDC),
)

@Composable
fun BurrowTheme(content: @Composable () -> Unit) {
    MaterialTheme(colorScheme = if (isSystemInDarkTheme()) DarkScheme else LightScheme, content = content)
}

// A user without a colour of their own gets one of these by their id: the
// shared front end's rule (ui/js/util.js, userColor), so that a person is
// the colour here that they are in the browser.
private val USER_PALETTE = listOf(
    0xFF4E79A7, 0xFFF28E2B, 0xFF59A14F, 0xFFB07AA1, 0xFFE15759, 0xFF76B7B2, 0xFFEDC948, 0xFF9C755F, 0xFFFF9DA7, 0xFFBAB0AC,
)

/** The colour that stands for a user: their own ("#rrggbb") when set, else one by their id. */
fun userColor(id: Long, color: String?): Color {
    hexColor(color)?.let { return it }
    val i = (((if (id > 0) id else 1) - 1) % USER_PALETTE.size).toInt()
    return Color(USER_PALETTE[i])
}

/** "#rrggbb" as a colour; null for blank or malformed input. */
fun hexColor(hex: String?): Color? {
    if (hex.isNullOrBlank() || !hex.startsWith("#") || hex.length != 7) return null
    val n = hex.substring(1).toLongOrNull(16) ?: return null
    return Color(0xFF000000L or n)
}

/** Black or white text over [bg], like util.js contrastText. */
fun contrastOn(bg: Color): Color {
    val lum = 0.299f * bg.red + 0.587f * bg.green + 0.114f * bg.blue
    return if (lum > 0.6f) Color.Black else Color.White
}
