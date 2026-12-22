import Foundation

/// The text of a message with its formatting, as compose edits it. It is
/// read from and written to the same HTML as the web client's editor (see
/// web/src/mail/compose-html.ts and editor-schema.ts), so a draft begun in
/// one goes on in the other.
///
/// It is a list of lines, not a tree: a line knows how deep in lists and
/// quotes it is. That is how text views hold text, too.
public struct RichText: Codable, Sendable, Hashable {
    /// How characters look. Colors, sizes and fonts are CSS values; nil is
    /// the usual one.
    public struct Style: Codable, Sendable, Hashable {
        public var bold = false
        public var italic = false
        public var underline = false
        public var strike = false
        public var color: String?
        public var background: String?
        public var size: String?
        public var font: String?
        public var link: String?

        public init() {}
    }

    public enum List: String, Codable, Sendable { case bullet, number }
    public enum Align: String, Codable, Sendable { case center, right }

    /// How a line sits.
    public struct Format: Codable, Sendable, Hashable {
        public var list: List?
        /// How deep in lists, from 1; 0 outside one.
        public var level = 0
        /// A further line of the list item above: it has no mark.
        public var continues = false
        /// Steps in from the margin, outside lists.
        public var indent = 0
        public var align: Align?
        /// How many quotes it is in.
        public var quote = 0
        /// Part of the signature.
        public var signature = false

        public init() {}
    }

    /// An image among the text.
    public struct Image: Codable, Sendable, Hashable {
        /// The Content-ID the HTML names it by.
        public var cid: String
        public var name: String
        /// The width to show it at, in pixels.
        public var width: Int?

        public init(cid: String, name: String, width: Int?) {
            self.cid = cid
            self.name = name
            self.width = width
        }
    }

    /// Characters that look alike, or one image.
    public struct Run: Codable, Sendable, Hashable {
        public var text: String
        public var style: Style
        public var image: Image?

        public init(_ text: String, _ style: Style = Style(), image: Image? = nil) {
            self.text = image == nil ? text : String(ComposeBody.placeholder)
            self.style = style
            self.image = image
        }
    }

    public struct Line: Codable, Sendable, Hashable {
        public var runs: [Run]
        public var format: Format

        public init(_ runs: [Run] = [], _ format: Format = Format()) {
            self.runs = runs
            self.format = format
        }

        public var text: String { runs.map(\.text).joined() }

        /// Adds characters, to the last run if they look the same.
        mutating func add(_ s: String, _ style: Style) {
            guard !s.isEmpty else { return }
            if let last = runs.last, last.image == nil, last.style == style {
                runs[runs.count - 1].text += s
            } else {
                runs.append(Run(s, style))
            }
        }
    }

    public var lines: [Line]

    public static let maxIndent = 8
    static let indentStep = 40

    public init(lines: [Line]) { self.lines = lines }

    /// Text without formatting.
    public init(plain s: String) {
        lines = s.replacingOccurrences(of: "\r\n", with: "\n").replacingOccurrences(of: "\r", with: "\n")
            .split(separator: "\n", omittingEmptySubsequences: false)
            .map { Line($0.isEmpty ? [] : [Run(String($0))]) }
    }

    /// The characters, with a `ComposeBody.placeholder` for each image.
    public var text: String { lines.map(\.text).joined(separator: "\n") }

    public var images: [Image] { lines.flatMap { $0.runs.compactMap(\.image) } }

    /// Whether plain text says all there is.
    public var isPlain: Bool {
        lines.allSatisfy { l in
            var f = l.format
            f.signature = false
            return f == Format() && l.runs.allSatisfy { $0.image == nil && $0.style == Style() }
        }
    }

    /// Puts more text after this one, from its last line on.
    public static func + (a: RichText, b: RichText) -> RichText {
        guard let last = a.lines.last, let first = b.lines.first else { return a.lines.isEmpty ? b : a }
        var joined = last.runs.isEmpty ? Line([], first.format) : last
        joined.runs += first.runs
        return RichText(lines: a.lines.dropLast() + [joined] + b.lines.dropFirst())
    }

