import MailsailKit
import SwiftUI

/// The main window: mailboxes, the message list and the reader.
struct MailView: View {
    let account: Account
    @Environment(AccountModel.self) var model
    @EnvironmentObject var delegate: AppDelegate
    @Environment(\.openWindow) var openWindow
    @State var groups: [MailboxGroup] = []
    @State var mailboxID: String?
    @State var emailID: String?
    @State var email: Email?

    var mailbox: Mailbox? {
        groups.lazy.flatMap(\.mailboxes).first { $0.id == mailboxID }
    }

    var body: some View {
        NavigationSplitView {
            List(selection: $mailboxID) {
                ForEach(groups, id: \.accountId) { group in
                    Section(group.name) {
                        ForEach(group.mailboxes) { m in
                            Label {
                                Text(MailboxStyle.name(m))
                            } icon: {
                                Image(systemName: MailboxStyle.icon(m.role))
                            }
                            .badge(m.unreadEmails)
                            .tag(m.id)
                            .accessibilityIdentifier(m.role.map { "mailbox-\($0)" } ?? "mailbox")
                        }
                    }
                }
            }
            .navigationSplitViewColumnWidth(min: 180, ideal: 210)
            .overlay {
                if groups.isEmpty && model.syncing { ProgressView("Getting your mail…") }
            }
        } content: {
            Group {
                if let mailbox {
                    MessageList(account: account, mailbox: mailbox, selection: $emailID)
                } else {
                    ContentUnavailableView("Choose a mailbox", systemImage: "tray")
                }
            }
            .navigationSplitViewColumnWidth(min: 300, ideal: 380)
            .safeAreaInset(edge: .bottom, spacing: 0) { StatusBar() }
        } detail: {
            if let email {
                MessageView(account: account, email: email)
                    .id(email.id)
            } else {
                ContentUnavailableView("No message selected", systemImage: "envelope")
            }
        }
        .navigationTitle(mailbox.map(MailboxStyle.name) ?? "Mailsail")
        .toolbar {
            ToolbarItem(placement: .navigation) {
                Button { Task { await model.refresh() } } label: {
                    Label("Get New Mail", systemImage: "envelope.arrow.triangle.branch")
                }
                .help("Get New Mail")
            }
            ToolbarItem(placement: .primaryAction) {
                Button {
                    if let id = mailbox?.accountId ?? groups.first?.accountId { openWindow(id: "compose", value: Draft(accountId: id)) }
                } label: {
                    Label("New Message", systemImage: "square.and.pencil")
                }
                .help("New Message")
                .accessibilityIdentifier("compose")
            }
        }
        .focusedSceneValue(\.mail, MailFocus(account: account, accountId: mailbox?.accountId ?? groups.first?.accountId, email: email))
        .task {
            do {
                for try await all in MailboxGroup.observe(account) {
                    groups = all
                    // Open the inbox at first.
                    if mailboxID == nil, let inbox = all.first?.mailboxes.first(where: { $0.role == "inbox" }) {
                        mailboxID = inbox.id
                    }
                }
            } catch {}
        }
        .task(id: emailID) {
            // Follow the selected email as it changes (read, flagged, body
            // fetched), and clear it once it leaves the store.
            guard let emailID else {
                email = nil
                return
            }
            do {
                for try await fresh in ValueObservation.tracking({ try Email.fetchOne($0, key: emailID) }).values(in: account.store.db) {
                    email = fresh
                }
            } catch {}
        }
        .onChange(of: mailboxID) { emailID = nil }
        .onReceive(delegate.$openEmail) { id in
            guard let id, let e = try? account.store.email(id) else { return }
            mailboxID = e.mailboxIds.first
            emailID = e.id
            delegate.openEmail = nil
        }
    }
}

struct MessageList: View {
    let account: Account
    let mailbox: Mailbox
    @Binding var selection: String?
    @Environment(AccountModel.self) var model
    @Environment(\.openWindow) var openWindow
    @State var emails: [Email] = []
    @State var limit = 200

    var body: some View {
        List(selection: $selection) {
            ForEach(emails) { e in
                MessageRow(email: e)
                    .tag(e.id)
                    .accessibilityElement(children: .combine)
                    .accessibilityIdentifier("message")
                    .contextMenu { menu(e) }
                    .onAppear {
                        if e.id == emails.last?.id, emails.count >= limit { limit += 200 }
                    }
            }
        }
        .listStyle(.inset)
        .onDeleteCommand {
            if let e = emails.first(where: { $0.id == selection }) { trash(e) }
        }
        .overlay {
            if emails.isEmpty {
                if model.syncing { ProgressView() } else { ContentUnavailableView("No mail", systemImage: "tray") }
            }
        }
        .task(id: "\(mailbox.id)-\(limit)") {
            let request = Store.emailRequest(mailbox: mailbox.id, limit: limit)
            do {
                for try await list in ValueObservation.tracking({ try request.fetchAll($0) }).values(in: account.store.db) {
                    emails = list
                }
            } catch {}
        }
    }

    @ViewBuilder func menu(_ e: Email) -> some View {
        Button("Reply") { openWindow(id: "compose", value: Draft(accountId: e.accountId, replyTo: e.id)) }
        Button(e.isUnread ? "Mark as Read" : "Mark as Unread") { act { try await account.sync.setUnread(e, !e.isUnread) } }
        Button(e.isFlagged ? "Unflag" : "Flag") { act { try await account.sync.setFlagged(e, !e.isFlagged) } }
        Divider()
        Button("Move to Trash") { trash(e) }
    }

    func trash(_ e: Email) {
        if selection == e.id { selection = nil }
        act { try await account.sync.trash(e) }
    }

