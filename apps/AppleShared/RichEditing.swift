import MailsailKit
import SwiftUI
#if canImport(UIKit)
import UIKit
typealias PlatformFont = UIFont
typealias PlatformColor = UIColor
#else
import AppKit
typealias PlatformFont = NSFont
typealias PlatformColor = NSColor
#endif

// Formatting in compose, on iOS and macOS. The text view shows the text;
// what a character or a line is (RichText.Style and RichText.Format) is kept
// beside it in attributes of its own, and how it looks follows from those.

extension NSAttributedString.Key {
    /// A character's `RichText.Style`.
    static let mailStyle = NSAttributedString.Key("app.mailsail.style")
    /// Its line's `RichText.Format`.
    static let mailFormat = NSAttributedString.Key("app.mailsail.format")
    /// The bullet or number in front of the line.
    static let mailMark = NSAttributedString.Key("app.mailsail.mark")
}

extension RichText {
    private static let own = "<!--mailsail-->"

    /// Its HTML for the pasteboard, marked as written here.
    var copied: String { Self.own + html }

    /// Reads HTML from the pasteboard; nil when it says nothing.
    init?(copied html: String) {
        self.init(html: html, pasted: !html.contains(Self.own))
        if text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return nil }
    }
}

/// What the editors of both platforms have in common.
@MainActor @Observable class RichEditor: NSObject {
    /// What is written.
    fileprivate(set) var content = RichText(plain: "")
    /// The same without formatting, with a `ComposeBody.placeholder` for each image.
    var text: String { content.text }
    /// The images in the text, in order.
    fileprivate(set) var images: [ComposeBody.InlineImage] = []
    /// What is typed next looks like this, or the start of the selection does.
    fileprivate(set) var style = RichText.Style()
    fileprivate(set) var format = RichText.Format()
    /// A link is being entered, which takes the keyboard from the text.
    var isLinking = false

    /// Every image put in so far, by Content-ID: one deleted can come back with undo.
    @ObservationIgnored fileprivate var known: [String: ComposeBody.InlineImage] = [:]
    /// The format of the last line when it is empty: no character has it.
    @ObservationIgnored private var tail = RichText.Format()
    /// Formatting chosen with nothing selected, for what is typed at this place.
    @ObservationIgnored private var pending: (style: RichText.Style, at: Int, length: Int)?
    /// The length `content` was read at: another one means that something was
    /// typed and `didChange` is on its way.
    @ObservationIgnored private var length = 0
    /// The mark of an empty last line.
    @ObservationIgnored private var tailMark: String?
    /// The text is being changed here, not typed.
    @ObservationIgnored private var changing = false

    // Each platform's text view.
    var storage: NSTextStorage { fatalError("storage") }
    var selection: NSRange { get { fatalError("selection") } set {} }
    var isComposing: Bool { false }
    var undo: UndoManager? { nil }
    var baseFont: PlatformFont { fatalError("baseFont") }
    var ink: PlatformColor { fatalError("ink") }
    func setTyping(_ attributes: [NSAttributedString.Key: Any]) {}
    /// To do before a change made here.
    func willReplace() {}
    /// The text or its layout changed. An empty last line has no character to
    /// draw a list mark beside: it comes here, with how far in the line is.
    func refresh(mark: String?, indent: CGFloat) {}
    /// Shows an image; nil when it cannot be read.
    func attachment(for image: ComposeBody.InlineImage) -> InlineImageAttachment? { nil }
    func focus() {}

    // MARK: Attributes

    func attributes(_ style: RichText.Style, _ format: RichText.Format, mark: String? = nil) -> [NSAttributedString.Key: Any] {
        var a: [NSAttributedString.Key: Any] = [.mailStyle: style, .mailFormat: format, .font: font(style), .paragraphStyle: Self.paragraph(format)]
        if let mark { a[.mailMark] = mark }
        a[.foregroundColor] = Self.color(style.color) ?? (style.link == nil ? ink : PlatformColor(GmailPalette.accent))
        if let c = Self.color(style.background) {
            a[.backgroundColor] = c
            // Highlights are light: text on them stays dark at night.
            if style.color == nil, let rgb = RichText.rgb(style.background), rgb.r * 3 + rgb.g * 6 + rgb.b > 1500 { a[.foregroundColor] = PlatformColor.black }
        }
        if style.underline || style.link != nil { a[.underlineStyle] = NSUnderlineStyle.single.rawValue }
        if style.strike { a[.strikethroughStyle] = NSUnderlineStyle.single.rawValue }
        return a
    }

