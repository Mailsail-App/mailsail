import MailsailKit
import SwiftUI

struct RootView: View {
    @Environment(AccountModel.self) var model
    @Environment(AppLock.self) var lock
    @EnvironmentObject var delegate: AppDelegate
    @State var pairingError: String?

    var body: some View {
        Group {
            if let account = model.account {
                if lock.locked {
                    LockView()
                } else {
                    MailView(account: account)
                }
            } else {
                OnboardingView()
            }
        }
        .animation(.default, value: model.account == nil)
        // The web app's QR code, scanned or opened as a link.
        .alert("Sign in to this server?", isPresented: Binding(get: { delegate.pendingPairing != nil },
                                                                 set: { if !$0 { delegate.pendingPairing = nil } }),
               presenting: delegate.pendingPairing) { link in
            Button("Sign in") { Task { await pair(link) } }
            Button("Cancel", role: .cancel) {}
        } message: { link in
            if let account = model.account {
                Text("\(link.server.host() ?? "") — this signs \(account.user.email) out of this device.")
            } else {
                Text(link.server.host() ?? link.server.absoluteString)
            }
        }
        .alert("Could not sign in", isPresented: Binding(get: { pairingError != nil }, set: { if !$0 { pairingError = nil } })) {
            Button("OK") {}
        } message: {
            Text(pairingError ?? "")
        }
    }

    func pair(_ link: PairingLink) async {
        do {
            if model.account != nil { await model.signOut() }
            try await model.pair(link)
            await delegate.enablePush()
        } catch {
            pairingError = error.localizedDescription
        }
    }
}

struct LockView: View {
    @Environment(AppLock.self) var lock

    var body: some View {
        VStack(spacing: 16) {
            Image(systemName: "lock.fill").font(.system(size: 40)).foregroundStyle(.tint)
            Text("Mailsail is locked").font(.title2.bold())
            Button("Unlock") { Task { await unlock() } }
                .buttonStyle(.borderedProminent)
        }
        .task { await unlock() }
    }

    func unlock() async {
        await lock.unlock(reason: String(localized: "Unlock to see your mail."))
    }
}

struct MailView: View {
    let account: Account
    @Environment(AccountModel.self) var model
    @EnvironmentObject var delegate: AppDelegate
    @State var mailbox: Mailbox?
    @State var email: Email?
    @State var settings = false

    var body: some View {
        NavigationSplitView {
            MailboxList(account: account, selection: $mailbox)
                .navigationTitle("Mailboxes")
                .toolbar {
                    ToolbarItem(placement: .topBarLeading) {
                        Button { settings = true } label: { Label("Settings", systemImage: "gearshape") }
                            .accessibilityIdentifier("settings")
                    }
                }
        } content: {
            if let mailbox {
                MessageList(account: account, mailbox: mailbox, selection: $email)
            } else {
                ContentUnavailableView("Choose a mailbox", systemImage: "tray")
            }
        } detail: {
            if let email {
                MessageView(account: account, email: email)
            } else {
                ContentUnavailableView("No message selected", systemImage: "envelope")
            }
        }
        .sheet(isPresented: $settings) { SettingsView(account: account) }
        .onReceive(delegate.$openEmail) { id in
            guard let id, let e = try? account.store.email(id) else { return }
            if let inbox = try? account.store.db.read({ db in
                try Mailbox.filter(Column("id") == e.mailboxIds.first ?? "").fetchOne(db)
            }) { mailbox = inbox }
            email = e
            delegate.openEmail = nil
        }
    }
}

struct MailboxList: View {
    let account: Account
    @Binding var selection: Mailbox?
    @Environment(AccountModel.self) var model
    @State var groups: [MailboxGroup] = []

