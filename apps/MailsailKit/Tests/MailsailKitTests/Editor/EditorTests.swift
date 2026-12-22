import AppKit
import MailsailKit
import SwiftUI
import Testing

// The Mac app's editor, which has no test target that runs without a screen:
// its files are linked into this folder. What is in RichEditing.swift is the
// iOS app's editor, too.

/// Stands in for the app's colors.
enum GmailPalette {
    static let accent = Color.blue
    static let ink = Color.primary
}

@MainActor @Suite(.serialized) struct EditorTests {
    let editor = ComposeEditor()
    var view: ComposeNSTextView { editor.view }
    var html: String { editor.content.html.replacingOccurrences(of: " dir=\"auto\"", with: "") }

    init() {
        editor.view.frame = NSRect(x: 0, y: 0, width: 400, height: 300)
    }

    /// Types as the keyboard does.
    func type(_ s: String) {
        for ch in s { ch == "\n" ? view.insertNewline(nil) : view.insertText(String(ch), replacementRange: view.selectedRange()) }
    }

    func select(_ from: Int, _ length: Int) { view.setSelectedRange(NSRange(location: from, length: length)) }

    /// Shows it, to run what draws the marks.
    func draw() throws {
        let image = try #require(view.bitmapImageRepForCachingDisplay(in: view.bounds))
        view.cacheDisplay(in: view.bounds, to: image)
    }

    @Test func formatsWhatIsTyped() throws {
        type("a ")
        editor.toggle(\.bold)
        type("b")
        #expect(editor.style.bold)
        editor.toggle(\.bold)
        type("c")
        #expect(html == "<div>a <strong>b</strong>c</div>")
        select(0, 5)
        editor.apply { $0.color = "#ff0000" }
        editor.apply { $0.size = "xx-large" }
        editor.apply { $0.font = "georgia, serif" }
        #expect(html.contains("color: #ff0000; font-family: georgia, serif; font-size: xx-large;"))
        try draw()
        editor.clear()
        #expect(html == "<div>a bc</div>")
    }

    @Test func composesWithAnInputMethod() {
        editor.toggle(\.bold)
        let none = NSRange(location: NSNotFound, length: 0)
        view.setMarkedText("ni", selectedRange: NSRange(location: 2, length: 0), replacementRange: none)
        view.setMarkedText("ni hao", selectedRange: NSRange(location: 6, length: 0), replacementRange: none)
        view.insertText("你好", replacementRange: none)
        type("!")
        #expect(html == "<div><strong>你好!</strong></div>")
    }

    @Test func makesLists() throws {
        type("- a\nb\n")
        #expect(view.mark?.text == "•")
        try draw()
        type("\nc")
        #expect(view.mark == nil)
        #expect(html == "<ul><li><div>a</div></li><li><div>b</div></li></ul><div>c</div>")
        editor.toggleList(.number)
        editor.indent(1)
        #expect(editor.content.marks == ["•", "•", "1."])
        try draw()
        select(4, 0)
        view.deleteBackward(nil)
        view.deleteBackward(nil)
        #expect(editor.format.list == nil)
        editor.toggleQuote()
        #expect(editor.format.quote == 1)
        try draw()
    }

    @Test func undoes() {
        let window = NSWindow(contentRect: view.frame, styleMask: [.titled], backing: .buffered, defer: true)
        window.contentView = view
        window.makeFirstResponder(view)
        type("one two")
        select(0, 3)
        // Each turn of the run loop is a step to undo.
        RunLoop.current.run(until: Date(timeIntervalSinceNow: 0.05))
        editor.toggle(\.bold)
        RunLoop.current.run(until: Date(timeIntervalSinceNow: 0.05))
        #expect(html == "<div><strong>one</strong> two</div>")
        editor.undo?.undo()
        #expect(html == "<div>one two</div>")
        editor.undo?.redo()
        #expect(html == "<div><strong>one</strong> two</div>")
    }

    @Test func keepsImagesAndSignature() throws {
        let png = try #require(Data(base64Encoded: "iVBORw0KGgoAAAANSUhEUgAAAAoAAAAKCAYAAACNMs+9AAAAFUlEQVR42mNk+M9Qz0AEYBxVSF+FAAhKDveksOjmAAAAAElFTkSuQmCC"))
        editor.append(RichText(html: "<div><br></div><div class=\"gmail_signature\"><div><b>Me</b></div></div>"))
        #expect(view.selectedRange().location == 0)
        #expect(editor.insert(OutboxAttachment(name: "dot.png", type: "image/png", data: png)))
        type("Hi")
        let image = try #require(editor.images.first)
        #expect(html.hasPrefix("<div><img src=\"cid:\(image.shown.cid)\" alt=\"dot.png\" width=\"10\""))
        #expect(html.hasSuffix("<div>Hi</div><div class=\"gmail_signature\"><div><strong>Me</strong></div></div>"))
        try draw()
        // Opened again as a draft.
        let kept = editor.content
        let again = ComposeEditor()
        again.restore(kept, images: [image])
        #expect(again.content == kept)
        #expect(again.remove(image.shown.cid)?.cid == nil)
        #expect(again.images.isEmpty)
    }

    @Test func linksText() {
        type("see here now")
        select(4, 4)
        let link = editor.linkAtSelection()
        #expect(link.text == "here")
        editor.setLink(link.range, text: link.text, url: "x.org")
        type("!")
        #expect(html == "<div>see <a href=\"https://x.org\">here</a>! now</div>")
    }
}
