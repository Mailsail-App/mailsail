import Foundation

/// Cleans an HTML mail body for showing in a web view, like the server's
/// `sanitizeEmailHTML` (internal/jmap/render.go) does for the web client:
/// scripts, event handlers, forms, frames, objects, `<meta>`, `<link>` and
/// `<base>` go; links keep only http, https, mailto and tel; `cid:` images
/// point at `cidScheme`, so the app can serve them from the user's own
/// server. Remote images stay in the markup, and are counted: the page's
/// CSP and a content blocker stop them until the reader asks for them.
///
/// It is a filter over the tags, not a full HTML parser; the web view
/// runs no scripts and loads nothing from the network anyway.
public enum EmailHTML {
    /// The URL scheme inline (cid:) images are rewritten to:
    /// `mailsail-cid://part/<percent-encoded Content-ID>`.
    public static let cidScheme = "mailsail-cid"

    public struct Result: Sendable, Equatable {
        /// The cleaned markup: `<style>` blocks and the body's content,
        /// the `<body>` itself turned into a `<div>`.
        public var html: String
        /// How many remote images (img, background, CSS url()) it has.
        public var remoteImages: Int
        /// The Content-IDs its images refer to.
        public var cids: Set<String>
        /// Whether it paints its own canvas (backgrounds, layout tables):
        /// then it is shown as the sender styled it, on white, also in dark
        /// mode, rather than recoloured.
        public var isRich: Bool
    }

    /// The Content-ID in a rewritten image URL.
    public static func cid(from url: URL) -> String? {
        guard url.scheme == cidScheme else { return nil }
        let raw = url.absoluteString.dropFirst(cidScheme.count + 1).drop(while: { $0 == "/" })
        guard raw.hasPrefix("part/") else { return nil }
        return String(raw.dropFirst(5)).removingPercentEncoding
    }

    static func cidURL(_ id: String) -> String {
        "\(cidScheme)://part/" + (id.addingPercentEncoding(withAllowedCharacters: .alphanumerics.union(CharacterSet(charactersIn: "-._~"))) ?? "")
    }

    // Elements dropped with everything inside them.
    static let dropWithContent: Set<String> = [
        "script", "iframe", "object", "embed", "applet", "frame", "frameset", "noembed", "noframes", "template",
        "svg", "math", "title", "textarea", "select", "xml", "audio", "video", "canvas", "head-script", "xmp",
        "plaintext", "dialog", "portal",
    ]
    // Their content is raw text up to the closing tag.
    static let rawText: Set<String> = ["script", "style", "textarea", "title", "xmp", "noembed", "noframes", "iframe", "plaintext", "xml"]

    static let allowed: Set<String> = [
        "a", "abbr", "acronym", "address", "area", "article", "aside", "b", "bdi", "bdo", "big", "blockquote", "br",
        "caption", "center", "cite", "code", "col", "colgroup", "dd", "del", "details", "dfn", "div", "dl", "dt", "em",
        "figcaption", "figure", "font", "footer", "h1", "h2", "h3", "h4", "h5", "h6", "header", "hgroup", "hr", "i", "img",
        "ins", "kbd", "label", "li", "main", "map", "mark", "nav", "ol", "p", "pre", "q", "rp", "rt", "ruby", "s", "samp",
        "section", "small", "span", "strike", "strong", "sub", "summary", "sup", "table", "tbody", "td", "tfoot", "th",
        "thead", "time", "tr", "tt", "u", "ul", "var", "wbr",
    ]
    static let void: Set<String> = ["area", "br", "col", "hr", "img", "wbr"]

    static let allowedAttrs: Set<String> = [
        "style", "class", "id", "name", "dir", "align", "valign", "width", "height", "bgcolor", "color", "title", "lang",
        "border", "cellpadding", "cellspacing", "colspan", "rowspan", "nowrap", "face", "size", "alt", "start", "type",
        "reversed", "value", "span", "abbr", "scope", "headers", "datetime", "role", "hspace", "vspace", "frame",
        "rules", "summary", "shape", "coords", "open", "background", "href", "src", "aria-label", "aria-hidden",
    ]

    public static func sanitize(_ src: String) -> Result {
        var s = Sanitizer(Array(src.utf8))
        s.run()
        let html = String(decoding: s.out, as: UTF8.self)
        return Result(html: html, remoteImages: s.remote, cids: s.cids, isRich: s.rich)
    }

