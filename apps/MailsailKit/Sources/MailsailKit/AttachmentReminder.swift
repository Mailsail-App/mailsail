import Foundation

/// Whether a message speaks of an attachment, in the apps' languages.
public enum AttachmentReminder {
    /// The Android app has the same words (core/AttachmentReminder.kt).
    static let words = "attach|attached|attachments?|enclosed"
        + "|anhang|anhänge|angehängt|anbei|beigefügt"
        + "|adjunt[oa]s?|adjunté|ci-joint(?:e|s|es)?|pièces? jointes?"
        + "|allegat[oaie]|allego|anexos?|anexad[oa]s?|anexei"
        + "|вложени[а-я]*|прикрепл[а-я]*|прикрепил[а-я]*"
        + "|ekte|ekteki|ekli|ekledim|ilişikte"

    public static func mentions(_ text: String) -> Bool {
        text.range(of: "(?<!\\p{L})(?:\(words))(?!\\p{L})|附件|附上|附檔|隨附|随附|添付|첨부", options: [.regularExpression, .caseInsensitive]) != nil
    }
}