    /// Without the images `keep` turns down.
    public func keepingImages(_ keep: (Image) -> Bool) -> RichText {
        RichText(lines: lines.map { l in
            Line(l.runs.filter { $0.image.map(keep) ?? true }, l.format)
        })
    }

    /// The mark in front of each line: a bullet, a number, or nothing.
    public var marks: [String?] { Self.marks(lines.map(\.format)) }

    public static func marks(_ formats: [Format]) -> [String?] {
        // The kind and count of the list open at each level.
        var open: [(kind: List, count: Int)] = []
        var quote = 0
        return formats.map { f in
            guard let kind = f.list, f.level > 0 else {
                open = []
                return nil
            }
            if f.quote != quote { open = [] }
            quote = f.quote
            if open.count > f.level { open.removeLast(open.count - f.level) }
            if f.continues, open.count == f.level { return nil }
            if open.count == f.level, open[f.level - 1].kind != kind { open[f.level - 1] = (kind, 0) }
            while open.count < f.level { open.append((kind, 0)) }
            open[f.level - 1].count += 1
            return kind == .bullet ? "•" : "\(open[f.level - 1].count)."
        }
    }

    // MARK: Plain text

    /// What it says without formatting, as the web client writes it: lists
    /// with their marks, quotes with "> ", links with their address.
    public var plain: String {
        let marks = marks
        // Where the text of the items open at each level starts.
        var widths: [Int] = []
        return zip(lines, marks).map { line, mark -> String in
            var s = ""
            var i = line.runs.startIndex
            while i < line.runs.endIndex {
                let link = line.runs[i].style.link
                var shown = ""
                while i < line.runs.endIndex, line.runs[i].style.link == link {
                    let r = line.runs[i]
                    shown += r.image.map { $0.name.isEmpty ? "" : "[\($0.name)]" } ?? r.text
                    i += 1
                }
                s += shown
                if let link, link.lowercased().hasPrefix("http"), !shown.trimmingCharacters(in: .whitespaces).isEmpty,
                   Self.bare(shown) != Self.bare(link) {
                    s += " <\(link)>"
                }
            }
            let f = line.format
            if f.list != nil, f.level > 0 {
                if widths.count > f.level { widths.removeLast(widths.count - f.level) }
                while widths.count < f.level - 1 { widths.append(2) }
                if let mark {
                    let m = (mark == "•" ? "-" : mark) + " "
                    if widths.count == f.level { widths.removeLast() }
                    s = String(repeating: " ", count: widths.reduce(0, +)) + m + s
                    widths.append(m.count)
                } else {
                    s = String(repeating: " ", count: widths.reduce(0, +)) + s
                }
            } else {
                widths = []
            }
            if f.quote > 0 { s = String(repeating: ">", count: f.quote) + (s.hasPrefix(">") ? "" : " ") + s }
            return s
        }.joined(separator: "\n")
    }

    private static func bare(_ url: String) -> String {
        var u = url.trimmingCharacters(in: .whitespaces).lowercased()
        for p in ["https://", "http://"] where u.hasPrefix(p) { u.removeFirst(p.count) }
        if u.hasSuffix("/") { u.removeLast() }
        return u
    }

    // MARK: HTML

    /// The HTML to send: one `<div>` a line, formatting as inline styles.
    public var html: String {
        var out = ""
        var signature = false
        var quote = 0
        // The list open at each level.
        var open: [List] = []
        func closeLists(to level: Int) {
            while open.count > level { out += "</li></\(open.removeLast() == .bullet ? "ul" : "ol")>" }
        }
        func closeQuotes(to depth: Int) {
            while quote > depth {
                out += "</blockquote>"
                quote -= 1
            }
        }
        for line in lines {
            let f = line.format
            let level = f.list == nil ? 0 : max(1, f.level)
            if f.signature != signature || f.quote != quote { closeLists(to: 0) }
            if f.signature != signature {
                closeQuotes(to: 0)
                out += f.signature ? "<div class=\"gmail_signature\">" : "</div>"
                signature = f.signature
            }
            closeQuotes(to: f.quote)
            while quote < f.quote {
                out += "<blockquote style=\"\(Self.bar)\">"
                quote += 1
            }
            closeLists(to: level)
            if let kind = f.list {
                if open.count == level, open[level - 1] != kind { closeLists(to: level - 1) }
                if open.count == level {
                    if !f.continues { out += "</li><li>" }
                } else {
                    while open.count < level {
                        out += (kind == .bullet ? "<ul>" : "<ol>") + "<li>"
                        open.append(kind)
                    }
                }
            }
            var style: [String] = []
            if let align = f.align { style.append("text-align: \(align.rawValue);") }
            if f.list == nil, f.indent > 0 { style.append("margin-left: \(f.indent * Self.indentStep)px;") }
            let content = Self.content(line.runs)
            out += "<div dir=\"auto\"" + (style.isEmpty ? "" : " style=\"\(style.joined(separator: " "))\"") + ">"
                + (content.isEmpty ? "<br>" : content) + "</div>"
        }
        closeLists(to: 0)
        closeQuotes(to: 0)
        if signature { out += "</div>" }
        return out
    }

