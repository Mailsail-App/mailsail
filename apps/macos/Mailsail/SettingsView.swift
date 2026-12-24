import LocalAuthentication
import MailsailKit
import SwiftUI

/// Mailsail → Settings (⌘,).
struct SettingsView: View {
    @Environment(AccountModel.self) var model
    @Environment(AppLock.self) var lock
    @EnvironmentObject var delegate: AppDelegate
    @State var confirmSignOut = false
    @AppStorage(EventReminders.key) private var eventReminders = true
    @State var confirmSignOutAll = false
    @State var deleting = false
    @State var addingAccount = false
    /// Bytes of mail stored on the Mac; nil until measured.
    @State var cacheSize: Int64?
    @State var confirmClear = false
    @State var clearing = false
    @State private var page: Page?
    @State var clearError: String?

    var body: some View {
        @Bindable var lock = lock
        VStack(alignment: .leading, spacing: 14) {
            if let account = model.account {
                // Signed-in accounts list + Add Account button
                VStack(alignment: .leading, spacing: 10) {
                    HStack {
                        Text(model.accounts.count > 1 ? "Accounts" : "Account")
                            .font(.system(size: 12, weight: .semibold))
                            .foregroundStyle(GmailPalette.secondaryText)
                        Spacer()
                        Button {
                            addingAccount = true
                        } label: {
                            HStack(spacing: 4) {
                                Image(systemName: "plus")
                                    .font(.system(size: 11, weight: .semibold))
                                Text("Add Account…")
                                    .font(.system(size: 12, weight: .medium))
                            }
                            .foregroundStyle(GmailPalette.accent)
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("settingsAddAccount")
                    }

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
                        .padding(10)
                        .background(
                            RoundedRectangle(cornerRadius: 10, style: .continuous)
                                .fill(isActive ? GmailPalette.surfaceSubtle : .clear)
                        )
                    }
                }
                .padding(16)
                .background(cardBackground)

                VStack(spacing: 10) {
                    pageRow("Notifications", .notices)
                    pageRow("Signature", .signature)
                    pageRow("Templates", .templates)
                    pageRow("Auto-reply", .autoReply)
                    pageRow("Blocked senders", .blocked)
                    pageRow("Remote images", .images)
                }
                .padding(16)
                .background(cardBackground)
                .sheet(item: $page) { page in
                    switch page {
                    case .notices: NoticesView(account: account)
                    case .signature: SignatureView(account: account)
                    case .templates: TemplatesView(account: account)
                    case .autoReply: AutoReplyView(account: account)
                    case .blocked: BlockedSendersView(account: account)
                    case .images: ImageSendersView(account: account)
                    }
                }

                VStack(alignment: .leading, spacing: 8) {
                    Toggle("Event reminders", isOn: $eventReminders)
                        .toggleStyle(.switch)
                        .font(.system(size: 13.5, weight: .medium))
                        .foregroundStyle(GmailPalette.ink)
                        .accessibilityIdentifier("eventReminders")
                        .onChange(of: eventReminders) { Task { await EventReminders.shared?.refresh(now: true) } }
                    Text("Notifies you on this device before the events in your own calendars, at the time set in each event.")
                        .font(.system(size: 12))
                        .foregroundStyle(GmailPalette.secondaryText)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .padding(16)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(cardBackground)

                // Security lock card
                VStack(alignment: .leading, spacing: 8) {
                    Toggle(Self.lockName, isOn: $lock.enabled)
                        .toggleStyle(.switch)
                        .font(.system(size: 13.5, weight: .medium))
                        .foregroundStyle(GmailPalette.ink)
                        .accessibilityIdentifier("lockToggle")
                    Text("Ask for \(Self.lockName) or your password when Mailsail opens, and after the Mac sleeps or locks.")
                        .font(.system(size: 12))
                        .foregroundStyle(GmailPalette.secondaryText)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .padding(16)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(cardBackground)

                UpdatesCard(background: cardBackground)

                // Offline & Outbox status card
                VStack(alignment: .leading, spacing: 8) {
                    HStack {
                        Text("Waiting to send")
                            .font(.system(size: 13.5, weight: .medium))
                            .foregroundStyle(GmailPalette.ink)
                        Spacer()
                        Text(model.outboxCount, format: .number)
                            .font(.system(size: 13, weight: .semibold))
                            .monospacedDigit()
                            .foregroundStyle(GmailPalette.secondaryText)
                    }
                    HStack {
                        Text("Stored on this Mac")
                            .font(.system(size: 13.5, weight: .medium))
                            .foregroundStyle(GmailPalette.ink)
                        Spacer()
                        if let cacheSize, !clearing {
                            Text(cacheSize, format: .byteCount(style: .file))
                                .font(.system(size: 13, weight: .semibold))
                                .monospacedDigit()
                                .foregroundStyle(GmailPalette.secondaryText)
                        } else {
                            ProgressView().controlSize(.small)
                        }
                        Button("Clear Cache…") { confirmClear = true }
                            .disabled(clearing)
                            .accessibilityIdentifier("clearCache")
                    }
                    if let clearError {
                        Text(clearError)
                            .font(.system(size: 12))
                            .foregroundStyle(GmailPalette.danger)
                    }
                    Text("Mail from the last 30 days is kept on this Mac, encrypted, so you can read it offline.")
                        .font(.system(size: 12))
                        .foregroundStyle(GmailPalette.secondaryText)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .padding(16)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(cardBackground)

                // Account actions
                HStack(spacing: 10) {
                    Button {
                        confirmSignOut = true
                    } label: {
                        Text("Sign Out of This Mac…")
                            .font(.system(size: 13, weight: .medium))
                            .foregroundStyle(GmailPalette.ink)
                            .padding(.horizontal, 16)
                            .frame(height: 34)
                            .background(
                                Capsule()
                                    .fill(GmailPalette.surface)
                                    .overlay(Capsule().stroke(GmailPalette.border, lineWidth: 1))
                            )
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("signOut")

                    if model.accounts.count > 1 {
                        Button {
                            confirmSignOutAll = true
                        } label: {
                            Text("Sign Out All…")
                                .font(.system(size: 13, weight: .medium))
                                .foregroundStyle(GmailPalette.secondaryText)
                                .padding(.horizontal, 14)
                                .frame(height: 34)
                                .background(
                                    Capsule()
                                        .fill(GmailPalette.surface)
                                        .overlay(Capsule().stroke(GmailPalette.border, lineWidth: 1))
                                )
                        }
                        .buttonStyle(.plain)
                    }

                    Spacer()

                    Button(role: .destructive) {
                        deleting = true
                    } label: {
                        Text("Delete Account…")
                            .font(.system(size: 13, weight: .medium))
                            .foregroundStyle(GmailPalette.danger)
                            .padding(.horizontal, 16)
                            .frame(height: 34)
                            .background(
                                Capsule()
                                    .fill(GmailPalette.danger.opacity(0.1))
                                    .overlay(Capsule().stroke(GmailPalette.danger.opacity(0.28), lineWidth: 1))
                            )
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("deleteAccount")
                }
                .padding(.top, 4)
            } else {
                Text("Sign in to change settings.")
                    .font(.system(size: 13.5))
                    .foregroundStyle(GmailPalette.secondaryText)
                    .frame(maxWidth: .infinity, minHeight: 120, alignment: .center)
            }
        }
        .padding(20)
        .frame(width: 500)
        .background(GmailPalette.chrome)
        .fixedSize(horizontal: false, vertical: true)
        .task { cacheSize = model.cacheSize() }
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

    /// What opens in a sheet of its own.
    private enum Page: String, Identifiable {
        case notices, signature, templates, autoReply, blocked, images
        var id: Self { self }
    }

    private func pageRow(_ title: LocalizedStringKey, _ to: Page) -> some View {
        HStack {
            Text(title)
                .font(.system(size: 13.5, weight: .medium))
                .foregroundStyle(GmailPalette.ink)
            Spacer()
            Button("Edit…") { page = to }
                .accessibilityIdentifier(to.rawValue + "Settings")
        }
    }

    private var cardBackground: some View {
        RoundedRectangle(cornerRadius: 14, style: .continuous)
            .fill(GmailPalette.surface)
            .overlay(
                RoundedRectangle(cornerRadius: 14, style: .continuous)
                    .stroke(GmailPalette.border, lineWidth: 1)
            )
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
