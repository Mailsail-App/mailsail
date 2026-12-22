import AppKit
import ImageIO
import MailsailKit
import SwiftUI
import UniformTypeIdentifiers

/// The text of a message being written, with its formatting and images, as on
/// iOS. It owns the text view, so images can be put in at the cursor and taken out.
@MainActor @Observable final class ComposeEditor: RichEditor, NSTextViewDelegate {
    @ObservationIgnored var onPasteImage: (OutboxAttachment) -> Void = { _ in }
    /// An image taken out of the text to go along as an attachment.
    @ObservationIgnored var onDetach: (OutboxAttachment) -> Void = { _ in }

    var imageSize: Int { images.reduce(0) { $0 + $1.file.size } }

    @ObservationIgnored lazy var view: ComposeNSTextView = {
        // TextKit 1: its layout manager draws list marks and tells which image was clicked.
        let storage = NSTextStorage(), layout = RichLayoutManager()
        let container = NSTextContainer(size: NSSize(width: 0, height: CGFloat.greatestFiniteMagnitude))
        container.widthTracksTextView = true
        layout.addTextContainer(container)
        storage.addLayoutManager(layout)
        let v = ComposeNSTextView(frame: .zero, textContainer: container)
        v.storage = storage
        v.drawsBackground = false
        v.isRichText = true
        v.importsGraphics = false
        v.usesFontPanel = false
        v.allowsUndo = true
        v.isVerticallyResizable = true
        v.isHorizontallyResizable = false
        v.autoresizingMask = [.width]
        v.minSize = .zero
        v.maxSize = NSSize(width: CGFloat.greatestFiniteMagnitude, height: .greatestFiniteMagnitude)
        v.textContainerInset = NSSize(width: 16, height: 12)
        v.insertionPointColor = NSColor(GmailPalette.accent)
        v.typingAttributes = attributes(RichText.Style(), RichText.Format())
        v.setAccessibilityIdentifier("bodyField")
        v.delegate = self
        v.editor = self
        return v
    }()

    // MARK: RichEditor

    override var storage: NSTextStorage { view.textStorage ?? view.storage ?? NSTextStorage() }
    override var selection: NSRange {
        get { view.selectedRange() }
        set { view.setSelectedRange(newValue) }
    }
    override var isComposing: Bool { view.hasMarkedText() }
    override var undo: UndoManager? { view.undoManager }
    override var baseFont: NSFont { NSFont.systemFont(ofSize: 14) }
    override var ink: NSColor { NSColor(GmailPalette.ink) }

    override func setTyping(_ attributes: [NSAttributedString.Key: Any]) { view.typingAttributes = attributes }
    override func willReplace() { view.breakUndoCoalescing() }

    override func refresh(mark: String?, indent: CGFloat) {
        view.mark = mark.map { ($0, indent) }
        view.needsDisplay = true
    }

    override func attachment(for image: ComposeBody.InlineImage) -> InlineImageAttachment? {
        guard let cid = image.file.cid, let data = image.file.data, let picture = Picture(data) else { return nil }
        let width = min(CGFloat(image.width), picture.pixels.width)
        return InlineImageAttachment(id: cid, preview: picture.preview,
                                     size: CGSize(width: width, height: picture.pixels.height * width / max(picture.pixels.width, 1)))
    }

    override func focus() { view.window?.makeFirstResponder(view) }

    // MARK: Images

    /// Puts an image at the cursor, on a line of its own. False when it cannot be read.
    func insert(_ picked: OutboxAttachment) -> Bool {
        guard let picked = Self.sendable(picked), let data = picked.data, let picture = Picture(data) else { return false }
        return insert(ComposeBody.InlineImage(file: picked, width: Int(picture.pixels.width)))
    }

    /// HEIC photos go as JPEG, which every mail app opens.
    private static func sendable(_ file: OutboxAttachment) -> OutboxAttachment? {
        guard file.type.hasPrefix("image/hei") else { return file }
        guard let data = file.data, let source = CGImageSourceCreateWithData(data as CFData, nil),
              let image = CGImageSourceCreateThumbnailAtIndex(source, 0, [
                  kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceCreateThumbnailWithTransform: true,
                  kCGImageSourceThumbnailMaxPixelSize: 8192,
              ] as CFDictionary),
              let jpeg = NSBitmapImageRep(cgImage: image).representation(using: .jpeg, properties: [.compressionFactor: 0.85]) else { return nil }
        return OutboxAttachment(name: (file.name as NSString).deletingPathExtension + ".jpg", type: "image/jpeg", data: jpeg)
    }

    // MARK: NSTextViewDelegate

    func textView(_ textView: NSTextView, shouldChangeTextIn range: NSRange, replacementString: String?) -> Bool {
        guard let replacementString else { return true }
        return shouldType(replacementString, in: range)
    }

    func textDidChange(_ notification: Notification) { didChange() }
    func textViewDidChangeSelection(_ notification: Notification) { moved() }
}

/// An image's preview, the right way up, and its size in pixels.
struct Picture {
    let preview: NSImage
    let pixels: CGSize

