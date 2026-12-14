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

    private enum Field { case address, email, password, code, link }
    @FocusState private var focus: Field?

    private var canSignIn: Bool {
        !busy && !email.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !password.isEmpty
            && (!needsCode || !code.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
    }

    var body: some View {
        ScrollView {
            if isAddingAccount {
                VStack(spacing: 22) {
                    HStack(spacing: 12) {
                        MailsailMark(size: 46)
                        VStack(alignment: .leading, spacing: 3) {
                            Text("Add another account")
                                .font(.title3.weight(.semibold))
                                .foregroundStyle(GmailPalette.ink)
                            Text("Sign in to another Mailsail account on this Mac.")
                                .foregroundStyle(GmailPalette.secondaryText)
                        }
                        Spacer()
                        Button {
                            onFinished?()
                        } label: {
                            Image(systemName: "xmark")
                                .frame(width: 28, height: 28)
                        }
                        .buttonStyle(GmailIconHoverButtonStyle())
                        .keyboardShortcut(.cancelAction)
                        .accessibilityLabel("Cancel")
                    }
                    signInForm
                }
                .padding(28)
            } else {
                HStack(spacing: 0) {
                    SignInArtwork()
                        .frame(width: 350)
                    signInForm
                        .padding(38)
                        .frame(width: 440)
                        .frame(minHeight: 452)
                }
                .fixedSize(horizontal: false, vertical: true)
                .clipShape(RoundedRectangle(cornerRadius: 22))
                .background {
                    RoundedRectangle(cornerRadius: 22)
                        .fill(GmailPalette.surface)
                        .shadow(color: .black.opacity(0.07), radius: 20, y: 8)
                }
                .overlay {
                    RoundedRectangle(cornerRadius: 22)
                        .strokeBorder(GmailPalette.border, lineWidth: 1)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 36)
            }
        }
        .defaultScrollAnchor(isAddingAccount ? .top : .center, for: .alignment)
        .background(isAddingAccount ? GmailPalette.surface : GmailPalette.chrome)
        .overlay(alignment: .top) {
            if !isAddingAccount { WindowDragArea().frame(height: 32) }
        }
        .onAppear { focus = server == nil ? .address : .email }
    }

    private var signInForm: some View {
        VStack(alignment: .leading, spacing: 18) {
            if !isAddingAccount, let reason = model.signedOutReason {
                Label { Text(reason.message) } icon: { Image(systemName: "info.circle.fill") }
                    .font(.system(size: 12.5))
                    .foregroundStyle(GmailPalette.activePillText)
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(GmailPalette.selectedRow, in: RoundedRectangle(cornerRadius: 9))
            }

            if let server {
                if !isAddingAccount {
                    Text("Sign in")
                        .font(.system(size: 24, weight: .semibold))
                        .foregroundStyle(GmailPalette.ink)
                }
                HStack(spacing: 8) {
                    Image(systemName: isDefaultServer ? "cloud" : "server.rack")
                    VStack(alignment: .leading, spacing: 2) {
                        if !isDefaultServer && !serverName.isEmpty {
                            Text(serverName)
                                .fontWeight(.medium)
                                .foregroundStyle(GmailPalette.ink)
                                .lineLimit(1)
                        }
                        Text(verbatim: server.absoluteString.replacingOccurrences(of: "https://", with: ""))
                            .lineLimit(1)
                            .truncationMode(.middle)
                            .help(server.absoluteString)
                    }
                    Spacer(minLength: 2)
                    Button {
                        address = isDefaultServer ? "" : server.absoluteString
                        selectServer(nil)
                    } label: {
                        if isDefaultServer { Text("Custom server") }
                        else { Text("Change") }
                    }
                    .buttonStyle(.plain)
                    .foregroundStyle(GmailPalette.accent)
                    .disabled(busy)
                    .accessibilityIdentifier(isDefaultServer ? "customServer" : "changeServer")
                }
                .font(.system(size: 12.5))
                .foregroundStyle(GmailPalette.secondaryText)

                labeledField("Email", icon: "envelope", field: .email) {
                    TextField("name@company.com", text: $email)
                        .textContentType(.username)
                        .onSubmit { focus = .password }
                        .accessibilityIdentifier("email")
                }
                labeledField("Password", icon: "lock", field: .password) {
                    SecureField("Password", text: $password)
                        .textContentType(.password)
                        .onSubmit {
                            if needsCode { focus = .code }
                            else { Task { await signIn(server) } }
                        }
                        .accessibilityIdentifier("password")
                }
                if needsCode {
                    labeledField("Code from your authenticator app", icon: "number", field: .code) {
                        TextField("000000", text: $code)
                            .textContentType(.oneTimeCode)
                            .onSubmit { Task { await signIn(server) } }
                            .accessibilityIdentifier("totp")
                    }
                }

                primaryButton("Sign in", enabled: canSignIn, identifier: "signIn") {
                    Task { await signIn(server) }
                }

                Button {
                    showLinkSignIn.toggle()
                    focus = showLinkSignIn ? .link : .email
                } label: {
                    HStack(spacing: 6) {
                        Image(systemName: "link")
                        Text("Or sign in with a link")
                        Image(systemName: showLinkSignIn ? "chevron.up" : "chevron.down")
                            .font(.system(size: 10, weight: .semibold))
                    }
                    .font(.system(size: 12.5, weight: .medium))
                    .foregroundStyle(GmailPalette.accent)
                    .frame(maxWidth: .infinity, minHeight: 22)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(busy)
                .accessibilityIdentifier("toggleLink")
                if showLinkSignIn { linkSignInSection }
            } else {
                HStack(alignment: .firstTextBaseline) {
                    Text("Custom server")
                        .font(.system(size: 21, weight: .semibold))
                        .foregroundStyle(GmailPalette.ink)
                    Spacer()
                    Button("Use Mailsail Cloud") { selectServer(Self.defaultServerURL) }
                        .buttonStyle(.plain)
                        .foregroundStyle(GmailPalette.accent)
                        .disabled(busy)
                        .accessibilityIdentifier("defaultServer")
                }
                VStack(alignment: .leading, spacing: 7) {
                    labeledField("Server address", icon: "server.rack", field: .address) {
                        TextField("mail.example.com", text: $address)
                            .textContentType(.URL)
                            .onSubmit { Task { await connect() } }
                            .accessibilityIdentifier("server")
                    }
                    Text("The address you open Mailsail at in a browser.")
                        .font(.system(size: 12))
                        .foregroundStyle(GmailPalette.secondaryText)
                }
                primaryButton("Continue", enabled: !busy && !address.isEmpty, identifier: "continue") {
                    Task { await connect() }
                }
                Divider()
                linkSignInSection
            }

            if let error {
                Label { Text(error) } icon: { Image(systemName: "exclamationmark.circle.fill") }
                    .font(.system(size: 12.5))
                    .foregroundStyle(GmailPalette.danger)
                    .padding(10)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(GmailPalette.danger.opacity(0.1), in: RoundedRectangle(cornerRadius: 9))
                    .accessibilityIdentifier("error")
            }
        }
    }

    private var linkSignInSection: some View {
        VStack(alignment: .leading, spacing: 9) {
            if server == nil {
                Text("Or sign in with a link")
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(GmailPalette.ink)
            }
            HStack(spacing: 8) {
                TextField("mailsail://pair?…", text: $link)
                    .textFieldStyle(.plain)
                    .focused($focus, equals: .link)
                    .padding(.horizontal, 12)
                    .frame(height: 36)
                    .background(fieldBackground(.link))
                    .onSubmit { openLink() }
                    .accessibilityIdentifier("pairLink")
                Button("Open link") { openLink() }
                    .controlSize(.large)
                    .disabled(busy || link.isEmpty)
                    .accessibilityIdentifier("openLink")
            }
            Text("In Mailsail on the web, open Security → Phones and computers → Sign in an app, then choose Open in the Mac app, or paste the link here.")
                .font(.system(size: 12))
                .foregroundStyle(GmailPalette.secondaryText)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private func primaryButton(_ label: LocalizedStringKey, enabled: Bool, identifier: String,
                               action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 8) {
                if busy { ProgressView().controlSize(.small) }
                Text(label).font(.system(size: 13.5, weight: .semibold))
            }
        }
        .buttonStyle(PrimaryMailButtonStyle())
        .keyboardShortcut(.defaultAction)
        .disabled(!enabled)
        .accessibilityIdentifier(identifier)
    }

    private func labeledField<Content: View>(_ label: LocalizedStringKey, icon: String, field: Field,
                                            @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 7) {
            Text(label).font(.system(size: 13, weight: .medium))
            HStack(spacing: 9) {
                Image(systemName: icon)
                    .foregroundStyle(focus == field ? GmailPalette.accent : GmailPalette.secondaryText)
                    .frame(width: 16)
                    .accessibilityHidden(true)
                content()
                    .textFieldStyle(.plain)
                    .focused($focus, equals: field)
                    .accessibilityLabel(Text(label))
            }
            .font(.system(size: 13.5))
            .padding(.horizontal, 12)
            .frame(height: 39)
            .background(fieldBackground(field))
        }
        .foregroundStyle(GmailPalette.ink)
    }

    private func fieldBackground(_ field: Field) -> some View {
        RoundedRectangle(cornerRadius: 9)
            .fill(focus == field ? GmailPalette.surface : GmailPalette.surfaceSubtle)
            .strokeBorder(focus == field ? GmailPalette.accent : GmailPalette.border, lineWidth: focus == field ? 1.5 : 1)
    }

    private func selectServer(_ target: URL?) {
        server = target
        serverName = ""
        password = ""
        code = ""
        needsCode = false
        showLinkSignIn = false
        error = nil
        focus = target == nil ? .address : .email
    }

    func openLink() {
        guard !busy else { return }
        guard let url = URL(string: link.trimmingCharacters(in: .whitespacesAndNewlines)), let pairing = PairingLink(url) else {
            error = String(localized: "That is not a Mailsail sign-in link.")
            return
        }
        error = nil
        link = ""
        delegate.pendingPairing = pairing
    }

    func connect() async {
        guard !busy, !address.isEmpty else { return }
        busy = true
        defer { busy = false }
        error = nil
        do {
            let url = try ServerAddress.parse(address)
            let info = try await model.info(server: url)
            serverName = info.name
            server = url
            focus = .email
        } catch let e as ServerAddress.Problem {
            error = e.localizedDescription
        } catch {
            self.error = String(localized: "Could not reach a Mailsail server at that address.")
        }
    }

    func signIn(_ server: URL) async {
        guard canSignIn else { return }
        busy = true
        defer { busy = false }
        error = nil
        do {
            try await model.signIn(server: server, email: email.trimmingCharacters(in: .whitespaces), password: password,
                                   totpCode: needsCode ? code : nil)
            await delegate.enablePush()
            onFinished?()
        } catch let e as APIError where e.code == "totp_required" {
            if needsCode { error = e.message }
            needsCode = true
            focus = .code
        } catch {
            self.error = error.localizedDescription
        }
    }
}

