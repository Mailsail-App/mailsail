import MailsailKit
import SwiftUI

/// The end of a message list: once on screen it reads more of the mail
/// stored here, then asks the server for older mail.
struct OlderMailRow: View {
    let loader: OlderLoader
    let ends: [(account: Account, end: MailPage.End)]
    /// Ask by itself; off for a filtered list, which might read a whole mailbox to find nothing.
    var automatic = true
    let readMore: () -> Void

    static func isNeeded(_ ends: [(account: Account, end: MailPage.End)]) -> Bool { ends.contains { !$0.end.isLast } }

    /// Something can still be read, or asked of a server that answers.
    private var open: Bool { ends.contains { $0.end.more || (!$0.end.older.isEmpty && !loader.failed.contains($0.account.id)) } }

    private var key: String {
        let pages = ends.map { "\($0.account.id) \($0.end.messages) \($0.end.more) \($0.end.older.map { "\($0.mailbox) \($0.before.timeIntervalSince1970)" })" }
        return "\(pages) \(loader.loading) \(loader.failed.sorted()) \(automatic)"
    }

    private func step() {
        if ends.contains(where: \.end.more) { readMore() } else { loader.load(ends) }
    }

    var body: some View {
        Group {
            if !open {
                VStack(spacing: 6) {
                    Text("Older mail could not be loaded.")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                    Button("Try again") { loader.retry() }
                        .buttonStyle(.borderless)
                        .accessibilityIdentifier("retryOlder")
                }
            } else if !automatic && !loader.loading {
                Button("Load older mail") { step() }.buttonStyle(.borderless)
            } else {
                ProgressView().controlSize(.small).accessibilityLabel("Loading older mail")
            }
        }
        .frame(maxWidth: .infinity, minHeight: 28)
        .padding(.vertical, 14)
        .padding(.horizontal, 24)
        .task(id: key) { if automatic, !loader.loading { step() } }
    }
}
