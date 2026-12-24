import MailsailKit
import SwiftUI
import UIKit

/// The share sheet's "Mailsail": a new message with what was shared.
final class ShareViewController: UIViewController {
    override func viewDidLoad() {
        super.viewDidLoad()
        let items = (extensionContext?.inputItems as? [NSExtensionItem]) ?? []
        let view = ShareView(
            secrets: Keychain(accessGroup: Bundle.main.object(forInfoDictionaryKey: "MailsailKeychainGroup") as? String),
            items: items,
            close: { [weak self] sent in
                if sent {
                    self?.extensionContext?.completeRequest(returningItems: nil)
                } else {
                    self?.extensionContext?.cancelRequest(withError: CocoaError(.userCancelled))
                }
            })
        let host = UIHostingController(rootView: view)
        addChild(host)
        host.view.frame = self.view.bounds
        host.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        self.view.addSubview(host.view)
        host.didMove(toParent: self)
        // Swiping down must not throw away what was typed.
        isModalInPresentation = true
    }
}

struct ShareView: View {
    let secrets: Keychain
    let items: [NSExtensionItem]
    /// Closes the sheet; true once the message is sent.
    let close: (Bool) -> Void

    @State private var logins: [ShareLogin] = []
    @State private var from: ShareLogin?
    @State private var sender: ShareSender?
    @State private var to = ""
    @State private var subject = ""
    @State private var text = ""
    @State private var files: [OutboxAttachment] = []
    @State private var found: [Address] = []
    @State private var loading = true
    @State private var sending = false
    @State private var problem: String?
    @FocusState private var addressing: Bool

    private var recipients: [Address] { MessageText.addresses(to) }

    /// What is being typed: the text after the last separator.
    private var typed: String {
        String(to.split(omittingEmptySubsequences: false) { $0 == "," || $0 == ";" || $0 == " " }.last ?? "")
    }

    var body: some View {
        NavigationStack {
            Form {
                if !loading, logins.isEmpty {
                    Text("Open Mailsail and sign in first.").foregroundStyle(.secondary)
                } else {
                    message
                }
            }
            .disabled(sending)
            .navigationTitle("New message")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { finish(sent: false) }.disabled(sending)
                }
                ToolbarItem(placement: .confirmationAction) {
                    if sending || loading {
                        ProgressView().accessibilityLabel(sending ? Text("Sending…") : Text("New message"))
                    } else {
                        Button("Send") { Task { await send() } }.disabled(recipients.isEmpty || sender == nil)
                    }
                }
            }
        }
        .task { await start() }
        .task(id: typed) { await look() }
        .onChange(of: from) { _, login in open(login) }
    }

    @ViewBuilder private var message: some View {
        if let problem {
            Section { Text(problem).font(.footnote).foregroundStyle(.red) }
        }
        Section {
            if logins.count > 1 {
                Picker("From", selection: $from) {
                    ForEach(logins) { Text(verbatim: $0.email).tag(Optional($0)) }
                }
            }
            TextField("To", text: $to)
                .keyboardType(.emailAddress)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .focused($addressing)
            ForEach(found, id: \.email) { a in
                Button { pick(a) } label: {
                    VStack(alignment: .leading, spacing: 1) {
                        Text(verbatim: a.display).font(.subheadline).foregroundStyle(.primary)
                        if a.display != a.email { Text(verbatim: a.email).font(.footnote).foregroundStyle(.secondary) }
                    }
                }
            }
            TextField("Subject", text: $subject)
        }
        Section {
            TextField("Message", text: $text, axis: .vertical).lineLimit(5...)
        }
        if !files.isEmpty {
            Section {
                ForEach(files) { file in
                    HStack {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(verbatim: file.name).font(.subheadline).lineLimit(1).truncationMode(.middle)
                            Text(Int64(file.size), format: .byteCount(style: .file)).font(.caption).foregroundStyle(.secondary)
                        }
                        Spacer()
                        Button { files.removeAll { $0.id == file.id } } label: { Image(systemName: "xmark").foregroundStyle(.secondary) }
                            .buttonStyle(.borderless)
                            .accessibilityLabel(Text("Remove \(file.name)"))
                    }
                }
            }
        }
    }

    private func start() async {
        guard loading else { return }
        ShareSender.cleanUp()
        logins = ShareLogin.all(in: secrets)
        from = logins.first
        guard !logins.isEmpty else {
            loading = false
            return
        }
        let shared = await SharedItems.load(items)
        // Added to anything typed meanwhile.
        text = [text, shared.text].filter { !$0.isEmpty }.joined(separator: "\n")
        if subject.isEmpty { subject = shared.subject }
        files = shared.files
        if let p = shared.problem { problem = p }
        loading = false
        addressing = true
    }

    private func open(_ login: ShareLogin?) {
        sender?.close()
        sender = nil
        found = []
        guard let login else { return }
        do {
            sender = try ShareSender(login, secrets: secrets)
        } catch {
            problem = error.localizedDescription
        }
    }

    private func look() async {
        let text = typed
        guard text.count >= 2, !MessageText.isAddress(text), let sender else {
            found = []
            return
        }
        try? await Task.sleep(for: .milliseconds(200))
        guard !Task.isCancelled else { return }
        let people = await sender.suggest(text)
        guard !Task.isCancelled else { return }
        var seen = Set(recipients.map { $0.email.lowercased() })
        found = Array(people.filter { seen.insert($0.email.lowercased()).inserted }.prefix(4))
    }

    private func pick(_ a: Address) {
        to = String(to.dropLast(typed.count)) + a.email + ", "
        found = []
    }

    private func send() async {
        guard let sender, !sending else { return }
        sending = true
        problem = nil
        do {
            try await sender.send(to: recipients, subject: subject, text: text, files: files)
            finish(sent: true)
        } catch {
            // Everything stays here to try again.
            problem = error.localizedDescription
            sending = false
        }
    }

    private func finish(sent: Bool) {
        sender?.close()
        close(sent)
    }
}
