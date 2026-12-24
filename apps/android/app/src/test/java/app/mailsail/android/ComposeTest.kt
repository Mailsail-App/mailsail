package app.mailsail.android

import app.mailsail.android.core.moveTargets
import app.mailsail.android.core.ALL_HERE
import app.mailsail.android.core.OlderMail
import app.mailsail.android.core.SyncState
import app.mailsail.android.core.joinPages
import app.mailsail.android.core.labelOfList
import app.mailsail.android.core.olderMail
import app.mailsail.android.core.Mailbox
import app.mailsail.android.core.Conversation
import app.mailsail.android.core.MailPage
import app.mailsail.android.core.Address
import app.mailsail.android.core.ComposeBody
import app.mailsail.android.core.Email
import app.mailsail.android.core.EmailHtml
import app.mailsail.android.core.Part
import app.mailsail.android.core.Reply
import app.mailsail.android.core.RichText
import app.mailsail.android.core.SenderCount
import app.mailsail.android.core.joinConversations
import app.mailsail.android.core.rankPeople
import app.mailsail.android.ui.OpenedFiles
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ComposeTest {
    private fun mail(id: String, thread: String = "t", box: String = "inbox", at: Long = 0, from: String = "a@x.org", draft: Boolean = false, unread: Boolean = false) = Email(
        id = id, accountId = "acc", threadId = thread, receivedAt = at, fromName = null, fromEmail = from, to = emptyList(), cc = emptyList(),
        subject = "s", preview = "p", hasAttachment = false, isUnread = unread, isFlagged = false, mailboxIds = listOf(box), isDraft = draft,
    )

    @Test fun sanitizerDropsWhatRuns() {
        val r = EmailHtml.sanitize(
            """<p onclick="x()">Hi</p><script>alert(1)</script><iframe src="https://e.org"></iframe><a href="jav&#x61;script:x()">l</a>""" +
                """<a href="https://ok.org">ok</a><form action="/x"><input name="a"></form>""",
        )
        for (bad in listOf("onclick", "script", "alert", "iframe", "<form", "<input")) assertFalse(bad, r.html.contains(bad))
        assertTrue(r.html.contains("<a href=\"https://ok.org\">ok</a>"))
        assertTrue(r.html.contains("<p>Hi</p>"))
    }

    @Test fun sanitizerCountsAndRewritesImages() {
        val r = EmailHtml.sanitize("""<img src="cid:Logo@x"><img src="https://t.org/p.gif?a=1&amp;b=2"><div style="background:url(//t.org/b.png)">x</div>""")
        assertEquals(2, r.remoteImages)
        assertEquals(setOf("Logo@x"), r.cids)
        assertTrue(r.html.contains(EmailHtml.cidUrl("Logo@x")))
        assertEquals("Logo@x", EmailHtml.cid(EmailHtml.cidUrl("Logo@x")))
        assertNull(EmailHtml.cid("https://t.org/p.gif"))
    }

    @Test fun replyRecipients() {
        val from = Address("Ann", "ann@x.org")
        val me = Address(email = "me@x.org")
        val bob = Address(email = "bob@x.org")
        fun go(all: Boolean, f: Address = from, replyTo: List<Address> = emptyList()) =
            Reply.recipients(f, replyTo, listOf(me, bob), listOf(from), listOf("ME@x.org"), all)
        assertEquals(listOf(from) to emptyList<Address>(), go(false))
        assertEquals(listOf(from) to listOf(bob), go(true))
        assertEquals(listOf(bob), go(false, replyTo = listOf(bob)).first)
        // To mail of one's own, the answer goes to its recipients.
        assertTrue(bob in go(false, f = me).first)
    }

    @Test fun quotedText() {
        assertEquals("> a\n>> b", Reply.quote("a\n> b\n\n"))
        assertEquals("\n\nOn x:\n> hi\n", Reply.body("hi", "On x:"))
        assertEquals("", Reply.body(" ", "On x:"))
    }

    @Test fun quotedHtmlTakesItsImagesAlong() {
        val doc = EmailHtml.sanitize("""<b>Hi</b><img src="cid:logo">""")
        val q = ComposeBody.quote(doc, listOf(Part("blob", "image/png", "l.png", "Logo", "inline", 3)), listOf("On <x>:"), true, "\n\n> Hi")
        assertEquals(1, q.files.size)
        val html = ComposeBody.html(RichText.plain("a <b>\nhttps://x.org."), q)!!
        assertTrue(html.contains("cid:" + q.files[0].cid))
        assertFalse(html.contains(EmailHtml.CID_BASE))
        assertTrue(html.contains("a &lt;b&gt;"))
        assertTrue(html.contains("<a href=\"https://x.org\">https://x.org</a>."))
        assertTrue(html.contains("On &lt;x&gt;:"))
        assertNull(ComposeBody.html(RichText.plain("plain"), null))
    }

    @Test fun conversations() {
        val old = mail("1", at = 1, unread = true)
        val reply = mail("2", box = "sent", at = 2, from = "me@x.org")
        val draft = mail("3", box = "drafts", at = 3, draft = true)
        val binned = mail("4", box = "trash", at = 4)
        val c = joinConversations(listOf(old), mapOf(("acc" to "t") to listOf(old, reply, draft, binned)), setOf("trash")).single()
        assertEquals(3, c.count)
        assertEquals(listOf("1"), c.memberIds)
        assertTrue(c.hasDraft)
        assertTrue(c.isUnread)
        assertEquals(listOf("a@x.org", "me@x.org"), c.senders.map { it.email })
    }

    @Test fun suggestions() {
        val found = rankPeople("an", listOf(SenderCount("Ann Lee", "z@x.org", 3), SenderCount(null, "andy@x.org", 1), SenderCount("Bob", "b@x.org", 9)), listOf(Address(null, "andy@x.org")))
        assertEquals(listOf("andy@x.org", "z@x.org"), found.map { it.email })
    }

    @Test fun smallThings() {
        assertEquals(".._.._etc_passwd".trimStart('.'), OpenedFiles.safe("../../etc/passwd"))
        assertEquals("attachment", OpenedFiles.safe(".."))
    }

    @Test fun inboxesOfSeveralAccounts() {
        fun page(messages: Int, vararg at: Pair<String, Long>) = MailPage(at.map { (id, t) -> Conversation(id, mail(id, at = t)) }, messages)
        // The first has more to read: nothing older than its last is shown yet.
        val some = joinPages(listOf(page(2, "a" to 9, "b" to 5), page(2, "c" to 7, "d" to 1)), 2)
        assertEquals(listOf("a", "c", "b"), some.conversations.map { it.id })
        val all = joinPages(listOf(page(2, "a" to 9, "b" to 5), page(3, "c" to 7, "b" to 5, "d" to 1)), 300)
        assertEquals(listOf("a", "c", "b", "d"), all.conversations.map { it.id })
    }

    @Test fun inboxesNotDownloadedWhole() {
        fun page(older: Long?, vararg at: Pair<String, Long>) =
            MailPage(at.map { (id, t) -> Conversation(id, mail(id, at = t)) }, at.size, listOfNotNull(older?.let { OlderMail("in", "acc", it) }))
        val pages = listOf(page(5, "a" to 9, "b" to 5), page(null, "c" to 7, "d" to 1))
        assertEquals(listOf("a", "c", "b"), joinPages(pages, 300).conversations.map { it.id })
        // Its server does not answer: the other account's mail is not held back.
        assertEquals(listOf("a", "c", "b", "d"), joinPages(pages, 300, setOf(0)).conversations.map { it.id })
    }

    @Test fun whereTheStoredMailEnds() {
        fun state(vararg s: Pair<String, String>) = s.map { SyncState(it.first, it.second) }
        val account = "backfilled:acc" to "2026-11-01T00:00:00Z"
        assertEquals(OlderMail("in", "acc", 1793491200000), olderMail(state(account), "in", "acc"))
        assertEquals(1790812800000, olderMail(state(account, "older:in" to "2026-10-01T00:00:00Z"), "in", "acc")?.before)
        assertEquals(null, olderMail(state(account, "older:in" to ALL_HERE), "in", "acc"))
        // Recent mail is still coming, or an older version did not note how far it went.
        assertEquals(null, olderMail(emptyList(), "in", "acc"))
        assertEquals(null, olderMail(state("backfilled:acc" to "1"), "in", "acc"))
        assertEquals("acc" to "a:b", labelOfList("label:acc:a:b"))
        assertEquals(null, labelOfList("in"))
    }

    @Test fun mailboxesToMoveTo() {
        fun box(id: String, role: String?, account: String = "acc") = Mailbox(id, account, id, role, null, 0, 0, 0)
        val boxes = listOf(box("in", "inbox"), box("sent", "sent"), box("later", "snoozed"), box("work", null), box("x", null, "other"))
        assertEquals(listOf("work"), moveTargets(boxes, "acc", listOf("in")).map { it.id })
    }
}
