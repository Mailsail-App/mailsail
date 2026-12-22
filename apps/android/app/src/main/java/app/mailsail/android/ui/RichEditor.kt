package app.mailsail.android.ui

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import app.mailsail.android.core.ComposeBody
import app.mailsail.android.core.InlineImage
import app.mailsail.android.core.OutboxAttachment
import app.mailsail.android.core.RichText
import app.mailsail.android.core.RichText.Companion.add
import app.mailsail.android.core.RichText.Format
import app.mailsail.android.core.RichText.ListKind
import app.mailsail.android.core.RichText.Style

/**
 * The text of a message being written, with its formatting and images. It
 * knows how each character looks and how each line sits; the text view
 * ([Surface]) shows that and tells what is typed. It outlives the view when
 * the phone is turned.
 */
class RichEditor {
    /** The text view. */
    interface Surface {
        fun replace(from: Int, to: Int, text: String)
        fun select(from: Int, to: Int)
        /** Shows the formatting again. */
        fun render()
        fun focus()
    }

    enum class Mark(val on: (Style) -> Boolean, val set: (Style, Boolean) -> Style) {
        BOLD({ it.bold }, { s, v -> s.copy(bold = v) }),
        ITALIC({ it.italic }, { s, v -> s.copy(italic = v) }),
        UNDERLINE({ it.underline }, { s, v -> s.copy(underline = v) }),
        STRIKE({ it.strike }, { s, v -> s.copy(strike = v) }),
    }

    class LineAt(val from: Int, val to: Int, val format: Format, val mark: String?)
    class RunAt(val from: Int, val to: Int, val style: Style, val cid: String?)
    class LinkAt(val from: Int, val to: Int, val text: String, val url: String)

    private data class Cell(val style: Style, val cid: String? = null)
    private class Kept(val text: String, val cells: List<Cell>, val formats: List<Format>, val from: Int, val to: Int)

    var surface: Surface? = null

    /** What is written. */
    var content by mutableStateOf(RichText.plain(""))
        private set
    /** The images in the text, in order. */
    var images by mutableStateOf(emptyList<InlineImage>())
        private set
    /** What is typed next looks like this, or the start of the selection does. */
    var style by mutableStateOf(Style())
        private set
    var format by mutableStateOf(Format())
        private set

    private val chars = StringBuilder()
    private val cells = ArrayList<Cell>()
    /** One for each line. */
    private val formats = arrayListOf(Format())
    /** Every image so far, by Content-ID: one deleted can come back with undo. */
    private val known = mutableMapOf<String, InlineImage>()
    /** Formatting chosen with nothing selected, for what is typed at this place. */
    private var pending: Pair<Int, Style>? = null

    var from = 0
        private set
    var to = 0
        private set

    val characters get() = chars.toString()
    val length get() = chars.length
    fun image(cid: String?) = known[cid]

    // Lines and runs, to show them.

    val lines: List<LineAt>
        get() {
            val marks = RichText.marks(formats)
            var at = 0
            return formats.mapIndexed { i, f ->
                val end = lineEnd(at)
                LineAt(at, minOf(end + 1, chars.length), f, marks[i]).also { at = end + 1 }
            }
        }

    val runs: List<RunAt>
        get() = buildList {
            var at = 0
            while (at < cells.size) {
                var end = at + 1
                while (end < cells.size && cells[at].cid == null && cells[end] == cells[at]) end++
                add(RunAt(at, end, cells[at].style, cells[at].cid))
                at = end
            }
        }

    private fun lineStart(at: Int) = chars.lastIndexOf("\n", at - 1).let { if (at <= 0) 0 else it + 1 }
    private fun lineEnd(at: Int) = chars.indexOf("\n", at).let { if (it < 0) chars.length else it }
    private fun lineOf(at: Int) = (0 until at).count { chars[it] == '\n' }
    private fun styleAt(i: Int) = cells.getOrNull(i)?.style

    // Changes to the characters.

    /** [lines]: the format of each line of [text], when it has its own. */
    private fun splice(from: Int, to: Int, text: String, new: List<Cell>, lines: List<Format>? = null, tell: Boolean = true) {
        val line = lineOf(from)
        val gone = (from until to).count { chars[it] == '\n' }
        // When whole lines go, the one after them stays what it is.
        val base = if (text.isEmpty() && gone > 0 && from == lineStart(from)) formats[line + gone] else formats[line]
        val now = lines ?: List(text.count { it == '\n' } + 1) { if (it == 0) base else base.copy(continues = false) }
        chars.replace(from, to, text)
        cells.subList(from, to).clear()
        cells.addAll(from, new)
        formats.subList(line, line + gone + 1).clear()
        formats.addAll(line, now)
        if (tell) surface?.replace(from, to, text)
    }

