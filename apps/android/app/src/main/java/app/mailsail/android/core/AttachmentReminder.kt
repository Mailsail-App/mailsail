package app.mailsail.android.core

/** Whether a message speaks of an attachment, in the apps' languages. MailsailKit has the same words. */
object AttachmentReminder {
    private const val WORDS = "attach|attached|attachments?|enclosed" +
        "|anhang|anhänge|angehängt|anbei|beigefügt" +
        "|adjunt[oa]s?|adjunté|ci-joint(?:e|s|es)?|pièces? jointes?" +
        "|allegat[oaie]|allego|anexos?|anexad[oa]s?|anexei" +
        "|вложени[а-я]*|прикрепл[а-я]*|прикрепил[а-я]*" +
        "|ekte|ekteki|ekli|ekledim|ilişikte"
    private val mention = Regex("(?<!\\p{L})(?:$WORDS)(?!\\p{L})|附件|附上|附檔|隨附|随附|添付|첨부")

    fun mentions(text: String) = mention.containsMatchIn(text.lowercase())
}
