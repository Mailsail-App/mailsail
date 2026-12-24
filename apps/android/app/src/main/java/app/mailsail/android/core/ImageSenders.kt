package app.mailsail.android.core

private fun key(address: String) = "images:" + address.trim().lowercase()

/** Whether the remote images of a message show without asking. Not in Junk, where a sender's name proves the least. */
suspend fun MailDao.showsImages(email: Email): Boolean {
    val from = email.from?.email?.takeIf { it.isNotBlank() } ?: return false
    if (state(key(from)) == null) return false
    return roleId(email.accountId, "junk")?.let { it in email.mailboxIds } != true
}

/** Keeps the choice in the encrypted store of the account the sender writes to. */
suspend fun MailDao.setShowsImages(from: String, on: Boolean) = setState(key(from), if (on) "1" else null)