    static func color(_ css: String?) -> PlatformColor? {
        RichText.rgb(css).map { PlatformColor(red: CGFloat($0.r) / 255, green: CGFloat($0.g) / 255, blue: CGFloat($0.b) / 255, alpha: 1) }
    }

    private static func paragraph(_ f: RichText.Format) -> NSParagraphStyle {
        let p = NSMutableParagraphStyle()
        let depth = f.quote * 16 + (f.list == nil ? f.indent * 28 : f.level * 26)
        p.firstLineHeadIndent = CGFloat(depth)
        p.headIndent = CGFloat(depth)
        if let align = f.align { p.alignment = align == .center ? .center : .right }
        return p
    }

    private func font(_ s: RichText.Style) -> PlatformFont {
        let size = baseFont.pointSize * RichText.scale(s.size)
        var font = baseFont.withSize(size)
        if let choice = MailFont.named(s.font) {
            for family in choice.families {
                #if canImport(UIKit)
                let found = UIFont.fontNames(forFamilyName: family).isEmpty ? nil : UIFont(descriptor: UIFontDescriptor(fontAttributes: [.family: family]), size: size)
                #else
                let found = NSFontManager.shared.font(withFamily: family, traits: [], weight: 5, size: size)
                #endif
                if let found {
                    font = found
                    break
                }
            }
        }
        #if canImport(UIKit)
        var traits = font.fontDescriptor.symbolicTraits
        if s.bold { traits.insert(.traitBold) }
        if s.italic { traits.insert(.traitItalic) }
        if let d = font.fontDescriptor.withSymbolicTraits(traits) { font = UIFont(descriptor: d, size: size) }
        #else
        if s.bold { font = NSFontManager.shared.convert(font, toHaveTrait: .boldFontMask) }
        if s.italic { font = NSFontManager.shared.convert(font, toHaveTrait: .italicFontMask) }
        #endif
        return font
    }

    /// How the text shows on screen, without its marks and number.
    private func attributed(_ rich: RichText) -> NSMutableAttributedString {
        let out = NSMutableAttributedString()
        for (i, line) in rich.lines.enumerated() {
            for run in line.runs {
                let a = attributes(run.style, line.format)
                if let image = run.image {
                    guard let file = known[image.cid], let shown = attachment(for: file) else { continue }
                    let s = NSMutableAttributedString(attachment: shown)
                    s.addAttributes(a, range: NSRange(location: 0, length: s.length))
                    out.append(s)
                } else {
                    out.append(NSAttributedString(string: run.text, attributes: a))
                }
            }
            if i < rich.lines.count - 1 {
                out.append(NSAttributedString(string: "\n", attributes: attributes(line.runs.last?.style ?? RichText.Style(), line.format)))
            }
        }
        return out
    }

    // MARK: Lines

    private var string: NSString { storage.string as NSString }

    private var tailIsEmpty: Bool { storage.length == 0 || string.character(at: storage.length - 1) == 10 }

    /// The lines a range touches, line breaks included; the empty last line
    /// is an empty range at the end.
    private func lines(in range: NSRange) -> [NSRange] {
        if tailIsEmpty, range.location >= storage.length { return [NSRange(location: storage.length, length: 0)] }
        var out: [NSRange] = []
        var at = range.location
        repeat {
            let line = string.paragraphRange(for: NSRange(location: at, length: 0))
            out.append(line)
            at = NSMaxRange(line)
        } while at < min(NSMaxRange(range), storage.length)
        return out
    }

    private func format(of line: NSRange) -> RichText.Format {
        guard line.location < storage.length else { return tail }
        return storage.attribute(.mailFormat, at: line.location, effectiveRange: nil) as? RichText.Format ?? RichText.Format()
    }

    private func style(at i: Int) -> RichText.Style? {
        i >= 0 && i < storage.length ? storage.attribute(.mailStyle, at: i, effectiveRange: nil) as? RichText.Style : nil
    }

    // MARK: After a change

