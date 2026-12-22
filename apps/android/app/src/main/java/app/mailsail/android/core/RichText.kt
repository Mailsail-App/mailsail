package app.mailsail.android.core

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlin.math.roundToInt

/**
 * The text of a message with its formatting, as compose edits it. It is read
 * from and written to the same HTML as the web client's editor (see
 * web/src/mail/compose-html.ts) and the Apple apps' RichText, so a draft
 * begun in one goes on in the other.
 *
 * It is a list of lines, not a tree: a line knows how deep in lists and
 * quotes it is. That is how text views hold text, too.
 */
@Serializable
data class RichText(val lines: List<Line>) {
    /** How characters look. Colors, sizes and fonts are CSS values; null is the usual one. */
    @Serializable
    data class Style(
        val bold: Boolean = false,
        val italic: Boolean = false,
        val underline: Boolean = false,
        val strike: Boolean = false,
        val color: String? = null,
        val background: String? = null,
        val size: String? = null,
        val font: String? = null,
        val link: String? = null,
    )

    @Serializable
    enum class ListKind {
        @SerialName("bullet") BULLET,
        @SerialName("number") NUMBER,
    }

    @Serializable
    enum class Align(val css: String) {
        @SerialName("center") CENTER("center"),
        @SerialName("right") RIGHT("right"),
        ;

        companion object {
            fun of(css: String) = entries.firstOrNull { it.css == css }
        }
    }

    /** How a line sits. */
    @Serializable
    data class Format(
        val list: ListKind? = null,
        /** How deep in lists, from 1; 0 outside one. */
        val level: Int = 0,
        /** A further line of the list item above: it has no mark. */
        val continues: Boolean = false,
        /** Steps in from the margin, outside lists. */
        val indent: Int = 0,
        val align: Align? = null,
        /** How many quotes it is in. */
        val quote: Int = 0,
        /** Part of the signature. */
        val signature: Boolean = false,
    )

    /** An image among the text: the Content-ID the HTML names it by, and the width to show it at, in pixels. */
    @Serializable
    data class Image(val cid: String, val name: String, val width: Int? = null)

    /** Characters that look alike, or one image. */
    @Serializable
    data class Run(val text: String, val style: Style = Style(), val image: Image? = null)

    @Serializable
    data class Line(val runs: List<Run> = emptyList(), val format: Format = Format()) {
        val text get() = runs.joinToString("") { it.text }
    }

    /** The characters, with a [ComposeBody.PLACEHOLDER] for each image. */
    val text get() = lines.joinToString("\n") { it.text }

    val images get() = lines.flatMap { l -> l.runs.mapNotNull { it.image } }

    /** Whether plain text says all there is. */
    val isPlain
        get() = lines.all { l -> l.format.copy(signature = false) == Format() && l.runs.all { it.image == null && it.style == Style() } }

    /** Puts more text after this one, from its last line on. */
    operator fun plus(b: RichText): RichText {
        val last = lines.lastOrNull() ?: return b
        val first = b.lines.firstOrNull() ?: return this
        val joined = Line(last.runs + first.runs, if (last.runs.isEmpty()) first.format else last.format)
        return RichText(lines.dropLast(1) + joined + b.lines.drop(1))
    }

    /** Without the images [keep] turns down. */
    fun keepingImages(keep: (Image) -> Boolean) =
        RichText(lines.map { l -> l.copy(runs = l.runs.filter { it.image == null || keep(it.image) }) })

    /** The mark in front of each line: a bullet, a number, or nothing. */
    val marks get() = marks(lines.map { it.format })

