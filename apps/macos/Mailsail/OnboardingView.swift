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
        // A sign-in link from the web app.
        .alert("Sign in to this server?", isPresented: Binding(get: { delegate.pendingPairing != nil },
                                                                 set: { if !$0 { delegate.pendingPairing = nil } }),
               presenting: delegate.pendingPairing) { link in
            Button("Sign in") { Task { await pair(link) } }
                .accessibilityIdentifier("confirmPair")
            Button("Cancel", role: .cancel) {}
        } message: { link in
            if let account = model.account {
                Text("\(link.server.host() ?? "") — this signs \(account.user.email) out of this Mac.")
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
                .keyboardShortcut(.defaultAction)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .task { await unlock() }
    }

    func unlock() async {
        await lock.unlock(reason: String(localized: "unlock to see your mail"))
    }
}

/// Connects to a server: by typing its address and signing in, or with a
/// sign-in link from Security in the web app.
struct OnboardingView: View {
    @Environment(AccountModel.self) var model
    @EnvironmentObject var delegate: AppDelegate
    @State var address = ""
    @State var server: URL?
    @State var serverName = ""
    @State var email = ""
    @State var password = ""
    @State var code = ""
    @State var needsCode = false
    @State var link = ""
    @State var busy = false
    @State var error: String?

    var body: some View {
        ScrollView {
            VStack(spacing: 20) {
                VStack(spacing: 8) {
                    Image(systemName: "sailboat.fill")
                        .font(.system(size: 44))
                        .foregroundStyle(.tint)
                        .accessibilityHidden(true)
                    Text("Mailsail").font(.largeTitle.bold())
                    Text("Your mail, on your own server.").foregroundStyle(.secondary)
                }
                .padding(.top, 40)

                if let reason = model.signedOutReason {
                    Label(reason.message, systemImage: "info.circle")
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(12)
                        .background(.quaternary, in: .rect(cornerRadius: 8))
                }

                Form {
                    if let server {
                        Section(serverName) {
                            LabeledContent("Server", value: server.host() ?? server.absoluteString)
                            TextField("Email", text: $email)
                                .textContentType(.username)
                                .accessibilityIdentifier("email")
                            SecureField("Password", text: $password)
                                .textContentType(.password)
                                .accessibilityIdentifier("password")
                                .onSubmit { Task { await signIn(server) } }
                            if needsCode {
                                TextField("Code from your authenticator app", text: $code)
                                    .textContentType(.oneTimeCode)
                                    .accessibilityIdentifier("totp")
                                    .onSubmit { Task { await signIn(server) } }
                            }
                        }
                        HStack {
                            Button("Use another server") {
                                self.server = nil
                                error = nil
                            }
                            Spacer()
                            if busy { ProgressView().controlSize(.small) }
                            Button("Sign in") { Task { await signIn(server) } }
                                .keyboardShortcut(.defaultAction)
                                .disabled(busy || email.isEmpty || password.isEmpty)
                                .accessibilityIdentifier("signIn")
                        }
                    } else {
                        Section {
                            TextField("Server address", text: $address, prompt: Text("mail.example.com"))
                                .textContentType(.URL)
                                .onSubmit { Task { await connect() } }
                                .accessibilityIdentifier("server")
                        } footer: {
                            Text("The address you open Mailsail at in a browser.")
                        }
                        HStack {
                            Spacer()
                            if busy { ProgressView().controlSize(.small) }
                            Button("Continue") { Task { await connect() } }
                                .keyboardShortcut(.defaultAction)
                                .disabled(busy || address.isEmpty)
                                .accessibilityIdentifier("continue")
                        }
                        Section {
                            TextField("Sign-in link", text: $link, prompt: Text("mailsail://pair?…"))
                                .onSubmit { openLink() }
                                .accessibilityIdentifier("pairLink")
                        } header: {
                            Text("Or sign in with a link")
                        } footer: {
                            Text("In Mailsail on the web, open Security → Phones and computers → Sign in an app, then choose Open in the Mac app, or paste the link here.")
                        }
                        HStack {
                            Spacer()
                            Button("Open link") { openLink() }
                                .disabled(link.isEmpty)
                                .accessibilityIdentifier("openLink")
                        }
                    }
                    if let error {
                        Text(error)
                            .foregroundStyle(.red)
                            .accessibilityIdentifier("error")
                    }
                }
                .formStyle(.grouped)
                .scrollDisabled(true)
            }
            .frame(maxWidth: 460)
            .frame(maxWidth: .infinity)
            .padding()
        }
    }

    func openLink() {
        guard let url = URL(string: link.trimmingCharacters(in: .whitespacesAndNewlines)), let pairing = PairingLink(url) else {
            error = String(localized: "That is not a Mailsail sign-in link.")
            return
        }
        error = nil
        link = ""
        delegate.pendingPairing = pairing
    }

    func connect() async {
        busy = true
        defer { busy = false }
        error = nil
        do {
            let url = try ServerAddress.parse(address)
            let info = try await model.info(server: url)
            serverName = info.name
            server = url
        } catch let e as ServerAddress.Problem {
            error = e.localizedDescription
        } catch {
            self.error = String(localized: "Could not reach a Mailsail server at that address.")
        }
    }

    func signIn(_ server: URL) async {
        guard !busy, !email.isEmpty, !password.isEmpty else { return }
        busy = true
        defer { busy = false }
        error = nil
        do {
            try await model.signIn(server: server, email: email.trimmingCharacters(in: .whitespaces), password: password,
                                   totpCode: needsCode ? code : nil)
            await delegate.enablePush()
        } catch let e as APIError where e.code == "totp_required" {
            needsCode = true
            error = e.message
        } catch {
            self.error = error.localizedDescription
        }
    }
}
