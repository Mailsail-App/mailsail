package app.mailsail.android.ui

import android.annotation.SuppressLint
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.Rect
import android.graphics.RectF
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.text.Editable
import android.text.InputType
import android.text.Layout
import android.text.TextPaint
import android.text.TextWatcher
import android.text.style.AlignmentSpan
import android.text.style.LeadingMarginSpan
import android.text.style.MetricAffectingSpan
import android.text.style.ReplacementSpan
import android.text.style.UpdateLayout
import android.view.KeyEvent
import android.view.MotionEvent
import android.view.inputmethod.BaseInputConnection
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputConnection
import android.view.inputmethod.InputConnectionWrapper
import android.view.inputmethod.InputMethodManager
import android.widget.EditText
import app.mailsail.android.core.RichText
import kotlin.math.roundToInt

/** Marks what is drawn from the editor, to tell it from what keyboards add. */
private interface MailSpan

/** How characters look. */
private data class LookSpan(val style: RichText.Style, val accent: Int) : MetricAffectingSpan(), MailSpan {
    override fun updateMeasureState(p: TextPaint) {
        MailFont.named(style.font)?.family?.let { p.typeface = Typeface.create(it, Typeface.NORMAL) }
        val look = (if (style.bold) Typeface.BOLD else 0) or (if (style.italic) Typeface.ITALIC else 0)
        if (look != 0) {
            val face = Typeface.create(p.typeface ?: Typeface.DEFAULT, look)
            // Fonts without a bold or slanted cut are made so.
            val missing = look and face.style.inv()
            p.isFakeBoldText = missing and Typeface.BOLD != 0
            if (missing and Typeface.ITALIC != 0) p.textSkewX = -0.25f
            p.typeface = face
        }
        p.textSize *= RichText.scale(style.size).toFloat()
    }

    override fun updateDrawState(p: TextPaint) {
        updateMeasureState(p)
        if (style.link != null) p.color = accent
        opaque(style.background)?.let {
            p.bgColor = it
            // Highlights are light: text on them stays dark at night.
            if (bright(it)) p.color = 0xFF000000.toInt()
        }
        opaque(style.color)?.let { p.color = it }
        if (style.underline || style.link != null) p.isUnderlineText = true
        if (style.strike) p.isStrikeThruText = true
    }

    private fun bright(c: Int) = (c shr 16 and 255) * 3 + (c shr 8 and 255) * 6 + (c and 255) > 1500
}

/** A CSS color to draw with. */
fun opaque(css: String?): Int? = RichText.rgb(css)?.let { it or 0xFF000000.toInt() }

/** How a line sits, with its list mark and the bars of quotes. */
private data class SitSpan(val format: RichText.Format, val mark: String?, val density: Float) : LeadingMarginSpan, AlignmentSpan, UpdateLayout, MailSpan {
    private fun dp(n: Int) = (n * density).roundToInt()

    override fun getLeadingMargin(first: Boolean) = dp(format.quote * 16 + if (format.list == null) format.indent * 28 else format.level * 26)

    override fun getAlignment() = when (format.align) {
        RichText.Align.CENTER -> Layout.Alignment.ALIGN_CENTER
        RichText.Align.RIGHT -> Layout.Alignment.ALIGN_OPPOSITE
        null -> Layout.Alignment.ALIGN_NORMAL
    }

    override fun drawLeadingMargin(c: Canvas, p: Paint, x: Int, dir: Int, top: Int, baseline: Int, bottom: Int, text: CharSequence, start: Int, end: Int, first: Boolean, layout: Layout?) {
        val color = p.color
        val style = p.style
        p.style = Paint.Style.FILL
        p.color = 0x80808080.toInt()
        for (q in 0 until format.quote) {
            val at = x + dir * dp(q * 16 + 2)
            c.drawRect(minOf(at, at + dir * dp(2)).toFloat(), top.toFloat(), maxOf(at, at + dir * dp(2)).toFloat(), bottom.toFloat(), p)
        }
        p.color = color
        if (first && mark != null) {
            val edge = x + dir * (getLeadingMargin(true) - dp(7))
            c.drawText(mark, if (dir > 0) edge - p.measureText(mark) else edge.toFloat(), baseline.toFloat(), p)
        }
        p.style = style
    }
}

