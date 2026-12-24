import LocalAuthentication
import MailsailKit
import SwiftUI

struct SettingsView: View {
    let account: Account
    @Environment(AccountModel.self) var model
    @Environment(AppLock.self) var lock
    @Environment(\.dismiss) var dismiss
    @State var confirmSignOut = false
    @AppStorage(EventReminders.key) private var eventReminders = true
    @State var confirmSignOutAll = false
    /// Bytes of mail stored on the device; nil until measured.
    @State var cacheSize: Int64?
    @State var confirmClear = false
    @State var clearing = false
    @State var clearError: String?

    private var hasOtherAccounts: Bool { model.accounts.count > 1 }

    var body: some View {
        @Bindable var lock = lock
        NavigationStack {
            List {
                Section {
                    HStack(spacing: 14) {
                        SenderAvatar(
                            name: account.user.displayName ?? account.user.email,
                            email: account.user.email,
                            size: 48
                        )
                        VStack(alignment: .leading, spacing: 2) {
                            Text(account.user.displayName?.isEmpty == false ? account.user.displayName! : account.user.email)
                                .font(.headline)
                            Text(account.user.email)
                                .font(.subheadline)
                                .foregroundStyle(.secondary)
                            Text(account.server.host() ?? account.server.absoluteString)
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                        }
                    }
                    .padding(.vertical, 4)
                } header: {
                    Text("Account")
                }

                Section {
                    Toggle(isOn: $lock.enabled) {
                        Label(Self.biometryName, systemImage: "faceid")
                    }
                    .tint(GmailPalette.accent)
                    .accessibilityIdentifier("lockToggle")
                } footer: {
                    Text("Ask for \(Self.biometryName) or your passcode when Mailsail opens.")
                }

                Section {
                    NavigationLink {
                        SwipeSettingsView()
                    } label: {
                        Label("Swipe actions", systemImage: "hand.draw")
                    }
                    .accessibilityIdentifier("swipeSettings")
                    NavigationLink {
                        NoticesView(account: account)
                    } label: {
                        Label("Notifications", systemImage: "bell.badge")
                    }
                    .accessibilityIdentifier("noticeSettings")
                    NavigationLink {
                        SignatureView(account: account)
                    } label: {
                        Label("Signature", systemImage: "signature")
                    }
                    .accessibilityIdentifier("signatureSettings")
                    NavigationLink {
                        TemplatesView(account: account)
                    } label: {
                        Label("Templates", systemImage: "doc.text")
                    }
                    .accessibilityIdentifier("templateSettings")
                    NavigationLink {
                        AutoReplyView(account: account)
                    } label: {
                        Label("Auto-reply", systemImage: "airplane.departure")
                    }
                    .accessibilityIdentifier("autoReplySettings")
                    NavigationLink {
                        BlockedSendersView(account: account)
                    } label: {
                        Label("Blocked senders", systemImage: "nosign")
                    }
                    .accessibilityIdentifier("blockedSettings")
                    NavigationLink {
                        ImageSendersView(account: account)
                    } label: {
                        Label("Remote images", systemImage: "photo")
                    }
                    .accessibilityIdentifier("imageSettings")
                }

                Section {
                    Toggle(isOn: $eventReminders) { Label("Event reminders", systemImage: "bell") }
                        .tint(GmailPalette.accent)
                        .accessibilityIdentifier("eventReminders")
                        .onChange(of: eventReminders) { Task { await EventReminders.shared?.refresh(now: true) } }
                } footer: {
                    Text("Notifies you on this device before the events in your own calendars, at the time set in each event.")
                }

                Section {
                    LabeledContent("Waiting to send", value: model.outboxCount, format: .number)
                    LabeledContent("Stored on this device") {
                        if let cacheSize, !clearing {
                            Text(cacheSize, format: .byteCount(style: .file))
                        } else {
                            ProgressView()
                        }
                    }
                    .accessibilityIdentifier("cacheSize")
                    Button("Clear cache", role: .destructive) { confirmClear = true }
                        .disabled(clearing)
                        .accessibilityIdentifier("clearCache")
                    if let clearError {
                        Text(clearError).font(.footnote).foregroundStyle(.red)
                    }
                } header: {
                    Text("Storage")
                } footer: {
                    Text("Mail from the last 30 days is kept on this device, encrypted, so you can read it offline.")
                }

                Section {
                    Button(hasOtherAccounts ? LocalizedStringKey("Sign out of this account") : LocalizedStringKey("Sign out of this device")) { confirmSignOut = true }
                        .accessibilityIdentifier("signOut")
                    if hasOtherAccounts {
                        Button("Sign out of all accounts") { confirmSignOutAll = true }
                            .accessibilityIdentifier("signOutAll")
                    }
                    NavigationLink("Delete account") { DeleteAccountView(account: account) }
                        .foregroundStyle(.red)
                        .accessibilityIdentifier("deleteAccount")
                }
            }
            .listStyle(.insetGrouped)
            .navigationTitle("Settings")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
            .task { cacheSize = model.cacheSize() }
            .confirmationDialog("Clear cache?", isPresented: $confirmClear, titleVisibility: .visible) {
                Button("Clear cache", role: .destructive) { Task { await clearCache() } }
                    .accessibilityIdentifier("confirmClearCache")
            } message: {
                Text("Mail stored on this device for every account will be erased, then recent mail downloads again. Messages waiting to be sent are kept.")
            }
            .confirmationDialog("Sign out?", isPresented: $confirmSignOut, titleVisibility: .visible) {
                // Only this account; the next one becomes active.
                Button("Sign out", role: .destructive) { Task { await model.signOut(account) } }
                    .accessibilityIdentifier("confirmSignOut")
            } message: {
                if hasOtherAccounts {
                    Text("Mail for \(account.user.email) stored on this device will be erased. Your other accounts stay signed in.")
                } else {
                    Text("Mail stored on this device will be erased. Your account and mail stay on the server.")
                }
            }
            .confirmationDialog("Sign out of all accounts?", isPresented: $confirmSignOutAll, titleVisibility: .visible) {
                Button("Sign out of all accounts", role: .destructive) { Task { await model.signOutAll() } }
                    .accessibilityIdentifier("confirmSignOutAll")
            } message: {
                Text("Mail stored on this device for every account will be erased. Your accounts and mail stay on the server.")
            }
        }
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

    static var biometryName: String {
        let ctx = LAContext()
        _ = ctx.canEvaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, error: nil)
        return switch ctx.biometryType {
        case .touchID: String(localized: "Touch ID lock")
        case .opticID: String(localized: "Optic ID lock")
        default: String(localized: "Face ID lock")
        }
    }
}

