import LocalAuthentication
import MailsailKit
import SwiftUI

/// Mailsail → Settings (⌘,): the pages on the left, the chosen one on the right.
struct SettingsView: View {
    @Environment(AccountModel.self) var model
    @Environment(AppLock.self) var lock
    @EnvironmentObject var delegate: AppDelegate
    @EnvironmentObject var updates: Updates
    @State var confirmSignOut = false
    @AppStorage(EventReminders.key) private var eventReminders = true
    @State var confirmSignOutAll = false
    @State var deleting = false
    @State var addingAccount = false
    /// Bytes of mail stored on the Mac; nil until measured.
    @State var cacheSize: Int64?
    @State var confirmClear = false
    @State var clearing = false
    @State private var page = Page.general
    /// The pages with a Save button seen so far: they stay, so that what was
    /// typed is still there after a look at another page.
    @State private var drafts: Set<Page> = []
    @State var clearError: String?

    var body: some View {
        Group {
            if let account = model.account {
                HStack(spacing: 0) {
                    sidebar(account)
                        .frame(width: 210)
                    Divider()
                    ZStack {
                        content(account)
                        ForEach(Page.allCases.filter { drafts.contains($0) }) { draft in
                            let shown = draft == page
                            accountPage(draft, account)
                                .opacity(shown ? 1 : 0)
                                .disabled(!shown)
                                .allowsHitTesting(shown)
                                .accessibilityHidden(!shown)
                        }
                    }
                    .id(account.id)
                    .scrollContentBackground(.hidden)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(GmailPalette.chrome)
                }
                .onChange(of: page) { if page.saves { drafts.insert(page) } }
                .onChange(of: account.id) { drafts = page.saves ? [page] : [] }
                .navigationTitle("Settings")
            } else {
                Text("Sign in to change settings.")
                    .font(.system(size: 13.5))
                    .foregroundStyle(GmailPalette.secondaryText)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(GmailPalette.chrome)
            }
        }
        .frame(width: 740, height: 520)
        .tint(GmailPalette.accent)
        .confirmationDialog("Clear cache?", isPresented: $confirmClear) {
            Button("Clear Cache", role: .destructive) { Task { await clearCache() } }
                .accessibilityIdentifier("confirmClearCache")
        } message: {
            Text("Mail stored on this Mac for every account will be erased, then recent mail downloads again. Messages waiting to be sent are kept.")
        }
        .confirmationDialog("Sign out?", isPresented: $confirmSignOut) {
            Button("Sign Out", role: .destructive) { Task { await model.signOut() } }
                .accessibilityIdentifier("confirmSignOut")
        } message: {
            Text("Mail stored on this Mac will be erased. Your account and mail stay on the server.")
        }
        .confirmationDialog("Sign out of all accounts?", isPresented: $confirmSignOutAll) {
            Button("Sign Out All", role: .destructive) { Task { await model.signOutAll() } }
        } message: {
            Text("Mail stored on this Mac for every account will be erased. Your accounts and mail stay on the server.")
        }
        .sheet(isPresented: $deleting) { DeleteAccountView() }
        .sheet(isPresented: $addingAccount) {
            OnboardingView(isAddingAccount: true, onFinished: { addingAccount = false })
                .environment(model)
                .environmentObject(delegate)
                .frame(width: 520, height: 560)
        }
    }

    private enum Page: String, Identifiable, CaseIterable {
        case general, accounts, storage
        case notices, signature, templates, autoReply, blocked, images
        var id: Self { self }

        static let app: [Page] = [.general, .accounts, .storage]
        static let account: [Page] = [.notices, .signature, .templates, .autoReply, .blocked, .images]

        /// Whether the page has a Save button.
        var saves: Bool { [.notices, .signature, .autoReply].contains(self) }

        var title: LocalizedStringKey {
            switch self {
            case .general: "General"
            case .accounts: "Accounts"
            case .storage: "Storage"
            case .notices: "Notifications"
            case .signature: "Signature"
            case .templates: "Templates"
            case .autoReply: "Auto-reply"
            case .blocked: "Blocked senders"
            case .images: "Remote images"
            }
        }

        var symbol: String {
            switch self {
            case .general: "gearshape"
            case .accounts: "person.crop.circle"
            case .storage: "internaldrive"
            case .notices: "bell"
            case .signature: "pencil.line"
            case .templates: "doc.text"
            case .autoReply: "arrowshape.turn.up.left"
            case .blocked: "nosign"
            case .images: "photo"
            }
        }
    }

