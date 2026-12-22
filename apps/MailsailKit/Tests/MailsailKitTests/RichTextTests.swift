import Foundation
import Testing
@testable import MailsailKit

@Suite struct RichTextTests {
    /// What the web client's editor writes (web/src/mail/editor.test.ts).
    @Test func readsAndWritesTheWebsHTML() {
        for html in [
            #"<div dir="auto">a</div><div dir="auto"><br></div><div dir="auto">b &nbsp;c&nbsp;</div>"#,
            #"<div dir="auto"><strong>b</strong><em>i</em><u>u</u><s>s</s></div>"#,
            #"<div dir="auto"><span style="color: rgb(255, 0, 0); background-color: rgb(255, 255, 0); font-family: georgia, serif; font-size: large;">x</span></div>"#,
            #"<ol><li><div dir="auto">one</div><ul><li><div dir="auto">two</div></li></ul></li><li><div dir="auto">three</div><div dir="auto">more</div></li></ol>"#,
            #"<div dir="auto"><a href="https://x.org/?a=1&amp;b=2">x <strong>y</strong></a> z</div>"#,
            #"<div dir="auto"><img src="cid:p@web" alt="p.png" width="320" style="max-width:100%;height:auto"></div>"#,
            #"<div class="gmail_signature"><div dir="auto">--&nbsp;</div><div dir="auto">Me</div></div>"#,
            #"<div dir="auto" style="text-align: center; margin-left: 80px;">x</div>"#,
            #"<blockquote style="margin:0 0 0 .8ex;border-left:1px solid #ccc;padding-left:1ex"><div dir="auto">q</div></blockquote><div dir="auto">a</div>"#,
        ] {
            #expect(RichText(html: html).html == html)
        }
    }

    @Test func takesInWhatOthersWrite() {
        func again(_ s: String, pasted: Bool = false) -> String { RichText(html: s, pasted: pasted).html }
        #expect(again("<h1>T</h1><p>a</p>") == #"<div dir="auto"><span style="font-size: xx-large;"><strong>T</strong></span></div><div dir="auto">a</div>"#)
        #expect(again("<b style=\"font-weight:normal\"><p>doc</p></b>") == #"<div dir="auto">doc</div>"#)
        #expect(again("<span style='font-weight:700;color:#000;background:#fff'>x</span>") == #"<div dir="auto"><strong>x</strong></div>"#)
        #expect(again("<p>a<img src='https://x.org/t.gif'><script>x()</script>\n b<p>c") == #"<div dir="auto">a b</div><div dir="auto">c</div>"#)
        #expect(again("<ul><li>a<li>b</ul>c") == #"<ul><li><div dir="auto">a</div></li><li><div dir="auto">b</div></li></ul><div dir="auto">c</div>"#)
        #expect(again("<ul><li></li></ul>") == #"<ul><li><div dir="auto"><br></div></li></ul>"#)
        #expect(again("<table><tr><td>1</td><td>2</td></tr></table>") == #"<div dir="auto">1 2</div>"#)
        #expect(again("<span style='font-size:16px;font-family:Arial;color:red'>x</span>", pasted: true) == #"<div dir="auto"><span style="color: red;">x</span></div>"#)
        #expect(again("caf&eacute; &#x4F60;&#22909; &lt;b&gt; & x") == #"<div dir="auto">café 你好 &lt;b&gt; &amp; x</div>"#)
        #expect(again("") == "")
    }

    @Test func aStyleCannotLeaveItsPlace() {
        var style = RichText.Style()
        style.color = "red;background:url(https://x.org)"
        style.font = "a\" onclick=\"x()"
        let html = RichText(lines: [.init([.init("<x>", style)])]).html
        #expect(!html.contains("url") && !html.contains("onclick=\"") && html.contains("&lt;x&gt;"))
    }

    @Test func plainTextSaysTheSame() {
        let html = """
            <div>a</div><ol><li><div>one</div><ul><li>in</li></ul></li><li>two</li></ol><blockquote><div>q</div><blockquote>r</blockquote></blockquote>\
            <div>see <a href="https://x.org/">here</a> <a href="https://x.org">x.org</a></div><img src="cid:p" alt="p.png">
            """
        #expect(RichText(html: html).plain == "a\n1. one\n   - in\n2. two\n> q\n>> r\nsee here <https://x.org/> x.org\n[p.png]")
        #expect(RichText(plain: "Hi  there\r\n\n b").plain == "Hi  there\n\n b")
    }

    @Test func listsAreCounted() {
        let text = RichText(html: "<ol><li>a<ol><li>b</li><li>c</li></ol></li><li>d<div>e</div></li></ol><div>x</div><ol><li>f</li></ol>")
        #expect(text.marks == ["1.", "1.", "2.", "2.", nil, nil, "1."])
    }

