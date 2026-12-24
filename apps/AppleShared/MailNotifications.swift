import MailsailKit
import UserNotifications

/// The buttons on a new-mail notification: reply, archive and mark as read,
/// done without opening the app.
@MainActor
enum MailNotifications {
    private static let reply = "mail.reply", archive = "mail.archive", read = "mail.read"

    /// The notification service puts new mail in this category.
    static func register() {
        // What sends or files mail asks for the device to be unlocked.
        let actions = [
            UNTextInputNotificationAction(identifier: reply, title: String(localized: "Reply"), options: [.authenticationRequired],
                                          icon: UNNotificationActionIcon(systemImageName: "arrowshape.turn.up.left"),
                                          textInputButtonTitle: String(localized: "Send"), textInputPlaceholder: ""),
            UNNotificationAction(identifier: archive, title: String(localized: "Archive"), options: [.authenticationRequired],
                                 icon: UNNotificationActionIcon(systemImageName: "archivebox")),
            UNNotificationAction(identifier: read, title: String(localized: "Mark as read"), options: [.authenticationRequired],
                                 icon: UNNotificationActionIcon(systemImageName: "envelope.open")),
        ]
        UNUserNotificationCenter.current().setNotificationCategories([
            UNNotificationCategory(identifier: PushNotificationContent.category, actions: actions, intentIdentifiers: []),
        ])
    }

    /// Whether the notification was answered with one of the buttons.
    static func isAction(_ response: UNNotificationResponse) -> Bool { [reply, archive, read].contains(response.actionIdentifier) }

    /// Does what the button says. The system lets the app run until this returns.
    static func perform(_ response: UNNotificationResponse, model: AccountModel) async {
        let action = response.actionIdentifier
        let text = (response as? UNTextInputNotificationResponse)?.userText.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let info = response.notification.request.content.userInfo
        guard let id = info["emailId"] as? String else { return }
        let mailbox = info["accountId"] as? String
        if action == reply, text.isEmpty { return }
        do {
            let (owner, _) = await model.locate(email: id, mailbox: mailbox)
            guard let owner, let email = try owner.store.email(id) else { throw URLError(.cannotConnectToHost) }
            switch action {
            case reply:
                try await send(text, answering: email, from: owner, model: model)
                try? await owner.sync.setUnread(email, false)
            case archive:
                try await file(email, in: owner)
            default:
                try await owner.sync.setUnread(email, false)
            }
        } catch {
            // Nothing typed is lost; the unread count shows a message still unread.
            if action != read { await tell(action == reply ? text : nil, id: id, mailbox: mailbox) }
        }
        model.reshowUnreadBadge()
    }

    /// Archives the conversation's mail that is with this message, as in a list.
    private static func file(_ email: Email, in account: Account) async throws {
        guard let box = try account.store.mailboxes(account: email.accountId).first(where: { $0.role == "archive" })?.id else { throw URLError(.unknown) }
        let here = Set(email.mailboxIds)
        var all = try account.store.conversation(of: email).filter { !here.isDisjoint(with: $0.mailboxIds) }
        if !all.contains(where: { $0.id == email.id }) { all.append(email) }
        try await account.sync.move(all.filter { !$0.isDraft && !$0.mailboxIds.contains(box) }, to: box)
    }

    /// Sends a reply as compose would write it. Without a network it waits in the outbox.
    private static func send(_ text: String, answering email: Email, from account: Account, model: AccountModel) async throws {
        var e = email
        if MessageText.plain(e) == nil {
            try? await account.sync.fetchBody(e)
            e = try account.store.email(e.id) ?? e
        }
        let who = Reply.recipients(e, mine: (try? account.store.myAddresses()) ?? [], all: false)
        guard !who.to.isEmpty else { throw URLError(.badURL) }
        var typed = RichText(plain: text) + account.store.richSignature(account: e.accountId)
        var quote: ComposeBody.Quote?
        if let html = MessageHTML.source(e) {
            let doc = await Task.detached(priority: .userInitiated) { EmailHTML.sanitize(html) }.value
            let parts = doc.cids.isEmpty ? [] : (try? await account.sync.attachments(of: e)) ?? []
            quote = ComposeBody.Quote(doc, parts: parts, header: [MessageText.replyHeader(e)], barred: true, text: MessageText.replyBody(e))
        } else {
            typed = typed + RichText(plain: MessageText.replyBody(e))
        }
        try await model.send(account: e.accountId, loginAccountId: account.id, to: who.to, subject: MessageText.replySubject(e.subject),
                             body: ComposeBody.text(typed, quote: quote), bodyHTML: ComposeBody.html(typed, quote: quote),
                             inReplyTo: try? await account.sync.messageIdHeader(of: e), replyTo: e, attachments: quote?.files ?? [])
    }

    /// Says what was not done, with the text of a reply so it can be sent again.
    private static func tell(_ reply: String?, id: String, mailbox: String?) async {
        let content = UNMutableNotificationContent()
        content.title = reply == nil ? String(localized: "The message was not archived") : String(localized: "Your reply was not sent")
        content.body = reply ?? String(localized: "Open Mailsail and try again.")
        content.sound = .default
        content.userInfo = ["emailId": id, "accountId": mailbox ?? ""]
        try? await UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: "failed-\(id)", content: content, trigger: nil))
    }
}
