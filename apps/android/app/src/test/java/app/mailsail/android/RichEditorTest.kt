package app.mailsail.android

import app.mailsail.android.core.InlineImage
import app.mailsail.android.core.OutboxAttachment
import app.mailsail.android.core.RichText
import app.mailsail.android.ui.RichEditor
import app.mailsail.android.ui.RichEditor.Mark
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class RichEditorTest {
    /** Behaves like the text view: holds the characters and the selection, and tells what is typed. */
    private class Screen(val editor: RichEditor = RichEditor()) : RichEditor.Surface {
        val text = StringBuilder(editor.characters)
        var from = 0
        var to = 0

        init {
            editor.surface = this
        }

        override fun replace(from: Int, to: Int, text: String) {
            this.text.replace(from, to, text)
        }
        override fun select(from: Int, to: Int) {
            this.from = from
            this.to = to
        }
        override fun render() = assertEquals(text.toString(), editor.characters)
        override fun focus() {}

        fun put(start: Int, before: Int, s: String, composing: Boolean = false) {
            text.replace(start, start + before, s)
            from = start + s.length
            to = from
            editor.typed(start, before, s)
            editor.changed(from, to, composing)
        }

        fun type(s: String) = s.forEach { put(from, to - from, it.toString()) }
        fun mark(a: Int, b: Int) {
            select(a, b)
            editor.select(a, b)
        }
        /** As keyboards that ask the text view do it. */
        fun back() {
            if (editor.backspace()) return
            if (to > from) put(from, to - from, "") else if (from > 0) put(from - 1, 1, "")
        }
        val html get() = editor.content.html.replace(" dir=\"auto\"", "")
    }

    @Test fun formatsWhatIsTyped() {
        val s = Screen()
        s.type("a ")
        s.editor.toggle(Mark.BOLD)
        s.type("b")
        assertTrue(s.editor.style.bold)
        s.editor.toggle(Mark.BOLD)
        s.type("c")
        assertEquals("<div>a <strong>b</strong>c</div>", s.html)
        s.mark(0, 4)
        s.editor.apply { it.copy(color = "#ff0000") }
        assertTrue(s.html.contains("""<span style="color: #ff0000;"><strong>b</strong></span>"""))
        s.editor.clear()
        assertEquals("<div>a bc</div>", s.html)
    }

    @Test fun keyboardsWriteWordsAgain() {
        val s = Screen()
        s.type("x ")
        s.editor.toggle(Mark.BOLD)
        s.put(2, 0, "n", composing = true)
        s.put(2, 1, "ni", composing = true)
        s.put(2, 2, "你好")
        s.editor.toggle(Mark.BOLD)
        s.type("!")
        assertEquals("<div>x <strong>你好</strong>!</div>", s.html)
        // Autocorrection keeps the look of the word.
        s.put(2, 2, "您好")
        assertEquals("<div>x <strong>您好</strong>!</div>", s.html)
    }

    @Test fun listsByTyping() {
        val s = Screen()
        s.type("- a\nb\n")
        assertEquals(listOf("•", "•", "•"), s.editor.lines.map { it.mark })
        // The empty item has a character to be indented by; it is not written.
        assertTrue(s.text.endsWith(RichEditor.FILL))
        assertFalse(s.editor.content.text.contains(RichEditor.FILL))
        s.type("\nc")
        assertEquals("<ul><li><div>a</div></li><li><div>b</div></li></ul><div>c</div>", s.html)
        assertFalse(s.text.contains(RichEditor.FILL))
        s.type("\n1. d\ne")
        s.editor.indent(1)
        assertEquals("<ul><li><div>a</div></li><li><div>b</div></li></ul><div>c</div><ol><li><div>d</div><ol><li><div>e</div></li></ol></li></ol>", s.html)
    }

    @Test fun backspaceComesOut() {
        val s = Screen()
        s.editor.toggleList(RichText.ListKind.NUMBER)
        s.editor.indent(1)
        s.back()
        assertEquals(1, s.editor.format.level)
        // A keyboard that does not ask takes the hidden character.
        s.put(0, 1, "")
        assertNull(s.editor.format.list)
        assertEquals("", s.text.toString())
        s.type("ab")
        s.editor.toggleQuote()
        s.mark(0, 0)
        s.back()
        assertEquals("<div>ab</div>", s.html)
        s.back()
        assertEquals("<div>ab</div>", s.html)
    }

    @Test fun deletingLines() {
        val s = Screen()
        s.type("x\n- a\nb")
        // The whole first line: what follows stays a list.
        s.mark(0, 2)
        s.back()
        assertEquals("<ul><li><div>a</div></li><li><div>b</div></li></ul>", s.html)
        s.mark(0, 3)
        s.type("z")
        assertEquals("<ul><li><div>z</div></li></ul>", s.html)
    }

    @Test fun undoAndRedo() {
        val s = Screen()
        s.type("one two")
        s.mark(0, 3)
        s.editor.toggle(Mark.ITALIC)
        val now = s.html
        s.editor.undo()
        assertEquals("<div>one two</div>", s.html)
        s.editor.undo()
        assertEquals("<div>one&nbsp;</div>", s.html)
        s.editor.undo()
        assertEquals("", s.text.toString())
        repeat(5) { s.editor.redo() }
        assertEquals(now, s.html)
        s.mark(7, 7)
        s.type("\n- ")
        s.editor.undo()
        assertTrue(s.text.endsWith("\n- "))
    }

    @Test fun links() {
        val s = Screen()
        s.type("see here now")
        s.mark(4, 8)
        val at = s.editor.linkAtSelection()
        assertEquals("here", at.text)
        s.editor.setLink(at, at.text, "x.org")
        s.type("!")
        assertEquals("<div>see <a href=\"https://x.org\">here</a>! now</div>", s.html)
        s.mark(6, 6)
        val again = s.editor.linkAtSelection()
        assertEquals("https://x.org", again.url)
        s.editor.setLink(again, "there", "")
        assertEquals("<div>see there! now</div>", s.html)
        s.editor.setLink(again, "x", "javascript:x()")
        assertFalse(s.html.contains("javascript"))
    }

    @Test fun imagesAndSignature() {
        val s = Screen()
        s.editor.restore(RichText.html("<div><br></div><div class=\"gmail_signature\"><div><b>Me</b></div></div>"))
        val image = InlineImage(OutboxAttachment(id = "i", name = "p.png", type = "image/png", size = 1, data = byteArrayOf(1)), 10)
        s.type("Hi")
        s.editor.insert(image)
        s.type("there")
        val all = "<div>Hi</div><div><img src=\"cid:i@app.mailsail\" alt=\"p.png\" width=\"10\" style=\"max-width:100%;height:auto\"></div><div>there</div>" +
            "<div class=\"gmail_signature\"><div><strong>Me</strong></div></div>"
        assertEquals(all, s.html)
        // Opened again as a draft.
        val again = Screen()
        again.editor.restore(s.editor.content, listOf(image))
        assertEquals(all, again.html)
        assertEquals("i", again.editor.remove(image.cid)?.id)
        assertTrue(again.editor.images.isEmpty())
        // Taken back.
        again.editor.undo()
        assertEquals(all, again.html)
    }

    @Test fun pasting() {
        val s = Screen()
        s.type("- a")
        s.editor.insert(RichText.html("<p>x <b>y</b></p><ol><li>z</li></ol>", pasted = true))
        assertEquals("<ul><li><div>ax <strong>y</strong></div></li></ul><ol><li><div>z</div></li></ol>", s.html)
        s.mark(0, 2)
        assertEquals("ax", s.editor.selected().plain)
        s.mark(0, s.text.length)
        val all = s.editor.selected()
        val other = Screen()
        other.editor.insert(RichText.html(all.html))
        assertEquals(s.html, other.html)
    }

    /** Whatever is done, the text view and the editor agree, and what is written reads back the same. */
    @Test fun anyOrder() {
        for (seed in 1..60) {
            val r = java.util.Random(seed.toLong())
            val s = Screen()
            repeat(80) {
                val n = s.text.length
                when (r.nextInt(12)) {
                    0, 1, 2 -> s.type(listOf("a", "b c", "\n", "- ", "1. ", "你")[r.nextInt(6)])
                    3 -> s.back()
                    4 -> r.nextInt(n + 1).let { a -> s.mark(a, a + r.nextInt(n - a + 1)) }
                    5 -> s.editor.toggle(Mark.entries[r.nextInt(4)])
                    6 -> s.editor.toggleList(RichText.ListKind.entries[r.nextInt(2)])
                    7 -> s.editor.indent(r.nextInt(3) - 1)
                    8 -> s.editor.toggleQuote()
                    9 -> s.editor.undo()
                    10 -> s.editor.redo()
                    11 -> s.editor.align(RichText.Align.entries.getOrNull(r.nextInt(3)))
                }
                assertEquals(s.text.toString(), s.editor.characters)
                assertEquals(s.from to s.to, s.editor.from to s.editor.to)
                assertEquals(s.text.count { it == '\n' } + 1, s.editor.lines.size)
            }
            assertEquals(s.html, RichText.html(s.editor.content.html).html.replace(" dir=\"auto\"", ""))
        }
    }
}
