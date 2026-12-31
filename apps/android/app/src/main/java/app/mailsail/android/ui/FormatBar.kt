package app.mailsail.android.ui

import androidx.compose.foundation.ScrollState
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.BlendMode
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.CompositingStrategy
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.filled.FormatAlignLeft
import androidx.compose.material.icons.automirrored.filled.FormatAlignRight
import androidx.compose.material.icons.automirrored.filled.FormatIndentDecrease
import androidx.compose.material.icons.automirrored.filled.FormatIndentIncrease
import androidx.compose.material.icons.automirrored.filled.FormatListBulleted
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.FontDownload
import androidx.compose.material.icons.filled.FormatAlignCenter
import androidx.compose.material.icons.filled.FormatBold
import androidx.compose.material.icons.filled.FormatClear
import androidx.compose.material.icons.filled.FormatColorReset
import androidx.compose.material.icons.filled.FormatColorText
import androidx.compose.material.icons.filled.FormatItalic
import androidx.compose.material.icons.filled.FormatListNumbered
import androidx.compose.material.icons.filled.FormatQuote
import androidx.compose.material.icons.filled.FormatSize
import androidx.compose.material.icons.filled.FormatStrikethrough
import androidx.compose.material.icons.filled.FormatUnderlined
import androidx.compose.material.icons.filled.BorderColor
import androidx.compose.material.icons.filled.Link
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.VerticalDivider
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.PopupProperties
import app.mailsail.android.R
import app.mailsail.android.core.RichText
import app.mailsail.android.core.RichText.Align
import app.mailsail.android.core.RichText.ListKind

/** A font offered, as on the web: what mail says ([css]; null is the usual one), and what shows it here. */
class MailFont(val id: String, val css: String?, val family: String?) {
    companion object {
        val all = listOf(
            MailFont("sans", null, null),
            MailFont("serif", "times new roman, serif", "serif"),
            MailFont("fixed", "monospace", "monospace"),
            MailFont("wide", "arial black, sans-serif", "sans-serif-black"),
            MailFont("narrow", "arial narrow, sans-serif", "sans-serif-condensed"),
            MailFont("comic", "comic sans ms, sans-serif", "casual"),
            MailFont("garamond", "garamond, times new roman, serif", "serif"),
            MailFont("georgia", "georgia, serif", "serif"),
            MailFont("tahoma", "tahoma, sans-serif", "sans-serif"),
            MailFont("trebuchet", "trebuchet ms, sans-serif", "sans-serif"),
            MailFont("verdana", "verdana, sans-serif", "sans-serif"),
        )

        private fun names(css: String) = css.lowercase().split(',').map { it.trim('"', '\'', ' ') }

        fun named(css: String?): MailFont? {
            val wanted = names(css ?: return null)
            all.firstOrNull { it.css != null && names(it.css) == wanted }?.let { return it }
            // One from elsewhere: the first of its names known here.
            for (name in wanted) {
                if (name == "serif") return all[1]
                if (name in setOf("monospace", "courier new", "courier", "menlo", "consolas")) return all[2]
                all.firstOrNull { it.css != null && names(it.css).first() == name }?.let { return it }
            }
            return null
        }
    }
}

@Composable
private fun fontName(id: String) = when (id) {
    "sans" -> stringResource(R.string.format_font_sans)
    "serif" -> stringResource(R.string.format_font_serif)
    "fixed" -> stringResource(R.string.format_font_fixed)
    "wide" -> stringResource(R.string.format_font_wide)
    "narrow" -> stringResource(R.string.format_font_narrow)
    "comic" -> "Comic Sans MS"
    "trebuchet" -> "Trebuchet MS"
    else -> id.replaceFirstChar { it.uppercase() }
}

private val sizes = listOf("x-small" to R.string.format_size_small, null to R.string.format_size_normal, "large" to R.string.format_size_large, "xx-large" to R.string.format_size_huge)

private val mailColors = """
    #000000 #444444 #666666 #999999 #cccccc #eeeeee #f3f3f3 #ffffff #ff0000 #ff9900 #ffff00 #00ff00 #00ffff #0000ff #9900ff #ff00ff
    #f4cccc #fce5cd #fff2cc #d9ead3 #d0e0e3 #cfe2f3 #d9d2e9 #ead1dc #ea9999 #f9cb9c #ffe599 #b6d7a8 #a2c4c9 #9fc5e8 #b4a7d6 #d5a6bd
    #e06666 #f6b26b #ffd966 #93c47d #76a5af #6fa8dc #8e7cc3 #c27ba0 #cc0000 #e69138 #f1c232 #6aa84f #45818e #3d85c6 #674ea7 #a64d79
    #990000 #b45f06 #bf9000 #38761d #134f5c #0b5394 #351c75 #741b47
""".trim().split(Regex("\\s+"))

private enum class Coloring { TEXT, BACKGROUND }