    func act(_ f: @escaping @MainActor () async throws -> Void) {
        Task { do { try await f() } catch { model.handle(error) } }
    }
}

struct MessageView: View {
    let account: Account
    let email: Email
    @Environment(AccountModel.self) var model
    @Environment(\.openWindow) var openWindow

    var body: some View {
        let e = email
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                Text(e.subject.isEmpty ? String(localized: "(no subject)") : e.subject)
                    .font(.title2.bold())
                    .textSelection(.enabled)
                    .accessibilityIdentifier("subject")
                VStack(alignment: .leading, spacing: 2) {
                    HStack(alignment: .firstTextBaseline) {
                        Text(e.from?.display ?? "").font(.headline)
                        if let addr = e.fromEmail, e.fromName?.isEmpty == false { Text(addr).foregroundStyle(.secondary) }
                        Spacer()
                        Text(e.receivedAt, format: .dateTime).foregroundStyle(.secondary)
                    }
                    if !e.to.isEmpty {
                        Text("To \(e.to.map(\.display).formatted(.list(type: .and)))").foregroundStyle(.secondary)
                    }
                    if !e.cc.isEmpty {
                        Text("Cc \(e.cc.map(\.display).formatted(.list(type: .and)))").foregroundStyle(.secondary)
                    }
                }
                .textSelection(.enabled)
                Divider()
                if let body = MessageText.plain(e) {
                    Text(body)
                        .textSelection(.enabled)
                        .frame(maxWidth: 720, alignment: .leading)
                        .accessibilityIdentifier("body")
                } else if model.online {
                    ProgressView().frame(maxWidth: .infinity)
                } else {
                    Text(e.preview).foregroundStyle(.secondary)
                    Text("The full message is not stored on this device.").font(.footnote).foregroundStyle(.secondary)
                }
            }
            .padding(20)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .toolbar {
            ToolbarItemGroup {
                Button { openWindow(id: "compose", value: Draft(accountId: e.accountId, replyTo: e.id)) } label: {
                    Label("Reply", systemImage: "arrowshape.turn.up.left")
                }
                .help("Reply")
                .accessibilityIdentifier("reply")
                Button { act { try await account.sync.setFlagged(e, !e.isFlagged) } } label: {
                    Label(e.isFlagged ? "Unflag" : "Flag", systemImage: e.isFlagged ? "flag.slash" : "flag")
                }
                .help(e.isFlagged ? "Unflag" : "Flag")
                Button { act { try await account.sync.trash(e) } } label: {
                    Label("Move to Trash", systemImage: "trash")
                }
                .help("Move to Trash")
                .accessibilityIdentifier("trash")
            }
        }
        .task {
            if email.isUnread { act { try await account.sync.setUnread(email, false) } }
            if MessageText.plain(email) == nil { try? await account.sync.fetchBodies(account: email.accountId) }
        }
    }

    func act(_ f: @escaping @MainActor () async throws -> Void) {
        Task { do { try await f() } catch { model.handle(error) } }
    }
}

/// A compose window. Sending puts the message in the outbox: it goes out
/// now, or when the network returns.
struct ComposeWindow: View {
    let draft: Draft
    @Environment(AccountModel.self) var model
    @Environment(\.dismissWindow) var dismissWindow
    @State var to = ""
    @State var cc = ""
    @State var subject = ""
    @State var text = ""
    @State var error: String?
    @State var sending = false
    @State var filled = false

    var body: some View {
        VStack(spacing: 0) {
            Form {
                TextField("To:", text: $to)
                    .accessibilityIdentifier("to")
                TextField("Cc:", text: $cc)
                    .accessibilityIdentifier("cc")
                TextField("Subject:", text: $subject)
                    .accessibilityIdentifier("subjectField")
            }
            .padding([.horizontal, .top], 16)
            .padding(.bottom, 8)
            Divider()
            TextEditor(text: $text)
                .font(.body)
                .scrollContentBackground(.hidden)
                .padding(12)
                .accessibilityIdentifier("bodyField")
            if let error {
                Text(error)
                    .foregroundStyle(.red)
                    .padding(8)
                    .accessibilityIdentifier("sendError")
            }
        }
        .navigationTitle(subject.isEmpty ? (draft.replyTo == nil ? String(localized: "New Message") : String(localized: "Reply")) : subject)
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button { Task { await send() } } label: {
                    Label("Send", systemImage: "paperplane")
                }
                .keyboardShortcut(.return, modifiers: [.command, .shift])
                .help("Send")
                .disabled(sending || model.account == nil || MessageText.addresses(to).isEmpty)
                .accessibilityIdentifier("send")
            }
        }
        .onAppear(perform: fill)
        // Signed out while writing: the draft has nowhere to go.
        .onChange(of: model.account == nil) { _, out in if out { dismissWindow() } }
    }

    func fill() {
        guard !filled else { return }
        filled = true
        guard let id = draft.replyTo, let r = try? model.account?.store.email(id) else { return }
        to = r.fromEmail ?? ""
        subject = MessageText.replySubject(r.subject)
        if let body = MessageText.plain(r) {
            let who = r.from?.display ?? ""
            text = "\n\n" + String(localized: "On \(r.receivedAt.formatted(date: .abbreviated, time: .shortened)), \(who) wrote:") + "\n"
                + body.split(separator: "\n", omittingEmptySubsequences: false).map { "> " + $0 }.joined(separator: "\n")
        }
    }

    func send() async {
        sending = true
        defer { sending = false }
        do {
            try await model.send(account: draft.accountId, to: MessageText.addresses(to), cc: MessageText.addresses(cc),
                                 subject: subject, body: text, inReplyTo: nil)
            dismissWindow()
        } catch {
            self.error = error.localizedDescription
        }
    }
}