    @Test func knowsColorsAndSizes() {
        #expect(RichText.rgb("#F90").map { [$0.r, $0.g, $0.b] } == [255, 153, 0])
        #expect(RichText.rgb("rgb(1, 2, 3)").map { [$0.r, $0.g, $0.b] } == [1, 2, 3])
        #expect(RichText.rgb("rgba(1, 2, 3, 0)") == nil && RichText.rgb("inherit") == nil)
        #expect(RichText.scale("28px") == 2 && RichText.scale("xx-large") > RichText.scale("large") && RichText.scale(nil) == 1)
    }

    // MARK: A whole message

    @Test func plainMessageHasNoHTML() {
        let text = RichText(plain: "Hello\nthere")
        #expect(ComposeBody.html(text) == nil)
        #expect(ComposeBody.text(text) == "Hello\nthere")
    }

    @Test func imagesAreShownWhereTheySit() throws {
        let image = ComposeBody.InlineImage(file: OutboxAttachment(name: "a\"b.jpg", type: "image/jpeg", data: Data([1])), width: 4000)
        let cid = try #require(image.file.cid)
        // As a draft of an older version kept it.
        let state = ComposeState(to: "", cc: "", bcc: "", text: "1 < 2 & see https://example.org/a?b=1&c=2.\n\u{FFFC}\nbye", images: [], original: nil)
        let typed = state.content([image])
        #expect(ComposeBody.text(typed) == "1 < 2 & see https://example.org/a?b=1&c=2.\n[a\"b.jpg]\nbye")
        let html = try #require(ComposeBody.html(typed))
        #expect(html.contains("1 &lt; 2 &amp; see <a href=\"https://example.org/a?b=1&amp;c=2\">https://example.org/a?b=1&amp;c=2</a>.</div>"))
        #expect(html.contains("<img src=\"cid:\(cid)\" alt=\"a&quot;b.jpg\" width=\"640\""))
        #expect(html.contains("<div dir=\"auto\">bye</div>"))
    }

    @Test func replyKeepsTheFormattingAndImagesOfTheOriginal() throws {
        let doc = EmailHTML.sanitize("<h1 style=\"color:red\">News</h1><script>x()</script><img src=\"cid:logo@x\"><img src=\"cid:logo@x\">")
        let logo = Sync.Part(blobId: "b1", type: "image/png", name: "logo.png", cid: "Logo@x", disposition: "inline", size: 10)
        let other = Sync.Part(blobId: "b2", type: "application/pdf", name: "plan.pdf", cid: nil, disposition: "attachment", size: 10)
        let quote = ComposeBody.Quote(doc, parts: [other, logo], header: ["On Monday, A <a@x> wrote:"], barred: true, text: "\n\nOn Monday\n> News\n")
        #expect(quote.files.map(\.blobId) == ["b1"])
        let cid = try #require(quote.files.first?.cid)
        let thanks = RichText(plain: "Thanks")
        let html = try #require(ComposeBody.html(thanks, quote: quote))
        #expect(html.contains("On Monday, A &lt;a@x&gt; wrote:"))
        #expect(html.contains("<blockquote") && html.contains("color:red") && !html.contains("<script"))
        #expect(html.components(separatedBy: "cid:\(cid)").count == 3)
        #expect(!html.contains(EmailHTML.cidScheme))
        #expect(ComposeBody.text(thanks, quote: quote) == "Thanks\n\nOn Monday\n> News\n")

        // Read back, as from a draft written on another device.
        let (typed, block) = RichText.split(html)
        #expect(typed == #"<div dir="auto">Thanks</div>"#)
        let again = ComposeBody.Quote(whole: try #require(block), files: quote.files)
        #expect(ComposeBody.html(RichText(html: typed), quote: again) == html)
        #expect(again.text == "\n\nOn Monday, A <a@x> wrote:\n\n> News\n> \n")
    }

    @Test func aQuoteInsideTheTextIsText() {
        let html = #"<div><div class="gmail_quote">x</div></div><div>y</div>"#
        #expect(RichText.split(html).quote == nil)
    }

    @Test func draftsKeepTheirFormatting() throws {
        let rich = RichText(html: "<div><b>Hi</b></div><ul><li>a</li></ul>")
        let state = ComposeState(to: "", cc: "", bcc: "", text: rich.text, images: [], original: nil, rich: rich)
        #expect(try JSONDecoder().decode(ComposeState.self, from: JSONEncoder().encode(state)).content([]) == rich)
        // A draft kept by an older version.
        let old = #"{"to":"","cc":"","bcc":"","text":"a\nb","images":[]}"#
        #expect(try JSONDecoder().decode(ComposeState.self, from: Data(old.utf8)).content([]) == RichText(plain: "a\nb"))
    }
}
