package app.mailsail.android

import app.mailsail.android.core.ComposeBody
import app.mailsail.android.core.ComposeState
import app.mailsail.android.core.EmailHtml
import app.mailsail.android.core.InlineImage
import app.mailsail.android.core.OutboxAttachment
import app.mailsail.android.core.Part
import app.mailsail.android.core.RichText
import app.mailsail.android.core.plainJson
import app.mailsail.android.core.richSignature
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** The same as the Apple apps' RichTextTests. */
class RichTextTest {
    private fun again(s: String, pasted: Boolean = false) = RichText.html(s, pasted).html

    /** What the web client's editor writes (web/src/mail/editor.test.ts). */
    @Test fun readsAndWritesTheWebsHtml() {
        for (html in listOf(
            """<div dir="auto">a</div><div dir="auto"><br></div><div dir="auto">b &nbsp;c&nbsp;</div>""",
            """<div dir="auto"><strong>b</strong><em>i</em><u>u</u><s>s</s></div>""",
            """<div dir="auto"><span style="color: rgb(255, 0, 0); background-color: rgb(255, 255, 0); font-family: georgia, serif; font-size: large;">x</span></div>""",
            """<ol><li><div dir="auto">one</div><ul><li><div dir="auto">two</div></li></ul></li><li><div dir="auto">three</div><div dir="auto">more</div></li></ol>""",
            """<div dir="auto"><a href="https://x.org/?a=1&amp;b=2">x <strong>y</strong></a> z</div>""",
            """<div dir="auto"><img src="cid:p@web" alt="p.png" width="320" style="max-width:100%;height:auto"></div>""",
            """<div class="gmail_signature"><div dir="auto">--&nbsp;</div><div dir="auto">Me</div></div>""",
            """<div dir="auto" style="text-align: center; margin-left: 80px;">x</div>""",
            """<blockquote style="margin:0 0 0 .8ex;border-left:1px solid #ccc;padding-left:1ex"><div dir="auto">q</div></blockquote><div dir="auto">a</div>""",
        )) assertEquals(html, again(html))
    }

    @Test fun takesInWhatOthersWrite() {
        assertEquals("""<div dir="auto"><span style="font-size: xx-large;"><strong>T</strong></span></div><div dir="auto">a</div>""", again("<h1>T</h1><p>a</p>"))
        assertEquals("""<div dir="auto">doc</div>""", again("<b style=\"font-weight:normal\"><p>doc</p></b>"))
        assertEquals("""<div dir="auto"><strong>x</strong></div>""", again("<span style='font-weight:700;color:#000;background:#fff'>x</span>"))
        assertEquals("""<div dir="auto">a b</div><div dir="auto">c</div>""", again("<p>a<img src='https://x.org/t.gif'><script>x()</script>\n b<p>c"))
        assertEquals("""<ul><li><div dir="auto">a</div></li><li><div dir="auto">b</div></li></ul><div dir="auto">c</div>""", again("<ul><li>a<li>b</ul>c"))
        assertEquals("""<ul><li><div dir="auto"><br></div></li></ul>""", again("<ul><li></li></ul>"))
        assertEquals("""<div dir="auto">1 2</div>""", again("<table><tr><td>1</td><td>2</td></tr></table>"))
        assertEquals("""<div dir="auto"><span style="color: red;">x</span></div>""", again("<span style='font-size:16px;font-family:Arial;color:red'>x</span>", pasted = true))
        assertEquals("""<div dir="auto">café 你好 &lt;b&gt; &amp; x</div>""", again("caf&eacute; &#x4F60;&#22909; &lt;b&gt; & x"))
        assertEquals("", again(""))
    }

    @Test fun aStyleCannotLeaveItsPlace() {
        val style = RichText.Style(color = "red;background:url(https://x.org)", font = "a\" onclick=\"x()")
        val html = RichText(listOf(RichText.Line(listOf(RichText.Run("<x>", style))))).html
        assertTrue(!html.contains("url") && !html.contains("onclick=\"") && html.contains("&lt;x&gt;"))
    }

    @Test fun plainTextSaysTheSame() {
        val html = "<div>a</div><ol><li><div>one</div><ul><li>in</li></ul></li><li>two</li></ol><blockquote><div>q</div><blockquote>r</blockquote></blockquote>" +
            "<div>see <a href=\"https://x.org/\">here</a> <a href=\"https://x.org\">x.org</a></div><img src=\"cid:p\" alt=\"p.png\">"
        assertEquals("a\n1. one\n   - in\n2. two\n> q\n>> r\nsee here <https://x.org/> x.org\n[p.png]", RichText.html(html).plain)
        assertEquals("Hi  there\n\n b", RichText.plain("Hi  there\r\n\n b").plain)
    }