    private func sidebar(_ account: Account) -> some View {
        List(selection: Binding(get: { page }, set: { if let p = $0 { page = p } })) {
            Section { rows(Page.app) }
            // These are the active account's; Accounts switches it.
            Section { rows(Page.account) } header: {
                Text(verbatim: account.user.email).lineLimit(1).truncationMode(.middle)
            }
        }
        .listStyle(.sidebar)
    }

    private func rows(_ pages: [Page]) -> some View {
        ForEach(pages) { p in
            Label(p.title, systemImage: p.symbol)
                .tag(Optional(p))
                .listItemTint(.fixed(GmailPalette.accent))
                .accessibilityIdentifier(p.rawValue + "Settings")
        }
    }

    @ViewBuilder private func content(_ account: Account) -> some View {
        switch page {
        case .general: general
        case .accounts: accounts(account)
        case .storage: storage
        case .templates, .blocked, .images: accountPage(page, account)
        case .notices, .signature, .autoReply: EmptyView() // in drafts
        }
    }

    @ViewBuilder private func accountPage(_ page: Page, _ account: Account) -> some View {
        switch page {
        case .notices: NoticesView(account: account)
        case .signature: SignatureView(account: account)
        case .templates: TemplatesView(account: account)
        case .autoReply: AutoReplyView(account: account)
        case .blocked: BlockedSendersView(account: account)
        case .images: ImageSendersView(account: account)
        case .general, .accounts, .storage: EmptyView()
        }
    }

    private var general: some View {
        @Bindable var lock = lock
        return Form {
            Section {
                Toggle("Event reminders", isOn: $eventReminders)
                    .accessibilityIdentifier("eventReminders")
                    .onChange(of: eventReminders) { Task { await EventReminders.shared?.refresh(now: true) } }
            } footer: {
                footer("Notifies you on this device before the events in your own calendars, at the time set in each event.")
            }
            Section {
                Toggle(Self.lockName, isOn: $lock.enabled)
                    .accessibilityIdentifier("lockToggle")
            } footer: {
                footer("Ask for \(Self.lockName) or your password when Mailsail opens, and after the Mac sleeps or locks.")
            }
            Section {
                Toggle("Check for updates automatically", isOn: $updates.automatic)
                LabeledContent("Version \(Updates.version)") {
                    Button("Check Now") { updates.check() }
                        .disabled(!updates.canCheck)
                }
            }
        }
        .formStyle(.grouped)
    }

    private func accounts(_ account: Account) -> some View {
        Form {
            Section {
                ForEach(model.accounts) { acct in
                    let isActive = acct.id == account.id
                    HStack(spacing: 12) {
                        SenderAvatar(name: acct.user.displayName ?? "", email: acct.user.email, size: 38)
                        VStack(alignment: .leading, spacing: 2) {
                            Text((acct.user.displayName?.isEmpty == false ? acct.user.displayName : nil) ?? acct.user.email)
                                .font(.system(size: 14, weight: .semibold))
                                .foregroundStyle(GmailPalette.ink)
                                .lineLimit(1)
                            Text(acct.user.email)
                                .font(.system(size: 12))
                                .foregroundStyle(GmailPalette.secondaryText)
                                .lineLimit(1)
                            Text(acct.server.host() ?? acct.server.absoluteString)
                                .font(.system(size: 11))
                                .foregroundStyle(GmailPalette.secondaryText.opacity(0.85))
                                .lineLimit(1)
                        }
                        Spacer()
                        if isActive {
                            Image(systemName: "checkmark.circle.fill")
                                .font(.system(size: 16))
                                .foregroundStyle(GmailPalette.accent)
                        } else {
                            Button("Switch") {
                                model.selectAccount(acct.id)
                            }
                            .buttonStyle(.plain)
                            .font(.system(size: 12, weight: .medium))
                            .foregroundStyle(GmailPalette.accent)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 4)
                            .background(Capsule().fill(GmailPalette.activePill.opacity(0.45)))
                        }
                    }
                }
            } footer: {
                HStack {
                    Spacer()
                    Button("Add Account…") { addingAccount = true }
                        .accessibilityIdentifier("settingsAddAccount")
                }
            }
            Section {
                HStack {
                    Button("Sign Out of This Mac…") { confirmSignOut = true }
                        .accessibilityIdentifier("signOut")
                    if model.accounts.count > 1 {
                        Button("Sign Out All…") { confirmSignOutAll = true }
                    }
                    Spacer()
                    Button("Delete Account…", role: .destructive) { deleting = true }
                        .tint(GmailPalette.danger)
                        .accessibilityIdentifier("deleteAccount")
                }
            } header: {
                Text(verbatim: account.user.email)
            }
        }
        .formStyle(.grouped)
    }

    private var storage: some View {
        Form {
            Section {
                LabeledContent("Waiting to send") {
                    Text(model.outboxCount, format: .number).monospacedDigit()
                }
                LabeledContent("Stored on this Mac") {
                    if let cacheSize, !clearing {
                        Text(cacheSize, format: .byteCount(style: .file)).monospacedDigit()
                    } else {
                        ProgressView().controlSize(.small)
                    }
                    Button("Clear Cache…") { confirmClear = true }
                        .disabled(clearing)
                        .accessibilityIdentifier("clearCache")
                }
                if let clearError { Text(clearError).foregroundStyle(GmailPalette.danger) }
            } footer: {
                footer("Mail from the last 30 days is kept on this Mac, encrypted, so you can read it offline.")
            }
        }
        .formStyle(.grouped)
        .onAppear { cacheSize = model.cacheSize() }
    }

    private func footer(_ text: LocalizedStringKey) -> some View {
        Text(text)
            .foregroundStyle(GmailPalette.secondaryText)
            .frame(maxWidth: .infinity, alignment: .leading)
    }

    func clearCache() async {
        clearing = true
        clearError = nil
        do {
            try await model.clearCache()
        } catch {
            clearError = error.localizedDescription
        }
        cacheSize = model.cacheSize()
        clearing = false
    }

    static var lockName: String {
        let ctx = LAContext()
        _ = ctx.canEvaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, error: nil)
        return ctx.biometryType == .touchID ? String(localized: "Touch ID lock") : String(localized: "Password lock")
    }
}