    /** What it says without formatting, as the web client writes it: lists with their marks, quotes with "> ", links with their address. */
    val plain: String
        get() {
            // Where the text of the items open at each level starts.
            val widths = mutableListOf<Int>()
            return lines.zip(marks).joinToString("\n") { (line, mark) ->
                var s = ""
                var i = 0
                while (i < line.runs.size) {
                    val link = line.runs[i].style.link
                    val shown = StringBuilder()
                    while (i < line.runs.size && line.runs[i].style.link == link) {
                        val r = line.runs[i++]
                        shown.append(if (r.image == null) r.text else if (r.image.name.isEmpty()) "" else "[${r.image.name}]")
                    }
                    s += shown
                    if (link != null && link.lowercase().startsWith("http") && shown.isNotBlank() && bare(shown.toString()) != bare(link)) s += " <$link>"
                }
                val f = line.format
                if (f.list != null && f.level > 0) {
                    while (widths.size > f.level) widths.removeAt(widths.lastIndex)
                    while (widths.size < f.level - 1) widths += 2
                    if (mark != null) {
                        val m = (if (mark == BULLET) "-" else mark) + " "
                        if (widths.size == f.level) widths.removeAt(widths.lastIndex)
                        s = " ".repeat(widths.sum()) + m + s
                        widths += m.length
                    } else {
                        s = " ".repeat(widths.sum()) + s
                    }
                } else {
                    widths.clear()
                }
                if (f.quote > 0) ">".repeat(f.quote) + (if (s.startsWith(">")) "" else " ") + s else s
            }
        }

    /** The HTML to send: one `<div>` a line, formatting as inline styles. */
    val html: String
        get() {
            val out = StringBuilder()
            var signature = false
            var quote = 0
            // The list open at each level.
            val open = mutableListOf<ListKind>()
            fun closeLists(level: Int) {
                while (open.size > level) out.append("</li></").append(if (open.removeAt(open.lastIndex) == ListKind.BULLET) "ul>" else "ol>")
            }
            fun closeQuotes(depth: Int) {
                while (quote > depth) {
                    out.append("</blockquote>")
                    quote--
                }
            }
            for (line in lines) {
                val f = line.format
                val level = if (f.list == null) 0 else f.level.coerceAtLeast(1)
                if (f.signature != signature || f.quote != quote) closeLists(0)
                if (f.signature != signature) {
                    closeQuotes(0)
                    out.append(if (f.signature) "<div class=\"gmail_signature\">" else "</div>")
                    signature = f.signature
                }
                closeQuotes(f.quote)
                while (quote < f.quote) {
                    out.append("<blockquote style=\"$BAR\">")
                    quote++
                }
                closeLists(level)
                if (f.list != null) {
                    if (open.size == level && open[level - 1] != f.list) closeLists(level - 1)
                    if (open.size == level) {
                        if (!f.continues) out.append("</li><li>")
                    } else {
                        while (open.size < level) {
                            out.append(if (f.list == ListKind.BULLET) "<ul><li>" else "<ol><li>")
                            open += f.list
                        }
                    }
                }
                val style = listOfNotNull(
                    f.align?.let { "text-align: ${it.css};" },
                    if (f.list == null && f.indent > 0) "margin-left: ${f.indent * INDENT_STEP}px;" else null,
                )
                out.append("<div dir=\"auto\"")
                if (style.isNotEmpty()) out.append(" style=\"").append(style.joinToString(" ")).append('"')
                out.append('>').append(content(line.runs).ifEmpty { "<br>" }).append("</div>")
            }
            closeLists(0)
            closeQuotes(0)
            if (signature) out.append("</div>")
            return out.toString()
        }