    /// To call after typing, pasting, undo: brings attributes, lists and
    /// `content` in line with the characters.
    func didChange() {
        guard !changing else { return }
        if !isComposing {
            if let p = pending, storage.length > p.length, selection.location > p.at {
                restyle(NSRange(location: p.at, length: selection.location - p.at)) { $0 = p.style }
                pending = nil
            }
            if tailIsEmpty, selection.location == storage.length { tail = format }
            tidy()
        }
        read()
        moved()
        shown()
    }

    private func shown() { refresh(mark: tailMark, indent: Self.paragraph(tail).headIndent) }

    /// Gives every line one format and its mark, and characters that came
    /// without attributes those of what is typed.
    private func tidy() {
        var ranges: [NSRange] = []
        var at = 0
        while at < storage.length {
            let line = string.paragraphRange(for: NSRange(location: at, length: 0))
            ranges.append(line)
            at = NSMaxRange(line)
        }
        let formats = ranges.map { line -> RichText.Format in
            storage.attribute(.mailFormat, at: line.location, effectiveRange: nil) as? RichText.Format ?? format
        }
        let marks = RichText.marks(formats + (tailIsEmpty ? [tail] : []))
        storage.beginEditing()
        for (i, line) in ranges.enumerated() {
            var same = NSRange()
            let known = storage.attribute(.mailFormat, at: line.location, longestEffectiveRange: &same, in: line) != nil && same == line
            var bare = !known || (storage.attribute(.mailMark, at: line.location, effectiveRange: nil) as? String) != marks[i]
            storage.enumerateAttribute(.mailStyle, in: line) { value, _, stop in
                if value == nil {
                    bare = true
                    stop.pointee = true
                }
            }
            if bare { render(line, formats[i], marks[i]) }
        }
        storage.endEditing()
        tailMark = tailIsEmpty ? marks.last ?? nil : nil
    }

    /// Sets how a line looks from what it is.
    private func render(_ line: NSRange, _ format: RichText.Format, _ mark: String?) {
        var runs: [(NSRange, RichText.Style, Any?)] = []
        storage.enumerateAttributes(in: line) { a, range, _ in
            runs.append((range, a[.mailStyle] as? RichText.Style ?? style, a[.attachment]))
        }
        for (range, style, image) in runs {
            var a = attributes(style, format, mark: mark)
            if let image { a[.attachment] = image }
            storage.setAttributes(a, range: range)
        }
    }

    /// Shows everything again, as when the text size of the device changes.
    func renderAll() {
        storage.beginEditing()
        for line in lines(in: NSRange(location: 0, length: storage.length)) where line.length > 0 {
            render(line, format(of: line), storage.attribute(.mailMark, at: line.location, effectiveRange: nil) as? String)
        }
        storage.endEditing()
        setTyping(attributes(style, format))
        tidy()
        shown()
    }

    private func read() {
        var lines: [RichText.Line] = []
        var shown: [ComposeBody.InlineImage] = []
        var at = 0
        while at < storage.length {
            let line = string.paragraphRange(for: NSRange(location: at, length: 0))
            var runs: [RichText.Run] = []
            storage.enumerateAttributes(in: line) { a, range, _ in
                let style = a[.mailStyle] as? RichText.Style ?? RichText.Style()
                if let image = a[.attachment] as? InlineImageAttachment, let file = known[image.id] {
                    for _ in 0..<range.length {
                        runs.append(RichText.Run("", style, image: file.shown))
                        shown.append(file)
                    }
                    return
                }
                let s = string.substring(with: range).replacingOccurrences(of: "\n", with: "").replacingOccurrences(of: String(ComposeBody.placeholder), with: "")
                if s.isEmpty { return }
                if let last = runs.last, last.image == nil, last.style == style { runs[runs.count - 1].text += s } else { runs.append(RichText.Run(s, style)) }
            }
            lines.append(RichText.Line(runs, format(of: line)))
            at = NSMaxRange(line)
        }
        if tailIsEmpty { lines.append(RichText.Line([], tail)) }
        content = RichText(lines: lines)
        length = storage.length
        images = shown
    }