    private fun cellsOf(text: String, style: Style) = List(text.length) { Cell(style) }

    private fun flat(rich: RichText): Pair<String, List<Cell>> {
        val text = StringBuilder()
        val out = ArrayList<Cell>()
        rich.lines.forEachIndexed { i, line ->
            for (run in line.runs) {
                text.append(run.text)
                repeat(run.text.length) { out += Cell(run.style, run.image?.cid) }
            }
            if (i < rich.lines.lastIndex) {
                text.append('\n')
                out += Cell(line.runs.lastOrNull()?.style ?: Style())
            }
        }
        return text.toString() to out
    }

    // Typing.

    private class Typed(val at: Int, val removed: String, val text: String)

    private var typed: Typed? = null

    /** The text view put [text] in place of [before] characters at [start]. [changed] follows. */
    fun typed(start: Int, before: Int, text: String) {
        // Keyboards write a whole word again to add a letter.
        val most = minOf(before, text.length)
        var head = 0
        while (head < most && chars[start + head] == text[head]) head++
        var end = 0
        while (end < most - head && chars[start + before - 1 - end] == text[text.length - 1 - end]) end++
        val at = start + head
        val until = start + before - end
        val new = text.substring(head, text.length - end)
        if (at == until && new.isEmpty()) return
        remember(typing = true, breaks = new.any { it.isWhitespace() })
        val look = pending?.takeIf { it.first == at }?.second ?: (if (until > at) styleAt(at) else null) ?: style
        typed = Typed(at, chars.substring(at, until), new)
        splice(at, until, new, cellsOf(new, look), tell = false)
        pending = null
    }

    /** The text view is done changing; [composing]: the keyboard is still at a word. */
    fun changed(from: Int, to: Int, composing: Boolean) {
        this.from = from
        this.to = to
        typed?.let(::follow)
        typed = null
        finish(composing)
    }

    /** What some keys do beside typing. */
    private fun follow(t: Typed) {
        val line = lineOf(t.at)
        val f = formats[line]
        val start = lineStart(t.at)
        when {
            // Return on an empty line of a list or quote leaves it.
            t.text == "\n" && t.removed.isEmpty() && f.sits && blank(start) && blank(t.at + 1) -> {
                splice(t.at, t.at + 1, "", emptyList())
                from = t.at
                to = t.at
                surface?.select(from, to)
                stepOut(f)
            }
            t.text == " " && t.removed.isEmpty() && f.list == null -> {
                val kind = when (chars.substring(start, t.at).trim(FILL)) {
                    "-", "*" -> ListKind.BULLET
                    "1." -> ListKind.NUMBER
                    else -> return
                }
                remember()
                splice(start, t.at + 1, "", emptyList())
                from = start
                to = start
                surface?.select(from, to)
                formats[line] = f.listed(kind)
            }
            // Backspace, by keyboards that do not ask first.
            t.text.isEmpty() && t.removed == "$FILL" && t.at == start && f.sits -> stepOut(f)
        }
    }

    private val Format.sits get() = list != null || quote > 0 || indent > 0

    private fun blank(start: Int) = chars.substring(start, lineEnd(start)).all { it == FILL }

    /** Backspace at the start of an indented line brings it out a step. */
    fun backspace(): Boolean {
        val start = lineStart(from)
        if (from != to || chars.substring(start, from).any { it != FILL }) return false
        val f = formats[lineOf(from)]
        if (!f.sits) return false
        remember()
        stepOut(f)
        finish()
        return true
    }

    private fun stepOut(f: Format) = eachLine { if (f.list != null || f.indent > 0) it.moved(-1) else it.copy(quote = it.quote - 1) }

    /** The selection moved. */
    fun select(from: Int, to: Int) {
        this.from = from
        this.to = to
        look()
    }

    /** What is typed next looks like what is before it. */
    private fun look() {
        val line = lineStart(from)
        val f = formats[lineOf(from)]
        if (format != f) format = f
        pending?.let { (at, s) ->
            if (from == to && at == from) {
                style = s
                return
            }
            pending = null
        }
        var found = styleAt(if (to > from || from == line) from else from - 1) ?: styleAt(from - 1) ?: style
        // Text after a link is not more of it.
        if (from == to && found.link != null && (from == line || styleAt(from)?.link != found.link)) found = found.copy(link = null)
        if (style != found) style = found
    }

