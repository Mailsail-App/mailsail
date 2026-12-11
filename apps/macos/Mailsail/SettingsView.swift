import LocalAuthentication
import MailsailKit
import SwiftUI

/// Mailsail → Settings (⌘,).
struct SettingsView: View {
    @Environment(AccountModel.self) var model
    @Environment(AppLock.self) var lock
    @State var confirmSignOut = false
    @State var deleting = false

    var body: some View {
        @Bindable var lock = lock
        Form {
            if let account = model.account {
                Section("Account") {
                    LabeledContent("Email", value: account.user.email)
                    LabeledContent("Server", value: account.server.host() ?? account.server.absoluteString)
                }
                Section {
                    Toggle(Self.lockName, isOn: $lock.enabled)
                        .accessibilityIdentifier("lockToggle")
                } footer: {
                    Text("Ask for \(Self.lockName) or your password when Mailsail opens, and after the Mac sleeps or locks.")
                }
                Section {
                    LabeledContent("Waiting to send", value: model.outboxCount, format: .number)
                } footer: {
                    Text("Mail from the last 30 days is kept on this Mac, encrypted, so you can read it offline.")
                }
                Section {
                    HStack {
                        Button("Sign Out of This Mac…") { confirmSignOut = true }
                            .accessibilityIdentifier("signOut")
                        Spacer()
                        Button("Delete Account…", role: .destructive) { deleting = true }
                            .accessibilityIdentifier("deleteAccount")
                    }
                }
            } else {
                Text("Sign in to change settings.")
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .center)
            }
        }
        .formStyle(.grouped)
        .frame(width: 480)
        .fixedSize(horizontal: false, vertical: true)
        .confirmationDialog("Sign out?", isPresented: $confirmSignOut) {
            Button("Sign Out", role: .destructive) { Task { await model.signOut() } }
                .accessibilityIdentifier("confirmSignOut")
        } message: {
            Text("Mail stored on this Mac will be erased. Your account and mail stay on the server.")
        }
        .sheet(isPresented: $deleting) { DeleteAccountView() }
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
            Text("Delete account").font(.title2.bold())
            Text("This deletes your Mailsail account and your personal mailboxes with all their mail. Shared mailboxes stay for the people who share them. It cannot be undone.")
                .fixedSize(horizontal: false, vertical: true)
            SecureField("Password", text: $password)
                .textContentType(.password)
                .accessibilityIdentifier("deletePassword")
            Text("If you are the workspace's only owner, make someone else an owner first, or delete the workspace on the web.")
                .font(.callout)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            if let error {
                Text(error).foregroundStyle(.red).accessibilityIdentifier("deleteError")
            }
            HStack {
                Spacer()
                Button("Cancel", role: .cancel) { dismiss() }
                    .keyboardShortcut(.cancelAction)
                    .accessibilityIdentifier("cancelDelete")
                Button("Delete Account", role: .destructive) { confirm = true }
                    .disabled(password.isEmpty || busy)
                    .accessibilityIdentifier("deleteButton")
            }
        }
        .padding(20)
        .frame(width: 420)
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