    static let bar = "margin:0 0 0 .8ex;border-left:1px solid #ccc;padding-left:1ex"

    private static func content(_ runs: [Run]) -> String {
        // Mail apps join spaces and drop those at a line's ends.
        var spaced = runs
        var before: Character = " "
        for i in spaced.indices {
            guard spaced[i].image == nil else {
                before = "x"
                continue
            }
            spaced[i].text = String(spaced[i].text.replacingOccurrences(of: "\t", with: "    ").map { ch -> Character in
                before = ch == " " && before == " " ? "\u{A0}" : ch
                return before
            })
        }
        if let i = spaced.indices.last, spaced[i].text.last == " " {
            spaced[i].text.removeLast()
            spaced[i].text.append("\u{A0}")
        }

        var out = ""
        var link: String?
        for run in spaced {
            if run.style.link != link {
                if link != nil { out += "</a>" }
                link = run.style.link
                if let link { out += "<a href=\"\(ComposeBody.escape(link))\">" }
            }
            let s = run.style
            var css: [String] = []
            if let c = safe(s.color) { css.append("color: \(c);") }
            if let c = safe(s.background) { css.append("background-color: \(c);") }
            if let c = safe(s.font) { css.append("font-family: \(c);") }
            if let c = safe(s.size) { css.append("font-size: \(c);") }
            var tags = [(String, String)]()
            if !css.isEmpty { tags.append(("<span style=\"\(ComposeBody.escape(css.joined(separator: " ")))\">", "</span>")) }
            for (on, tag) in [(s.bold, "strong"), (s.italic, "em"), (s.underline, "u"), (s.strike, "s")] where on {
                tags.append(("<\(tag)>", "</\(tag)>"))
            }
            out += tags.map(\.0).joined()
            if let image = run.image {
                // The width attribute is for mail apps that ignore max-width.
                let width = image.width.map { " width=\"\(max(1, $0))\"" } ?? ""
                out += "<img src=\"cid:\(ComposeBody.escape(image.cid))\" alt=\"\(ComposeBody.escape(image.name))\"\(width) style=\"max-width:100%;height:auto\">"
            } else {
                out += link == nil ? linked(run.text) : escaped(run.text)
            }
            out += tags.reversed().map(\.1).joined()
        }
        if link != nil { out += "</a>" }
        return out
    }

    private static func escaped(_ s: String) -> String {
        ComposeBody.escape(s).replacingOccurrences(of: "\u{A0}", with: "&nbsp;").replacingOccurrences(of: "\u{2028}", with: "<br>")
    }

    private static let address = try! NSRegularExpression(pattern: "https?://[^\\s\u{A0}<>\"，。；：！？、）】》」]+", options: .caseInsensitive)

    /// Escaped text whose web addresses are links.
    private static func linked(_ s: String) -> String {
        var out = ""
        var last = s.startIndex
        for m in address.matches(in: s, range: NSRange(s.startIndex..., in: s)) {
            guard let r = Range(m.range, in: s) else { continue }
            var url = String(s[r])
            while let end = url.last, ".,;:!?)'".contains(end) { url.removeLast() }
            out += escaped(String(s[last..<r.lowerBound])) + "<a href=\"\(ComposeBody.escape(url))\">\(ComposeBody.escape(url))</a>"
            last = s.index(r.lowerBound, offsetBy: url.count)
        }
        return out + escaped(String(s[last...]))
    }

