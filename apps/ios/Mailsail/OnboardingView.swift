import MailsailKit
import SwiftUI
import VisionKit

/// Connects to a server: by typing its address and signing in, or by
/// scanning the QR code under Security in the web app.
struct OnboardingView: View {
    /// Signing in to one more account, in a sheet over the mail, rather than the first.
    var isAddingAccount = false
    /// Closes the sheet: after Cancel, or once the new account is signed in.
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
    @State var busy = false
    @State var error: String?
    @State var scanning = false

    private var isDefaultServer: Bool {
        server?.absoluteString.lowercased() == Self.defaultServerURL.absoluteString.lowercased()
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(spacing: 24) {
                    VStack(spacing: 12) {
                        Image(systemName: isAddingAccount ? "person.crop.circle.badge.plus" : "sailboat.fill")
                            .font(.system(size: 36, weight: .semibold))
                            .foregroundStyle(.white)
                            .frame(width: 72, height: 72)
                            .background(GmailPalette.sailBlue.gradient, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
                            .shadow(color: GmailPalette.sailBlue.opacity(0.28), radius: 14, y: 6)
                            .accessibilityHidden(true)
                        if isAddingAccount {
                            Text("Add another account")
                                .font(.title.bold())
                                .multilineTextAlignment(.center)
                            Text("Sign in to another Mailsail account on this device.")
                                .font(.subheadline)
                                .foregroundStyle(.secondary)
                                .multilineTextAlignment(.center)
                        } else {
                            Text("Mailsail")
                                .font(.largeTitle.bold())
                            Text("Your mail, on your own server.")
                                .font(.subheadline)
                                .foregroundStyle(.secondary)
                        }
                    }
                    .padding(.top, isAddingAccount ? 8 : 28)

                    if !isAddingAccount, let reason = model.signedOutReason {
                        HStack(spacing: 10) {
                            Image(systemName: "info.circle.fill").foregroundStyle(GmailPalette.accent)
                            Text(reason.message).font(.footnote).foregroundStyle(.primary)
                            Spacer()
                        }
                        .padding(14)
                        .background(GmailPalette.subtleCard, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                    }

                    VStack(spacing: 16) {
                        if let server {
                            if !isDefaultServer {
                                HStack {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(serverName.isEmpty ? (server.host() ?? "") : serverName)
                                            .font(.headline)
                                        Text(server.host() ?? server.absoluteString)
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                    }
                                    Spacer()
                                    Button("Change") {
                                        self.address = server.host() ?? ""
                                        self.server = nil
                                        self.needsCode = false
                                        self.error = nil
                                    }
                                    .font(.footnote.weight(.semibold))
                                }
                                .padding(.bottom, 4)
                            }

                            fieldBox(title: "Email") {
                                TextField("name@company.com", text: $email)
                                    .textContentType(.username)
                                    .keyboardType(.emailAddress)
                                    .textInputAutocapitalization(.never)
                                    .autocorrectionDisabled()
                                    .accessibilityIdentifier("email")
                            }

                            fieldBox(title: "Password") {
                                SecureField("Password", text: $password)
                                    .textContentType(.password)
                                    .submitLabel(.go)
                                    .onSubmit { Task { await signIn(server) } }
                                    .accessibilityIdentifier("password")
                            }

                            if needsCode {
                                fieldBox(title: "Two-step code") {
                                    TextField("Code from your authenticator app", text: $code)
                                        .textContentType(.oneTimeCode)
                                        .keyboardType(.numberPad)
                                        .accessibilityIdentifier("totp")
                                }
                            }

                            Button {
                                Task { await signIn(server) }
                            } label: {
                                HStack(spacing: 8) {
                                    if busy { ProgressView().tint(GmailPalette.onAccent) }
                                    Text(busy ? "Signing in…" : "Sign in").font(.subheadline.weight(.semibold))
                                }
                                .frame(maxWidth: .infinity)
                                .frame(height: 48)
                                .foregroundStyle(busy || email.isEmpty || password.isEmpty ? Color.secondary : GmailPalette.onAccent)
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(GmailPalette.accent)
                            .clipShape(Capsule())
                            .disabled(busy || email.isEmpty || password.isEmpty)
                            .accessibilityIdentifier("signIn")

                            if DataScannerViewController.isSupported {
                                Button {
                                    scanning = true
                                } label: {
                                    Label("Scan the code from the web app", systemImage: "qrcode.viewfinder")
                                        .font(.subheadline.weight(.medium))
                                        .frame(maxWidth: .infinity)
                                        .frame(height: 46)
                                }
                                .buttonStyle(.bordered)
                                .clipShape(Capsule())
                            }
                        } else {
                            fieldBox(title: "Server address", hint: "The address you open Mailsail at in a browser.") {
                                HStack(spacing: 6) {
                                    TextField("mail.example.com", text: $address)
                                        .keyboardType(.URL)
                                        .textContentType(.URL)
                                        .textInputAutocapitalization(.never)
                                        .autocorrectionDisabled()
                                        .onSubmit { Task { await connect() } }
                                        .accessibilityIdentifier("server")
                                    if !address.isEmpty {
                                        Button {
                                            address = ""
                                        } label: {
                                            Image(systemName: "xmark.circle.fill")
                                                .foregroundStyle(.secondary)
                                        }
                                        .buttonStyle(.plain)
                                        .accessibilityLabel("Clear")
                                    }
                                }
                            }

                            Button {
                                Task { await connect() }
                            } label: {
                                HStack(spacing: 8) {
                                    if busy { ProgressView().tint(GmailPalette.onAccent) }
                                    Text("Continue").font(.subheadline.weight(.semibold))
                                }
                                .frame(maxWidth: .infinity)
                                .frame(height: 48)
                                .foregroundStyle(busy || address.isEmpty ? Color.secondary : GmailPalette.onAccent)
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(GmailPalette.accent)
                            .clipShape(Capsule())
                            .disabled(busy || address.isEmpty)
                            .accessibilityIdentifier("continue")

                            if DataScannerViewController.isSupported {
                                Button {
                                    scanning = true
                                } label: {
                                    Label("Scan the code from the web app", systemImage: "qrcode.viewfinder")
                                        .font(.subheadline.weight(.medium))
                                        .frame(maxWidth: .infinity)
                                        .frame(height: 46)
                                }
                                .buttonStyle(.bordered)
                                .clipShape(Capsule())
                            }

                            Text("In Mailsail on the web, open Security → Phones and computers → Sign in an app.")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .multilineTextAlignment(.center)
                        }

                        if let error {
                            Text(error)
                                .font(.footnote)
                                .foregroundStyle(.red)
                                .multilineTextAlignment(.center)
                                .accessibilityIdentifier("error")
                        }
                    }
                    .padding(20)
                    .background(GmailPalette.subtleCard, in: RoundedRectangle(cornerRadius: 24, style: .continuous))

                    if isDefaultServer {
                        Button {
                            withAnimation(.snappy(duration: 0.2)) {
                                address = ""
                                server = nil
                                serverName = ""
                                needsCode = false
                                error = nil
                            }
                        } label: {
                            Label("Custom server", systemImage: "server.rack")
                                .font(.footnote.weight(.medium))
                                .foregroundStyle(.secondary)
                                .padding(.horizontal, 16)
                                .padding(.vertical, 10)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("customServer")
                    } else {
                        Button {
                            withAnimation(.snappy(duration: 0.2)) {
                                server = Self.defaultServerURL
                                serverName = ""
                                needsCode = false
                                error = nil
                            }
                        } label: {
                            Label("Use Mailsail Cloud", systemImage: "cloud")
                                .font(.footnote.weight(.medium))
                                .foregroundStyle(.secondary)
                                .padding(.horizontal, 16)
                                .padding(.vertical, 10)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("defaultServer")
                    }
                }
                .padding(.horizontal, 20)
                .padding(.bottom, 32)
            }
            // In the add-account sheet the keyboard covers Sign in; dragging the form puts it away.
            .scrollDismissesKeyboard(.interactively)
            .background(GmailPalette.canvas.ignoresSafeArea())
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                if isAddingAccount {
                    ToolbarItem(placement: .cancellationAction) {
                        Button("Cancel") { onFinished?() }
                            .accessibilityIdentifier("cancelAddAccount")
                    }
                }
            }
            .sheet(isPresented: $scanning) {
                QRScanner { url in
                    scanning = false
                    guard let link = PairingLink(url) else { return }
                    if isAddingAccount {
                        // Already in the add-account sheet: no second confirmation.
                        Task { await pair(link) }
                    } else {
                        delegate.pendingPairing = link
                    }
                }
                .ignoresSafeArea()
            }
        }
    }

    @ViewBuilder
    private func fieldBox<Content: View>(title: LocalizedStringKey, hint: LocalizedStringKey? = nil, @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title).font(.caption.weight(.semibold)).foregroundStyle(.secondary)
            content()
                .font(.body)
                .padding(.horizontal, 14)
                .frame(height: 46)
                .background(GmailPalette.canvas, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).stroke(Color.secondary.opacity(0.22), lineWidth: 1))
            if let hint {
                Text(hint).font(.caption2).foregroundStyle(.secondary)
            }
        }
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
        // Put the keyboard away now, so it does not stay up over the mailbox loading in.
        UIApplication.shared.sendAction(#selector(UIResponder.resignFirstResponder), to: nil, from: nil, for: nil)
        error = nil
        // The first sync of the new account shows the brand screen, not the inbox skeleton.
        if !isAddingAccount { delegate.splash.armForSignIn() }
        do {
            try await model.signIn(server: server, email: email.trimmingCharacters(in: .whitespaces), password: password,
                                   totpCode: needsCode ? code : nil)
            // Still "Signing in…" while this screen fades out to the mailbox.
            onFinished?()
            await delegate.enablePush()
        } catch let e as APIError where e.code == "totp_required" {
            delegate.splash.disarm()
            busy = false
            needsCode = true
            error = e.message
        } catch {
            delegate.splash.disarm()
            busy = false
            self.error = error.localizedDescription
        }
    }
}

