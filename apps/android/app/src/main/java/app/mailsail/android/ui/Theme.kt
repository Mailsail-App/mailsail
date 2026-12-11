package app.mailsail.android.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

val SailBlue = Color(0xFF2563EB)
val StarGold = Color(0xFFF1B41E)

private val LightColors = lightColorScheme(
    primary = Color(0xFF0B57D0),
    onPrimary = Color.White,
    primaryContainer = Color(0xFFC2E7FF),
    onPrimaryContainer = Color(0xFF001D35),
    secondaryContainer = Color(0xFFD3E3FD),
    onSecondaryContainer = Color(0xFF041E49),
    background = Color(0xFFFFFFFF),
    onBackground = Color(0xFF1F1F1F),
    surface = Color(0xFFFFFFFF),
    onSurface = Color(0xFF1F1F1F),
    surfaceVariant = Color(0xFFF0F4F9),
    onSurfaceVariant = Color(0xFF5F6368),
    surfaceContainerLowest = Color(0xFFFFFFFF),
    surfaceContainerLow = Color(0xFFF6F8FC),
    surfaceContainer = Color(0xFFEAF1FB),
    surfaceContainerHigh = Color(0xFFE1E9F6),
    outline = Color(0xFFD1D5DB),
    outlineVariant = Color(0xFFE8EAED),
)

private val DarkColors = darkColorScheme(
    primary = Color(0xFFA8C7FA),
    onPrimary = Color(0xFF062E6F),
    primaryContainer = Color(0xFF2B4C7E),
    onPrimaryContainer = Color(0xFFD3E3FD),
    secondaryContainer = Color(0xFF31476B),
    onSecondaryContainer = Color(0xFFD3E3FD),
    background = Color(0xFF1F1F1F),
    onBackground = Color(0xFFE8EAED),
    surface = Color(0xFF1F1F1F),
    onSurface = Color(0xFFE8EAED),
    surfaceVariant = Color(0xFF2D2E30),
    onSurfaceVariant = Color(0xFF9AA0A6),
    surfaceContainerLowest = Color(0xFF18191B),
    surfaceContainerLow = Color(0xFF252628),
    surfaceContainer = Color(0xFF2D2E30),
    surfaceContainerHigh = Color(0xFF35363A),
    outline = Color(0xFF5F6368),
    outlineVariant = Color(0xFF3C4043),
)

private val AvatarTints = listOf(
    Color(0xFFC2E7FF) to Color(0xFF001D35),
    Color(0xFFC4EED0) to Color(0xFF072711),
    Color(0xFFFFDDB3) to Color(0xFF2B1700),
    Color(0xFFE8DEF8) to Color(0xFF1D192B),
    Color(0xFFFDD8E0) to Color(0xFF4F0E20),
    Color(0xFFD3E3FD) to Color(0xFF041E49),
)

@Composable
fun GmailAvatar(name: String, email: String, size: Dp = 40.dp, modifier: Modifier = Modifier) {
    val label = (name.ifBlank { email }).trim()
    val initial = label.firstOrNull()?.uppercaseChar()?.toString() ?: "?"
    val seed = email.ifBlank { name }.lowercase()
    var hash = 5381L
    for (ch in seed) hash = ((hash shl 5) + hash) + ch.code
    val (bg, fg) = AvatarTints[((hash % AvatarTints.size + AvatarTints.size) % AvatarTints.size).toInt()]

    Box(
        modifier = modifier.size(size).background(bg, CircleShape),
        contentAlignment = Alignment.Center,
    ) {
        Text(
            text = initial,
            color = fg,
            fontWeight = FontWeight.SemiBold,
            fontSize = (size.value * 0.43f).sp,
        )
    }
}

@Composable
fun MailsailTheme(content: @Composable () -> Unit) {
    val colors = if (isSystemInDarkTheme()) DarkColors else LightColors
    MaterialTheme(colorScheme = colors, content = content)
}
