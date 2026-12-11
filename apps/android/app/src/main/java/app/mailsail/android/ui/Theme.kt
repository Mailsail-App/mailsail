package app.mailsail.android.ui

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color

private val Sail = Color(0xFF2563EB)

@Composable
fun MailsailTheme(content: @Composable () -> Unit) {
    val colors = if (isSystemInDarkTheme()) {
        darkColorScheme(primary = Color(0xFF8AB4FF), onPrimary = Color(0xFF002E6E), primaryContainer = Color(0xFF1D3F8A))
    } else {
        lightColorScheme(primary = Sail, onPrimary = Color.White, primaryContainer = Color(0xFFDCE6FF), onPrimaryContainer = Color(0xFF0B2A6B))
    }
    MaterialTheme(colorScheme = colors, content = content)
}