/// Deletes the user's account, as App Store review requires apps that
/// create or sign in to accounts to offer.
struct DeleteAccountView: View {
    /// The account to delete: the active one when settings opened.
    let account: Account
    @Environment(AccountModel.self) var model
    @State var password = ""
    @State var confirm = false
    @State var error: String?
    @State var busy = false

    var body: some View {
        Form {
            Section {
                if model.accounts.count > 1 {
                    Text(verbatim: account.user.email).font(.headline)
                }
                Text("This deletes your Mailsail account and your personal mailboxes with all their mail. Shared mailboxes stay for the people who share them. It cannot be undone.")
            }
            Section {
                SecureField("Password", text: $password)
                    .textContentType(.password)
                    .accessibilityIdentifier("deletePassword")
            } footer: {
                Text("If you are the workspace's only owner, make someone else an owner first, or delete the workspace on the web.")
            }
            if let error {
                Section { Text(error).foregroundStyle(.red).accessibilityIdentifier("deleteError") }
            }
            Section {
                Button("Delete account", role: .destructive) { confirm = true }
                    .disabled(password.isEmpty || busy)
                    .accessibilityIdentifier("deleteButton")
            }
        }
        .navigationTitle("Delete account")
        .confirmationDialog("Delete your account?", isPresented: $confirm, titleVisibility: .visible) {
            Button("Delete account and mail", role: .destructive) { Task { await delete() } }
        }
    }

    func delete() async {
        busy = true
        defer { busy = false }
        do {
            try await model.deleteAccount(password: password, target: account)
        } catch {
            self.error = error.localizedDescription
        }
    }
}
