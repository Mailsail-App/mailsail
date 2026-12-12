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
                        .id(account.id)
                }
            } else {
                OnboardingView()
            }
        }
        .sheet(isPresented: $delegate.addingAccount) {
            OnboardingView(isAddingAccount: true, onFinished: { delegate.addingAccount = false })
                .frame(width: 520, height: 560)
        }
        // A sign-in link from the web app.
        .alert(model.account == nil ? "Sign in to this server?" : "Add account from this server?",
               isPresented: Binding(get: { delegate.pendingPairing != nil },
                                    set: { if !$0 { delegate.pendingPairing = nil } }),
               presenting: delegate.pendingPairing) { link in
            Button("Sign in") { Task { await pair(link) } }
                .accessibilityIdentifier("confirmPair")
            Button("Cancel", role: .cancel) {}
        } message: { link in
            if model.account != nil {
                Text("\(link.server.host() ?? link.server.absoluteString) — this adds the account alongside your existing accounts.")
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
            try await model.pair(link)
            delegate.addingAccount = false
            await delegate.enablePush()
        } catch {
            pairingError = error.localizedDescription
        }
    }
}

struct LockView: View {
    @Environment(AppLock.self) var lock

    var body: some View {
        VStack(spacing: 18) {
            ZStack {
                Circle()
                    .fill(GmailPalette.activePill)
                    .frame(width: 68, height: 68)
                Image(systemName: "lock.fill")
                    .font(.system(size: 28, weight: .semibold))
                    .foregroundStyle(GmailPalette.accent)
            }
            Text("Mailsail is locked")
                .font(.system(size: 20, weight: .semibold))
                .foregroundStyle(GmailPalette.ink)
            Button {
                Task { await unlock() }
            } label: {
                Text("Unlock")
                    .font(.system(size: 13.5, weight: .semibold))
                    .foregroundStyle(GmailPalette.accentButtonText)
                    .padding(.horizontal, 26)
                    .frame(height: 36)
                    .background(Capsule().fill(GmailPalette.accent))
            }
            .buttonStyle(.plain)
            .keyboardShortcut(.defaultAction)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(GmailPalette.chrome)
        .overlay(alignment: .top) { WindowDragArea().frame(height: 36) }
        .task { await unlock() }
    }

    func unlock() async {
        await lock.unlock(reason: String(localized: "unlock to see your mail"))
    }
}

/// Connects to a server: by typing its address and signing in, or with a
/// sign-in link from Security in the web app.
struct OnboardingView: View {
    var isAddingAccount = false
    var onFinished: (() -> Void)? = nil
    @Environment(AccountModel.self) var model
    @EnvironmentObject var delegate: AppDelegate
    private static let defaultServerHost = "cloud.mailsail.app"
    private static let defaultServerURL = try! ServerAddress.parse(defaultServerHost)
    private static var isUITesting: Bool {
        ProcessInfo.processInfo.arguments.contains("-resetForUITests")
    }

    @State var address = ""
    @State var server: URL? = OnboardingView.isUITesting ? nil : OnboardingView.defaultServerURL
    @State var serverName = ""
    @State var email = ""
    @State var password = ""
    @State var code = ""
    @State var needsCode = false
    @State var link = ""
    @State var showLinkSignIn = false
    @State var busy = false
    @State var error: String?

    private var isDefaultServer: Bool {
        server?.absoluteString.lowercased() == Self.defaultServerURL.absoluteString.lowercased()
    }

