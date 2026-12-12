// Views and helpers that the iOS and macOS apps share. Both apps compile
// this file, so its strings are in each app's own String Catalog.
import MailsailKit
import SwiftUI

/// How mailboxes are named, ordered and drawn.
enum MailboxStyle {
    static let roleOrder = ["inbox", "drafts", "sent", "archive", "junk", "trash"]

    static func order(_ a: Mailbox, _ b: Mailbox) -> Bool {
        let ra = a.role.flatMap { roleOrder.firstIndex(of: $0) } ?? roleOrder.count
        let rb = b.role.flatMap { roleOrder.firstIndex(of: $0) } ?? roleOrder.count
        return (ra, a.sortOrder, a.name) < (rb, b.sortOrder, b.name)
    }

    static func name(_ m: Mailbox) -> String {
        switch m.role {
        case "inbox": String(localized: "Inbox")
        case "drafts": String(localized: "Drafts")
        case "sent": String(localized: "Sent")
        case "archive": String(localized: "Archive")
        case "junk": String(localized: "Junk")
        case "trash": String(localized: "Trash")
        default: m.name
        }
    }

    static func icon(_ role: String?) -> String {
        switch role {
        case "inbox": "tray"
        case "drafts": "doc"
        case "sent": "paperplane"
        case "archive": "archivebox"
        case "junk": "xmark.bin"
        case "trash": "trash"
        default: "folder"
        }
    }
}

/// Mailboxes of one JMAP account (a personal or shared mailbox).
struct MailboxGroup: Sendable, Equatable {
    var accountId: String
    var name: String
    var mailboxes: [Mailbox]
    /// The mailbox's labels, by name.
    var labels: [MailLabel] = []