    /// To call when the selection moves: what is typed next looks like what
    /// is before it.
    func moved() {
        guard !changing, !isComposing, storage.length == length else { return }
        let at = selection
        if let p = pending {
            if at.length == 0, at.location == p.at {
                setTyping(attributes(p.style, format))
                return
            }
            pending = nil
        }
        let line = lines(in: NSRange(location: at.location, length: 0)).first ?? NSRange(location: 0, length: 0)
        let next = at.length > 0 || at.location == line.location ? at.location : at.location - 1
        var found = style(at: next) ?? style(at: at.location - 1) ?? style
        // Text after a link is not more of it.
        if at.length == 0, found.link != nil, at.location == line.location || style(at: at.location)?.link != found.link { found.link = nil }
        style = found
        format = format(of: line)
        setTyping(attributes(style, format))
    }

    // MARK: Changes made here

    private struct Kept: @unchecked Sendable {
        var text: NSAttributedString
        var tail: RichText.Format
        var selection: NSRange
    }

    /// Changes the text so that undo takes it back.
    private func replace(_ range: NSRange, with new: NSAttributedString, tail newTail: RichText.Format, selection after: NSRange) {
        willReplace()
        let undo = undo
        let old = Kept(text: storage.attributedSubstring(from: range), tail: tail, selection: selection)
        if new.length != range.length, undo?.isUndoing != true, undo?.isRedoing != true {
            // Steps recorded by the text view refer to positions that move.
            undo?.removeAllActions()
        }
        let place = NSRange(location: range.location, length: new.length)
        undo?.registerUndo(withTarget: self) { editor in
            MainActor.assumeIsolated { editor.replace(place, with: old.text, tail: old.tail, selection: old.selection) }
        }
        changing = true
        storage.replaceCharacters(in: range, with: new)
        tail = newTail
        selection = after
        changing = false
        pending = nil
        tidy()
        read()
        moved()
        shown()
    }

    /// Changes the text for good: undo does not go back behind it.
    private func reset(_ new: NSAttributedString, tail newTail: RichText.Format, selection after: NSRange) {
        changing = true
        storage.setAttributedString(new)
        tail = newTail
        selection = after
        changing = false
        pending = nil
        undo?.removeAllActions()
        tidy()
        read()
        moved()
        shown()
    }

    private func restyle(_ range: NSRange, _ change: (inout RichText.Style) -> Void) {
        var runs: [(NSRange, RichText.Style, RichText.Format, Any?, String?)] = []
        storage.enumerateAttributes(in: range) { a, r, _ in
            runs.append((r, a[.mailStyle] as? RichText.Style ?? style, a[.mailFormat] as? RichText.Format ?? format, a[.attachment], a[.mailMark] as? String))
        }
        storage.beginEditing()
        for (r, old, format, image, mark) in runs {
            var s = old
            change(&s)
            var a = attributes(s, format, mark: mark)
            if let image { a[.attachment] = image }
            storage.setAttributes(a, range: r)
        }
        storage.endEditing()
    }

    /// Formats the selection, or what is typed next.
    func apply(_ change: (inout RichText.Style) -> Void) {
        let at = selection
        if at.length == 0 {
            var s = style
            change(&s)
            pending = (s, at.location, storage.length)
            style = s
            setTyping(attributes(s, format))
            return
        }
        let copy = NSMutableAttributedString(attributedString: storage.attributedSubstring(from: at))
        copy.enumerateAttributes(in: NSRange(location: 0, length: copy.length)) { a, r, _ in
            var s = a[.mailStyle] as? RichText.Style ?? RichText.Style()
            change(&s)
            var new = attributes(s, a[.mailFormat] as? RichText.Format ?? RichText.Format(), mark: a[.mailMark] as? String)
            if let image = a[.attachment] { new[.attachment] = image }
            copy.setAttributes(new, range: r)
        }
        replace(at, with: copy, tail: tail, selection: at)
    }

    func toggle(_ what: WritableKeyPath<RichText.Style, Bool>) {
        var on = style[keyPath: what]
        if selection.length > 0 {
            on = true
            storage.enumerateAttribute(.mailStyle, in: selection) { value, _, _ in
                if (value as? RichText.Style)?[keyPath: what] != true { on = false }
            }
        }
        apply { $0[keyPath: what] = !on }
    }