    companion object {
        const val BULLET = "•"
        const val MAX_INDENT = 8
        private const val INDENT_STEP = 40
        private const val NBSP = '\u00A0'
        internal const val BAR = "margin:0 0 0 .8ex;border-left:1px solid #ccc;padding-left:1ex"

        /** Text without formatting. */
        fun plain(s: String) = RichText(s.replace("\r\n", "\n").replace('\r', '\n').split('\n').map { Line(if (it.isEmpty()) emptyList() else listOf(Run(it))) })

        fun image(image: Image, style: Style = Style()) = Run(ComposeBody.PLACEHOLDER.toString(), style, image)

        /** Adds characters, to the last run if they look the same. */
        internal fun MutableList<Run>.add(s: String, style: Style) {
            if (s.isEmpty()) return
            val last = lastOrNull()
            if (last != null && last.image == null && last.style == style) this[lastIndex] = last.copy(text = last.text + s) else add(Run(s, style))
        }

        fun marks(formats: List<Format>): List<String?> {
            // The kind and count of the list open at each level.
            val open = mutableListOf<Pair<ListKind, Int>>()
            var quote = 0
            return formats.map { f ->
                val kind = f.list
                if (kind == null || f.level <= 0) {
                    open.clear()
                    return@map null
                }
                if (f.quote != quote) open.clear()
                quote = f.quote
                while (open.size > f.level) open.removeAt(open.lastIndex)
                if (f.continues && open.size == f.level) return@map null
                if (open.size == f.level && open[f.level - 1].first != kind) open[f.level - 1] = kind to 0
                while (open.size < f.level) open += kind to 0
                val n = open[f.level - 1].second + 1
                open[f.level - 1] = kind to n
                if (kind == ListKind.BULLET) BULLET else "$n."
            }
        }

        private fun bare(url: String) = url.trim().lowercase().removePrefix("https://").removePrefix("http://").removeSuffix("/")

        private fun content(runs: List<Run>): String {
            // Mail apps join spaces and drop those at a line's ends.
            var before = ' '
            val spaced = runs.map { r ->
                if (r.image != null) {
                    before = 'x'
                    r
                } else {
                    r.copy(text = r.text.replace("\t", "    ").map { c -> (if (c == ' ' && before == ' ') NBSP else c).also { before = it } }.joinToString(""))
                }
            }.toMutableList()
            spaced.lastOrNull()?.let { if (it.text.endsWith(' ')) spaced[spaced.lastIndex] = it.copy(text = it.text.dropLast(1) + NBSP) }

            val out = StringBuilder()
            var link: String? = null
            for (run in spaced) {
                val s = run.style
                if (s.link != link) {
                    if (link != null) out.append("</a>")
                    link = s.link
                    if (link != null) out.append("<a href=\"").append(ComposeBody.escape(link)).append("\">")
                }
                val css = listOf("color" to s.color, "background-color" to s.background, "font-family" to s.font, "font-size" to s.size)
                    .mapNotNull { (k, v) -> safe(v)?.let { "$k: $it;" } }.joinToString(" ")
                val tags = listOf(s.bold to "strong", s.italic to "em", s.underline to "u", s.strike to "s").filter { it.first }.map { it.second }
                if (css.isNotEmpty()) out.append("<span style=\"").append(ComposeBody.escape(css)).append("\">")
                tags.forEach { out.append("<$it>") }
                if (run.image != null) {
                    // The width attribute is for mail apps that ignore max-width.
                    val width = run.image.width?.let { " width=\"${it.coerceAtLeast(1)}\"" } ?: ""
                    out.append("<img src=\"cid:${ComposeBody.escape(run.image.cid)}\" alt=\"${ComposeBody.escape(run.image.name)}\"$width style=\"max-width:100%;height:auto\">")
                } else {
                    out.append(if (link == null) linked(run.text) else escaped(run.text))
                }
                tags.reversed().forEach { out.append("</$it>") }
                if (css.isNotEmpty()) out.append("</span>")
            }
            if (link != null) out.append("</a>")
            return out.toString()
        }

        private fun escaped(s: String) = ComposeBody.escape(s).replace(NBSP.toString(), "&nbsp;").replace("\u2028", "<br>")

        private val address = Regex("(?i)https?://[^\\s\u00A0<>\"，。；：！？、）】》」]+")

        /** Escaped text whose web addresses are links. */
        private fun linked(s: String): String {
            val out = StringBuilder()
            var last = 0
            for (m in address.findAll(s)) {
                val url = m.value.trimEnd('.', ',', ';', ':', '!', '?', ')', '\'')
                out.append(escaped(s.substring(last, m.range.first))).append("<a href=\"").append(ComposeBody.escape(url)).append("\">").append(ComposeBody.escape(url)).append("</a>")
                last = m.range.first + url.length
            }
            return out.append(escaped(s.substring(last))).toString()
        }

        /** A CSS value that cannot end the declaration it is in. */
        private fun safe(css: String?) = css?.takeIf { v -> v.isNotEmpty() && v.length < 200 && !v.contains("url", true) && v.all { it.isLetter() || it in "0123456789 #(),.%'\"-+/" } }

        private val colors = mapOf(
            "black" to 0x000000, "white" to 0xFFFFFF, "red" to 0xFF0000, "green" to 0x008000, "blue" to 0x0000FF, "yellow" to 0xFFFF00,
            "orange" to 0xFFA500, "purple" to 0x800080, "gray" to 0x808080, "grey" to 0x808080, "silver" to 0xC0C0C0, "maroon" to 0x800000,
            "navy" to 0x000080, "teal" to 0x008080, "lime" to 0x00FF00, "aqua" to 0x00FFFF, "cyan" to 0x00FFFF, "fuchsia" to 0xFF00FF,
            "magenta" to 0xFF00FF, "olive" to 0x808000, "pink" to 0xFFC0CB, "brown" to 0xA52A2A,
        )

        /** A CSS color as 0xRRGGBB; null when it is none, or not one of the ways mail programs write them. */
        fun rgb(css: String?): Int? {
            val c = css?.trim()?.lowercase() ?: return null
            if (c.startsWith("#")) {
                val hex = c.drop(1).let { h -> if (h.length == 3) h.map { "$it$it" }.joinToString("") else h }
                return if (hex.length == 6 || hex.length == 8) hex.take(6).toIntOrNull(16)?.takeIf { it >= 0 } else null
            }
            if (c.startsWith("rgb")) {
                val n = c.split(Regex("[^0-9.%]+")).mapNotNull { it.toDoubleOrNull() }
                if (n.size < 3 || (n.size > 3 && n[3] <= 0)) return null
                val (r, g, b) = n.map { it.coerceIn(0.0, 255.0).roundToInt() }
                return (r shl 16) or (g shl 8) or b
            }
            return colors[c]
        }

        private val sizes = mapOf("xx-small" to .7, "x-small" to .77, "small" to .9, "medium" to 1.0, "smaller" to .85, "larger" to 1.2,
            "large" to 1.35, "x-large" to 1.8, "xx-large" to 2.4, "xxx-large" to 3.0)
        private val units = listOf("px" to 14.0, "pt" to 10.5, "rem" to 1.0, "em" to 1.0, "%" to 100.0)

        /** How much larger than usual text of a CSS size is. */
        fun scale(size: String?): Double {
            val s = size?.trim()?.lowercase() ?: return 1.0
            sizes[s]?.let { return it }
            val (unit, usual) = units.firstOrNull { s.endsWith(it.first) } ?: return 1.0
            return s.removeSuffix(unit).trim().toDoubleOrNull()?.let { (it / usual).coerceIn(.6, 4.0) } ?: 1.0
        }

        /**
         * Reads HTML. What cannot be edited goes: tables become lines, images
         * not sent with the message are left out. [pasted] text comes without
         * the fonts and sizes of the page it was copied from.
         */
        fun html(html: String, pasted: Boolean = false) = RichText(HtmlReader(pasted).read(EmailHtml.sanitize(html).html))

        /**
         * Takes a message written in one of the apps apart: what was typed,
         * and the HTML of the message answered or forwarded below it, if any.
         * Both come cleaned.
         */
        fun split(message: String): Pair<String, String?> {
            val html = ComposeBody.named(EmailHtml.sanitize(message).html)
            var depth = 0
            var at = 0
            while (true) {
                val tag = HtmlTag.next(html, at) ?: return html to null
                at = tag.end
                if (tag.name !in setOf("div", "blockquote", "table")) continue
                if (tag.closes) {
                    depth = (depth - 1).coerceAtLeast(0)
                    continue
                }
                if (depth == 0 && tag.name == "div" && tag.hasClass("gmail_quote")) return html.substring(0, tag.start).trim().removeSuffix("<br>") to html.substring(tag.start)
                depth++
            }
        }
    }
}