    var body: some View {
        ScrollView {
            VStack(spacing: 22) {
                if isAddingAccount {
                    HStack {
                        HStack(spacing: 10) {
                            ZStack {
                                RoundedRectangle(cornerRadius: 10, style: .continuous)
                                    .fill(GmailPalette.accent)
                                    .frame(width: 32, height: 32)
                                Image(systemName: "person.badge.plus")
                                    .font(.system(size: 14, weight: .semibold))
                                    .foregroundStyle(.white)
                            }
                            VStack(alignment: .leading, spacing: 1) {
                                Text("Add another account")
                                    .font(.system(size: 17, weight: .bold))
                                    .foregroundStyle(GmailPalette.ink)
                                Text("Sign in to another Mailsail account on this Mac.")
                                    .font(.system(size: 12))
                                    .foregroundStyle(GmailPalette.secondaryText)
                            }
                        }
                        Spacer()
                        Button {
                            onFinished?()
                        } label: {
                            Image(systemName: "xmark")
                                .font(.system(size: 12, weight: .semibold))
                                .foregroundStyle(GmailPalette.secondaryText)
                                .frame(width: 28, height: 28)
                        }
                        .buttonStyle(GmailIconHoverButtonStyle())
                        .keyboardShortcut(.cancelAction)
                    }
                    .padding(.top, 4)
                } else {
                    // Brand badge
                    VStack(spacing: 10) {
                        ZStack {
                            RoundedRectangle(cornerRadius: 16, style: .continuous)
                                .fill(GmailPalette.accent)
                                .frame(width: 56, height: 56)
                                .shadow(color: GmailPalette.accent.opacity(0.28), radius: 10, y: 4)
                            Image(systemName: "sailboat.fill")
                                .font(.system(size: 26, weight: .semibold))
                                .foregroundStyle(.white)
                        }
                        .accessibilityHidden(true)

                        Text("Mailsail")
                            .font(.system(size: 28, weight: .bold))
                            .foregroundStyle(GmailPalette.ink)
                        Text("Your mail, on your own server.")
                            .font(.system(size: 14))
                            .foregroundStyle(GmailPalette.secondaryText)
                    }
                    .padding(.top, 36)
                }

                if !isAddingAccount, let reason = model.signedOutReason {
                    HStack(spacing: 10) {
                        Image(systemName: "info.circle.fill")
                            .foregroundStyle(GmailPalette.accent)
                        Text(reason.message)
                            .font(.system(size: 13))
                            .foregroundStyle(GmailPalette.ink)
                        Spacer()
                    }
                    .padding(14)
                    .background(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .fill(GmailPalette.activePill.opacity(0.45))
                            .overlay(
                                RoundedRectangle(cornerRadius: 12, style: .continuous)
                                    .stroke(GmailPalette.accent.opacity(0.25), lineWidth: 1)
                            )
                    )
                }

                // Main sign-in card
                VStack(alignment: .leading, spacing: 18) {
                    if let server {
                        if !isDefaultServer {
                            HStack(spacing: 10) {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(serverName.isEmpty ? (server.host() ?? server.absoluteString) : serverName)
                                        .font(.system(size: 16, weight: .semibold))
                                        .foregroundStyle(GmailPalette.ink)
                                    Text(server.host() ?? server.absoluteString)
                                        .font(.system(size: 12))
                                        .foregroundStyle(GmailPalette.secondaryText)
                                }
                                Spacer()
                                Button("Change") {
                                    self.address = server.host() ?? ""
                                    self.server = nil
                                    self.needsCode = false
                                    error = nil
                                }
                                .buttonStyle(.plain)
                                .font(.system(size: 12.5, weight: .medium))
                                .foregroundStyle(GmailPalette.accent)
                            }

                            Divider()
                        }

                        VStack(alignment: .leading, spacing: 12) {
                            labeledField(label: String(localized: "Email")) {
                                TextField("name@company.com", text: $email)
                                    .textFieldStyle(.plain)
                                    .textContentType(.username)
                                    .accessibilityIdentifier("email")
                            }

                            labeledField(label: String(localized: "Password")) {
                                SecureField("Password", text: $password)
                                    .textFieldStyle(.plain)
                                    .textContentType(.password)
                                    .accessibilityIdentifier("password")
                                    .onSubmit { Task { await signIn(server) } }
                            }

                            if needsCode {
                                labeledField(label: String(localized: "Code from your authenticator app")) {
                                    TextField("000000", text: $code)
                                        .textFieldStyle(.plain)
                                        .textContentType(.oneTimeCode)
                                        .accessibilityIdentifier("totp")
                                        .onSubmit { Task { await signIn(server) } }
                                }
                            }
                        }

                        HStack {
                            Button {
                                withAnimation(.easeOut(duration: 0.16)) { showLinkSignIn.toggle() }
                            } label: {
                                Text("Or sign in with a link")
                                    .font(.system(size: 12.5))
                                    .foregroundStyle(GmailPalette.secondaryText)
                            }
                            .buttonStyle(.plain)

                            Spacer()

                            if busy { ProgressView().controlSize(.small).padding(.trailing, 4) }

                            let canSignIn = !busy && !email.isEmpty && !password.isEmpty
                            Button {
                                Task { await signIn(server) }
                            } label: {
                                Text("Sign in")
                                    .font(.system(size: 13.5, weight: .semibold))
                                    .foregroundStyle(canSignIn ? GmailPalette.accentButtonText : GmailPalette.secondaryText)
                                    .padding(.horizontal, 22)
                                    .frame(height: 36)
                                    .background(Capsule().fill(canSignIn ? GmailPalette.accent : GmailPalette.surfaceSubtle))
                            }
                            .buttonStyle(.plain)
                            .keyboardShortcut(.defaultAction)
                            .disabled(!canSignIn)
                            .accessibilityIdentifier("signIn")
                        }

                        if showLinkSignIn {
                            Divider()
                            linkSignInSection
                        }
                    } else {
                        VStack(alignment: .leading, spacing: 10) {
                            labeledField(label: String(localized: "Server address")) {
                                HStack(spacing: 6) {
                                    TextField("mail.example.com", text: $address)
                                        .textFieldStyle(.plain)
                                        .textContentType(.URL)
                                        .onSubmit { Task { await connect() } }
                                        .accessibilityIdentifier("server")
                                    if !address.isEmpty {
                                        Button {
                                            address = ""
                                        } label: {
                                            Image(systemName: "xmark.circle.fill")
                                                .font(.system(size: 13))
                                                .foregroundStyle(GmailPalette.secondaryText)
                                        }
                                        .buttonStyle(.plain)
                                    }
                                }
                            }
                            Text("The address you open Mailsail at in a browser.")
                                .font(.system(size: 12))
                                .foregroundStyle(GmailPalette.secondaryText)
                        }

                        HStack {
                            Spacer()
                            if busy { ProgressView().controlSize(.small).padding(.trailing, 4) }
                            let canContinue = !busy && !address.isEmpty
                            Button {
                                Task { await connect() }
                            } label: {
                                Text("Continue")
                                    .font(.system(size: 13.5, weight: .semibold))
                                    .foregroundStyle(canContinue ? GmailPalette.accentButtonText : GmailPalette.secondaryText)
                                    .padding(.horizontal, 22)
                                    .frame(height: 36)
                                    .background(Capsule().fill(canContinue ? GmailPalette.accent : GmailPalette.surfaceSubtle))
                            }
                            .buttonStyle(.plain)
                            .keyboardShortcut(.defaultAction)
                            .disabled(!canContinue)
                            .accessibilityIdentifier("continue")
                        }

                        Divider()

                        linkSignInSection
                    }

                    if let error {
                        HStack(spacing: 8) {
                            Image(systemName: "exclamationmark.circle.fill")
                                .foregroundStyle(GmailPalette.danger)
                            Text(error)
                                .font(.system(size: 12.5))
                                .foregroundStyle(GmailPalette.danger)
                                .accessibilityIdentifier("error")
                        }
                        .padding(10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(
                            RoundedRectangle(cornerRadius: 10, style: .continuous)
                                .fill(GmailPalette.danger.opacity(0.1))
                        )
                    }
                }
                .padding(24)
                .background(
                    RoundedRectangle(cornerRadius: 20, style: .continuous)
                        .fill(GmailPalette.surface)
                        .overlay(
                            RoundedRectangle(cornerRadius: 20, style: .continuous)
                                .stroke(GmailPalette.border, lineWidth: 1)
                        )
                )
                .shadow(color: .black.opacity(0.05), radius: 14, y: 4)

                if isDefaultServer {
                    Button {
                        withAnimation(.easeOut(duration: 0.16)) {
                            address = ""
                            server = nil
                            serverName = ""
                            needsCode = false
                            showLinkSignIn = false
                            error = nil
                        }
                    } label: {
                        Label("Custom server", systemImage: "server.rack")
                            .font(.system(size: 12.5, weight: .medium))
                            .foregroundStyle(GmailPalette.secondaryText)
                            .padding(.horizontal, 12)
                            .padding(.vertical, 6)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("customServer")
                } else {
                    Button {
                        withAnimation(.easeOut(duration: 0.16)) {
                            server = Self.defaultServerURL
                            serverName = ""
                            needsCode = false
                            showLinkSignIn = false
                            error = nil
                        }
                    } label: {
                        Label("Use Mailsail Cloud", systemImage: "cloud")
                            .font(.system(size: 12.5, weight: .medium))
                            .foregroundStyle(GmailPalette.secondaryText)
                            .padding(.horizontal, 12)
                            .padding(.vertical, 6)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("defaultServer")
                }
            }
            .frame(maxWidth: 460)
            .frame(maxWidth: .infinity)
            .padding(24)
        }
        .background(GmailPalette.chrome)
        .overlay(alignment: .top) { WindowDragArea().frame(height: 36) }
    }

    private var linkSignInSection: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("Or sign in with a link")
                .font(.system(size: 13, weight: .semibold))
                .foregroundStyle(GmailPalette.ink)
            HStack(spacing: 8) {
                TextField("mailsail://pair?…", text: $link)
                    .textFieldStyle(.plain)
                    .font(.system(size: 13))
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
                    .onSubmit { openLink() }
                    .accessibilityIdentifier("pairLink")

                Button {
                    openLink()
                } label: {
                    Text("Open link")
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(link.isEmpty ? GmailPalette.secondaryText : GmailPalette.ink)
                        .padding(.horizontal, 14)
                        .frame(height: 36)
                        .background(
                            Capsule()
                                .fill(GmailPalette.surfaceSubtle)
                                .overlay(Capsule().stroke(GmailPalette.border, lineWidth: 1))
                        )
                }
                .buttonStyle(.plain)
                .disabled(link.isEmpty)
                .accessibilityIdentifier("openLink")
            }
            Text("In Mailsail on the web, open Security → Phones and computers → Sign in an app, then choose Open in the Mac app, or paste the link here.")
                .font(.system(size: 12))
                .foregroundStyle(GmailPalette.secondaryText)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private func labeledField<Field: View>(label: String, @ViewBuilder field: () -> Field) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(label)
                .font(.system(size: 12.5, weight: .medium))
                .foregroundStyle(GmailPalette.secondaryText)
            field()
                .font(.system(size: 13.5))
                .foregroundStyle(GmailPalette.ink)
                .padding(.horizontal, 12)
                .frame(height: 38)
                .background(
                    RoundedRectangle(cornerRadius: 10, style: .continuous)
                        .fill(GmailPalette.surfaceSubtle)
                        .overlay(
                            RoundedRectangle(cornerRadius: 10, style: .continuous)
                                .stroke(GmailPalette.border, lineWidth: 1)
                        )
                )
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
            onFinished?()
        } catch let e as APIError where e.code == "totp_required" {
            needsCode = true
            error = e.message
        } catch {
            self.error = error.localizedDescription
        }
    }
}
