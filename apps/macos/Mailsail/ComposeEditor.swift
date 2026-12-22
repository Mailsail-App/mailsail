import AppKit
import ImageIO
import MailsailKit
import SwiftUI
import UniformTypeIdentifiers

/// The text of a message being written, with images among it, as on iOS. It
/// owns the text view, so images can be put in at the cursor and taken out.
@MainActor @Observable final class ComposeEditor: NSObject, NSTextViewDelegate {
    /// What is written, with a `ComposeBody.placeholder` for each image.
    private(set) var text = ""
    /// The images in the text, in order.
    private(set) var images: [ComposeBody.InlineImage] = []

    @ObservationIgnored var onPasteImage: (OutboxAttachment) -> Void = { _ in }
    /// An image taken out of the text to go along as an attachment.
    @ObservationIgnored var onDetach: (OutboxAttachment) -> Void = { _ in }

    /// Every image put in so far: one deleted can come back with undo.
    @ObservationIgnored private var known: [String: ComposeBody.InlineImage] = [:]

    var imageSize: Int { images.reduce(0) { $0 + $1.file.size } }

    @ObservationIgnored lazy var view: ComposeNSTextView = {
        // TextKit 1: its layout manager tells which image was clicked.
        let storage = NSTextStorage(), layout = NSLayoutManager()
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
        v.typingAttributes = Self.style
        v.setAccessibilityIdentifier("bodyField")
        v.delegate = self
        v.editor = self
        return v
    }()

    static var style: [NSAttributedString.Key: Any] {
        [.font: NSFont.systemFont(ofSize: 14), .foregroundColor: NSColor(GmailPalette.ink)]
    }

    private var storage: NSTextStorage { view.textStorage ?? NSTextStorage() }

    // MARK: Changes

    /// Adds text after what is there; the cursor stays where it is.
    func append(_ s: String) {
        guard !s.isEmpty else { return }
        let selection = view.selectedRange()
        storage.append(NSAttributedString(string: s, attributes: Self.style))
        changed(selection: selection)
    }

    /// Puts an image at the cursor, on a line of its own. False when it cannot be read.
    func insert(_ picked: OutboxAttachment) -> Bool {
        guard let picked = Self.sendable(picked), let data = picked.data, let picture = Picture(data) else { return false }
        let inline = ComposeBody.InlineImage(file: picked, width: Int(picture.pixels.width))
        known[inline.id] = inline

        let at = view.selectedRange()
        let s = NSMutableAttributedString()
        if at.location > 0, (storage.string as NSString).character(at: at.location - 1) != 10 {
            s.append(NSAttributedString(string: "\n"))
        }
        s.append(NSAttributedString(attachment: InlineImageAttachment(id: inline.id, picture: picture)))
        s.append(NSAttributedString(string: "\n"))
        s.addAttributes(Self.style, range: NSRange(location: 0, length: s.length))
        storage.replaceCharacters(in: at, with: s)
        changed(selection: NSRange(location: at.location + s.length, length: 0))
        return true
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

    /// Shows text as it was left, its images in their places.
    func restore(_ s: String, images: [ComposeBody.InlineImage]) {
        var rest = images[...]
        let all = NSMutableAttributedString()
        var run = ""
        for ch in s {
            guard ch == ComposeBody.placeholder else {
                run.append(ch)
                continue
            }
            all.append(NSAttributedString(string: run))
            run = ""
            guard let image = rest.popFirst(), let data = image.file.data, let picture = Picture(data) else { continue }
            known[image.id] = image
            all.append(NSAttributedString(attachment: InlineImageAttachment(id: image.id, picture: picture)))
        }
        all.append(NSAttributedString(string: run))
        all.addAttributes(Self.style, range: NSRange(location: 0, length: all.length))
        storage.setAttributedString(all)
        changed(selection: NSRange(location: 0, length: 0))
    }

    /// Takes an image out of the text and returns its file.
    @discardableResult func remove(_ id: String) -> OutboxAttachment? {
        var found: NSRange?
        storage.enumerateAttribute(.attachment, in: NSRange(location: 0, length: storage.length)) { value, range, _ in
            if (value as? InlineImageAttachment)?.id == id { found = range }
        }
        guard let found else { return nil }
        storage.deleteCharacters(in: found)
        changed(selection: NSRange(location: found.location, length: 0))
        var file = known[id]?.file
        file?.cid = nil
        return file
    }

    /// After a change made here rather than typed.
    private func changed(selection: NSRange) {
        view.setSelectedRange(selection)
        view.typingAttributes = Self.style
        // Undo steps recorded before refer to positions that have moved.
        view.undoManager?.removeAllActions()
        read()
    }

    private func read() {
        var s = ""
        var ids: [String] = []
        let storage = storage
        storage.enumerateAttribute(.attachment, in: NSRange(location: 0, length: storage.length)) { value, range, _ in
            if let a = value as? InlineImageAttachment {
                for _ in 0..<range.length {
                    s.append(ComposeBody.placeholder)
                    ids.append(a.id)
                }
            } else {
                s += (storage.string as NSString).substring(with: range).replacingOccurrences(of: String(ComposeBody.placeholder), with: "")
            }
        }
        text = s
        images = ids.compactMap { known[$0] }
    }

    // MARK: NSTextViewDelegate

    func textDidChange(_ notification: Notification) { read() }

    func textViewDidChangeSelection(_ notification: Notification) {
        // Text typed after an image is text, not more of the image.
        if !view.hasMarkedText(), view.typingAttributes[.attachment] != nil { view.typingAttributes = Self.style }
    }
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

/// An image among the text, as wide as the text at most.
final class InlineImageAttachment: NSTextAttachment {
    let id: String
    private let size: CGSize

    init(id: String, picture: Picture) {
        self.id = id
        size = picture.pixels
        super.init(data: nil, ofType: nil)
        image = picture.preview
    }

    required init?(coder: NSCoder) { nil }

    override func attachmentBounds(for textContainer: NSTextContainer?, proposedLineFragment lineFrag: NSRect, glyphPosition position: NSPoint,
                                   characterIndex charIndex: Int) -> NSRect {
        let room = max(lineFrag.width - 2 * (textContainer?.lineFragmentPadding ?? 0), 1)
        let scale = min(1, room / max(size.width, 1))
        return NSRect(x: 0, y: 0, width: size.width * scale, height: size.height * scale)
    }
}

/// Takes plain text and images; files dropped on it are for the window to attach.
final class ComposeNSTextView: NSTextView {
    weak var editor: ComposeEditor?
    /// A text view made from its parts does not keep its storage.
    var storage: NSTextStorage?

    override var acceptableDragTypes: [NSPasteboard.PasteboardType] { [.string] }

    override var readablePasteboardTypes: [NSPasteboard.PasteboardType] { [.string, .png, .tiff] }

    override func paste(_ sender: Any?) {
        let board = NSPasteboard.general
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