    /// Whether a plain-text body is really HTML (some senders put HTML in
    /// their only part, which then comes back as the text body).
    public static func looksLikeHTML(_ s: String) -> Bool {
        s.contains("</") && s.range(of: "(?i)<(html|body|div|p|table|br|span|a|font|b|strong)[\\s/>]", options: .regularExpression) != nil
    }

    // MARK: CSS

    static let remoteURL = try! NSRegularExpression(pattern: "url\\(\\s*['\"]?\\s*(https?:)?//", options: .caseInsensitive)
    static let cssBad = try! NSRegularExpression(
        pattern: "@import[^;]*;?|expression\\s*\\(|-moz-binding|behavior\\s*:|javascript:|vbscript:", options: .caseInsensitive)
    static let cssCid = try! NSRegularExpression(pattern: "url\\(\\s*(['\"]?)\\s*cid:([^'\")\\s]+)\\s*\\1\\s*\\)", options: .caseInsensitive)
    static let background = try! NSRegularExpression(pattern: "background(?:-color|-image)?\\s*:\\s*([^;}\"]*)", options: .caseInsensitive)
    static let transparent = try! NSRegularExpression(
        pattern: "^(?:transparent|none|inherit|initial|unset|rgba\\(\\s*\\d+\\s*,\\s*\\d+\\s*,\\s*\\d+\\s*,\\s*0(?:\\.0+)?\\s*\\))$", options: .caseInsensitive)

    static func matches(_ re: NSRegularExpression, _ s: String) -> Int {
        re.numberOfMatches(in: s, range: NSRange(s.startIndex..., in: s))
    }

    /// Cleans CSS, counts its remote images and rewrites its cid: images.
    static func css(_ text: String, remote: inout Int, cids: inout Set<String>) -> String {
        var t = text
        let ns = NSRange(t.startIndex..., in: t)
        t = cssBad.stringByReplacingMatches(in: t, range: ns, withTemplate: "")
        remote += matches(remoteURL, decodeEntities(t))
        var out = ""
        var last = t.startIndex
        for m in cssCid.matches(in: t, range: NSRange(t.startIndex..., in: t)) {
            guard let r = Range(m.range, in: t), let idr = Range(m.range(at: 2), in: t) else { continue }
            let id = String(t[idr]).trimmingCharacters(in: CharacterSet(charactersIn: "<>")).removingPercentEncoding ?? String(t[idr])
            cids.insert(id)
            out += String(t[last..<r.lowerBound]) + "url(\"\(cidURL(id))\")"
            last = r.upperBound
        }
        out += String(t[last...])
        return out
    }

    static func hasBackground(_ css: String) -> Bool {
        for m in background.matches(in: css, range: NSRange(css.startIndex..., in: css)) {
            guard let r = Range(m.range(at: 1), in: css) else { continue }
            let v = css[r].replacingOccurrences(of: "!important", with: "", options: .caseInsensitive).trimmingCharacters(in: .whitespaces)
            if !v.isEmpty, matches(transparent, v) == 0 { return true }
        }
        return false
    }

    // MARK: Entities

    /// Decodes the entities that matter for checking URLs.
    static func decodeEntities(_ s: String) -> String {
        guard s.contains("&") else { return s }
        var out = ""
        var i = s.startIndex
        while i < s.endIndex {
            if s[i] == "&", let semi = s[i...].prefix(12).firstIndex(of: ";") {
                let name = s[s.index(after: i)..<semi]
                var rep: String?
                if name.hasPrefix("#x") || name.hasPrefix("#X") {
                    rep = UInt32(name.dropFirst(2), radix: 16).flatMap(Unicode.Scalar.init).map { String(Character($0)) }
                } else if name.hasPrefix("#") {
                    rep = UInt32(name.dropFirst()).flatMap(Unicode.Scalar.init).map { String(Character($0)) }
                } else {
                    rep = ["amp": "&", "lt": "<", "gt": ">", "quot": "\"", "apos": "'", "colon": ":", "tab": "\t",
                           "newline": "\n", "nbsp": " ", "sol": "/", "lpar": "(", "rpar": ")"][name.lowercased()]
                }
                if let rep {
                    out += rep
                    i = s.index(after: semi)
                    continue
                }
            }
            out.append(s[i])
            i = s.index(after: i)
        }
        return out
    }

    /// A URL as the browser would read it: entities decoded, controls and
    /// whitespace removed.
    static func normalizedURL(_ raw: String) -> String {
        String(decodeEntities(raw).unicodeScalars.filter { $0.value > 0x20 && $0.value != 0x7F })
    }
}

