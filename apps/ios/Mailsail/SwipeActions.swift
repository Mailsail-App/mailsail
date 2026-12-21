import MailsailKit
import SwiftUI

/// What swiping a message in a list does. Each direction is chosen in
/// Settings; a full swipe runs it.
enum SwipeAction: String, CaseIterable, Identifiable {
    case archive, trash, readUnread, star, none

    var id: String { rawValue }

    /// Swiping left: archive, as in most mail apps.
    static let leftKey = "swipeLeftAction"
    static let leftDefault = SwipeAction.archive
    /// Swiping right: mark read or unread.
    static let rightKey = "swipeRightAction"
    static let rightDefault = SwipeAction.readUnread

    /// The name in Settings.
    var title: LocalizedStringKey {
        switch self {
        case .archive: "Move to Archive"
        case .trash: "Trash"
        case .readUnread: "Mark as read or unread"
        case .star: "Star or unstar"
        case .none: "None"
        }
    }

    var systemImage: String {
        switch self {
        case .archive: "archivebox"
        case .trash: "trash"
        case .readUnread: "envelope.badge"
        case .star: "star"
        case .none: "nosign"
        }
    }
}

/// Puts the swipe actions chosen in Settings on a message row.
struct MessageSwipeActions: ViewModifier {
    let conversation: Conversation
    let account: Account
    /// The message's account's Archive mailbox, if it has one.
    let archiveId: String?
    let onError: (Error) -> Void
    @Environment(AccountModel.self) private var model

    private var email: Email { conversation.email }
    /// Its messages in the listed mailbox, as they are now.
    private var members: [Email] { (try? account.store.emails(ids: conversation.memberIds)) ?? [email] }

    @AppStorage(SwipeAction.leftKey) private var left = SwipeAction.leftDefault
    @AppStorage(SwipeAction.rightKey) private var right = SwipeAction.rightDefault

    func body(content: Content) -> some View {
        content
            .swipeActions(edge: .leading, allowsFullSwipe: true) { button(right) }
            // A draft cannot be archived: it is deleted instead.
            .swipeActions(edge: .trailing, allowsFullSwipe: true) { button(email.isDraft ? .trash : left) }
    }

    /// The Archive mailbox to move to, unless the message is already there.
    private var archiveTarget: String? {
        guard let archiveId, !email.isDraft, !email.mailboxIds.contains(archiveId) else { return nil }
        return archiveId
    }

    @ViewBuilder private func button(_ action: SwipeAction) -> some View {
        let c = conversation, sync = account.sync
        switch action {
        case .archive:
            if let target = archiveTarget {
                Button {
                    run { try await model.archive(members, to: target, in: account) }
                } label: {
                    Label("Move to Archive", systemImage: "archivebox")
                }
                .tint(.green)
                .accessibilityIdentifier("swipeArchive")
            }
        case .trash:
            Button(role: .destructive) {
                run { try await model.trash(members, in: account) }
            } label: {
                Label("Trash", systemImage: "trash")
            }
            .accessibilityIdentifier("swipeTrash")
        case .readUnread:
            Button {
                run { try await sync.setUnread(c.isUnread ? members : [c.email], !c.isUnread) }
            } label: {
                Label(c.isUnread ? "Read" : "Unread", systemImage: c.isUnread ? "envelope.open" : "envelope.badge")
            }
            .tint(.indigo)
            .accessibilityIdentifier("swipeReadUnread")
        case .star:
            Button {
                run { try await sync.setFlagged(c.isFlagged ? account.store.conversation(of: c.email) : [c.email], !c.isFlagged) }
            } label: {
                Label(c.isFlagged ? "Unstar" : "Star", systemImage: c.isFlagged ? "star.slash" : "star.fill")
            }
            .tint(.orange)
            .accessibilityIdentifier("swipeStar")
        case .none:
            EmptyView()
        }
    }

    private func run(_ f: @escaping () async throws -> Void) {
        Task {
            do { try await f() } catch { onError(error) }
        }
    }
}

extension View {
    func messageSwipeActions(_ conversation: Conversation, account: Account, groups: [MailboxGroup], onError: @escaping (Error) -> Void) -> some View {
        let archiveId = groups.first { $0.accountId == conversation.email.accountId }?
            .mailboxes.first { $0.role == "archive" }?.id
        return modifier(MessageSwipeActions(conversation: conversation, account: account, archiveId: archiveId, onError: onError))
    }
}

/// Settings › Swipe actions: what swiping left and right does.
struct SwipeSettingsView: View {
    @AppStorage(SwipeAction.leftKey) private var left = SwipeAction.leftDefault
    @AppStorage(SwipeAction.rightKey) private var right = SwipeAction.rightDefault

    var body: some View {
        List {
            picker("Swipe left", selection: $left, identifier: "swipeLeft")
            picker("Swipe right", selection: $right, identifier: "swipeRight")
        }
        .listStyle(.insetGrouped)
        .navigationTitle("Swipe actions")
        .navigationBarTitleDisplayMode(.inline)
    }

    private func picker(_ title: LocalizedStringKey, selection: Binding<SwipeAction>, identifier: String) -> some View {
        Section {
            Picker(title, selection: selection) {
                ForEach(SwipeAction.allCases) { action in
                    Label(action.title, systemImage: action.systemImage).tag(action)
                }
            }
            .pickerStyle(.inline)
            .labelsHidden()
            .accessibilityIdentifier(identifier)
        } header: {
            Text(title)
        }
    }
}