    /// Changes the lines the selection touches.
    func applyLines(_ change: (inout RichText.Format) -> Void) {
        let at = selection
        let touched = lines(in: at)
        guard let first = touched.first, let last = touched.last else { return }
        let all = NSRange(location: first.location, length: NSMaxRange(last) - first.location)
        let copy = NSMutableAttributedString(attributedString: storage.attributedSubstring(from: all))
        var newTail = tail
        for line in touched {
            var f = format(of: line)
            change(&f)
            if line.length == 0 {
                newTail = f
            } else {
                copy.addAttribute(.mailFormat, value: f, range: NSRange(location: line.location - all.location, length: line.length))
                // Shown anew by `tidy`.
                copy.removeAttribute(.mailMark, range: NSRange(location: line.location - all.location, length: line.length))
                copy.addAttribute(.paragraphStyle, value: Self.paragraph(f), range: NSRange(location: line.location - all.location, length: line.length))
            }
        }
        replace(all, with: copy, tail: newTail, selection: at)
    }

    func toggleList(_ kind: RichText.List) {
        let on = format.list != kind
        applyLines {
            $0.list = on ? kind : nil
            $0.level = on ? max(1, $0.level) : 0
            $0.continues = false
            $0.indent = 0
        }
    }

    func toggleQuote() {
        let on = format.quote == 0
        applyLines { $0.quote = on ? 1 : 0 }
    }

    func setAlign(_ align: RichText.Align?) { applyLines { $0.align = align } }

    func indent(_ by: Int) {
        applyLines {
            if $0.list == nil {
                $0.indent = min(RichText.maxIndent, max(0, $0.indent + by))
            } else {
                $0.level = min(RichText.maxIndent, $0.level + by)
                if $0.level < 1 { ($0.list, $0.level, $0.continues) = (nil, 0, false) }
            }
        }
    }

    /// Takes formatting off the selection, or off what is typed next.
    func clear() {
        apply { s in
            let link = s.link
            s = RichText.Style()
            s.link = link
        }
        if selection.length > 0 { applyLines { ($0.align, $0.indent, $0.quote) = (nil, 0, 0) } }
    }

    /// The link the selection is in, and its text, to change it.
    func linkAtSelection() -> (range: NSRange, text: String, url: String) {
        var range = selection
        let i = range.length == 0 && style(at: range.location)?.link == nil ? range.location - 1 : range.location
        if let url = style(at: i)?.link {
            var from = i, to = i + 1
            while style(at: from - 1)?.link == url { from -= 1 }
            while style(at: to)?.link == url { to += 1 }
            range = NSRange(location: from, length: to - from)
            return (range, string.substring(with: range), url)
        }
        let text = string.substring(with: range)
        if text.contains("\n") || text.contains(ComposeBody.placeholder) { range = NSRange(location: NSMaxRange(range), length: 0) }
        let shown = range.length == 0 ? "" : text
        return (range, shown, shown.lowercased().hasPrefix("http") ? shown : "")
    }

    /// Makes `range` a link; an empty `url` makes it text again.
    func setLink(_ range: NSRange, text: String, url: String) {
        guard NSMaxRange(range) <= storage.length else { return }
        var address = url.trimmingCharacters(in: .whitespacesAndNewlines)
        if !address.isEmpty, address.range(of: "^[a-z][a-z0-9+.-]*:", options: [.regularExpression, .caseInsensitive]) == nil {
            address = (address.contains("@") && !address.contains("/") ? "mailto:" : "https://") + address
        }
        guard ["http://", "https://", "mailto:", "tel:"].contains(where: { address.lowercased().hasPrefix($0) }) || address.isEmpty else { return }
        let shown = text.isEmpty ? url.trimmingCharacters(in: .whitespacesAndNewlines) : text.replacingOccurrences(of: "\n", with: " ")
        if shown.isEmpty { return }
        var s = style(at: range.location) ?? style
        s.link = address.isEmpty ? nil : address
        let line = format(of: lines(in: NSRange(location: range.location, length: 0)).first ?? range)
        let new = NSAttributedString(string: shown, attributes: attributes(s, line))
        replace(range, with: new, tail: tail, selection: NSRange(location: range.location + new.length, length: 0))
    }

    /// Puts text in place of the selection, as when it is pasted. Its lines
    /// take the format of the line it lands in unless they have their own.
    func insert(_ rich: RichText) {
        guard !rich.text.isEmpty else { return }
        let at = selection
        let line = lines(in: NSRange(location: at.location, length: 0)).first ?? at
        let here = format(of: line)
        var new = rich.keepingImages { known[$0.cid] != nil }
        for i in new.lines.indices where new.lines[i].format == RichText.Format() || (i == 0 && at.location > line.location) { new.lines[i].format = here }
        let text = attributed(new)
        replace(at, with: text, tail: NSMaxRange(at) == storage.length ? new.lines.last?.format ?? here : tail,
                selection: NSRange(location: at.location + text.length, length: 0))
    }