    var body: some View {
        List(selection: $selection) {
            ForEach(groups, id: \.accountId) { group in
                Section(group.name) {
                    ForEach(group.mailboxes) { m in
                        NavigationLink(value: m) { row(m) }
                            .accessibilityIdentifier(m.role.map { "mailbox-\($0)" } ?? "mailbox")
                    }
                }
            }
        }
        .refreshable { await model.refresh() }
        .overlay {
            if groups.isEmpty && model.syncing { ProgressView("Getting your mail…") }
        }
        .task {
            do {
                for try await all in MailboxGroup.observe(account) {
                    groups = all
                    // Open the inbox at first.
                    if selection == nil, UIDevice.current.userInterfaceIdiom == .pad || groups.count == 1,
                       let inbox = groups.first?.mailboxes.first(where: { $0.role == "inbox" }) {
                        selection = inbox
                    }
                }
            } catch {}
        }
    }

    func row(_ m: Mailbox) -> some View {
        Label {
            HStack {
                Text(MailboxStyle.name(m))
                Spacer()
                if m.unreadEmails > 0 {
                    Text(m.unreadEmails, format: .number).foregroundStyle(.secondary).monospacedDigit()
                }
            }
        } icon: {
            Image(systemName: MailboxStyle.icon(m.role))
        }
    }
}

struct MessageList: View {
    let account: Account
    let mailbox: Mailbox
    @Binding var selection: Email?
    @Environment(AccountModel.self) var model
    @State var emails: [Email] = []
    @State var limit = 200
    @State var composing = false

    var body: some View {
        List(selection: $selection) {
            ForEach(emails) { e in
                row(e)
            }
        }
        .listStyle(.plain)
        .navigationTitle(mailbox.role == "inbox" ? String(localized: "Inbox") : mailbox.name)
        .refreshable { await model.refresh() }
        .overlay {
            if emails.isEmpty {
                if model.syncing { ProgressView() } else { ContentUnavailableView("No mail", systemImage: "tray") }
            }
        }
        .safeAreaInset(edge: .bottom) { StatusBar() }
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button { composing = true } label: { Label("New message", systemImage: "square.and.pencil") }
                    .accessibilityIdentifier("compose")
            }
        }
        .sheet(isPresented: $composing) { ComposeView(account: account, accountId: mailbox.accountId) }
        .task(id: "\(mailbox.id)-\(limit)") {
            let request = Store.emailRequest(mailbox: mailbox.id, limit: limit)
            do {
                for try await list in ValueObservation.tracking({ try request.fetchAll($0) }).values(in: account.store.db) {
                    emails = list
                }
            } catch {}
        }
    }

    func row(_ e: Email) -> some View {
        NavigationLink(value: e) { MessageRow(email: e) }
            .accessibilityIdentifier("message")
            .swipeActions(edge: .leading) {
                Button {
                    Task { await act { try await account.sync.setUnread(e, !e.isUnread) } }
                } label: {
                    Label(e.isUnread ? "Read" : "Unread", systemImage: e.isUnread ? "envelope.open" : "envelope.badge")
                }
                .tint(.blue)
            }
            .swipeActions(edge: .trailing) {
                Button(role: .destructive) {
                    Task { await act { try await account.sync.trash(e) } }
                } label: {
                    Label("Trash", systemImage: "trash")
                }
                Button {
                    Task { await act { try await account.sync.setFlagged(e, !e.isFlagged) } }
                } label: {
                    Label(e.isFlagged ? "Unflag" : "Flag", systemImage: "flag")
                }
                .tint(.orange)
            }
            .onAppear {
                if e.id == emails.last?.id, emails.count >= limit { limit += 200 }
            }
    }

    func act(_ f: () async throws -> Void) async {
        do { try await f() } catch { model.handle(error) }
    }
}

struct MessageView: View {
    let account: Account
    let email: Email
    @Environment(AccountModel.self) var model
    @Environment(\.dismiss) var dismiss
    @State var current: Email?
    @State var replying = false