/**
 * The formatting bar, laid out like Gmail's. It scrolls sideways; colors take
 * its place while one is picked, so that the keyboard stays. [onLink] opens
 * [LinkDialog].
 */
/** Fades the trailing 24dp while more tools lie past the edge. */
internal fun Modifier.fadingEnd(scroll: ScrollState): Modifier =
    graphicsLayer(compositingStrategy = CompositingStrategy.Offscreen).drawWithContent {
        drawContent()
        if (scroll.canScrollForward) {
            val fade = 24.dp.toPx().coerceAtMost(size.width)
            val rtl = layoutDirection == LayoutDirection.Rtl
            val left = if (rtl) 0f else size.width - fade
            val colors = if (rtl) listOf(Color.Transparent, Color.Black) else listOf(Color.Black, Color.Transparent)
            drawRect(Brush.horizontalGradient(colors, startX = left, endX = left + fade), topLeft = Offset(left, 0f), size = Size(fade, size.height), blendMode = BlendMode.DstIn)
        }
    }

@Composable
fun FormatBar(editor: RichEditor, onLink: () -> Unit) {
    var coloring by remember { mutableStateOf<Coloring?>(null) }
    val style = editor.style
    val format = editor.format
    val now = coloring
    if (now != null) {
        Colors(now, if (now == Coloring.TEXT) style.color else style.background, { coloring = null }) { css ->
            editor.apply { if (now == Coloring.TEXT) it.copy(color = css) else it.copy(background = css) }
            coloring = null
        }
        return
    }
    val scroll = rememberScrollState()
    Row(
        Modifier.fillMaxWidth().fadingEnd(scroll).horizontalScroll(scroll).padding(horizontal = 6.dp, vertical = 3.dp).testTag("formatBar"),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Choices(R.string.format_font, Icons.Default.FontDownload, "formatFont") { close ->
            val font = MailFont.named(style.font)?.id ?: "sans"
            MailFont.all.forEach { f -> Choice(fontName(f.id), f.id == font) { close(); editor.apply { it.copy(font = f.css) } } }
        }
        Choices(R.string.format_size, Icons.Default.FormatSize, "formatSize") { close ->
            sizes.forEach { (css, name) -> Choice(stringResource(name), css == style.size) { close(); editor.apply { it.copy(size = css) } } }
        }
        Divider()
        Tool(R.string.format_bold, Icons.Default.FormatBold, "formatBold", style.bold) { editor.toggle(RichEditor.Mark.BOLD) }
        Tool(R.string.format_italic, Icons.Default.FormatItalic, "formatItalic", style.italic) { editor.toggle(RichEditor.Mark.ITALIC) }
        Tool(R.string.format_underline, Icons.Default.FormatUnderlined, "formatUnderline", style.underline) { editor.toggle(RichEditor.Mark.UNDERLINE) }
        Tool(R.string.format_color, Icons.Default.FormatColorText, "formatColor", tint = opaque(style.color)) { coloring = Coloring.TEXT }
        Tool(R.string.format_background, Icons.Default.BorderColor, "formatBackground", tint = opaque(style.background)) { coloring = Coloring.BACKGROUND }
        Divider()
        val align = when (format.align) {
            Align.CENTER -> Icons.Default.FormatAlignCenter
            Align.RIGHT -> Icons.AutoMirrored.Filled.FormatAlignRight
            null -> Icons.AutoMirrored.Filled.FormatAlignLeft
        }
        Choices(R.string.format_align, align, "formatAlign") { close ->
            for ((a, name) in listOf(null to R.string.format_align_left, Align.CENTER to R.string.format_align_center, Align.RIGHT to R.string.format_align_right)) {
                Choice(stringResource(name), format.align == a) { close(); editor.align(a) }
            }
        }
        Tool(R.string.format_numbered, Icons.Default.FormatListNumbered, "formatNumbered", format.list == ListKind.NUMBER) { editor.toggleList(ListKind.NUMBER) }
        Tool(R.string.format_bulleted, Icons.AutoMirrored.Filled.FormatListBulleted, "formatBulleted", format.list == ListKind.BULLET) { editor.toggleList(ListKind.BULLET) }
        Tool(R.string.format_indent_less, Icons.AutoMirrored.Filled.FormatIndentDecrease, "formatIndentLess") { editor.indent(-1) }
        Tool(R.string.format_indent_more, Icons.AutoMirrored.Filled.FormatIndentIncrease, "formatIndentMore") { editor.indent(1) }
        Tool(R.string.format_quote, Icons.Default.FormatQuote, "formatQuote", format.quote > 0) { editor.toggleQuote() }
        Divider()
        Tool(R.string.format_link, Icons.Default.Link, "formatLink", style.link != null, onClick = onLink)
        Tool(R.string.format_strike, Icons.Default.FormatStrikethrough, "formatStrike", style.strike) { editor.toggle(RichEditor.Mark.STRIKE) }
        Tool(R.string.format_clear, Icons.Default.FormatClear, "formatClear") { editor.clear() }
    }
}

