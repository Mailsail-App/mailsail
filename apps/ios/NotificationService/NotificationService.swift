#if os(iOS)
import Intents
#endif
import MailsailKit
import UserNotifications
import os

private let log = Logger(subsystem: "app.mailsail", category: "push")

/// Decrypts new-mail previews on the device. Pushes arrive with only the
/// stand-in "New mail" and the ciphertext in "m"; the relay, Apple and
/// the server's network never see the sender or subject in the clear. The
/// sender's picture comes from the user's own server.
final class NotificationService: UNNotificationServiceExtension {
    private var delivery: Delivery?

    override func didReceive(_ request: UNNotificationRequest, withContentHandler handler: @escaping (UNNotificationContent) -> Void) {
        let content = (request.content.mutableCopy() as? UNMutableNotificationContent) ?? UNMutableNotificationContent()
        let delivery = Delivery(content, handler)
        self.delivery = delivery
        let keychain = Keychain(accessGroup: Bundle.main.object(forInfoDictionaryKey: "MailsailKeychainGroup") as? String)
        guard let shown = PushNotificationContent(userInfo: request.content.userInfo, secrets: keychain) else {
            // Never log the payload: only that it could not be opened.
            log.error("push preview could not be decrypted; showing the stand-in")
            delivery.finish()
            return
        }
        content.title = shown.title
        content.subtitle = shown.subtitle
        content.body = shown.body
        content.threadIdentifier = shown.threadIdentifier
        content.userInfo = shown.userInfo
        content.categoryIdentifier = PushNotificationContent.category
        // New mail: one more on the icon until the app counts again.
        content.badge = NSNumber(value: UnreadBadge.next(in: keychain))
        delivery.sender = shown
        log.info("push preview decrypted")
        Task {
            delivery.finish(picture: await shown.picture(secrets: keychain))
        }
    }

    /// Out of time: show what there is rather than nothing.
    override func serviceExtensionTimeWillExpire() {
        delivery?.finish()
    }
}

/// Hands the notification to the system, once: from the task that loads the
/// picture, or when the time is up. It is complete before that task starts.
private final class Delivery: @unchecked Sendable {
    private let content: UNMutableNotificationContent
    private let handler: (UNNotificationContent) -> Void
    private let lock = NSLock()
    private var done = false
    /// Set once the preview is decrypted.
    var sender: PushNotificationContent?

    init(_ content: UNMutableNotificationContent, _ handler: @escaping (UNNotificationContent) -> Void) {
        self.content = content
        self.handler = handler
    }

    func finish(picture: Data? = nil) {
        let first = lock.withLock {
            defer { done = true }
            return !done
        }
        guard first else { return }
        guard let sender else { return handler(content) }
        handler(withPicture(sender, picture))
    }

    #if os(iOS)
    /// As from a person: their picture large, the app's icon small on it.
    /// Needs the Communication Notifications capability of the app.
    private func withPicture(_ sender: PushNotificationContent, _ picture: Data?) -> UNNotificationContent {
        let image = picture ?? SenderPicture.initial(name: sender.title, email: sender.fromEmail)
        let person = INPerson(personHandle: INPersonHandle(value: sender.fromEmail, type: .emailAddress), nameComponents: nil,
                              displayName: sender.title, image: image.map { INImage(imageData: $0) }, contactIdentifier: nil,
                              customIdentifier: sender.fromEmail)
        // Without the text: the system keeps what it is told here.
        let intent = INSendMessageIntent(recipients: nil, outgoingMessageType: .outgoingMessageText, content: nil, speakableGroupName: nil,
                                         conversationIdentifier: sender.threadIdentifier, serviceName: nil, sender: person, attachments: nil)
        let interaction = INInteraction(intent: intent, response: nil)
        interaction.direction = .incoming
        interaction.donate(completion: nil)
        do {
            return try content.updating(from: intent)
        } catch {
            log.error("no sender picture: \(error.localizedDescription, privacy: .public)")
            return content
        }
    }
    #else
    /// Beside the text. An initial there would say nothing.
    private func withPicture(_: PushNotificationContent, _ picture: Data?) -> UNNotificationContent {
        guard let picture else { return content }
        // The system moves the file away.
        let file = FileManager.default.temporaryDirectory.appending(path: "\(UUID().uuidString).png")
        do {
            try picture.write(to: file)
            content.attachments = [try UNNotificationAttachment(identifier: "sender", url: file)]
        } catch {
            log.error("no sender picture: \(error.localizedDescription, privacy: .public)")
        }
        return content
    }
    #endif
}