/** A tag of cleaned HTML, in which a "<" always starts one. */
private class HtmlTag(val name: String, val closes: Boolean, val attributes: Map<String, String>, val start: Int, val end: Int) {
    operator fun get(name: String) = attributes[name]
    fun hasClass(name: String) = name in this["class"].orEmpty().split(' ')

    companion object {
        fun next(s: String, from: Int): HtmlTag? {
            val start = s.indexOf('<', from)
            if (start < 0) return null
            var i = start + 1
            fun word(stop: String): String {
                val at = i
                while (i < s.length && s[i] !in stop && !s[i].isWhitespace()) i++
                return s.substring(at, i)
            }
            val closes = s.startsWith("/", i)
            if (closes) i++
            val name = word(">/").lowercase()
            val attributes = mutableMapOf<String, String>()
            while (i < s.length && s[i] != '>') {
                if (s[i].isWhitespace() || s[i] == '/') {
                    i++
                    continue
                }
                val key = word("=>/").lowercase()
                var value = ""
                if (i < s.length && s[i] == '=') {
                    i++
                    if (i < s.length && s[i] == '"') {
                        val end = s.indexOf('"', i + 1).let { if (it < 0) s.length else it }
                        value = s.substring(i + 1, end)
                        i = minOf(end + 1, s.length)
                    } else {
                        value = word(">")
                    }
                } else if (key.isEmpty()) {
                    i++
                    continue
                }
                attributes.putIfAbsent(key, decode(value))
            }
            return HtmlTag(name, closes, attributes, start, minOf(i + 1, s.length))
        }

        private val entities = mapOf(
            "amp" to "&", "lt" to "<", "gt" to ">", "quot" to "\"", "apos" to "'", "nbsp" to "\u00A0", "copy" to "©", "reg" to "®", "trade" to "™",
            "hellip" to "…", "mdash" to "—", "ndash" to "–", "lsquo" to "‘", "rsquo" to "’", "ldquo" to "“", "rdquo" to "”", "laquo" to "«",
            "raquo" to "»", "bull" to "•", "middot" to "·", "euro" to "€", "pound" to "£", "yen" to "¥", "deg" to "°", "times" to "×", "rarr" to "→",
            "larr" to "←", "ensp" to " ", "emsp" to " ", "thinsp" to " ", "zwnj" to "\u200C", "zwj" to "\u200D", "shy" to "\u00AD", "eacute" to "é",
            "egrave" to "è", "agrave" to "à", "ccedil" to "ç", "auml" to "ä", "ouml" to "ö", "uuml" to "ü", "Auml" to "Ä", "Ouml" to "Ö",
            "Uuml" to "Ü", "szlig" to "ß", "ntilde" to "ñ", "iexcl" to "¡", "iquest" to "¿",
        )
        private val entity = Regex("&(#[xX][0-9a-fA-F]{1,8}|#[0-9]{1,9}|[a-zA-Z]{1,10});")

        fun decode(s: String): String = if ('&' !in s) s else entity.replace(s) { m ->
            val name = m.groupValues[1]
            val code = when {
                name.startsWith("#x", true) -> name.drop(2).toLongOrNull(16)
                name.startsWith("#") -> name.drop(1).toLongOrNull()
                else -> return@replace entities[name] ?: m.value
            }
            if (code != null && code in 1..0x10FFFF && code !in 0xD800..0xDFFF) String(Character.toChars(code.toInt())) else m.value
        }
    }
}