@Composable
private fun Divider() = VerticalDivider(Modifier.height(20.dp).padding(horizontal = 4.dp), color = MaterialTheme.colorScheme.outlineVariant)

@Composable
private fun Tool(label: Int, icon: ImageVector, tag: String, on: Boolean = false, tint: Int? = null, onClick: () -> Unit) {
    val colors = MaterialTheme.colorScheme
    val name = stringResource(label)
    Box(
        Modifier.size(42.dp).clip(RoundedCornerShape(8.dp))
            .background(if (on) colors.primary.copy(alpha = 0.14f) else Color.Transparent)
            .clickable(role = Role.Button, onClick = onClick)
            .semantics { contentDescription = name; selected = on }.testTag(tag),
        contentAlignment = Alignment.Center,
    ) {
        Icon(icon, null, Modifier.size(22.dp), tint = if (on) colors.primary else colors.onSurfaceVariant)
        if (tint != null) Box(Modifier.align(Alignment.BottomCenter).padding(bottom = 4.dp).size(20.dp, 3.dp).background(Color(tint), CircleShape))
    }
}

/** A menu that leaves the keyboard open. */
@Composable
private fun Choices(label: Int, icon: ImageVector, tag: String, content: @Composable (close: () -> Unit) -> Unit) {
    var open by remember { mutableStateOf(false) }
    Box {
        Tool(label, icon, tag) { open = true }
        DropdownMenu(open, { open = false }, properties = PopupProperties(focusable = false)) { content { open = false } }
    }
}

@Composable
private fun Choice(name: String, on: Boolean, onClick: () -> Unit) = DropdownMenuItem(
    text = { Text(name) }, onClick = onClick, trailingIcon = if (on) ({ Icon(Icons.Default.Check, null) }) else null, modifier = Modifier.semantics { selected = on },
)

@Composable
private fun Colors(what: Coloring, now: String?, onBack: () -> Unit, onPick: (String?) -> Unit) {
    val colors = MaterialTheme.colorScheme
    Row(Modifier.fillMaxWidth().padding(horizontal = 6.dp, vertical = 3.dp).testTag("formatColors"), verticalAlignment = Alignment.CenterVertically) {
        Tool(R.string.back, Icons.AutoMirrored.Filled.ArrowBack, "formatColorsBack", onClick = onBack)
        val title = stringResource(if (what == Coloring.TEXT) R.string.format_color else R.string.format_background)
        Row(
            Modifier.weight(1f).horizontalScroll(rememberScrollState()).semantics { contentDescription = title },
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Tool(R.string.format_no_color, Icons.Default.FormatColorReset, "formatNoColor", now == null) { onPick(null) }
            val rgb = RichText.rgb(now)
            for (css in mailColors) {
                val on = rgb != null && RichText.rgb(css) == rgb
                Box(
                    Modifier.size(40.dp, 42.dp).clickable(role = Role.Button) { onPick(css) }.semantics { contentDescription = css; selected = on }.testTag("color$css"),
                    contentAlignment = Alignment.Center,
                ) {
                    if (on) Box(Modifier.size(34.dp).border(2.dp, colors.primary, CircleShape))
                    Box(Modifier.size(26.dp).background(Color(opaque(css)!!), CircleShape).border(0.5.dp, colors.outline.copy(alpha = 0.5f), CircleShape))
                }
            }
        }
    }
}

/** Asks for a link's text and address. */
@Composable
fun LinkDialog(editor: RichEditor, onClose: () -> Unit) {
    val at = remember { editor.linkAtSelection() }
    var text by remember { mutableStateOf(at.text) }
    var url by remember { mutableStateOf(at.url) }
    AlertDialog(
        onDismissRequest = onClose,
        title = { Text(stringResource(R.string.format_link)) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedTextField(text, { text = it }, Modifier.fillMaxWidth().testTag("linkText"), label = { Text(stringResource(R.string.format_link_text)) }, singleLine = true)
                OutlinedTextField(
                    url, { url = it }, Modifier.fillMaxWidth().testTag("linkUrl"), label = { Text(stringResource(R.string.format_link_url)) }, singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, autoCorrectEnabled = false),
                )
            }
        },
        confirmButton = {
            TextButton({ editor.setLink(at, text, url); onClose() }, Modifier.testTag("linkApply"), enabled = url.isNotBlank()) { Text(stringResource(R.string.format_apply)) }
        },
        dismissButton = {
            Row {
                if (at.url.isNotEmpty() && at.to > at.from) {
                    TextButton({ editor.setLink(at, at.text, ""); onClose() }) { Text(stringResource(R.string.format_unlink), color = MaterialTheme.colorScheme.error) }
                }
                TextButton(onClose) { Text(stringResource(R.string.cancel)) }
            }
        },
    )
}