    /// Adds text after what is there; the cursor stays where it is.
    func append(_ rich: RichText) {
        let at = selection
        let all = NSMutableAttributedString(attributedString: storage)
        all.append(attributed(rich))
        reset(all, tail: rich.lines.count > 1 || all.length == 0 ? rich.lines.last?.format ?? tail : tail, selection: at)
    }

    func append(_ s: String) {
        if !s.isEmpty { append(RichText(plain: s)) }
    }

    /// Shows a draft again as it was left, its images in their places.
    func restore(_ rich: RichText, images: [ComposeBody.InlineImage]) {
        for image in images { if let cid = image.file.cid { known[cid] = image } }
        reset(attributed(rich), tail: rich.lines.last?.format ?? RichText.Format(), selection: NSRange(location: 0, length: 0))
    }

    /// Puts an image at the cursor, on a line of its own. False when it cannot be read.
    @discardableResult func insert(_ image: ComposeBody.InlineImage) -> Bool {
        guard let cid = image.file.cid, let shown = attachment(for: image) else { return false }
        known[cid] = image
        let at = selection
        let here = attributes(RichText.Style(), format)
        let s = NSMutableAttributedString()
        if at.location > 0, string.character(at: at.location - 1) != 10 { s.append(NSAttributedString(string: "\n")) }
        s.append(NSAttributedString(attachment: shown))
        s.append(NSAttributedString(string: "\n"))
        s.addAttributes(here, range: NSRange(location: 0, length: s.length))
        replace(at, with: s, tail: tail, selection: NSRange(location: at.location + s.length, length: 0))
        return true
    }

    /// Takes an image out of the text and returns its file, for an attachment.
    @discardableResult func remove(_ id: String) -> OutboxAttachment? {
        var found: NSRange?
        storage.enumerateAttribute(.attachment, in: NSRange(location: 0, length: storage.length)) { value, range, stop in
            guard (value as? InlineImageAttachment)?.id == id else { return }
            found = NSRange(location: range.location, length: 1)
            stop.pointee = true
        }
        guard let found else { return nil }
        replace(found, with: NSAttributedString(), tail: tail, selection: NSRange(location: found.location, length: 0))
        var file = known[id]?.file
        file?.cid = nil
        return file
    }

    /// The selection, to copy: the HTML names its images by Content-ID, so
    /// they are found again when it is pasted here.
    func selected() -> RichText {
        let at = selection
        var lines: [RichText.Line] = []
        for line in self.lines(in: at) {
            let part = NSIntersectionRange(line, at)
            var runs: [RichText.Run] = []
            if part.length > 0 {
                storage.enumerateAttributes(in: part) { a, range, _ in
                    let style = a[.mailStyle] as? RichText.Style ?? RichText.Style()
                    if let image = a[.attachment] as? InlineImageAttachment, let file = known[image.id] {
                        runs.append(RichText.Run("", style, image: file.shown))
                    } else {
                        let s = string.substring(with: range).replacingOccurrences(of: "\n", with: "")
                        if !s.isEmpty { runs.append(RichText.Run(s, style)) }
                    }
                }
            }
            lines.append(RichText.Line(runs, format(of: line)))
        }
        // Part of a line is text, not a list item.
        if lines.count == 1 { lines[0].format = RichText.Format() }
        if at.length > 0, string.character(at: NSMaxRange(at) - 1) == 10 { lines.append(RichText.Line()) }
        return RichText(lines: lines)
    }

    // MARK: Keys