    var body: some View {
        let e = current ?? email
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                Text(e.subject.isEmpty ? String(localized: "(no subject)") : e.subject)
                    .font(.title2.bold())
                    .textSelection(.enabled)
                    .accessibilityIdentifier("subject")
                VStack(alignment: .leading, spacing: 2) {
                    Text(e.from?.display ?? "").font(.headline)
                    if let addr = e.fromEmail, e.fromName?.isEmpty == false { Text(addr).font(.subheadline).foregroundStyle(.secondary) }
                    if !e.to.isEmpty {
                        Text("To \(e.to.map(\.display).formatted(.list(type: .and)))").font(.subheadline).foregroundStyle(.secondary)
                    }
                    Text(e.receivedAt, format: .dateTime).font(.subheadline).foregroundStyle(.secondary)
                }
                Divider()
                if let body = MessageText.plain(e) {
                    Text(body)
                        .textSelection(.enabled)
                        .accessibilityIdentifier("body")
                } else if model.online {
                    ProgressView().frame(maxWidth: .infinity)
                } else {
                    Text(e.preview).foregroundStyle(.secondary)
                    Text("The full message is not stored on this device.").font(.footnote).foregroundStyle(.secondary)
                }
            }
            .padding()
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .toolbar {
            ToolbarItemGroup(placement: .bottomBar) {
                Button { Task { await act { try await account.sync.trash(e) }; dismiss() } } label: { Label("Trash", systemImage: "trash") }
                Spacer()
                Button { Task { await act { try await account.sync.setFlagged(e, !e.isFlagged) } } } label: {
                    Label(e.isFlagged ? "Unflag" : "Flag", systemImage: e.isFlagged ? "flag.slash" : "flag")
                }
                Spacer()
                Button { replying = true } label: { Label("Reply", systemImage: "arrowshape.turn.up.left") }
                    .accessibilityIdentifier("reply")
            }
        }
        .sheet(isPresented: $replying) {
            ComposeView(account: account, accountId: e.accountId, replyTo: e)
        }
        .task(id: email.id) {
            if email.isUnread { await act { try await account.sync.setUnread(email, false) } }
            if MessageText.plain(email) == nil { try? await account.sync.fetchBodies(account: email.accountId) }
            do {
                for try await fresh in ValueObservation.tracking({ try Email.fetchOne($0, key: email.id) }).values(in: account.store.db) {
                    current = fresh
                }
            } catch {}
        }
    }

    func act(_ f: () async throws -> Void) async {
        do { try await f() } catch { model.handle(error) }
    }
}

struct ComposeView: View {
    let account: Account
    let accountId: String
    var replyTo: Email?
    @Environment(AccountModel.self) var model
    @Environment(\.dismiss) var dismiss
    @State var to = ""
    @State var cc = ""
    @State var subject = ""
    @State var text = ""
    @State var error: String?
    @State var sending = false
    @FocusState var focusTo: Bool

    var body: some View {
        NavigationStack {
            Form {
                TextField("To", text: $to)
                    .keyboardType(.emailAddress)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .focused($focusTo)
                    .accessibilityIdentifier("to")
                TextField("Cc", text: $cc)
                    .keyboardType(.emailAddress)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("Subject", text: $subject)
                    .accessibilityIdentifier("subjectField")
                TextEditor(text: $text)
                    .frame(minHeight: 220)
                    .accessibilityIdentifier("bodyField")
                if let error {
                    Text(error).foregroundStyle(.red)
                }
            }
            .navigationTitle(replyTo == nil ? String(localized: "New message") : String(localized: "Reply"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Send") { Task { await send() } }
                        .disabled(sending || MessageText.addresses(to).isEmpty)
                        .accessibilityIdentifier("send")
                }
            }
            .onAppear {
                guard let r = replyTo, to.isEmpty else {
                    focusTo = true
                    return
                }
                to = r.fromEmail ?? ""
                subject = MessageText.replySubject(r.subject)
            }
        }
    }

    func send() async {
        sending = true
        defer { sending = false }
        do {
            // Into the outbox first: it goes out now, or when the network returns.
            try await model.send(account: accountId, to: MessageText.addresses(to), cc: MessageText.addresses(cc), subject: subject, body: text,
                                 inReplyTo: nil)
            dismiss()
        } catch {
            self.error = error.localizedDescription
        }
    }
}