/** An image among the text, as wide as the text at most. */
private data class PictureSpan(val cid: String, val bitmap: Bitmap?, val width: Int, val room: Int) : ReplacementSpan(), MailSpan {
    private val w get() = minOf(width, room).coerceAtLeast(1)
    private val h get() = if (bitmap == null) w / 2 else (w.toLong() * bitmap.height / bitmap.width).toInt().coerceAtLeast(1)

    override fun getSize(p: Paint, text: CharSequence?, start: Int, end: Int, fm: Paint.FontMetricsInt?): Int {
        fm?.apply {
            ascent = -h
            top = ascent
            descent = 0
            bottom = 0
        }
        return w
    }

    override fun draw(c: Canvas, text: CharSequence?, start: Int, end: Int, x: Float, top: Int, y: Int, bottom: Int, p: Paint) {
        val box = RectF(x, (y - h).toFloat(), x + w, y.toFloat())
        if (bitmap != null) {
            c.drawBitmap(bitmap, null, box, smooth)
        } else {
            val color = p.color
            p.color = 0x20808080
            c.drawRect(box, p)
            p.color = color
        }
    }

    private companion object {
        val smooth = Paint(Paint.FILTER_BITMAP_FLAG)
    }
}

/** The text view of a [RichEditor]. */
@SuppressLint("ViewConstructor", "AppCompatCustomView")
class RichEditText(context: Context, private val editor: RichEditor) : EditText(context), RichEditor.Surface {
    /** The images as far as they are read, by Content-ID. */
    var pictures: Map<String, Bitmap> = emptyMap()
        set(value) {
            if (field != value) {
                field = value
                render()
            }
        }
    var accent = 0
        set(value) {
            if (field != value) {
                field = value
                highlightColor = value and 0xFFFFFF or 0x40000000
                textCursorDrawable = GradientDrawable().apply {
                    setColor(value)
                    setSize((2 * density).roundToInt(), 0)
                }
                render()
            }
        }
    /** An image was tapped: its Content-ID and the place. */
    var onPicture: (String, Float, Float) -> Unit = { _, _, _ -> }
    /** The cursor went to this place in the view. */
    var onCursor: (Rect) -> Unit = {}
    var onLinkKey: () -> Unit = {}

    private val density = resources.displayMetrics.density
    /** The text is being changed from the editor, not typed. */
    private var busy = false
    /** False while the superclass is being made, which calls back already. */
    private val made = true
    private var room = 0

    init {
        background = null
        setPadding(0, 0, 0, 0)
        gravity = android.view.Gravity.TOP or android.view.Gravity.START
        inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_MULTI_LINE or InputType.TYPE_TEXT_FLAG_CAP_SENTENCES or InputType.TYPE_TEXT_FLAG_AUTO_CORRECT
        imeOptions = EditorInfo.IME_FLAG_NO_EXTRACT_UI or EditorInfo.IME_FLAG_NO_FULLSCREEN
        // The editor keeps it.
        isSaveEnabled = false
        setText(editor.characters, BufferType.EDITABLE)
        setSelection(editor.from, editor.to)
        addTextChangedListener(object : TextWatcher {
            override fun beforeTextChanged(s: CharSequence, start: Int, count: Int, after: Int) = Unit
            override fun onTextChanged(s: CharSequence, start: Int, before: Int, count: Int) {
                if (!busy) editor.typed(start, before, s.substring(start, start + count))
            }
            override fun afterTextChanged(s: Editable) {
                if (!busy) editor.changed(selectionStart.coerceAtLeast(0), selectionEnd.coerceAtLeast(0), BaseInputConnection.getComposingSpanStart(s) >= 0)
            }
        })
        editor.surface = this
    }

