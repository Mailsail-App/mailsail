import MailsailKit
import SwiftUI
import VisionKit

/// Connects to a server: by typing its address and signing in, or by
/// scanning the QR code under Security in the web app.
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
    @State var busy = false
    @State var error: String?
    @State var scanning = false

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    VStack(spacing: 12) {
                        Image(systemName: "sailboat.fill")
                            .font(.system(size: 44))
                            .foregroundStyle(.tint)
                            .accessibilityHidden(true)
                        Text("Mailsail")
                            .font(.largeTitle.bold())
                        Text("Your mail, on your own server.")
                            .foregroundStyle(.secondary)
                    }
                    .frame(maxWidth: .infinity)
                    .listRowBackground(Color.clear)
                }
                if let reason = model.signedOutReason {
                    Section {
                        Label(message(reason), systemImage: "info.circle")
                    }
                }
                if let server {
                    Section {
                        LabeledContent("Server", value: server.host() ?? server.absoluteString)
                        TextField("Email", text: $email)
                            .textContentType(.username)
                            .keyboardType(.emailAddress)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .accessibilityIdentifier("email")
                        SecureField("Password", text: $password)
                            .textContentType(.password)
                            .accessibilityIdentifier("password")
                        if needsCode {
                            TextField("Code from your authenticator app", text: $code)
                                .textContentType(.oneTimeCode)
                                .keyboardType(.numberPad)
                                .accessibilityIdentifier("totp")
                        }
                    } header: {
                        Text(serverName)
                    }
                    Section {
                        Button {
                            Task { await signIn(server) }
                        } label: {
                            HStack {
                                Text("Sign in")
                                if busy { Spacer(); ProgressView() }
                            }
                        }
                        .disabled(busy || email.isEmpty || password.isEmpty)
                        .accessibilityIdentifier("signIn")
                        Button("Use another server", role: .cancel) {
                            self.server = nil
                            error = nil
                        }
                    }
                } else {
                    Section {
                        TextField("mail.example.com", text: $address)
                            .keyboardType(.URL)
                            .textContentType(.URL)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .onSubmit { Task { await connect() } }
                            .accessibilityIdentifier("server")
                    } header: {
                        Text("Server address")
                    } footer: {
                        Text("The address you open Mailsail at in a browser.")
                    }
                    Section {
                        Button {
                            Task { await connect() }
                        } label: {
                            HStack {
                                Text("Continue")
                                if busy { Spacer(); ProgressView() }
                            }
                        }
                        .disabled(busy || address.isEmpty)
                        .accessibilityIdentifier("continue")
                        if DataScannerViewController.isSupported {
                            Button {
                                scanning = true
                            } label: {
                                Label("Scan the code from the web app", systemImage: "qrcode.viewfinder")
                            }
                        }
                    } footer: {
                        Text("In Mailsail on the web, open Security → Phones and computers → Sign in an app.")
                    }
                }
                if let error {
                    Section {
                        Text(error)
                            .foregroundStyle(.red)
                            .accessibilityIdentifier("error")
                    }
                }
            }
            .navigationBarTitleDisplayMode(.inline)
            .sheet(isPresented: $scanning) {
                QRScanner { url in
                    scanning = false
                    if let link = PairingLink(url) { delegate.pendingPairing = link }
                }
                .ignoresSafeArea()
            }
        }
    }

    func message(_ reason: AccountModel.SignedOutReason) -> LocalizedStringKey {
        switch reason {
        case .revoked: "This device was signed out, and the mail stored on it was erased."
        case .signedOut: "You signed out. The mail stored on this device was erased."
        case .deleted: "Your account was deleted."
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
