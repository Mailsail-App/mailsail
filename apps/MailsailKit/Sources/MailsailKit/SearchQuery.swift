import Foundation
import GRDB

/// What is typed in the search field, in the web app's syntax:
/// from: to: cc: bcc: subject: body: has:attachment is:unread is:read
/// is:starred after:2026-01-31 before:2026-03-01 in:archive, and words.
/// Unknown operators are searched as words.
public struct SearchQuery: Equatable, Sendable {
    enum Term: Equatable, Sendable {
        case field(String, String)
        case attachment
        case seen(Bool)
        case starred
        /// Received at this time or later; and before this time.
        case since(Date)
        case until(Date)
        case words(String)
    }

    var terms: [Term] = []
    /// The role of the mailbox named with in:.
    var role: String?

    public init(_ typed: String) {
        var words: [String] = []
        for token in Self.tokens(typed) {
            if !read(token.text) { words.append(token.text) }
        }
        if !words.isEmpty { terms.append(.words(words.joined(separator: " "))) }
    }

    public var isEmpty: Bool { terms.isEmpty && role == nil }

    private mutating func read(_ token: String) -> Bool {
        guard let i = token.firstIndex(of: ":"), i != token.startIndex else { return false }
        let name = token[..<i].lowercased(), value = String(token[token.index(after: i)...])
        switch (name, value.lowercased()) {
        case ("from", _), ("to", _), ("cc", _), ("bcc", _), ("subject", _), ("body", _):
            if !value.isEmpty { terms.append(.field(name, value)) }
        case ("has", "attachment"): terms.append(.attachment)
        case ("is", "unread"): terms.append(.seen(false))
        case ("is", "read"): terms.append(.seen(true))
        case ("is", "starred"), ("is", "flagged"): terms.append(.starred)
        // "before:" a day means before its start; "after:" a day, after its end.
        case ("before", _):
            guard let day = Self.day(value) else { return false }
            terms.append(.until(day))
        case ("after", _):
            guard let day = Self.day(value) else { return false }
            terms.append(.since(day.addingTimeInterval(86400)))
        case ("in", let r) where ["inbox", "archive", "sent", "drafts", "trash", "junk"].contains(r): role = r
        default: return false
        }
        return true
    }

    // MARK: Text

    /// The words of a search, with "quoted phrases" (also after an
    /// operator) kept together: as typed, and without the quotes.
    static func tokens(_ q: String) -> [(typed: String, text: String)] {
        q.matches(of: #/(\S+?:)?"([^"]*)"?|\S+/#).compactMap { m in
            let text = m.output.2.map { (m.output.1.map { String($0) } ?? "") + $0 } ?? String(m.output.0)
            return text.isEmpty ? nil : (String(m.output.0), text)
        }
    }

    private static var utc: Calendar {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = .gmt
        return c
    }