    /// A CSS value that cannot end the declaration it is in.
    private static func safe(_ css: String?) -> String? {
        guard let css, !css.isEmpty, css.count < 200, !css.lowercased().contains("url"),
              css.unicodeScalars.allSatisfy({ $0.properties.isAlphabetic || "0123456789 #(),.%'\"-+/".unicodeScalars.contains($0) }) else { return nil }
        return css
    }

    /// A CSS color's red, green and blue, from 0 to 255; nil when it is
    /// none, or not one of the ways mail programs write them.
    public static func rgb(_ css: String?) -> (r: Int, g: Int, b: Int)? {
        guard let c = css?.trimmingCharacters(in: .whitespaces).lowercased() else { return nil }
        if c.hasPrefix("#") {
            var hex = String(c.dropFirst())
            if hex.count == 3 { hex = hex.map { "\($0)\($0)" }.joined() }
            guard hex.count == 6 || hex.count == 8, let v = UInt32(hex.prefix(6), radix: 16) else { return nil }
            return (Int(v >> 16), Int(v >> 8 & 255), Int(v & 255))
        }
        if c.hasPrefix("rgb") {
            let n = c.split(whereSeparator: { !"0123456789.%".contains($0) }).compactMap { Double($0) }
            guard n.count >= 3, n.count < 4 || n[3] > 0 else { return nil }
            func byte(_ v: Double) -> Int { Int(min(255, max(0, v)).rounded()) }
            return (byte(n[0]), byte(n[1]), byte(n[2]))
        }
        let names = ["black": 0x000000, "white": 0xFFFFFF, "red": 0xFF0000, "green": 0x008000, "blue": 0x0000FF, "yellow": 0xFFFF00,
                     "orange": 0xFFA500, "purple": 0x800080, "gray": 0x808080, "grey": 0x808080, "silver": 0xC0C0C0, "maroon": 0x800000,
                     "navy": 0x000080, "teal": 0x008080, "lime": 0x00FF00, "aqua": 0x00FFFF, "cyan": 0x00FFFF, "fuchsia": 0xFF00FF,
                     "magenta": 0xFF00FF, "olive": 0x808000, "pink": 0xFFC0CB, "brown": 0xA52A2A]
        return names[c].map { ($0 >> 16, $0 >> 8 & 255, $0 & 255) }
    }

    /// How much larger than usual text of a CSS size is.
    public static func scale(_ size: String?) -> Double {
        guard let s = size?.trimmingCharacters(in: .whitespaces).lowercased() else { return 1 }
        let named = ["xx-small": 0.7, "x-small": 0.77, "small": 0.9, "medium": 1, "smaller": 0.85, "larger": 1.2, "large": 1.35, "x-large": 1.8, "xx-large": 2.4, "xxx-large": 3]
        if let n = named[s] { return n }
        for (unit, usual) in [("px", 14.0), ("pt", 10.5), ("rem", 1.0), ("em", 1.0), ("%", 100.0)] where s.hasSuffix(unit) {
            guard let n = Double(s.dropLast(unit.count).trimmingCharacters(in: .whitespaces)) else { return 1 }
            return min(4, max(0.6, n / usual))
        }
        return 1
    }

    // MARK: Reading HTML

    /// Reads HTML. What cannot be edited goes: tables become lines, images
    /// not sent with the message are left out. `pasted` text comes without
    /// the fonts and sizes of the page it was copied from.
    public init(html: String, pasted: Bool = false) {
        var reader = Reader(pasted: pasted)
        reader.read(EmailHTML.sanitize(html).html)
        lines = reader.lines
    }