extension OnboardingView {
    func pair(_ link: PairingLink) async {
        busy = true
        defer { busy = false }
        error = nil
        if !isAddingAccount { delegate.splash.armForSignIn() }
        do {
            try await model.pair(link)
            onFinished?()
            await delegate.enablePush()
        } catch {
            delegate.splash.disarm()
            self.error = error.localizedDescription
        }
    }
}

/// Scans the web app's sign-in QR code.
struct QRScanner: UIViewControllerRepresentable {
    var found: (URL) -> Void

    func makeUIViewController(context: Context) -> DataScannerViewController {
        let vc = DataScannerViewController(recognizedDataTypes: [.barcode(symbologies: [.qr])], isHighlightingEnabled: true)
        vc.delegate = context.coordinator
        try? vc.startScanning()
        return vc
    }

    func updateUIViewController(_: DataScannerViewController, context _: Context) {}

    func makeCoordinator() -> Coordinator { Coordinator(found: found) }

    final class Coordinator: NSObject, DataScannerViewControllerDelegate {
        let found: (URL) -> Void
        init(found: @escaping (URL) -> Void) { self.found = found }

        func dataScanner(_: DataScannerViewController, didAdd items: [RecognizedItem], allItems _: [RecognizedItem]) {
            for case .barcode(let code) in items {
                if let s = code.payloadStringValue, let url = URL(string: s), url.scheme == "mailsail" {
                    found(url)
                    return
                }
            }
        }
    }
}