    private static func day(_ s: String) -> Date? {
        guard let m = s.wholeMatch(of: #/(\d{4})[-/](\d{1,2})[-/](\d{1,2})/#), let y = Int(m.1), let mo = Int(m.2), let d = Int(m.3) else { return nil }
        return utc.date(from: DateComponents(year: y, month: mo, day: d))
    }

    /// The value for after: that finds the mail of the last `days` days.
    public static func after(days: Int, now: Date = Date()) -> String {
        let c = utc.dateComponents([.year, .month, .day], from: now.addingTimeInterval(-Double(days) * 86400))
        return String(format: "%04d-%02d-%02d", c.year ?? 0, c.month ?? 0, c.day ?? 0)
    }

    /// Whether the search has this condition, such as is:unread.
    public static func has(_ condition: String, in q: String) -> Bool { tokens(q).contains { $0.text.lowercased() == condition } }

    public static func toggling(_ condition: String, in q: String) -> String {
        let had = has(condition, in: q)
        return join(tokens(q).filter { $0.text.lowercased() != condition }.map(\.typed) + (had ? [] : [condition]))
    }

    /// What an operator such as from is set to.
    public static func value(of name: String, in q: String) -> String? {
        tokens(q).first { $0.text.lowercased().hasPrefix(name + ":") }.map { String($0.text.dropFirst(name.count + 1)) }
    }

    /// The search with an operator set to a value, or without it.
    public static func setting(_ name: String, to value: String?, in q: String) -> String {
        let clean = value?.replacingOccurrences(of: "\"", with: "").trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let new = clean.isEmpty ? [] : [clean.contains(where: \.isWhitespace) ? "\(name):\"\(clean)\"" : "\(name):\(clean)"]
        return join(tokens(q).filter { !$0.text.lowercased().hasPrefix(name + ":") }.map(\.typed) + new)
    }

    /// With a space at the end, so that typing goes on with a new word.
    private static func join(_ tokens: [String]) -> String { tokens.isEmpty ? "" : tokens.joined(separator: " ") + " " }

    // MARK: Asking

    /// The JMAP filter, in a folder or in all mail.
    func filter(folder: String?) -> JSON {
        var all: [JSON] = terms.map { term in
            switch term {
            case .field(let name, let value): .object([name: .string(value)])
            case .attachment: ["hasAttachment": true]
            case .seen(let yes): .object([yes ? "hasKeyword" : "notKeyword": "$seen"])
            case .starred: ["hasKeyword": "$flagged"]
            case .since(let d): .object(["after": .string(Sync.utc(d))])
            case .until(let d): .object(["before": .string(Sync.utc(d))])
            case .words(let w): .object(["text": .string(w)])
            }
        }
        if let folder { all.append(.object(["inMailbox": .string(folder)])) }
        return all.count == 1 ? all[0] : ["operator": "AND", "conditions": .array(all)]
    }

    /// The same as conditions on the mail stored here.
    var sql: (conditions: [String], arguments: [any DatabaseValueConvertible]) {
        var conditions: [String] = [], arguments: [any DatabaseValueConvertible] = []
        func like(_ columns: [String], _ text: String) {
            let escaped = text.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: "%", with: "\\%").replacingOccurrences(of: "_", with: "\\_")
            conditions.append("(" + columns.map { "\($0) LIKE ? ESCAPE '\\'" }.joined(separator: " OR ") + ")")
            for _ in columns { arguments.append("%\(escaped)%") }
        }
        for term in terms {
            switch term {
            case .field("from", let v): like(["fromName", "fromEmail"], v)
            case .field("to", let v): like(["\"to\""], v)
            case .field("cc", let v): like(["cc"], v)
            case .field("subject", let v): like(["subject"], v)
            case .field("body", let v): like(["bodyText", "preview"], v)
            // Not stored here.
            case .field: conditions.append("0")
            case .attachment: conditions.append("hasAttachment")
            case .seen(let yes): conditions.append(yes ? "NOT isUnread" : "isUnread")
            case .starred: conditions.append("isFlagged")
            case .since(let d):
                conditions.append("receivedAt >= ?")
                arguments.append(d)
            case .until(let d):
                conditions.append("receivedAt < ?")
                arguments.append(d)
            case .words(let w): like(["subject", "fromName", "fromEmail", "\"to\"", "cc", "preview", "bodyText"], w)
            }
        }
        return (conditions, arguments)
    }
}

/// The last searches, in the encrypted store of the account.
extension Store {
    public func recentSearches() -> [String] {
        ((try? state("searches")) ?? nil).flatMap { try? JSONDecoder().decode([String].self, from: Data($0.utf8)) } ?? []
    }

    func rememberSearch(_ typed: String) {
        let q = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        guard q.count >= 2 else { return }
        // One that was typed further, or shortened again, counts once.
        let others = recentSearches().filter { !q.lowercased().hasPrefix($0.lowercased()) && !$0.lowercased().hasPrefix(q.lowercased()) }
        guard let data = try? JSONEncoder().encode(Array(([q] + others).prefix(8))) else { return }
        try? db.write { try setState($0, "searches", String(decoding: data, as: UTF8.self)) }
    }

    public func forgetSearches() throws { try db.write { try setState($0, "searches", nil) } }
}
