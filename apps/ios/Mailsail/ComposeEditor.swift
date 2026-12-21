import MailsailKit
import SwiftUI
import UIKit

/// The text of a message being written, with images among it. It owns the
/// text view, so images can be put in at the cursor and taken out again.
@MainActor @Observable final class ComposeEditor: NSObject, UITextViewDelegate, UIGestureRecognizerDelegate {
    /// What is written, with a `ComposeBody.placeholder` for each image.
    private(set) var text = ""
    /// The images in the text, in order.
    private(set) var images: [ComposeBody.InlineImage] = []
    /// The image tapped or held, to offer what can be done with it.
    var tapped: String?

    /// Every image put in so far: one deleted can come back with undo.
    @ObservationIgnored private var known: [String: ComposeBody.InlineImage] = [:]

    @ObservationIgnored lazy var view: UITextView = {
        // TextKit 1: its layout manager tells which image was tapped.
        let v = UITextView(usingTextLayoutManager: false)
        v.backgroundColor = .clear
        v.isScrollEnabled = false
        v.textContainerInset = UIEdgeInsets(top: 12, left: 11, bottom: 12, right: 11)
        v.adjustsFontForContentSizeCategory = true
        v.font = Self.style[.font] as? UIFont
        v.textColor = .label
        v.typingAttributes = Self.style
        v.textDragInteraction?.isEnabled = false
        v.accessibilityIdentifier = "bodyField"
        v.delegate = self
        let tap = UITapGestureRecognizer(target: self, action: #selector(imageTapped(_:)))
        let hold = UILongPressGestureRecognizer(target: self, action: #selector(imageTapped(_:)))
        for g in [tap, hold] {
            g.delegate = self
            v.addGestureRecognizer(g)
        }
        return v
    }()

    private static var style: [NSAttributedString.Key: Any] {
        [.font: UIFont.preferredFont(forTextStyle: .body), .foregroundColor: UIColor.label]
    }

    // MARK: Changes

    /// Adds text after what is there; the cursor stays where it is.
    func append(_ s: String) {
        guard !s.isEmpty else { return }
        let selection = view.selectedRange
        let end = NSRange(location: view.textStorage.length, length: 0)
        view.textStorage.replaceCharacters(in: end, with: NSAttributedString(string: s, attributes: Self.style))
        changed(selection: selection)
    }

    /// Puts an image at the cursor, on a line of its own.
    func insert(_ file: OutboxAttachment, image: UIImage) {
        let inline = ComposeBody.InlineImage(file: file, width: Int(image.size.width * image.scale))
        known[inline.id] = inline

        let at = view.selectedRange
        let s = NSMutableAttributedString()
        if at.location > 0, (view.textStorage.string as NSString).character(at: at.location - 1) != 10 {
            s.append(NSAttributedString(string: "\n"))
        }
        s.append(NSAttributedString(attachment: attachment(inline.id, image)))
        s.append(NSAttributedString(string: "\n"))
        s.addAttributes(Self.style, range: NSRange(location: 0, length: s.length))
        view.textStorage.replaceCharacters(in: at, with: s)
        changed(selection: NSRange(location: at.location + s.length, length: 0))
    }

    /// Shows a draft again as it was left, its images in their places.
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
            guard let image = rest.popFirst(), let data = image.file.data, let picture = UIImage(data: data) else { continue }
            known[image.id] = image
            all.append(NSAttributedString(attachment: attachment(image.id, picture)))
        }
        all.append(NSAttributedString(string: run))
        all.addAttributes(Self.style, range: NSRange(location: 0, length: all.length))
        view.textStorage.setAttributedString(all)
        changed(selection: NSRange(location: 0, length: 0))
    }

    private func attachment(_ id: String, _ image: UIImage) -> InlineImageAttachment {
        let pixels = CGSize(width: image.size.width * image.scale, height: image.size.height * image.scale)
        let shrink = min(1, 1200 / max(pixels.width, pixels.height, 1))
        let preview = image.preparingThumbnail(of: CGSize(width: pixels.width * shrink, height: pixels.height * shrink)) ?? image
        return InlineImageAttachment(id: id, preview: preview, size: pixels)
    }

    /// Takes an image out of the text and returns its file.
    @discardableResult func remove(_ id: String) -> OutboxAttachment? {
        var found: NSRange?
        view.textStorage.enumerateAttribute(.attachment, in: NSRange(location: 0, length: view.textStorage.length)) { value, range, _ in
            if (value as? InlineImageAttachment)?.id == id { found = range }
        }
        guard let found else { return nil }
        view.textStorage.deleteCharacters(in: found)
        changed(selection: NSRange(location: found.location, length: 0))
        var file = known[id]?.file
        file?.cid = nil
        return file
    }

    /// After a change made here rather than typed.
    private func changed(selection: NSRange) {
        view.selectedRange = selection
        view.typingAttributes = Self.style
        // Undo steps recorded before refer to positions that have moved.
        view.undoManager?.removeAllActions()
        read()
        view.invalidateIntrinsicContentSize()
    }