    private fun finish(composing: Boolean = false) {
        fill(composing)
        content = read(0, chars.length)
        images = content.images.mapNotNull { known[it.cid] }
        look()
        surface?.render()
    }

    /**
     * Android cannot indent a last line that is empty: a character without
     * width stands in it. It goes again when there is something else.
     */
    private fun fill(composing: Boolean) {
        val (a, b) = from to to
        val last = lineStart(chars.length)
        val needed = formats.last().let { it.sits || it.align != null }
        if (!composing) {
            for (i in chars.indices.reversed()) {
                if (chars[i] != FILL || (i == last && needed && blank(last) && chars.length == last + 1)) continue
                splice(i, i + 1, "", emptyList(), formats.subList(lineOf(i), lineOf(i) + 1).toList())
                if (i < from) from--
                if (i < to) to--
            }
        }
        if (needed && lineStart(chars.length) == chars.length) {
            val end = chars.length
            splice(end, end, "$FILL", cellsOf("$FILL", style))
            if (pending?.first == end) pending = end + 1 to pending!!.second
            if (from == end) from++
            if (to == end) to++
        }
        if (from != a || to != b) surface?.select(from, to)
    }

    private fun read(from: Int, to: Int): RichText {
        val out = mutableListOf<RichText.Line>()
        var runs = mutableListOf<RichText.Run>()
        var line = lineOf(from)
        for (i in from until to) {
            val c = chars[i]
            val cell = cells[i]
            val image = known[cell.cid]
            when {
                c == '\n' -> {
                    out += RichText.Line(runs, formats[line++])
                    runs = mutableListOf()
                }
                image != null -> runs += RichText.image(image.shown, cell.style)
                c != FILL && c != ComposeBody.PLACEHOLDER -> runs.add(c.toString(), cell.style)
            }
        }
        out += RichText.Line(runs, formats[line])
        return RichText(out)
    }

    // Undo.

    private val past = ArrayDeque<Kept>()
    private val future = ArrayDeque<Kept>()
    private var typing = false

    private fun kept() = Kept(chars.toString(), cells.toList(), formats.toList(), from, to)

    /** To call before a change. What is typed in one go is one step. */
    private fun remember(typing: Boolean = false, breaks: Boolean = false) {
        if (!(typing && this.typing)) {
            past += kept()
            if (past.size > 100) past.removeFirst()
        }
        this.typing = typing && !breaks
        future.clear()
    }

    private fun go(back: ArrayDeque<Kept>, forth: ArrayDeque<Kept>) {
        val k = back.removeLastOrNull() ?: return
        forth += kept()
        typing = false
        pending = null
        splice(0, chars.length, k.text, k.cells, k.formats)
        from = k.from
        to = k.to
        surface?.select(from, to)
        finish()
    }

    fun undo() = go(past, future)
    fun redo() = go(future, past)

    // What the formatting bar does.

    /** Formats the selection, or what is typed next. */
    fun apply(change: (Style) -> Style) {
        if (from == to) {
            val s = change(style)
            pending = from to s
            style = s
            return
        }
        remember()
        for (i in from until to) cells[i] = cells[i].copy(style = change(cells[i].style))
        finish()
    }

    fun toggle(mark: Mark) {
        val on = if (from == to) mark.on(style) else (from until to).all { mark.on(cells[it].style) }
        apply { mark.set(it, !on) }
    }

    private fun eachLine(change: (Format) -> Format) {
        val last = lineOf(if (to > from && lineStart(to) == to) to - 1 else to)
        for (i in lineOf(from)..last) formats[i] = change(formats[i])
    }

    /** Changes the lines the selection touches. */
    private fun applyLines(change: (Format) -> Format) {
        remember()
        eachLine(change)
        finish()
    }

    private fun Format.listed(kind: ListKind?) = copy(list = kind, level = if (kind == null) 0 else level.coerceAtLeast(1), continues = false, indent = 0)

    private fun Format.moved(by: Int): Format = when {
        list == null -> copy(indent = (indent + by).coerceIn(0, RichText.MAX_INDENT))
        level + by < 1 -> copy(list = null, level = 0, continues = false)
        else -> copy(level = (level + by).coerceAtMost(RichText.MAX_INDENT))
    }

    fun toggleList(kind: ListKind) {
        val to = if (format.list == kind) null else kind
        applyLines { it.listed(to) }
    }

    fun toggleQuote() {
        val depth = if (format.quote == 0) 1 else 0
        applyLines { it.copy(quote = depth) }
    }

    fun align(align: RichText.Align?) = applyLines { it.copy(align = align) }