private class HtmlReader(private val pasted: Boolean) {
    private class Open(val name: String, val style: RichText.Style, val format: RichText.Format)

    private val lines = mutableListOf<RichText.Line>()
    private val stack = mutableListOf<Open>()
    private val current = mutableListOf<RichText.Run>()
    /** A list item that has no line yet. */
    private var item = false

    private val style get() = stack.lastOrNull()?.style ?: RichText.Style()
    private val format get() = stack.lastOrNull()?.format ?: RichText.Format()

    fun read(html: String): List<RichText.Line> {
        var at = 0
        while (true) {
            val tag = HtmlTag.next(html, at) ?: break
            text(html.substring(at, tag.start))
            at = tag.end
            if (tag.closes) close(tag.name)
            else if (tag.name == "style") at = html.indexOf("</style>", at).let { if (it < 0) html.length else it + 8 }
            else open(tag)
        }
        text(html.substring(at))
        endLine()
        return lines
    }

    /** Ends the line if there is anything on it, or if it [must]. */
    private fun endLine(must: Boolean = false) {
        current.lastOrNull()?.let {
            if (it.image == null && it.text.endsWith(' ')) {
                current.removeAt(current.lastIndex)
                if (it.text.length > 1) current += it.copy(text = it.text.dropLast(1))
            }
        }
        if (must || current.isNotEmpty()) {
            var f = format
            if (f.list != null) {
                f = f.copy(continues = !item)
                item = false
            }
            lines += RichText.Line(current.map { if (it.image == null) it.copy(text = it.text.replace('\u00A0', ' ')) else it }, f)
        }
        current.clear()
    }

