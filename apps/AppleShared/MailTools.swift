import MailsailKit
import SwiftUI

/// People to pick from while an address is typed.
struct RecipientSuggestions: View {
    let account: Account
    @Binding var field: String
    @State private var found: [Address] = []

    /// What is being typed: the text after the last separator.
    private var typed: String {
        String(field.split(omittingEmptySubsequences: false) { $0 == "," || $0 == ";" || $0 == " " }.last ?? "")
    }

    var body: some View {
        VStack(spacing: 0) {
            ForEach(found, id: \.email) { a in
                Button { pick(a) } label: {
                    HStack(spacing: 12) {
                        SenderAvatar(name: a.name ?? "", email: a.email, size: 32)
                        VStack(alignment: .leading, spacing: 1) {
                            Text(a.display).font(.subheadline).foregroundStyle(.primary).lineLimit(1)
                            if a.display != a.email {
                                Text(a.email).font(.footnote).foregroundStyle(.secondary).lineLimit(1)
                            }
                        }
                        Spacer(minLength: 0)
                    }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 8)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("suggestion")
            }
        }
        .task(id: typed) { await look() }
    }

    private func look() async {
        let text = typed
        guard text.count >= 2, !MessageText.isAddress(text) else {
            found = []
            return
        }
        let already = Set(MessageText.addresses(field).map { $0.email.lowercased() })
        let near = ((try? account.store.people(matching: text)) ?? []).filter { !already.contains($0.email.lowercased()) }
        found = Array(near.prefix(5))
        try? await Task.sleep(for: .milliseconds(200))
        guard !Task.isCancelled, let contacts = try? await account.api.suggest(text), !Task.isCancelled else { return }
        var seen = already
        found = Array((contacts + near).filter { seen.insert($0.email.lowercased()).inserted }.prefix(5))
    }

    private func pick(_ a: Address) {
        field = String(field.dropLast(typed.count)) + a.email + ", "
        found = []
    }
}

/// The meeting invitation of a message, with buttons to answer it.
struct InvitationCard: View {
    let account: Account
    let email: Email
    @State private var invitation: Invitation?
    @State private var answering: Invitation.Answer?
    @State private var failure: String?

