import MailsailKit
import SwiftUI

/// What a button under a message starts.
struct ReplyTarget: Identifiable {
    var email: Email
    var all = false
    var id: String { "\(email.id)-\(all)" }
}

/// One message of a conversation on its card: a line when folded, or the
/// sender, details, body and files.
struct MessageCard: View {
    let account: Account
    let email: Email
    let expanded: Bool
    /// The only message: it does not fold.
    let alone: Bool
    let toggle: () -> Void
    let reply: (ReplyTarget) -> Void
    let forward: (Email) -> Void
    let edit: (Email) -> Void
    let onMailto: (URL) -> Void
    let onError: (Error) -> Void
    @Environment(AccountModel.self) private var model
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var showDetails = false

    private var senderLayout: AnyLayout {
        typeSize.isAccessibilitySize
            ? AnyLayout(VStackLayout(alignment: .leading, spacing: 2))
            : AnyLayout(HStackLayout(alignment: .firstTextBaseline, spacing: 6))
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            if email.isDraft || !expanded {
                folded
            } else {
                header
                if showDetails { details }
                InvitationCard(account: account, email: email)
                content
                ReceivedAttachments(account: account, email: email)
            }
        }
        .padding(expanded && !email.isDraft ? 18 : 14)
        .frame(maxWidth: .infinity, minHeight: alone ? 320 : nil, alignment: .topLeading)
        .background(GmailPalette.readerCard, in: RoundedRectangle(cornerRadius: alone ? 28 : 22, style: .continuous))
        .padding(.horizontal, 8)
    }

    private var folded: some View {
        Button { email.isDraft ? edit(email) : toggle() } label: {
            HStack(alignment: .center, spacing: 12) {
                SenderAvatar(name: email.fromName ?? "", email: email.fromEmail ?? "", size: 36, picture: email.avatar)
                VStack(alignment: .leading, spacing: 2) {
                    senderLayout {
                        Group {
                            if email.isDraft {
                                Text("Draft").foregroundStyle(Color.red)
                            } else {
                                Text(email.from?.display ?? String(localized: "(no sender)"))
                            }
                        }
                        .font(.callout.weight(email.isUnread ? .semibold : .regular))
                        .lineLimit(1)
                        if !typeSize.isAccessibilitySize { Spacer(minLength: 4) }
                        Text(email.receivedAt, format: MessageRow.dateStyle(email.receivedAt))
                            .font(.footnote).foregroundStyle(.secondary).lineLimit(1).layoutPriority(1)
                    }
                    Text(email.preview).font(.footnote).foregroundStyle(.secondary).lineLimit(1)
                }
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier(email.isDraft ? "threadDraft" : "foldedMessage")
    }

    private var header: some View {
        HStack(alignment: .center, spacing: 12) {
            SenderAvatar(name: email.fromName ?? "", email: email.fromEmail ?? "", size: 42, picture: email.avatar)
                .onTapGesture { if !alone { toggle() } }
            VStack(alignment: .leading, spacing: 2) {
                senderLayout {
                    Text(email.from?.display ?? String(localized: "(no sender)"))
                        .font(.callout.weight(.semibold))
                        .lineLimit(typeSize.isAccessibilitySize ? 3 : 1)
                    Text(email.receivedAt, format: MessageRow.dateStyle(email.receivedAt))
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .layoutPriority(1)
                }
                .contentShape(Rectangle())
                .onTapGesture { if !alone { toggle() } }
                Button {
                    withAnimation(.easeInOut(duration: 0.16)) { showDetails.toggle() }
                } label: {
                    HStack(spacing: 4) {
                        Text(email.to.isEmpty ? String(localized: "to me") : String(localized: "To \(email.to.map(\.display).formatted(.list(type: .and)))"))
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                        Image(systemName: showDetails ? "chevron.up" : "chevron.down")
                            .font(.caption2)
                            .foregroundStyle(.secondary)
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }
            Spacer(minLength: 0)
            Button { reply(ReplyTarget(email: email)) } label: {
                Image(systemName: "arrowshape.turn.up.left")
                    .font(.system(size: 17, weight: .medium))
                    .foregroundStyle(.secondary)
                    .frame(width: 40, height: 40)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Reply")
            Menu {
                menu
            } label: {
                Image(systemName: "ellipsis")
                    .font(.system(size: 17, weight: .semibold))
                    .foregroundStyle(.secondary)
                    .frame(width: 40, height: 40)
                    .contentShape(Rectangle())
            }
            .accessibilityLabel("More")
            .accessibilityIdentifier("messageMore")
        }
    }

    @ViewBuilder private var menu: some View {
        Button { reply(ReplyTarget(email: email)) } label: { Label("Reply", systemImage: "arrowshape.turn.up.left") }
        if Reply.hasOthers(email, mine: (try? account.store.myAddresses()) ?? []) {
            Button { reply(ReplyTarget(email: email, all: true)) } label: { Label("Reply all", systemImage: "arrowshape.turn.up.left.2") }
        }
        Button { forward(email) } label: { Label("Forward", systemImage: "arrowshape.turn.up.right") }
        Divider()
        Button {
            act { try await account.sync.setFlagged(email, !email.isFlagged) }
        } label: {
            Label(email.isFlagged ? "Unstar" : "Star", systemImage: email.isFlagged ? "star.slash" : "star")
        }
        if !alone {
            Button(role: .destructive) {
                act { try await model.trash(email, in: account) }
            } label: {
                Label("Move to Trash", systemImage: "trash")
            }
        }
    }

    private var details: some View {
        VStack(alignment: .leading, spacing: 6) {
            if let addr = email.fromEmail { detailRow("From", addr) }
            if !email.to.isEmpty { detailRow("To", email.to.map(\.email).joined(separator: ", ")) }
            if !email.cc.isEmpty { detailRow("Cc", email.cc.map(\.email).joined(separator: ", ")) }
            detailRow("Date", email.receivedAt.formatted(date: .abbreviated, time: .shortened))
        }
        .font(.caption)
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(GmailPalette.readerBackground, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }

    @ViewBuilder private var content: some View {
        if let html = MessageHTML.source(email) {
            HTMLMessageBody(account: account, email: email, html: html, onMailto: onMailto)
        } else if let body = MessageText.plain(email) {
            Text(body)
                .font(.body)
                .lineSpacing(4)
                .textSelection(.enabled)
                .accessibilityIdentifier("body")
        } else if model.online {
            BodyPlaceholder()
        } else {
            Text(email.preview).foregroundStyle(.secondary)
            Text("The full message is not stored on this device.")
                .font(.footnote)
                .foregroundStyle(.secondary)
        }
    }

    private func detailRow(_ label: LocalizedStringKey, _ value: String) -> some View {
        HStack(alignment: .top, spacing: 8) {
            Text(label).foregroundStyle(.secondary).frame(width: 44, alignment: .leading)
            Text(value).foregroundStyle(.primary).textSelection(.enabled)
        }
    }

    private func act(_ f: @escaping () async throws -> Void) {
        Task { do { try await f() } catch { onError(error) } }
    }
}

/// Under search results: waiting for the server, or that it was not asked.
struct SearchStatus: View {
    let search: MailSearch

    var body: some View {
        Group {
            if search.searching {
                ProgressView().accessibilityLabel("Searching")
            } else if search.localOnly {
                Text("The server could not be reached. Only mail on this device was searched.")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 14)
        .padding(.horizontal, 24)
    }
}