    /// Groups every stored mailbox by account, named from the session.
    @MainActor static func observe(_ account: Account) -> AsyncThrowingStream<[MailboxGroup], Error> {
        let sync = account.sync, db = account.store.db
        return AsyncThrowingStream { continuation in
            let task = Task {
                let names = (try? await sync.accounts())?.reduce(into: [String: String]()) { $0[$1.id] = $1.account.name } ?? [:]
                let observation = ValueObservation.tracking { db in
                    (try Mailbox.order(Column("sortOrder"), Column("name")).fetchAll(db), try MailLabel.fetchAll(db))
                }
                do {
                    for try await (all, labels) in observation.values(in: db) {
                        let grouped = Dictionary(grouping: all, by: \.accountId)
                        let labelled = Dictionary(grouping: labels, by: \.accountId)
                        continuation.yield(grouped.keys.sorted { (names[$0] ?? $0) < (names[$1] ?? $1) }.map { id in
                            MailboxGroup(accountId: id, name: names[id] ?? "", mailboxes: (grouped[id] ?? []).sorted(by: MailboxStyle.order),
                                         labels: (labelled[id] ?? []).sorted { $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending })
                        })
                    }
                    continuation.finish()
                } catch {
                    continuation.finish(throwing: error)
                }
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }
}

/// Offline, sending and background-sync state under the list.
struct StatusBar: View {
    @Environment(AccountModel.self) var model

    var body: some View {
        let text: LocalizedStringKey? =
            if !model.online && model.outboxCount > 0 { "Offline. \(model.outboxCount) waiting to send." }
            else if !model.online { "Offline. Showing mail stored on this device." }
            else if model.outboxCount > 0 { "Sending \(model.outboxCount)…" }
            else if model.backfilling { "Saving recent mail for offline reading…" }
            else if let e = model.lastError { "\(e)" }
            else { nil }
        if let text {
            Text(text)
                .font(.footnote)
                .foregroundStyle(.secondary)
                .frame(maxWidth: .infinity)
                .padding(8)
                .background(.bar)
                .accessibilityIdentifier("status")
        }
    }
}

struct MessageRow: View {
    let email: Email

    var body: some View {
        HStack(alignment: .top, spacing: 8) {
            Circle()
                .fill(email.isUnread ? Color.accentColor : .clear)
                .frame(width: 8, height: 8)
                .padding(.top, 6)
                .accessibilityLabel(email.isUnread ? Text("Unread") : Text(""))
            VStack(alignment: .leading, spacing: 2) {
                HStack {
                    Text(email.from?.display ?? String(localized: "(no sender)"))
                        .font(.headline)
                        .fontWeight(email.isUnread ? .semibold : .regular)
                        .lineLimit(1)
                    Spacer()
                    if email.isFlagged { Image(systemName: "flag.fill").foregroundStyle(.orange).font(.caption) }
                    if email.hasAttachment { Image(systemName: "paperclip").foregroundStyle(.secondary).font(.caption) }
                    Text(email.receivedAt, format: Self.dateStyle(email.receivedAt))
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                }
                Text(email.subject.isEmpty ? String(localized: "(no subject)") : email.subject)
                    .font(.subheadline)
                    .lineLimit(1)
                Text(email.preview)
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
            }
        }
        .padding(.vertical, 2)
    }

    static func dateStyle(_ d: Date) -> Date.FormatStyle {
        Calendar.current.isDateInToday(d) ? .dateTime.hour().minute() : .dateTime.month(.abbreviated).day()
    }
}

enum MessageText {
    /// The text to show; HTML-only mail is shown as text (no remote
    /// content, no scripts).
    /// nil only while the body has not been fetched; a fetched message
    /// with no body is "" (the sync stores "" for it), not still loading.
    static func plain(_ e: Email) -> String? {
        if let t = e.bodyText, !t.isEmpty {
            return t.contains("</") ? stripHTML(t) : t
        }
        if let h = e.bodyHTML { return stripHTML(h) }
        return e.bodyText
    }

    static func stripHTML(_ html: String) -> String {
        var s = html.replacingOccurrences(of: "(?is)<(script|style)[^>]*>.*?</\\1>", with: "", options: .regularExpression)
        s = s.replacingOccurrences(of: "(?i)<br\\s*/?>|</p>|</div>|</li>|</tr>", with: "\n", options: .regularExpression)
        s = s.replacingOccurrences(of: "<[^>]+>", with: "", options: .regularExpression)
        for (k, v) in ["&nbsp;": " ", "&amp;": "&", "&lt;": "<", "&gt;": ">", "&quot;": "\"", "&#39;": "'"] {
            s = s.replacingOccurrences(of: k, with: v)
        }
        return s.replacingOccurrences(of: "\n{3,}", with: "\n\n", options: .regularExpression).trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// Addresses typed in a To or Cc field.
    static func addresses(_ s: String) -> [Address] {
        s.split(whereSeparator: { $0 == "," || $0 == ";" || $0 == " " })
            .map { $0.trimmingCharacters(in: .whitespaces) }
            .filter { $0.contains("@") && $0.count > 2 }
            .map { Address(email: $0) }
    }

    static func replySubject(_ subject: String) -> String {
        subject.lowercased().hasPrefix("re:") ? subject : "Re: \(subject)"
    }
}

extension AccountModel.SignedOutReason {
    var message: LocalizedStringKey {
        switch self {
        case .revoked: "This device was signed out, and the mail stored on it was erased."
        case .signedOut: "You signed out. The mail stored on this device was erased."
        case .deleted: "Your account was deleted."
        }
    }
}

/// The colours a label may have, as the web app shows them.
enum LabelColor {
    static func color(_ name: String) -> Color {
        switch name {
        case "red": Color(red: 0.94, green: 0.27, blue: 0.27)
        case "orange": Color(red: 0.98, green: 0.45, blue: 0.09)
        case "yellow": Color(red: 0.98, green: 0.75, blue: 0.14)
        case "green": Color(red: 0.06, green: 0.73, blue: 0.51)
        case "teal": Color(red: 0.08, green: 0.72, blue: 0.65)
        case "blue": Color(red: 0.23, green: 0.51, blue: 0.96)
        case "purple": Color(red: 0.55, green: 0.36, blue: 0.96)
        case "pink": Color(red: 0.93, green: 0.28, blue: 0.60)
        default: Color(red: 0.63, green: 0.63, blue: 0.67)
        }
    }
}

/// The labels a message carries, as small coloured chips.
struct LabelChips: View {
    let keywords: [String]
    let labels: [MailLabel]
    var max = 3

    var body: some View {
        let on = labels.filter { keywords.contains($0.keyword) }
        if !on.isEmpty {
            HStack(spacing: 4) {
                ForEach(on.prefix(max), id: \.id) { l in
                    Text(l.name)
                        .font(.caption2.weight(.medium))
                        .lineLimit(1)
                        .foregroundStyle(LabelColor.color(l.color))
                        .padding(.horizontal, 6)
                        .padding(.vertical, 1.5)
                        .background(LabelColor.color(l.color).opacity(0.16), in: RoundedRectangle(cornerRadius: 4, style: .continuous))
                }
                if on.count > max {
                    Text("+\(on.count - max)").font(.caption2).foregroundStyle(.secondary)
                }
            }
            // Chips keep their full width; a long subject next to them truncates instead.
            .fixedSize()
            .accessibilityElement(children: .combine)
        }
    }
}