    var body: some View {
        Group {
            if let v = invitation {
                VStack(alignment: .leading, spacing: 10) {
                    Text(heading(v)).font(.footnote).foregroundStyle(.secondary)
                    Text(v.summary.isEmpty ? String(localized: "(no title)") : v.summary)
                        .font(.headline)
                        .strikethrough(v.cancelled)
                    if let time = dates(v) { Label(time, systemImage: "calendar").font(.subheadline) }
                    if !v.location.isEmpty { Label(v.location, systemImage: "mappin.and.ellipse").font(.subheadline) }
                    if v.outdated {
                        Text("Your calendar has a later version of this event.").font(.footnote).foregroundStyle(.secondary)
                    }
                    if v.canAnswer {
                        HStack(spacing: 8) {
                            ForEach(Invitation.Answer.allCases, id: \.self) { a in button(a, v) }
                        }
                    }
                    if let failure { Text(failure).font(.footnote).foregroundStyle(.red) }
                }
                .padding(16)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(GmailPalette.readerBackground, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                .accessibilityElement(children: .contain)
                .accessibilityIdentifier("invitation")
            }
        }
        .task(id: "\(email.id)-\(email.mayInvite)") {
            guard email.mayInvite else { return }
            invitation = try? await account.api.invitation(message: email.id)
        }
    }

    private func button(_ a: Invitation.Answer, _ v: Invitation) -> some View {
        let chosen = v.status == a.rawValue
        return Button {
            answering = a
            Task {
                defer { answering = nil }
                do {
                    invitation = try await account.api.answer(message: email.id, a)
                    Task { await EventReminders.shared?.refresh(now: true) }
                    failure = nil
                } catch {
                    failure = error.localizedDescription
                }
            }
        } label: {
            Group {
                if answering == a { ProgressView() } else { Text(title(a)).lineLimit(1).minimumScaleFactor(0.7) }
            }
            .font(.subheadline.weight(.semibold))
            .foregroundStyle(chosen ? GmailPalette.onAccent : GmailPalette.accent)
            .frame(maxWidth: .infinity, minHeight: 44)
            .background(chosen ? GmailPalette.accent : GmailPalette.readerCard, in: Capsule())
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .disabled(answering != nil)
        .accessibilityAddTraits(chosen ? .isSelected : [])
    }

    private func title(_ a: Invitation.Answer) -> LocalizedStringKey {
        switch a {
        case .accepted: "Accept"
        case .tentative: "Maybe"
        case .declined: "Decline"
        }
    }

    private func heading(_ v: Invitation) -> String {
        if v.method == "REPLY", let r = v.reply {
            switch r.status {
            case "ACCEPTED": return String(localized: "\(r.display) accepted")
            case "DECLINED": return String(localized: "\(r.display) declined")
            case "TENTATIVE": return String(localized: "\(r.display) might come")
            default: return r.display
            }
        }
        return v.cancelled ? String(localized: "This event was cancelled") : String(localized: "Invitation from \(v.organizer.display)")
    }

    private func dates(_ v: Invitation) -> String? {
        guard let start = v.start else { return nil }
        if v.allDay {
            // Whole days have no time zone: they are the same date everywhere.
            var style = Date.FormatStyle(date: .complete, time: .omitted)
            style.timeZone = .gmt
            return start.formatted(style)
        }
        guard let end = v.end, end > start else { return start.formatted(date: .complete, time: .shortened) }
        return (start..<end).formatted(.interval.weekday().month().day().hour().minute())
    }
}

/// What to do with selected rows of a list.
@MainActor struct Selection {
    var rows: [(account: Account, conversation: Conversation)]

    var isUnread: Bool { rows.contains { $0.conversation.isUnread } }

    /// The messages, by the sign-in and mail account they belong to.
    private var groups: [(account: Account, emails: [Email])] {
        rows.reduce(into: [(account: Account, emails: [Email])]()) { out, r in
            let emails = (try? r.account.store.emails(ids: r.conversation.memberIds)) ?? []
            guard let mail = emails.first?.accountId else { return }
            if let i = out.firstIndex(where: { $0.account.id == r.account.id && $0.emails.first?.accountId == mail }) {
                out[i].emails += emails
            } else {
                out.append((r.account, emails))
            }
        }
    }

    func each(_ f: @MainActor (Account, [Email]) async throws -> Void) async throws {
        for g in groups { try await f(g.account, g.emails) }
    }

    /// The mail account all of it belongs to: only then can it be moved to
    /// one mailbox. With the mailboxes every message is in already.
    var place: (account: Account, accountId: String, mailboxIds: Set<String>)? {
        guard let first = rows.first else { return nil }
        let mail = first.conversation.email.accountId
        guard rows.allSatisfy({ $0.account.id == first.account.id && $0.conversation.email.accountId == mail && !$0.conversation.email.isDraft }) else { return nil }
        let boxes = rows.dropFirst().reduce(Set(first.conversation.email.mailboxIds)) { $0.intersection($1.conversation.email.mailboxIds) }
        return (first.account, mail, boxes)
    }

    static func archiveId(_ account: Account, _ emails: [Email]) -> String? {
        guard let id = emails.first?.accountId else { return nil }
        return (try? account.store.mailboxes(account: id))?.first { $0.role == "archive" }?.id
    }
}

/// Settings › Signature: one for each address, shared with the web client.
struct SignatureView: View {
    let account: Account
    @State private var boxes: [MailboxGroup] = []
    @State private var texts: [String: String] = [:]
    @State private var saving = false
    @State private var failure: String?
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        Form {
            ForEach(boxes, id: \.accountId) { box in
                Section(box.name) {
                    TextField("Signature", text: Binding(get: { texts[box.accountId] ?? "" }, set: { texts[box.accountId] = $0 }), axis: .vertical)
                        .lineLimit(4...10)
                        .accessibilityIdentifier("signature")
                }
            }
            if let failure { Text(failure).font(.footnote).foregroundStyle(.red) }
        }
        .navigationTitle("Signature")
        .inlineTitle()
        #if os(macOS)
        .formStyle(.grouped)
        .frame(width: 440, height: 340)
        #endif
        .toolbar {
            #if os(macOS)
            // A sheet there, with no Back button.
            ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
            #endif
            ToolbarItem(placement: .confirmationAction) {
                Button("Save") { Task { await save() } }.disabled(saving)
            }
        }
        .task {
            try? await account.sync.refreshIdentities()
            do {
                for try await list in MailboxGroup.observe(account) {
                    // Only addresses the user sends from have a signature.
                    boxes = list.filter { ((try? account.store.state("identity:\($0.accountId)")) ?? nil) != nil }
                    for b in boxes where texts[b.accountId] == nil { texts[b.accountId] = account.store.signature(account: b.accountId) }
                }
            } catch {}
        }
    }

    private func save() async {
        saving = true
        defer { saving = false }
        do {
            for (id, text) in texts where text != account.store.signature(account: id) {
                try await account.sync.setSignature(text, account: id)
            }
            dismiss()
        } catch {
            failure = error.localizedDescription
        }
    }
}

/// When to send: a few usual times, or any other.
struct ScheduleSheet: View {
    var title: LocalizedStringKey
    var schedule: (Date) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var date = Calendar.current.date(byAdding: .hour, value: 1, to: Date()) ?? Date()