    private fun text(raw: String) {
        if (raw.isEmpty()) return
        val s = StringBuilder()
        // Whitespace joins into one space; a no-break space stays.
        var space = current.lastOrNull().let { it == null || (it.image == null && it.text.endsWith(' ')) }
        for (c in HtmlTag.decode(raw)) {
            if (c in " \n\t\r\u000C") {
                if (!space) s.append(' ')
                space = true
            } else if (c != ComposeBody.PLACEHOLDER) {
                s.append(c)
                space = false
            }
        }
        with(RichText) { current.add(s.toString(), style) }
    }

    private fun open(tag: HtmlTag) {
        val name = tag.name
        when (name) {
            "br" -> return endLine(must = true)
            "img" -> return image(tag)
            "hr" -> return endLine()
            "col", "area", "wbr" -> return
        }
        val block = name in blocks
        if (block) {
            endLine()
            if (name == "li") closeItem() else if (stack.lastOrNull()?.name == "p") stack.removeAt(stack.lastIndex)
        }
        var s = style
        var f = format
        when (name) {
            "b", "strong" -> {
                val weight = css(tag["style"])["font-weight"] ?: "bold"
                // Google Docs wraps all it copies in a <b> that is not bold.
                if (weight != "normal" && (weight.toIntOrNull() ?: 700) >= 600) s = s.copy(bold = true)
            }
            "th", "h4", "h5", "h6" -> s = s.copy(bold = true)
            "i", "em", "cite", "dfn", "var" -> s = s.copy(italic = true)
            "u", "ins" -> s = s.copy(underline = true)
            "s", "strike", "del" -> s = s.copy(strike = true)
            "h1" -> s = s.copy(bold = true, size = "xx-large")
            "h2", "h3" -> s = s.copy(bold = true, size = "large")
            "font" -> s = s.copy(
                color = tag["color"] ?: s.color, font = tag["face"]?.takeIf { !pasted } ?: s.font, size = sizes[tag["size"]] ?: s.size,
            )
            "a" -> tag["href"]?.trim()?.takeIf { it.isNotEmpty() }?.let { s = s.copy(link = it) }
            "ul", "ol" -> f = f.copy(list = if (name == "ul") RichText.ListKind.BULLET else RichText.ListKind.NUMBER, level = f.level + 1, indent = 0)
            "blockquote" -> f = f.copy(quote = f.quote + 1)
            "center" -> f = f.copy(align = RichText.Align.CENTER)
            "div" -> if (tag.hasClass("gmail_signature")) f = f.copy(signature = true)
        }
        if (block) tag["align"]?.let { f = f.copy(align = RichText.Align.of(it.lowercase())) }
        val css = css(tag["style"])
        if (css.isNotEmpty()) {
            s = styled(tag.name, css, s)
            if (block) f = placed(tag.name, css, f)
        }
        stack += Open(name, s, f)
        if (name == "li") item = true
    }