private struct Sanitizer {
    let b: [UInt8]
    var i = 0
    var out: [UInt8] = []
    var remote = 0
    var cids: Set<String> = []
    var rich = false
    var tableDepth = 0

    init(_ b: [UInt8]) {
        self.b = b
        out.reserveCapacity(b.count)
    }

    static func isAlpha(_ c: UInt8) -> Bool { (c >= 65 && c <= 90) || (c >= 97 && c <= 122) }
    static func isSpace(_ c: UInt8) -> Bool { c == 32 || c == 9 || c == 10 || c == 13 || c == 12 }
    static func lower(_ c: UInt8) -> UInt8 { c >= 65 && c <= 90 ? c + 32 : c }

    mutating func emit(_ s: String) { out.append(contentsOf: s.utf8) }

    func hasPrefix(_ p: String, at k: Int, caseInsensitive: Bool = false) -> Bool {
        let u = Array(p.utf8)
        if k + u.count > b.count { return false }
        for j in 0..<u.count {
            let c = b[k + j]
            if caseInsensitive ? Self.lower(c) != Self.lower(u[j]) : c != u[j] { return false }
        }
        return true
    }

    /// Index of the next `needle` from k, or nil.
    func find(_ needle: String, from k: Int, caseInsensitive: Bool = false) -> Int? {
        var j = k
        while j < b.count {
            if hasPrefix(needle, at: j, caseInsensitive: caseInsensitive) { return j }
            j += 1
        }
        return nil
    }

    mutating func run() {
        while i < b.count {
            let c = b[i]
            if c != UInt8(ascii: "<") {
                out.append(c)
                i += 1
                continue
            }
            if hasPrefix("<!--", at: i) {
                i = (find("-->", from: i + 4).map { $0 + 3 }) ?? b.count
                continue
            }
            if i + 1 < b.count, b[i + 1] == UInt8(ascii: "!") || b[i + 1] == UInt8(ascii: "?") {
                i = (find(">", from: i).map { $0 + 1 }) ?? b.count
                continue
            }
            let closing = i + 1 < b.count && b[i + 1] == UInt8(ascii: "/")
            let start = closing ? i + 2 : i + 1
            guard start < b.count, Self.isAlpha(b[start]) else {
                emit("&lt;")
                i += 1
                continue
            }
            tag(closing: closing, nameStart: start)
        }
    }