    init?(_ data: Data) {
        guard let source = CGImageSourceCreateWithData(data as CFData, nil),
              let info = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
              let w = info[kCGImagePropertyPixelWidth] as? Double, let h = info[kCGImagePropertyPixelHeight] as? Double,
              let image = CGImageSourceCreateThumbnailAtIndex(source, 0, [
                  kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceCreateThumbnailWithTransform: true,
                  kCGImageSourceThumbnailMaxPixelSize: 1600,
              ] as CFDictionary) else { return nil }
        // Orientations from 5 on are turned a quarter.
        let turned = (info[kCGImagePropertyOrientation] as? Int ?? 1) >= 5
        pixels = turned ? CGSize(width: h, height: w) : CGSize(width: w, height: h)
        preview = NSImage(cgImage: image, size: pixels)
    }
}

/// Takes text and images; files dropped on it are for the window to attach.
final class ComposeNSTextView: NSTextView {
    weak var editor: ComposeEditor?
    /// A text view made from its parts does not keep its storage.
    var storage: NSTextStorage?
    /// The mark of a list item nothing is written in yet, at the end, and
    /// how far in it is.
    var mark: (text: String, indent: CGFloat)?

    override func draw(_ dirtyRect: NSRect) {
        super.draw(dirtyRect)
        guard let mark, let layout = layoutManager, let container = textContainer else { return }
        let line = layout.extraLineFragmentRect
        guard line.height > 0 else { return }
        let text = NSAttributedString(string: mark.text, attributes: [.font: NSFont.systemFont(ofSize: 14), .foregroundColor: NSColor(GmailPalette.ink)])
        text.draw(at: NSPoint(x: textContainerOrigin.x + container.lineFragmentPadding + mark.indent - 6 - text.size().width,
                              y: textContainerOrigin.y + line.midY - text.size().height / 2))
    }

    override func deleteBackward(_ sender: Any?) {
        if editor?.backspace() != true { super.deleteBackward(sender) }
    }

    override func copy(_ sender: Any?) {
        guard let editor, selectedRange().length > 0 else { return }
        put(editor.selected())
    }

    override func cut(_ sender: Any?) {
        guard let editor, selectedRange().length > 0 else { return }
        put(editor.selected())
        // As typed over, so that undo brings it back.
        insertText("", replacementRange: selectedRange())
    }

    private func put(_ text: RichText) {
        let board = NSPasteboard.general
        board.clearContents()
        board.setString(text.plain, forType: .string)
        board.setString(text.copied, forType: .html)
    }

    override var acceptableDragTypes: [NSPasteboard.PasteboardType] { [.string] }

    override var readablePasteboardTypes: [NSPasteboard.PasteboardType] { [.string, .html, .png, .tiff] }

    override func paste(_ sender: Any?) {
        let board = NSPasteboard.general
        if let html = board.string(forType: .html), let text = RichText(copied: html) {
            editor?.insert(text)
            return
        }
        if board.string(forType: .string) != nil { return pasteAsPlainText(sender) }
        if let png = board.data(forType: .png) {
            insert(png)
        } else if let tiff = board.data(forType: .tiff), let png = NSBitmapImageRep(data: tiff)?.representation(using: .png, properties: [:]) {
            insert(png)
        }
    }

    private func insert(_ png: Data) {
        editor?.onPasteImage(OutboxAttachment(name: "image.png", type: "image/png", data: png))
    }

    /// An image's own menu: keep it as an attachment, or take it out.
    override func menu(for event: NSEvent) -> NSMenu? {
        guard let id = image(at: convert(event.locationInWindow, from: nil)) else { return super.menu(for: event) }
        let menu = NSMenu()
        for (title, action) in [(String(localized: "Send as Attachment"), #selector(detachImage(_:))), (String(localized: "Remove"), #selector(removeImage(_:)))] {
            let item = NSMenuItem(title: title, action: action, keyEquivalent: "")
            item.target = self
            item.representedObject = id
            menu.addItem(item)
        }
        return menu
    }

    @objc private func detachImage(_ item: NSMenuItem) {
        guard let id = item.representedObject as? String, let file = editor?.remove(id) else { return }
        editor?.onDetach(file)
    }

    @objc private func removeImage(_ item: NSMenuItem) {
        if let id = item.representedObject as? String { editor?.remove(id) }
    }

    private func image(at point: NSPoint) -> String? {
        guard let layout = layoutManager, let container = textContainer, let storage = textStorage, layout.numberOfGlyphs > 0 else { return nil }
        let p = NSPoint(x: point.x - textContainerOrigin.x, y: point.y - textContainerOrigin.y)
        let glyph = layout.glyphIndex(for: p, in: container)
        guard layout.boundingRect(forGlyphRange: NSRange(location: glyph, length: 1), in: container).contains(p) else { return nil }
        let i = layout.characterIndexForGlyph(at: glyph)
        guard i < storage.length else { return nil }
        return (storage.attribute(.attachment, at: i, effectiveRange: nil) as? InlineImageAttachment)?.id
    }
}

/// The editor's text view, scrolling in the room it is given.
struct ComposeTextView: NSViewRepresentable {
    let editor: ComposeEditor

    func makeNSView(context: Context) -> NSScrollView {
        let scroll = NSScrollView()
        scroll.drawsBackground = false
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        scroll.documentView = editor.view
        return scroll
    }

    func updateNSView(_ view: NSScrollView, context: Context) {}
}