    fun indent(by: Int) = applyLines { it.moved(by) }

    /** Takes formatting off the selection, or off what is typed next. */
    fun clear() {
        if (to > from) {
            remember()
            eachLine { it.copy(align = null, indent = 0, quote = 0) }
            for (i in from until to) cells[i] = cells[i].copy(style = Style(link = cells[i].style.link))
            finish()
        } else {
            apply { Style(link = it.link) }
        }
    }

    /** The link the selection is in, and its text, to change it. */
    fun linkAtSelection(): LinkAt {
        val i = if (from == to && styleAt(from)?.link == null) from - 1 else from
        styleAt(i)?.link?.let { url ->
            var a = i
            var b = i + 1
            while (styleAt(a - 1)?.link == url) a--
            while (styleAt(b)?.link == url) b++
            return LinkAt(a, b, chars.substring(a, b), url)
        }
        val text = chars.substring(from, to).replace("$FILL", "")
        if (text.isEmpty() || '\n' in text || ComposeBody.PLACEHOLDER in text) return LinkAt(to, to, "", "")
        return LinkAt(from, to, text, if (text.startsWith("http", true)) text else "")
    }

    /** Makes the text at [at] a link; an empty [url] makes it text again. */
    fun setLink(at: LinkAt, text: String, url: String) {
        if (at.to > chars.length) return
        var address = url.trim()
        if (address.isNotEmpty() && !scheme.containsMatchIn(address)) address = (if ('@' in address && '/' !in address) "mailto:" else "https://") + address
        if (address.isNotEmpty() && listOf("http://", "https://", "mailto:", "tel:").none { address.startsWith(it, true) }) return
        val shown = text.replace('\n', ' ').ifEmpty { url.trim() }
        if (shown.isEmpty()) return
        remember()
        val look = (styleAt(at.from) ?: style).copy(link = address.ifEmpty { null })
        put(at.from, at.to, shown, cellsOf(shown, look))
    }

    /** Replaces text and puts the cursor after it. */
    private fun put(a: Int, b: Int, text: String, new: List<Cell>, lines: List<Format>? = null) {
        splice(a, b, text, new, lines)
        pending = null
        from = a + text.length
        to = from
        surface?.select(from, to)
        finish()
    }

    /** Puts text in place of the selection, as when it is pasted. Its lines take the format of the line it lands in unless they have their own. */
    fun insert(rich: RichText) {
        val new = rich.keepingImages { it.cid in known }
        val (text, look) = flat(new)
        if (text.isEmpty()) return
        val here = formats[lineOf(from)]
        val inLine = !(chars.substring(lineStart(from), from).all { it == FILL })
        remember()
        put(from, to, text, look, new.lines.mapIndexed { i, l -> if (l.format == Format() || (i == 0 && inLine)) here else l.format })
    }

    /** Puts an image at the cursor, on a line of its own. */
    fun insert(image: InlineImage) {
        known[image.cid] = image
        val lead = if (chars.substring(lineStart(from), from).any { it != FILL }) "\n" else ""
        remember()
        put(from, to, lead + ComposeBody.PLACEHOLDER + "\n", cellsOf(lead, Style()) + Cell(Style(), image.cid) + Cell(Style()))
    }

    /** Takes an image out of the text and returns its file, for an attachment. */
    fun remove(cid: String): OutboxAttachment? {
        val i = cells.indexOfFirst { it.cid == cid }
        if (i < 0) return null
        remember()
        put(i, i + 1, "", emptyList())
        return known[cid]?.file?.withCid(null)
    }

    /** Shows a message as it was left, its images in their places. */
    fun restore(rich: RichText, images: List<InlineImage> = emptyList()) {
        images.forEach { known[it.cid] = it }
        val kept = rich.keepingImages { it.cid in known }
        val (text, look) = flat(kept)
        splice(0, chars.length, text, look, kept.lines.map { it.format }.ifEmpty { listOf(Format()) })
        from = 0
        to = 0
        surface?.select(0, 0)
        finish()
        past.clear()
        future.clear()
        typing = false
    }

    /** The selection, to copy: the HTML names its images by Content-ID, so they are found again when it is pasted here. */
    fun selected(): RichText {
        val text = read(from, to)
        // Part of a line is text, not a list item.
        return if (text.lines.size == 1) RichText(text.lines.map { it.copy(format = Format()) }) else text
    }

    companion object {
        /** Stands in an empty last line. */
        const val FILL = '\u200B'
        private val scheme = Regex("(?i)^[a-z][a-z0-9+.-]*:")
    }
}