    private func read() {
        let storage = view.textStorage
        var s = ""
        var ids: [String] = []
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

    // MARK: UITextViewDelegate

    func textViewDidChange(_ textView: UITextView) {
        read()
        textView.invalidateIntrinsicContentSize()
        showCursor()
    }

    func textViewDidChangeSelection(_ textView: UITextView) {
        // Text typed after an image is text, not more of the image.
        if textView.markedTextRange == nil, textView.typingAttributes[.attachment] != nil { textView.typingAttributes = Self.style }
        showCursor()
    }

    /// The whole message scrolls, not the text view: keep the cursor in
    /// sight, above the keyboard.
    private func showCursor() {
        Task { [weak self] in
            guard let view = self?.view, view.isFirstResponder, let end = view.selectedTextRange?.end else { return }
            var parent = view.superview
            while let p = parent, !(p is UIScrollView) { parent = p.superview }
            let caret = view.caretRect(for: end)
            guard let scroll = parent as? UIScrollView, !caret.isNull, !caret.isInfinite else { return }
            scroll.scrollRectToVisible(view.convert(caret, to: scroll).insetBy(dx: 0, dy: -16), animated: false)
        }
    }

    // MARK: Tapping an image

    private func image(at point: CGPoint) -> String? {
        let layout = view.layoutManager
        guard layout.numberOfGlyphs > 0 else { return nil }
        let p = CGPoint(x: point.x - view.textContainerInset.left, y: point.y - view.textContainerInset.top)
        let glyph = layout.glyphIndex(for: p, in: view.textContainer)
        guard layout.boundingRect(forGlyphRange: NSRange(location: glyph, length: 1), in: view.textContainer).contains(p) else { return nil }
        let i = layout.characterIndexForGlyph(at: glyph)
        guard i < view.textStorage.length else { return nil }
        return (view.textStorage.attribute(.attachment, at: i, effectiveRange: nil) as? InlineImageAttachment)?.id
    }

    @objc private func imageTapped(_ g: UIGestureRecognizer) {
        guard g.state == .began || (g is UITapGestureRecognizer && g.state == .ended) else { return }
        tapped = image(at: g.location(in: view))
    }

    func gestureRecognizer(_ g: UIGestureRecognizer, shouldReceive touch: UITouch) -> Bool {
        image(at: touch.location(in: view)) != nil
    }

    func gestureRecognizer(_ g: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool { true }
}

/// An image among the text, as wide as the text at most.
final class InlineImageAttachment: NSTextAttachment {
    let id: String
    private let size: CGSize

    init(id: String, preview: UIImage, size: CGSize) {
        self.id = id
        self.size = size
        super.init(data: nil, ofType: nil)
        image = preview
    }

    required init?(coder: NSCoder) { nil }

    override func attachmentBounds(for textContainer: NSTextContainer?, proposedLineFragment lineFrag: CGRect, glyphPosition position: CGPoint,
                                   characterIndex charIndex: Int) -> CGRect {
        let room = max(lineFrag.width - 2 * (textContainer?.lineFragmentPadding ?? 0), 1)
        let scale = min(1, room / max(size.width, 1))
        return CGRect(x: 0, y: 0, width: size.width * scale, height: size.height * scale)
    }
}

/// The editor's text view, as tall as what is written.
struct ComposeTextView: UIViewRepresentable {
    let editor: ComposeEditor
    /// The editor's text: a change measures the view again.
    let text: String
    let minHeight: CGFloat

    func makeUIView(context: Context) -> UITextView { editor.view }
    func updateUIView(_ view: UITextView, context: Context) {}

    func sizeThatFits(_ proposal: ProposedViewSize, uiView: UITextView, context: Context) -> CGSize? {
        guard let width = proposal.width, width > 0, width.isFinite else { return nil }
        let fit = uiView.sizeThatFits(CGSize(width: width, height: .greatestFiniteMagnitude))
        return CGSize(width: width, height: max(fit.height.rounded(.up), minHeight))
    }
}

/// The message answered or forwarded, below what is written, as it came.
struct QuotedMessage: View {
    let account: Account
    let original: ComposeOriginal
    var editAsText: () -> Void
    var remove: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top, spacing: 8) {
                Text(verbatim: original.quote.header.joined(separator: "\n"))
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                Menu {
                    Button(action: editAsText) { Label("Edit as Plain Text", systemImage: "text.alignleft") }
                    Button(role: .destructive, action: remove) { Label("Remove Quoted Text", systemImage: "trash") }
                } label: {
                    Image(systemName: "ellipsis")
                        .foregroundStyle(.secondary)
                        .frame(width: 44, height: 28)
                        .contentShape(Rectangle())
                }
                .accessibilityLabel("Quoted text")
                .accessibilityIdentifier("quoteMenu")
            }
            HTMLMessageBody(account: account, email: original.email, html: original.html, showsAttachments: false) { _ in }
                .padding(.leading, original.quote.barred ? 16 : 0)
                .overlay(alignment: .leading) {
                    if original.quote.barred {
                        Rectangle().fill(Color.secondary.opacity(0.4)).frame(width: 2)
                    }
                }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
    }
}