    /// To call before text is typed. False when it was dealt with here:
    /// Return on an empty list item ends the list, and "- " or "1. " starts one.
    func shouldType(_ s: String, in range: NSRange) -> Bool {
        guard !changing, !isComposing, s == "\n" || s == " " || s == "\t",
              let line = lines(in: NSRange(location: range.location, length: 0)).first else { return true }
        let f = format(of: line)
        if s == "\t" {
            guard f.list != nil else { return true }
            indent(1)
            return false
        }
        if s == "\n" {
            let empty = string.substring(with: line).trimmingCharacters(in: .newlines).isEmpty
            guard range.length == 0, empty, f.list != nil || f.quote > 0 || f.indent > 0 else {
                if f.continues {
                    // What follows is a new item.
                    format.continues = false
                    setTyping(attributes(style, format))
                }
                return true
            }
            stepOut(f)
            return false
        }
        guard range.length == 0, f.list == nil else { return true }
        let start = NSRange(location: line.location, length: range.location - line.location)
        guard start.length > 0, start.length <= 2 else { return true }
        let kind: RichText.List
        switch string.substring(with: start) {
        case "-", "*": kind = .bullet
        case "1.": kind = .number
        default: return true
        }
        replace(start, with: NSAttributedString(), tail: tail, selection: NSRange(location: start.location, length: 0))
        toggleList(kind)
        return false
    }

    /// Backspace at the start of an indented line brings it out a step.
    func backspace() -> Bool {
        let at = selection
        guard !isComposing, at.length == 0, let line = lines(in: at).first, line.location == at.location else { return false }
        let f = format(of: line)
        guard f.list != nil || f.quote > 0 || f.indent > 0 else { return false }
        stepOut(f)
        return true
    }

    private func stepOut(_ f: RichText.Format) {
        if f.list != nil || f.indent > 0 { indent(-1) } else { applyLines { $0.quote -= 1 } }
    }
}

/// An image among the text, as wide as the text at most.
final class InlineImageAttachment: NSTextAttachment {
    /// Its Content-ID.
    let id: String
    private let size: CGSize

    #if canImport(UIKit)
    init(id: String, preview: UIImage, size: CGSize) {
        self.id = id
        self.size = size
        super.init(data: nil, ofType: nil)
        image = preview
    }
    #else
    init(id: String, preview: NSImage, size: CGSize) {
        self.id = id
        self.size = size
        super.init(data: nil, ofType: nil)
        image = preview
    }
    #endif

    required init?(coder: NSCoder) { nil }

    override func attachmentBounds(for textContainer: NSTextContainer?, proposedLineFragment lineFrag: CGRect, glyphPosition position: CGPoint,
                                   characterIndex charIndex: Int) -> CGRect {
        let room = max(lineFrag.width - 2 * (textContainer?.lineFragmentPadding ?? 0), 1)
        let scale = min(1, room / max(size.width, 1))
        return CGRect(x: 0, y: 0, width: size.width * scale, height: size.height * scale)
    }
}

/// Draws what is beside the text: list marks and the bars of quotes.
final class RichLayoutManager: NSLayoutManager {
    override func drawBackground(forGlyphRange glyphs: NSRange, at origin: CGPoint) {
        super.drawBackground(forGlyphRange: glyphs, at: origin)
        guard let storage = textStorage, storage.length > 0 else { return }
        let string = storage.string as NSString
        enumerateLineFragments(forGlyphRange: glyphs) { rect, _, _, fragment, _ in
            let i = self.characterIndexForGlyph(at: fragment.location)
            guard i < storage.length, let format = storage.attribute(.mailFormat, at: i, effectiveRange: nil) as? RichText.Format else { return }
            PlatformColor.gray.withAlphaComponent(0.5).setFill()
            for q in 0..<format.quote {
                let bar = CGRect(x: origin.x + 5 + CGFloat(q) * 16, y: origin.y + rect.minY, width: 2, height: rect.height)
                #if canImport(UIKit)
                UIRectFill(bar)
                #else
                bar.fill()
                #endif
            }
            guard let mark = storage.attribute(.mailMark, at: i, effectiveRange: nil) as? String,
                  string.paragraphRange(for: NSRange(location: i, length: 0)).location == i else { return }
            let font = storage.attribute(.font, at: i, effectiveRange: nil) as? PlatformFont ?? PlatformFont.systemFont(ofSize: 14)
            let color = storage.attribute(.foregroundColor, at: i, effectiveRange: nil) as? PlatformColor ?? PlatformColor.gray
            let text = NSAttributedString(string: mark, attributes: [.font: font, .foregroundColor: color])
            // On the line's baseline, whatever else makes the line taller.
            let first = self.location(forGlyphAt: fragment.location)
            text.draw(at: CGPoint(x: origin.x + rect.minX + first.x - 6 - text.size().width, y: origin.y + rect.minY + first.y - font.ascender))
        }
    }
}