    fun release() {
        if (editor.surface === this) editor.surface = null
    }

    // RichEditor.Surface

    override fun replace(from: Int, to: Int, text: String) {
        val was = busy
        busy = true
        editableText.replace(from, to, text)
        busy = was
    }

    override fun select(from: Int, to: Int) {
        val was = busy
        busy = true
        setSelection(from, to)
        busy = was
    }

    override fun focus() {
        requestFocus()
        post { context.getSystemService(InputMethodManager::class.java)?.showSoftInput(this, 0) }
    }

    /** Brings the spans in line with the editor, leaving alone those that are right. */
    override fun render() {
        val text = editableText ?: return
        if (text.length != editor.length) return
        val want = HashMap<Triple<Int, Int, MailSpan>, MailSpan>()
        fun put(from: Int, to: Int, span: MailSpan) {
            if (to > from) want[Triple(from, to, span)] = span
        }
        val plain = RichText.Format()
        for (l in editor.lines) if (l.format.copy(signature = false) != plain) put(l.from, l.to, SitSpan(l.format.copy(signature = false), l.mark, density))
        for (r in editor.runs) {
            val image = editor.image(r.cid)
            if (image != null) put(r.from, r.to, PictureSpan(image.cid, pictures[image.cid], (image.shown.width!! * density).roundToInt(), room))
            else if (r.style != RichText.Style()) put(r.from, r.to, LookSpan(r.style, accent))
        }
        for (s in text.getSpans(0, text.length, MailSpan::class.java)) {
            if (want.remove(Triple(text.getSpanStart(s), text.getSpanEnd(s), s)) == null) text.removeSpan(s)
        }
        for ((at, span) in want) text.setSpan(span, at.first, at.second, Editable.SPAN_EXCLUSIVE_EXCLUSIVE)
    }