    /// Takes a message written in one of the apps apart: what was typed, and
    /// the HTML of the message answered or forwarded below it, if any. Both
    /// come cleaned.
    static func split(_ message: String) -> (typed: String, quote: String?) {
        let html = ComposeBody.named(EmailHTML.sanitize(message).html)
        var depth = 0
        var at = html.startIndex
        while let tag = Tag(in: html, from: at) {
            at = tag.range.upperBound
            guard tag.name == "div" || tag.name == "blockquote" || tag.name == "table" else { continue }
            if tag.closes {
                depth = max(0, depth - 1)
                continue
            }
            if depth == 0, tag.name == "div", tag["class"]?.split(separator: " ").contains("gmail_quote") == true {
                var typed = String(html[..<tag.range.lowerBound]).trimmingCharacters(in: .whitespacesAndNewlines)
                if typed.hasSuffix("<br>") { typed.removeLast(4) }
                return (typed, String(html[tag.range.lowerBound...]))
            }
            depth += 1
        }
        return (html, nil)
    }

    /// A tag of cleaned HTML, in which a "<" always starts one.
    struct Tag {
        var name = ""
        var closes = false
        var attributes: [String: String] = [:]
        var range: Range<String.Index>

        subscript(_ name: String) -> String? { attributes[name] }

        init?(in s: String, from: String.Index) {
            guard let start = s[from...].firstIndex(of: "<") else { return nil }
            var i = s.index(after: start)
            range = start..<s.endIndex
            func word(_ stop: String) -> String {
                let from = i
                while i < s.endIndex, !stop.contains(s[i]), !s[i].isWhitespace { i = s.index(after: i) }
                return String(s[from..<i])
            }
            if i < s.endIndex, s[i] == "/" {
                closes = true
                i = s.index(after: i)
            }
            name = word(">/").lowercased()
            while i < s.endIndex, s[i] != ">" {
                if s[i].isWhitespace || s[i] == "/" {
                    i = s.index(after: i)
                    continue
                }
                let key = word("=>/").lowercased()
                var value = ""
                if i < s.endIndex, s[i] == "=" {
                    i = s.index(after: i)
                    if i < s.endIndex, s[i] == "\"" {
                        let from = s.index(after: i)
                        let end = s[from...].firstIndex(of: "\"") ?? s.endIndex
                        value = String(s[from..<end])
                        i = end < s.endIndex ? s.index(after: end) : end
                    } else {
                        value = word(">")
                    }
                } else if key.isEmpty {
                    i = s.index(after: i)
                    continue
                }
                if attributes[key] == nil { attributes[key] = RichText.decode(value) }
            }
            range = start..<(i < s.endIndex ? s.index(after: i) : i)
        }
    }

    private static let entities: [String: String] = [
        "amp": "&", "lt": "<", "gt": ">", "quot": "\"", "apos": "'", "nbsp": "\u{A0}", "copy": "©", "reg": "®", "trade": "™", "hellip": "…",
        "mdash": "—", "ndash": "–", "lsquo": "‘", "rsquo": "’", "ldquo": "“", "rdquo": "”", "laquo": "«", "raquo": "»", "bull": "•",
        "middot": "·", "euro": "€", "pound": "£", "yen": "¥", "deg": "°", "times": "×", "rarr": "→", "larr": "←", "ensp": " ", "emsp": " ",
        "thinsp": " ", "zwnj": "\u{200C}", "zwj": "\u{200D}", "shy": "\u{AD}", "eacute": "é", "egrave": "è", "agrave": "à", "ccedil": "ç",
        "auml": "ä", "ouml": "ö", "uuml": "ü", "Auml": "Ä", "Ouml": "Ö", "Uuml": "Ü", "szlig": "ß", "ntilde": "ñ", "iexcl": "¡", "iquest": "¿",
    ]

    static func decode(_ s: String) -> String {
        guard s.contains("&") else { return s }
        var out = ""
        var i = s.startIndex
        while i < s.endIndex {
            if s[i] == "&", let end = s[i...].prefix(12).firstIndex(of: ";") {
                let name = String(s[s.index(after: i)..<end])
                var ch = entities[name]
                if name.lowercased().hasPrefix("#x") {
                    ch = UInt32(name.dropFirst(2), radix: 16).flatMap(Unicode.Scalar.init).map { String(Character($0)) }
                } else if name.hasPrefix("#") {
                    ch = UInt32(name.dropFirst()).flatMap(Unicode.Scalar.init).map { String(Character($0)) }
                }
                if let ch {
                    out += ch
                    i = s.index(after: end)
                    continue
                }
            }
            out.append(s[i])
            i = s.index(after: i)
        }
        return out
    }