    mutating func tag(closing: Bool, nameStart: Int) {
        var j = nameStart
        while j < b.count, !Self.isSpace(b[j]), b[j] != UInt8(ascii: ">"), b[j] != UInt8(ascii: "/") { j += 1 }
        let name = String(decoding: b[nameStart..<j].map(Self.lower), as: UTF8.self)
        // Attributes.
        var attrs: [(String, String?)] = []
        var selfClosing = false
        while j < b.count {
            while j < b.count, Self.isSpace(b[j]) { j += 1 }
            guard j < b.count else { break }
            if b[j] == UInt8(ascii: ">") { j += 1; break }
            if b[j] == UInt8(ascii: "/") {
                if j + 1 < b.count, b[j + 1] == UInt8(ascii: ">") { selfClosing = true }
                j += 1
                continue
            }
            let ns = j
            j += 1
            while j < b.count, !Self.isSpace(b[j]), b[j] != UInt8(ascii: "="), b[j] != UInt8(ascii: ">"), b[j] != UInt8(ascii: "/") { j += 1 }
            let an = String(decoding: b[ns..<j].map(Self.lower), as: UTF8.self)
            while j < b.count, Self.isSpace(b[j]) { j += 1 }
            var value: String?
            if j < b.count, b[j] == UInt8(ascii: "=") {
                j += 1
                while j < b.count, Self.isSpace(b[j]) { j += 1 }
                if j < b.count, b[j] == UInt8(ascii: "\"") || b[j] == UInt8(ascii: "'") {
                    let q = b[j]
                    let vs = j + 1
                    j = vs
                    while j < b.count, b[j] != q { j += 1 }
                    value = String(decoding: b[vs..<min(j, b.count)], as: UTF8.self)
                    j = min(j + 1, b.count)
                } else {
                    let vs = j
                    while j < b.count, !Self.isSpace(b[j]), b[j] != UInt8(ascii: ">") { j += 1 }
                    value = String(decoding: b[vs..<j], as: UTF8.self)
                }
            }
            attrs.append((an, value))
        }
        i = j

        if closing {
            switch name {
            case "style": break
            case "body": emit("</div>")
            case _ where EmailHTML.allowed.contains(name) && !EmailHTML.void.contains(name):
                if name == "table" { tableDepth = max(0, tableDepth - 1) }
                emit("</\(name)>")
            default: break
            }
            return
        }

        if name == "style" {
            let end = find("</style", from: i, caseInsensitive: true) ?? b.count
            let text = String(decoding: b[i..<end], as: UTF8.self)
            i = (find(">", from: end).map { $0 + 1 }) ?? b.count
            let css = EmailHTML.css(text, remote: &remote, cids: &cids)
            if EmailHTML.hasBackground(css) { rich = true }
            emit("<style>" + css.replacingOccurrences(of: "</", with: "<\\/") + "</style>")
            return
        }
        if EmailHTML.dropWithContent.contains(name) {
            if !selfClosing { skipContent(of: name) }
            return
        }
        guard EmailHTML.allowed.contains(name) || name == "body" else { return }

        if name == "table" {
            if tableDepth > 0 || attrs.contains(where: { $0.0 == "width" }) { rich = true }
            tableDepth += 1
        }
        emit(name == "body" ? "<div class=\"ms-body\"" : "<\(name)")
        for (an, value) in attrs {
            guard EmailHTML.allowedAttrs.contains(an), !an.hasPrefix("on") else { continue }
            guard let value else {
                emit(" \(an)")
                continue
            }
            var v = value
            // Values built from decoded text need their & escaped again.
            var decoded = false
            switch an {
            case "href":
                guard name == "a" || name == "area" else { continue }
                let u = EmailHTML.normalizedURL(value).lowercased()
                guard ["http:", "https:", "mailto:", "tel:", "//"].contains(where: { u.hasPrefix($0) }) else { continue }
                if u.hasPrefix("//") { v = "https:" + value.trimmingCharacters(in: .whitespacesAndNewlines) }
            case "src", "background":
                if an == "src", name != "img" { continue }
                guard let img = image(value) else { continue }
                v = img
                decoded = true
            case "style":
                v = EmailHTML.css(EmailHTML.decodeEntities(value), remote: &remote, cids: &cids)
                decoded = true
                if EmailHTML.hasBackground(v) { rich = true }
            case "bgcolor":
                let t = value.trimmingCharacters(in: .whitespaces)
                if !t.isEmpty, EmailHTML.matches(EmailHTML.transparent, t) == 0 { rich = true }
            case "class":
                if name == "body" { continue }
            default: break
            }
            if decoded { v = v.replacingOccurrences(of: "&", with: "&amp;") }
            emit(" \(an)=\"" + v.replacingOccurrences(of: "\"", with: "&quot;") + "\"")
        }
        emit(">")
    }

    /// An image URL to keep (rewritten), or nil to drop it.
    mutating func image(_ raw: String) -> String? {
        let u = EmailHTML.normalizedURL(raw)
        let l = u.lowercased()
        if l.hasPrefix("cid:") {
            let id = String(u.dropFirst(4)).trimmingCharacters(in: CharacterSet(charactersIn: "<>"))
            let decoded = id.removingPercentEncoding ?? id
            cids.insert(decoded)
            return EmailHTML.cidURL(decoded)
        }
        if l.hasPrefix("data:image/") { return u }
        if l.hasPrefix("http://") || l.hasPrefix("https://") {
            remote += 1
            return u
        }
        if l.hasPrefix("//") {
            remote += 1
            return "https:" + u
        }
        return nil
    }

    /// Skips past the end of an element that is dropped with its content.
    mutating func skipContent(of name: String) {
        if EmailHTML.rawText.contains(name) {
            let end = find("</\(name)", from: i, caseInsensitive: true) ?? b.count
            i = (find(">", from: end).map { $0 + 1 }) ?? b.count
            return
        }
        var depth = 1
        var j = i
        while j < b.count {
            if b[j] == UInt8(ascii: "<") {
                if hasPrefix("</\(name)", at: j, caseInsensitive: true), boundary(j + name.count + 2) {
                    depth -= 1
                    if depth == 0 {
                        i = (find(">", from: j).map { $0 + 1 }) ?? b.count
                        return
                    }
                } else if hasPrefix("<\(name)", at: j, caseInsensitive: true), boundary(j + name.count + 1) {
                    depth += 1
                }
            }
            j += 1
        }
        i = b.count
    }

    func boundary(_ k: Int) -> Bool {
        k >= b.count || Self.isSpace(b[k]) || b[k] == UInt8(ascii: ">") || b[k] == UInt8(ascii: "/")
    }
}
