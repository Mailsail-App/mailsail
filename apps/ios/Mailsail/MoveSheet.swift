import MailsailKit
import SwiftUI

/// Picks the mailbox to move messages to.
struct MoveSheet: View {
    let account: Account
    let accountId: String
    /// Where the messages are now: not offered.
    let current: Set<String>
    let pick: (Mailbox) -> Void
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            List(MailboxStyle.moveTargets((try? account.store.mailboxes(account: accountId)) ?? [], from: current)) { m in
                Button {
                    dismiss()
                    pick(m)
                } label: {
                    Label {
                        Text(MailboxStyle.name(m)).foregroundStyle(.primary)
                    } icon: {
                        Image(systemName: MailboxStyle.icon(m.role)).foregroundStyle(.secondary)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("moveTarget")
            }
            .navigationTitle("Move to")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
            }
        }
        .presentationDetents([.medium, .large])
    }
}