    @Test fun listsAreCounted() {
        val text = RichText.html("<ol><li>a<ol><li>b</li><li>c</li></ol></li><li>d<div>e</div></li></ol><div>x</div><ol><li>f</li></ol>")
        assertEquals(listOf("1.", "1.", "2.", "2.", null, null, "1."), text.marks)
    }

    @Test fun knowsColorsAndSizes() {
        assertEquals(0xFF9900, RichText.rgb("#F90"))
        assertEquals(0x010203, RichText.rgb("rgb(1, 2, 3)"))
        assertNull(RichText.rgb("rgba(1, 2, 3, 0)"))
        assertNull(RichText.rgb("inherit"))
        assertEquals(2.0, RichText.scale("28px"), 0.0)
        assertTrue(RichText.scale("xx-large") > RichText.scale("large"))
    }

    @Test fun imagesAreShownWhereTheySit() {
        val image = InlineImage(OutboxAttachment(id = "i1", name = "a\"b.jpg", type = "image/jpeg", size = 1, data = byteArrayOf(1)), 4000)
        assertEquals("i1@app.mailsail", image.cid)
        // As a draft of an older version kept it.
        val typed = ComposeState("", "", "", "1 < 2 & see https://example.org/a?b=1&c=2.\n\uFFFC\nbye").content(listOf(image))
        assertEquals("1 < 2 & see https://example.org/a?b=1&c=2.\n[a\"b.jpg]\nbye", ComposeBody.text(typed))
        val html = ComposeBody.html(typed)!!
        assertTrue(html.contains("1 &lt; 2 &amp; see <a href=\"https://example.org/a?b=1&amp;c=2\">https://example.org/a?b=1&amp;c=2</a>.</div>"))
        assertTrue(html.contains("<img src=\"cid:i1@app.mailsail\" alt=\"a&quot;b.jpg\" width=\"640\""))
        assertTrue(html.contains("<div dir=\"auto\">bye</div>"))
        assertNull(ComposeBody.html(RichText.plain("Hello\nthere")))
    }

    @Test fun aReplyIsReadBackAsItWas() {
        val doc = EmailHtml.sanitize("<h1 style=\"color:red\">News</h1><img src=\"cid:logo@x\">")
        val quote = ComposeBody.quote(doc, listOf(Part("b1", "image/png", "logo.png", "Logo@x", "inline", 10)), listOf("On Monday, A <a@x> wrote:"), true, "\n\nx")
        val html = ComposeBody.html(RichText.plain("Thanks"), quote)!!
        val (typed, block) = RichText.split(html)
        assertEquals("<div dir=\"auto\">Thanks</div>", typed)
        val whole = ComposeBody.wholeQuote(block!!, quote.files)
        assertEquals(html, ComposeBody.html(RichText.html(typed), whole))
        assertEquals("\n\nOn Monday, A <a@x> wrote:\n\n> News\n> \n", whole.text)
        assertFalse(html.contains(EmailHtml.CID_BASE))
        assertNull(RichText.split("<div><div class=\"gmail_quote\">x</div></div><div>y</div>").second)
    }

    @Test fun draftsKeepTheirFormatting() {
        val rich = RichText.html("<div><b>Hi</b></div><ul><li>a</li></ul>")
        val state = ComposeState("", "", "", rich.text, rich = rich)
        val json = plainJson.encodeToString(ComposeState.serializer(), state)
        assertEquals(rich, plainJson.decodeFromString(ComposeState.serializer(), json).content(emptyList()))
        val old = plainJson.decodeFromString(ComposeState.serializer(), """{"to":"","cc":"","bcc":"","text":"a\nb"}""")
        assertEquals(RichText.plain("a\nb"), old.content(emptyList()))
    }

    @Test fun signatures() {
        assertEquals("", richSignature(" ", "<b>x</b>").text)
        val sign = """<div dir="auto"><br></div><div dir="auto"><br></div><div class="gmail_signature"><div dir="auto">--&nbsp;</div>"""
        assertEquals("$sign<div dir=\"auto\"><strong>Ann</strong></div></div>", richSignature("Ann", "<div><b>Ann</b></div>").html)
        // Changed in an app since: the text counts.
        assertEquals("$sign<div dir=\"auto\">Bob</div></div>", richSignature("Bob", "<div><b>Ann</b></div>").html)
        assertEquals("\n\n-- \nAnn", richSignature("Ann", null).plain)
    }
}
