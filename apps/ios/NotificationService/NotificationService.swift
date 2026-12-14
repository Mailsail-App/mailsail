import MailsailKit
import UserNotifications
import os

private let log = Logger(subsystem: "app.mailsail", category: "push")

/// Decrypts new-mail previews on the device. Pushes arrive with only the
/// stand-in "New mail" and the ciphertext in "m"; the relay, Apple and
/// the server's network never see the sender or subject in the clear.
final class NotificationService: UNNotificationServiceExtension {
    var content: UNMutableNotificationContent?
    var deliver: ((UNNotificationContent) -> Void)?

    override func didReceive(_ request: UNNotificationRequest, withContentHandler handler: @escaping (UNNotificationContent) -> Void) {
        deliver = handler
        let content = (request.content.mutableCopy() as? UNMutableNotificationContent) ?? UNMutableNotificationContent()
        self.content = content
        let keychain = Keychain(accessGroup: Bundle.main.object(forInfoDictionaryKey: "MailsailKeychainGroup") as? String)
        if let shown = PushNotificationContent(userInfo: request.content.userInfo, secrets: keychain) {
            content.title = shown.title
            content.subtitle = shown.subtitle
            content.body = shown.body
            content.threadIdentifier = shown.threadIdentifier
            content.userInfo = shown.userInfo
            // New mail: one more on the icon until the app counts again.
            content.badge = NSNumber(value: UnreadBadge.next(in: keychain))
            log.info("push preview decrypted")
        } else {
            // Never log the payload: only that it could not be opened.
            log.error("push preview could not be decrypted; showing the stand-in")
        }
        handler(content)
    }

    /// Out of time: show the stand-in text rather than nothing.
    override func serviceExtensionTimeWillExpire() {
        if let content, let deliver { deliver(content) }
    }
}