    private struct Choice: Identifiable {
        var title: LocalizedStringKey
        var date: Date
        var id: Date { date }
    }

    private var choices: [Choice] {
        let cal = Calendar.current, now = Date()
        guard let tomorrow = cal.date(byAdding: .day, value: 1, to: cal.startOfDay(for: now)) else { return [] }
        var out: [Choice] = []
        if let d = cal.date(bySettingHour: 8, minute: 0, second: 0, of: tomorrow) { out.append(Choice(title: "Tomorrow morning", date: d)) }
        if let d = cal.date(bySettingHour: 13, minute: 0, second: 0, of: tomorrow) { out.append(Choice(title: "Tomorrow afternoon", date: d)) }
        if let d = cal.nextDate(after: tomorrow, matching: DateComponents(hour: 8, minute: 0, weekday: 2), matchingPolicy: .nextTime),
           !out.contains(where: { $0.date == d }) {
            out.append(Choice(title: "Monday morning", date: d))
        }
        return out
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    ForEach(choices) { c in
                        Button { pick(c.date) } label: {
                            HStack {
                                Text(c.title).foregroundStyle(Color.primary)
                                Spacer()
                                Text(c.date, format: .dateTime.weekday().month().day().hour().minute()).foregroundStyle(.secondary)
                            }
                        }
                    }
                }
                Section {
                    DatePicker("Date and time", selection: $date, in: Date()...)
                    Button(title) { pick(date) }
                        .disabled(date <= Date())
                }
            }
            .navigationTitle(title)
            .inlineTitle()
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button { dismiss() } label: { Image(systemName: "xmark") }.accessibilityLabel("Close")
                }
            }
        }
        #if os(iOS)
        .presentationDetents([.medium, .large])
        #else
        .formStyle(.grouped)
        .frame(width: 400, height: 380)
        #endif
    }

    private func pick(_ d: Date) {
        dismiss()
        schedule(d)
    }
}

/// Under search results: waiting for the server, or that it was not asked.
struct SearchStatus: View {
    let search: MailSearch

    var body: some View {
        Group {
            if search.searching {
                ProgressView().accessibilityLabel("Searching")
            } else if search.localOnly {
                Text("The server could not be reached. Only mail on this device was searched.")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 14)
        .padding(.horizontal, 24)
    }
}

extension Conversation {
    /// Who wrote in it, and "Draft" in red when a reply is being written;
    /// for a draft of its own, who it is to.
    func names(mine: Set<String>, ink: Color, red: Color) -> Text {
        let draft = Text("Draft").foregroundStyle(red)
        let people = email.isDraft ? (email.to + email.cc).map(\.display) : writers(mine)
        guard !people.isEmpty else { return email.isDraft ? draft : Text("(no sender)").foregroundStyle(ink) }
        let all = people.joined(separator: ", ")
        return hasDraft ? Text(verbatim: all + ", ").foregroundStyle(ink) + draft : Text(verbatim: all).foregroundStyle(ink)
    }

    /// Full name when there is one, first names when there are more.
    private func writers(_ mine: Set<String>) -> [String] {
        guard senders.count > 1 else { return senders.map(\.display) }
        return senders.map { a in
            if mine.contains(a.email.lowercased()) { return String(localized: "me") }
            return a.display.split(separator: " ").first.map(String.init) ?? a.display
        }
    }
}

extension AccountModel.UndoOffer.Kind {
    /// What was done.
    var title: String {
        switch self {
        case .archived: String(localized: "Archived")
        case .trashed: String(localized: "Moved to Trash")
        case .sent: String(localized: "Message sent")
        case .snoozed: String(localized: "Snoozed")
        case .junk: String(localized: "Moved to Junk")
        case .notJunk: String(localized: "Moved to Inbox")
        case .moved: String(localized: "Moved")
        case .blocked: String(localized: "Sender blocked")
        }
    }
}

private extension View {
    @ViewBuilder func inlineTitle() -> some View {
        #if os(iOS)
        navigationBarTitleDisplayMode(.inline)
        #else
        self
        #endif
    }
}
