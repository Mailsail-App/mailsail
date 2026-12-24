import MailsailKit
import SwiftUI

/// Settings › Remote images: whose images are shown without asking.
struct ImageSendersView: View {
    let account: Account
    @State private var list: [String] = []
    @State private var failure: String?
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        Form {
            Section {
                if list.isEmpty {
                    Text("No senders yet. Choose “Always from this sender” in a message with blocked images.").foregroundStyle(.secondary)
                }
                ForEach(list, id: \.self) { address in
                    HStack {
                        Text(verbatim: address).lineLimit(1).truncationMode(.middle)
                        Spacer()
                        Button("Remove") { remove(address) }
                            .buttonStyle(.borderless)
                            .accessibilityIdentifier("removeImageSender")
                    }
                }
                if let failure { Text(failure).font(.footnote).foregroundStyle(.red) }
            } footer: {
                Text("Images from these senders are shown without asking, except in Junk. Loading them can tell the sender that you opened the message.")
            }
        }
        .settingsPage("Remote images")
        #if os(macOS)
        .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
        #endif
        .onAppear { list = (try? account.store.imageSenders()) ?? [] }
    }

    private func remove(_ address: String) {
        do {
            try account.store.setShowsImages(from: address, false)
            list = try account.store.imageSenders()
            failure = nil
        } catch {
            failure = error.localizedDescription
        }
    }
}