    private struct Reader {
        static let blocks: Set<String> = [
            "address", "article", "aside", "blockquote", "center", "dd", "div", "dl", "dt", "figure", "figcaption", "footer", "h1", "h2", "h3",
            "h4", "h5", "h6", "header", "hr", "li", "main", "nav", "ol", "p", "pre", "section", "table", "tbody", "tfoot", "thead", "tr", "ul",
        ]
        static let sizes = ["1": "x-small", "2": "small", "4": "large", "5": "x-large", "6": "xx-large", "7": "xx-large"]

        struct Open {
            var name: String
            var style: Style
            var format: Format
        }

        let pasted: Bool
        var lines: [Line] = []
        var stack: [Open] = []
        var current = Line()
        /// A list item that has no line yet.
        var item = false

        var style: Style { stack.last?.style ?? Style() }
        var format: Format { stack.last?.format ?? Format() }

        init(pasted: Bool) { self.pasted = pasted }

        mutating func read(_ html: String) {
            var at = html.startIndex
            while let tag = Tag(in: html, from: at) {
                text(html[at..<tag.range.lowerBound])
                at = tag.range.upperBound
                if tag.closes {
                    close(tag.name)
                } else if tag.name == "style" {
                    at = html.range(of: "</style>", range: at..<html.endIndex)?.upperBound ?? html.endIndex
                } else {
                    open(tag)
                }
            }
            text(html[at...])
            endLine()
        }

        /// Ends the line if there is anything on it, or if it `must`.
        mutating func endLine(must: Bool = false) {
            if let last = current.runs.last, last.image == nil, last.text.hasSuffix(" ") {
                current.runs[current.runs.count - 1].text.removeLast()
                if current.runs.last?.text.isEmpty == true { current.runs.removeLast() }
            }
            if must || !current.runs.isEmpty {
                var f = format
                if f.list != nil {
                    f.continues = !item
                    item = false
                }
                for i in current.runs.indices where current.runs[i].image == nil {
                    current.runs[i].text = current.runs[i].text.replacingOccurrences(of: "\u{A0}", with: " ")
                }
                current.format = f
                lines.append(current)
            }
            current = Line()
        }

        mutating func text(_ raw: Substring) {
            guard !raw.isEmpty else { return }
            var s = ""
            // Whitespace joins into one space; a no-break space stays.
            var space = current.runs.isEmpty || (current.runs.last?.image == nil && current.runs.last?.text.hasSuffix(" ") == true)
            for ch in RichText.decode(String(raw)) {
                if ch == " " || ch == "\n" || ch == "\t" || ch == "\r\n" || ch == "\r" || ch == "\u{0C}" {
                    if !space { s.append(" ") }
                    space = true
                } else if ch != ComposeBody.placeholder {
                    s.append(ch)
                    space = false
                }
            }
            current.add(s, style)
        }

        mutating func open(_ tag: Tag) {
            let name = tag.name
            switch name {
            case "br":
                endLine(must: true)
                return
            case "img":
                image(tag)
                return
            case "hr":
                endLine()
                return
            case "col", "area", "wbr":
                return
            default: break
            }
            if Self.blocks.contains(name) {
                endLine()
                if name == "li" { closeItem() } else if stack.last?.name == "p" { stack.removeLast() }
            }
            var s = style, f = format
            switch name {
            case "b", "strong":
                let weight = Self.css(tag["style"])["font-weight"] ?? "bold"
                // Google Docs wraps all it copies in a <b> that is not bold.
                if !(weight == "normal" || (Int(weight) ?? 700) < 600) { s.bold = true }
            case "th": s.bold = true
            case "i", "em", "cite", "dfn", "var": s.italic = true
            case "u", "ins": s.underline = true
            case "s", "strike", "del": s.strike = true
            case "h1": (s.bold, s.size) = (true, "xx-large")
            case "h2", "h3": (s.bold, s.size) = (true, "large")
            case "h4", "h5", "h6": s.bold = true
            case "font":
                if let c = tag["color"] { s.color = c }
                if let face = tag["face"], !pasted { s.font = face }
                if let size = tag["size"].flatMap({ Self.sizes[$0] }) { s.size = size }
            case "a":
                if let href = tag["href"], !href.isEmpty { s.link = href.trimmingCharacters(in: .whitespacesAndNewlines) }
            case "ul", "ol":
                f.list = name == "ul" ? .bullet : .number
                f.level += 1
                f.indent = 0
            case "blockquote":
                f.quote += 1
            case "center": f.align = .center
            case "div" where tag["class"]?.split(separator: " ").contains("gmail_signature") == true:
                f.signature = true
            default: break
            }
            if let a = tag["align"]?.lowercased(), Self.blocks.contains(name) { f.align = Align(rawValue: a) }
            style(tag, &s, &f)
            stack.append(Open(name: name, style: s, format: f))
            if name == "li" { item = true }
        }

