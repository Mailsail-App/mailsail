import MailsailKit
import SwiftUI
import UIKit

/// The text of a message being written, with its formatting and images. It
/// owns the text view, so images can be put in at the cursor and taken out again.
@MainActor @Observable final class ComposeEditor: RichEditor, UITextViewDelegate, UIGestureRecognizerDelegate {
    /// The image tapped or held, to offer what can be done with it.
    var tapped: String?
    /// The text is being written: the formatting bar shows.
    private(set) var isFocused = false

    /// The mark of a list item nothing is written in yet, at the end.
    @ObservationIgnored private let mark = UILabel()

    @ObservationIgnored lazy var view: ComposeUITextView = {
        // TextKit 1: its layout manager draws list marks and tells which image was tapped.
        let storage = NSTextStorage(), layout = RichLayoutManager()
        let container = NSTextContainer(size: CGSize(width: 0, height: CGFloat.greatestFiniteMagnitude))
        container.widthTracksTextView = true
        layout.addTextContainer(container)
        storage.addLayoutManager(layout)
        let v = ComposeUITextView(frame: .zero, textContainer: container)
        v.storage = storage
        v.editor = self
        v.backgroundColor = .clear
        v.isScrollEnabled = false
        v.textContainerInset = UIEdgeInsets(top: 12, left: 11, bottom: 12, right: 11)
        v.font = baseFont
        v.textColor = .label
        v.typingAttributes = attributes(RichText.Style(), RichText.Format())
        v.textDragInteraction?.isEnabled = false
        v.accessibilityIdentifier = "bodyField"
        v.delegate = self
        v.addSubview(mark)
        let tap = UITapGestureRecognizer(target: self, action: #selector(imageTapped(_:)))
        let hold = UILongPressGestureRecognizer(target: self, action: #selector(imageTapped(_:)))
        for g in [tap, hold] {
            g.delegate = self
            v.addGestureRecognizer(g)
        }
        v.registerForTraitChanges([UITraitPreferredContentSizeCategory.self]) { [weak self] (_: ComposeUITextView, _: UITraitCollection) in self?.renderAll() }
        return v
    }()

    // MARK: RichEditor

    override var storage: NSTextStorage { view.textStorage }
    override var selection: NSRange {
        get { view.selectedRange }
        set { view.selectedRange = newValue }
    }
    override var isComposing: Bool { view.markedTextRange != nil }
    override var undo: UndoManager? { view.undoManager }
    override var baseFont: UIFont { UIFont.preferredFont(forTextStyle: .body) }
    override var ink: UIColor { .label }

    override func setTyping(_ attributes: [NSAttributedString.Key: Any]) { view.typingAttributes = attributes }

    override func refresh(mark text: String?, indent: CGFloat) {
        mark.text = text
        mark.font = baseFont
        mark.textColor = .label
        mark.isHidden = text == nil
        mark.sizeToFit()
        view.invalidateIntrinsicContentSize()
        view.setNeedsLayout()
    }

    /// Puts the mark beside the cursor's place in the last line.
    func placeMark() {
        guard !mark.isHidden else { return }
        let caret = view.caretRect(for: view.endOfDocument)
        guard !caret.isNull, !caret.isInfinite else { return }
        mark.frame.origin = CGPoint(x: caret.minX - 6 - mark.frame.width, y: caret.midY - mark.frame.height / 2)
    }

    override func attachment(for image: ComposeBody.InlineImage) -> InlineImageAttachment? {
        guard let cid = image.file.cid, let data = image.file.data, let picture = UIImage(data: data) else { return nil }
        // As wide as the text says, where it says so.
        let pixels = CGSize(width: picture.size.width * picture.scale, height: picture.size.height * picture.scale)
        let shrink = min(1, 1200 / max(pixels.width, pixels.height, 1))
        let preview = picture.preparingThumbnail(of: CGSize(width: pixels.width * shrink, height: pixels.height * shrink)) ?? picture
        let width = min(CGFloat(image.width), pixels.width)
        return InlineImageAttachment(id: cid, preview: preview, size: CGSize(width: width, height: pixels.height * width / max(pixels.width, 1)))
    }

    override func focus() { view.becomeFirstResponder() }

    /// Puts an image at the cursor, on a line of its own.
    func insert(_ file: OutboxAttachment, image: UIImage) {
        insert(ComposeBody.InlineImage(file: file, width: Int(image.size.width * image.scale)))
    }

    // MARK: UITextViewDelegate

    func textView(_ textView: UITextView, shouldChangeTextIn range: NSRange, replacementText text: String) -> Bool {
        shouldType(text, in: range)
    }

    func textViewDidChange(_ textView: UITextView) {
        didChange()
        showCursor()
    }

    func textViewDidChangeSelection(_ textView: UITextView) {
        moved()
        showCursor()
    }

    func textViewDidBeginEditing(_ textView: UITextView) { isFocused = true }
    func textViewDidEndEditing(_ textView: UITextView) { isFocused = false }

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

/// Copies and pastes with formatting, and brings lines out with backspace.
final class ComposeUITextView: UITextView {
    weak var editor: ComposeEditor?
    /// A text view made from its parts does not keep its storage.
    var storage: NSTextStorage?

    override func layoutSubviews() {
        super.layoutSubviews()
        editor?.placeMark()
    }

    override func deleteBackward() {
        if editor?.backspace() != true { super.deleteBackward() }
    }

    override func copy(_ sender: Any?) {
        guard let editor, selectedRange.length > 0 else { return super.copy(sender) }
        put(editor.selected())
    }

    override func cut(_ sender: Any?) {
        guard let editor, selectedRange.length > 0 else { return super.cut(sender) }
        let text = editor.selected()
        super.cut(sender)
        put(text)
    }

    private func put(_ text: RichText) {
        UIPasteboard.general.setItems([["public.utf8-plain-text": text.plain, "public.html": Data(text.copied.utf8)]])
    }

    override func paste(_ sender: Any?) {
        if let editor, let data = UIPasteboard.general.data(forPasteboardType: "public.html"),
           let text = RichText(copied: String(decoding: data, as: UTF8.self)) {
            editor.insert(text)
        } else {
            super.paste(sender)
        }
    }
}

/// The editor's text view, as tall as what is written.
struct ComposeTextView: UIViewRepresentable {
    let editor: ComposeEditor
    /// The editor's text: a change measures the view again.
    let content: RichText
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