/// Deletes the user's account, as App Store review requires apps that
/// create or sign in to accounts to offer.
struct DeleteAccountView: View {
    @Environment(AccountModel.self) var model
    @Environment(\.dismiss) var dismiss
    @State var password = ""
    @State var confirm = false
    @State var error: String?
    @State var busy = false

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("Delete account")
                .font(.system(size: 18, weight: .bold))
                .foregroundStyle(GmailPalette.ink)
            Text("This deletes your Mailsail account and your personal mailboxes with all their mail. Shared mailboxes stay for the people who share them. It cannot be undone.")
                .font(.system(size: 13))
                .foregroundStyle(GmailPalette.ink)
                .fixedSize(horizontal: false, vertical: true)
            SecureField("Password", text: $password)
                .textFieldStyle(.plain)
                .textContentType(.password)
                .padding(.horizontal, 12)
                .frame(height: 36)
                .background(
                    RoundedRectangle(cornerRadius: 10, style: .continuous)
                        .fill(GmailPalette.surfaceSubtle)
                        .overlay(
                            RoundedRectangle(cornerRadius: 10, style: .continuous)
                                .stroke(GmailPalette.border, lineWidth: 1)
                        )
                )
                .accessibilityIdentifier("deletePassword")
            Text("If you are the workspace's only owner, make someone else an owner first, or delete the workspace on the web.")
                .font(.system(size: 12))
                .foregroundStyle(GmailPalette.secondaryText)
                .fixedSize(horizontal: false, vertical: true)
            if let error {
                Text(error)
                    .font(.system(size: 12.5))
                    .foregroundStyle(GmailPalette.danger)
                    .accessibilityIdentifier("deleteError")
            }
            HStack(spacing: 10) {
                Spacer()
                Button("Cancel", role: .cancel) { dismiss() }
                    .keyboardShortcut(.cancelAction)
                    .accessibilityIdentifier("cancelDelete")
                Button("Delete Account", role: .destructive) { confirm = true }
                    .disabled(password.isEmpty || busy)
                    .accessibilityIdentifier("deleteButton")
            }
            .padding(.top, 4)
        }
        .padding(22)
        .frame(width: 420)
        .background(GmailPalette.surface)
        .confirmationDialog("Delete your account?", isPresented: $confirm) {
            Button("Delete account and mail", role: .destructive) { Task { await delete() } }
                .accessibilityIdentifier("confirmDelete")
        }
    }

    func delete() async {
        busy = true
        defer { busy = false }
        do {
            try await model.deleteAccount(password: password)
            dismiss()
        } catch {
            self.error = error.localizedDescription
        }
    }
}