    override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
        val w = MeasureSpec.getSize(widthMeasureSpec) - totalPaddingLeft - totalPaddingRight
        if (w > 0 && w != room) {
            room = w
            render()
        }
        super.onMeasure(widthMeasureSpec, heightMeasureSpec)
    }

    // What the person does

    override fun onSelectionChanged(selStart: Int, selEnd: Int) {
        super.onSelectionChanged(selStart, selEnd)
        if (!made) return
        if (!busy && selStart >= 0 && length() == editor.length) editor.select(minOf(selStart, selEnd), maxOf(selStart, selEnd))
        post(::showCursor)
    }

    override fun onSizeChanged(w: Int, h: Int, oldw: Int, oldh: Int) {
        super.onSizeChanged(w, h, oldw, oldh)
        post(::showCursor)
    }

    fun showCursor() {
        val l = layout ?: return
        val at = selectionEnd
        if (!isFocused || at < 0 || at > length()) return
        val line = l.getLineForOffset(at)
        val x = l.getPrimaryHorizontal(at).toInt() + totalPaddingLeft
        onCursor(Rect(x, l.getLineTop(line) + totalPaddingTop, x + 1, l.getLineBottom(line) + totalPaddingTop))
    }

    override fun onCreateInputConnection(info: EditorInfo): InputConnection? {
        val made = super.onCreateInputConnection(info) ?: return null
        return object : InputConnectionWrapper(made, true) {
            override fun deleteSurroundingText(before: Int, after: Int) =
                (before == 1 && after == 0 && editor.backspace()) || super.deleteSurroundingText(before, after)
            override fun deleteSurroundingTextInCodePoints(before: Int, after: Int) =
                (before == 1 && after == 0 && editor.backspace()) || super.deleteSurroundingTextInCodePoints(before, after)
        }
    }

    override fun onKeyDown(key: Int, event: KeyEvent): Boolean {
        if (key == KeyEvent.KEYCODE_DEL && event.hasNoModifiers() && editor.backspace()) return true
        if (key == KeyEvent.KEYCODE_TAB && editor.format.list != null) {
            editor.indent(if (event.isShiftPressed) -1 else 1)
            return true
        }
        return super.onKeyDown(key, event)
    }

    override fun onKeyShortcut(key: Int, event: KeyEvent): Boolean {
        val shift = event.isShiftPressed
        when (key) {
            KeyEvent.KEYCODE_B -> editor.toggle(RichEditor.Mark.BOLD)
            KeyEvent.KEYCODE_I -> editor.toggle(RichEditor.Mark.ITALIC)
            KeyEvent.KEYCODE_U -> editor.toggle(RichEditor.Mark.UNDERLINE)
            KeyEvent.KEYCODE_K -> onLinkKey()
            KeyEvent.KEYCODE_Z -> if (shift) editor.redo() else editor.undo()
            KeyEvent.KEYCODE_Y -> editor.redo()
            KeyEvent.KEYCODE_7 -> if (shift) editor.toggleList(RichText.ListKind.NUMBER) else return super.onKeyShortcut(key, event)
            KeyEvent.KEYCODE_8 -> if (shift) editor.toggleList(RichText.ListKind.BULLET) else return super.onKeyShortcut(key, event)
            KeyEvent.KEYCODE_BACKSLASH -> editor.clear()
            else -> return super.onKeyShortcut(key, event)
        }
        return true
    }

    override fun onTextContextMenuItem(id: Int): Boolean {
        val board = context.getSystemService(ClipboardManager::class.java)
        when (id) {
            android.R.id.undo -> editor.undo()
            android.R.id.redo -> editor.redo()
            android.R.id.copy, android.R.id.cut -> {
                if (selectionStart == selectionEnd) return super.onTextContextMenuItem(id)
                val text = editor.selected()
                // Its HTML is marked as written here.
                board.setPrimaryClip(ClipData.newHtmlText(null, text.plain, OWN + text.html))
                if (id == android.R.id.cut) editableText.delete(selectionStart.coerceAtMost(selectionEnd), selectionStart.coerceAtLeast(selectionEnd))
                else setSelection(maxOf(selectionStart, selectionEnd))
            }
            android.R.id.paste, android.R.id.pasteAsPlainText -> {
                val item = board.primaryClip?.takeIf { it.itemCount > 0 }?.getItemAt(0) ?: return super.onTextContextMenuItem(id)
                val html = item.htmlText?.takeIf { id == android.R.id.paste }
                val rich = html?.let { RichText.html(it, pasted = OWN !in it) }?.takeIf { it.text.isNotBlank() }
                editor.insert(rich ?: RichText.plain((item.coerceToText(context) ?: "").toString()))
            }
            else -> return super.onTextContextMenuItem(id)
        }
        return true
    }

    @SuppressLint("ClickableViewAccessibility")
    override fun onTouchEvent(event: MotionEvent): Boolean {
        val done = super.onTouchEvent(event)
        if (event.action == MotionEvent.ACTION_UP && event.eventTime - event.downTime < 400) pictureAt(event.x, event.y)?.let { onPicture(it, event.x, event.y) }
        return done
    }

    private fun pictureAt(x: Float, y: Float): String? {
        val l = layout ?: return null
        val left = x - totalPaddingLeft
        val top = y - totalPaddingTop
        if (top < 0 || top > l.height) return null
        val line = l.getLineForVertical(top.toInt())
        val text = editableText
        return text.getSpans(l.getLineStart(line), l.getLineEnd(line), PictureSpan::class.java).firstOrNull {
            val from = l.getPrimaryHorizontal(text.getSpanStart(it))
            left >= from && left <= from + minOf(it.width, room)
        }?.cid
    }

    private companion object {
        const val OWN = "<!--mailsail-->"
    }
}