    private fun styled(name: String, css: Map<String, String>, from: RichText.Style): RichText.Style {
        var s = from
        if (name != "b" && name != "strong") css["font-weight"]?.lowercase()?.let { s = s.copy(bold = it == "bold" || it == "bolder" || (it.toIntOrNull() ?: 400) >= 600) }
        css["font-style"]?.lowercase()?.let { s = s.copy(italic = it == "italic" || it.startsWith("oblique")) }
        // The underline of a link is how links look, not formatting.
        if (name != "a") (css["text-decoration-line"] ?: css["text-decoration"])?.lowercase()?.let {
            s = s.copy(underline = s.underline || "underline" in it, strike = s.strike || "line-through" in it)
        }
        // Black on white is how text looks anyway, here also in the dark.
        css["color"]?.let { c -> RichText.rgb(c)?.let { s = s.copy(color = if (it == 0) null else c) } }
        (css["background-color"] ?: css["background"])?.let { c -> RichText.rgb(c)?.let { s = s.copy(background = if (it == 0xFFFFFF) null else c) } }
        if (!pasted) {
            css["font-size"]?.let { s = s.copy(size = if (it.lowercase() in setOf("medium", "initial", "inherit")) null else it) }
            css["font-family"]?.let { s = s.copy(font = it) }
        }
        return s
    }

    private fun placed(name: String, css: Map<String, String>, from: RichText.Format): RichText.Format {
        var f = from
        css["text-align"]?.let { f = f.copy(align = RichText.Align.of(it.lowercase())) }
        if (name != "blockquote" && f.list == null) css["margin-left"]?.takeIf { it.endsWith("px") }?.dropLast(2)?.toDoubleOrNull()?.let {
            f = f.copy(indent = (it / 40).roundToInt().coerceIn(0, RichText.MAX_INDENT))
        }
        return f
    }

    private fun css(style: String?) = style.orEmpty().split(';').filter { ':' in it }.associate {
        it.substringBefore(':').trim().lowercase() to it.substringAfter(':').replace("!important", "").trim()
    }

    private fun image(tag: HtmlTag) {
        val cid = tag["src"]?.let(EmailHtml::cid) ?: return
        current += RichText.image(RichText.Image(cid, tag["alt"].orEmpty(), tag["width"]?.takeWhile { it.isDigit() }?.toIntOrNull()), style)
    }

    /** Ends the list item before this one, when its end tag was left out. */
    private fun closeItem() {
        if (stack.lastOrNull { it.name == "li" || it.name == "ul" || it.name == "ol" }?.name == "li") close("li")
    }

    private fun close(name: String) {
        if ((name == "td" || name == "th") && current.isNotEmpty()) text(" ")
        val i = stack.indexOfLast { it.name == name }
        if (i < 0) return
        if (name in blocks) endLine(must = name == "li" && item)
        while (stack.size > i) stack.removeAt(stack.lastIndex)
    }

    private companion object {
        val blocks = setOf("address", "article", "aside", "blockquote", "center", "dd", "div", "dl", "dt", "figure", "figcaption", "footer", "h1", "h2",
            "h3", "h4", "h5", "h6", "header", "hr", "li", "main", "nav", "ol", "p", "pre", "section", "table", "tbody", "tfoot", "thead", "tr", "ul")
        val sizes = mapOf("1" to "x-small", "2" to "small", "4" to "large", "5" to "x-large", "6" to "xx-large", "7" to "xx-large")
    }
}
