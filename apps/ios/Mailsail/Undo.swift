import MailsailKit
import SwiftUI

/// "Archived", "Sent" and the like with a button to take it back, for a few
/// seconds at the bottom of the screen.
struct UndoBar: View {
    @Environment(AccountModel.self) private var model

    var body: some View {
        ZStack {
            if let offer = model.undoOffer {
                HStack(spacing: 16) {
                    Text(title(offer.kind)).foregroundStyle(Color(uiColor: .systemBackground))
                    Spacer(minLength: 0)
                    Button("Undo") { Task { await model.undo() } }
                        .fontWeight(.semibold)
                        .foregroundStyle(Color(uiColor: .systemBackground))
                        .frame(minHeight: 44)
                        .accessibilityIdentifier("undo")
                }
                .font(.subheadline)
                .padding(.horizontal, 18)
                .background(Color(uiColor: .label).opacity(0.92), in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                .frame(maxWidth: 480)
                .padding(.horizontal, 16)
                .padding(.bottom, 90)
                .transition(.move(edge: .bottom).combined(with: .opacity))
                .id(offer.id)
            }
        }
        .animation(.snappy(duration: 0.25), value: model.undoOffer)
        .onChange(of: model.undoOffer) { _, offer in
            if let offer { AccessibilityNotification.Announcement(title(offer.kind)).post() }
        }
    }

    private func title(_ kind: AccountModel.UndoOffer.Kind) -> String {
        switch kind {
        case .archived: String(localized: "Archived")
        case .trashed: String(localized: "Moved to Trash")
        case .sent: String(localized: "Message sent")
        case .snoozed: String(localized: "Snoozed")
        case .junk: String(localized: "Moved to Junk")
        case .notJunk: String(localized: "Moved to Inbox")
        }
    }
}

/// A draft tapped in a list, with the account it belongs to.
struct EditedDraft: Identifiable {
    var account: Account
    var email: Email
    var id: String { email.id }
}

/// Opens a draft in compose, fetching it first when it was written elsewhere.
struct DraftView: View {
    let edited: EditedDraft
    @Environment(\.dismiss) private var dismiss
    @State private var draft: OutboxDraft?
    @State private var failure: String?

    var body: some View {
        if let draft {
            ComposeView(account: edited.account, accountId: draft.item.accountId, draft: draft)
        } else {
            NavigationStack {
                Group {
                    if let failure {
                        ContentUnavailableView("The draft could not be opened", systemImage: "doc", description: Text(failure))
                    } else {
                        ProgressView()
                    }
                }
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) {
                        Button { dismiss() } label: { Image(systemName: "xmark") }.accessibilityLabel("Close")
                    }
                }
            }
            .task {
                do { draft = try await edited.account.sync.draft(for: edited.email) } catch { failure = error.localizedDescription }
            }
        }
    }
}