private struct SignInArtwork: View {
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        let dark = scheme == .dark
        let sky = dark ? Color(red: 0.12, green: 0.20, blue: 0.33) : Color(red: 217/255, green: 235/255, blue: 1)
        VStack(spacing: 0) {
            Spacer(minLength: 30)
            MailsailMark(size: 74)
            Text("Mailsail")
                .font(.system(size: 29, weight: .bold))
                .padding(.top, 4)
            Text("Your mail, on your own server.")
                .font(.system(size: 14))
                .opacity(0.8)
                .padding(.top, 8)
            Spacer(minLength: 12)
            Color.clear
                .frame(height: 266)
                .overlay {
                    Image("Harbor")
                        .resizable()
                        .scaledToFill()
                }
                .clipped()
                .mask {
                    LinearGradient(stops: [
                        .init(color: .clear, location: 0),
                        .init(color: .black.opacity(dark ? 0.55 : 1), location: dark ? 0.5 : 0.12),
                        .init(color: .black.opacity(dark ? 0.8 : 1), location: 1)
                    ], startPoint: .top, endPoint: .bottom)
                }
                .accessibilityHidden(true)
        }
        .foregroundStyle(dark ? .white : Color(red: 0.07, green: 0.20, blue: 0.43))
        .background(LinearGradient(colors: [dark ? GmailPalette.surfaceSubtle : .white.opacity(0.5), .clear],
                                   startPoint: .top, endPoint: .center))
        .background(sky)
    }
}
