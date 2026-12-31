package app.mailsail.android

import app.mailsail.android.core.breakableAddress
import app.mailsail.android.core.senderAddress
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Test

/** Ported from MailsailKit's MailDisplayTests (iOS 1.0.7, #36 and #41). */
class MailDisplayTest {
    @Test fun addressesBreakOnlyAfterAtAndDot() {
        val shown = breakableAddress("newsletter@weekly-byte.example")
        assertEquals("newsletter@\u200Bweekly\u2011byte.\u200Bexample", shown)
        assertFalse(shown.contains("-"))
        // Reads as the same address once the invisible breaks are gone.
        assertEquals("newsletter@weekly-byte.example", shown.replace("\u200B", "").replace("\u2011", "-"))
    }

    @Test fun composeShowsTheMailboxIdentity() {
        // A shared mailbox sends as itself, not as the signed-in user.
        assertEquals("sales@example.com", senderAddress("sales@example.com", null, "me@example.com"))
        assertEquals("me@example.com", senderAddress("me@example.com", null, "login@example.com"))
        // Not read yet: the mailbox's address when its name is one, else the user's.
        assertEquals("hello@example.com", senderAddress(null, "hello@example.com", "me@example.com"))
        assertEquals("me@example.com", senderAddress(null, "Sales", "me@example.com"))
        assertEquals("me@example.com", senderAddress("", null, "me@example.com"))
    }
}