        static func css(_ style: String?) -> [String: String] {
            var out: [String: String] = [:]
            for d in (style ?? "").split(separator: ";") {
                guard let colon = d.firstIndex(of: ":") else { continue }
                let key = d[..<colon].trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                out[key] = d[d.index(after: colon)...].replacingOccurrences(of: "!important", with: "").trimmingCharacters(in: .whitespacesAndNewlines)
            }
            return out
        }

        func style(_ tag: Tag, _ s: inout Style, _ f: inout Format) {
            let css = Self.css(tag["style"])
            guard !css.isEmpty else { return }
            if tag.name != "b", tag.name != "strong", let w = css["font-weight"]?.lowercased() {
                s.bold = w == "bold" || w == "bolder" || (Int(w) ?? 400) >= 600
            }
            if let v = css["font-style"]?.lowercased() { s.italic = v == "italic" || v.hasPrefix("oblique") }
            // The underline of a link is how links look, not formatting.
            if tag.name != "a", let v = (css["text-decoration-line"] ?? css["text-decoration"])?.lowercased() {
                if v.contains("underline") { s.underline = true }
                if v.contains("line-through") { s.strike = true }
            }
            // Black on white is how text looks anyway, here also in the dark.
            if let c = css["color"], let rgb = RichText.rgb(c) { s.color = rgb == (0, 0, 0) ? nil : c }
            if let c = css["background-color"] ?? css["background"] {
                if let rgb = RichText.rgb(c) { s.background = rgb == (255, 255, 255) ? nil : c }
            }
            if let v = css["font-size"], !pasted { s.size = ["medium", "initial", "inherit"].contains(v.lowercased()) ? nil : v }
            if let v = css["font-family"], !pasted { s.font = v }
            guard Reader.blocks.contains(tag.name) else { return }
            if let v = css["text-align"]?.lowercased() { f.align = Align(rawValue: v) }
            if tag.name != "blockquote", f.list == nil, let v = css["margin-left"], v.hasSuffix("px"), let px = Double(v.dropLast(2)) {
                f.indent = min(RichText.maxIndent, max(0, Int((px / Double(RichText.indentStep)).rounded())))
            }
        }

        mutating func image(_ tag: Tag) {
            guard let src = tag["src"], let cid = URL(string: src).flatMap(EmailHTML.cid(from:)) else { return }
            let width = tag["width"].flatMap { Int($0.prefix { $0.isNumber }) }
            current.runs.append(Run("", style, image: Image(cid: cid, name: tag["alt"] ?? "", width: width)))
        }

        /// Ends the list item before this one, when its end tag was left out.
        mutating func closeItem() {
            guard let i = stack.lastIndex(where: { ["li", "ul", "ol"].contains($0.name) }), stack[i].name == "li" else { return }
            close("li")
        }

        mutating func close(_ name: String) {
            if name == "td" || name == "th", !current.runs.isEmpty { text(" ") }
            guard let i = stack.lastIndex(where: { $0.name == name }) else { return }
            if Self.blocks.contains(name) { endLine(must: name == "li" && item) }
            stack.removeSubrange(i...)
        }
    }
}
