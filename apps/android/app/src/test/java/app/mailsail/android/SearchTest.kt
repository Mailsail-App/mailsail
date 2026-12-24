package app.mailsail.android

import app.mailsail.android.core.AttachmentReminder
import app.mailsail.android.core.SearchQuery
import java.time.Instant
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class SearchTest {
    @Test
    fun readsConditions() {
        val q = SearchQuery("from:ana subject:\"q3 plan\" has:attachment is:unread after:2026-11-01 before:2026-12-01 budget 预算")
        val conditions = listOf(
            mapOf("from" to "ana"), mapOf("subject" to "q3 plan"), mapOf("hasAttachment" to true), mapOf("notKeyword" to "\$seen"),
            mapOf("after" to "2026-11-02T00:00:00Z"), mapOf("before" to "2026-12-01T00:00:00Z"), mapOf("text" to "budget 预算"), mapOf("inMailbox" to "box"),
        )
        assertEquals(mapOf("operator" to "AND", "conditions" to conditions), q.filter("box"))
        assertEquals(mapOf("text" to "label:x before:soon"), SearchQuery("label:x before:soon").filter(null))
        assertEquals("trash", SearchQuery("in:Trash invoice").role)
        assertTrue(SearchQuery("  ").isEmpty)
    }

    @Test
    fun editsConditions() {
        assertEquals("from:\"Ana Lee\" hi is:unread ", SearchQuery.toggling("is:unread", "from:\"Ana Lee\" hi"))
        assertEquals("hi ", SearchQuery.toggling("is:unread", "is:unread hi"))
        assertEquals("hi from:\"Ana Lee\" ", SearchQuery.setting("from", "Ana Lee", "from:bo hi"))
        assertEquals("Ana Lee", SearchQuery.value("from", "hi from:\"Ana Lee\""))
        assertEquals("2026-12-17", SearchQuery.after(7, Instant.parse("2026-12-24T10:00:00Z")))
    }

    @Test
    fun noticesForgottenAttachments() {
        listOf(
            "See the attached file", "Im Anhang die Rechnung", "Te adjunto el informe", "ci-joint le devis", "In allegato", "Segue em anexo",
            "Файл во вложении", "Dosya ektedir, ekte", "详见附件", "添付します", "첨부합니다",
        ).forEach { assertTrue(it, AttachmentReminder.mentions(it)) }
        listOf("I am very attachable", "Hello there", "bereits erledigt").forEach { assertFalse(it, AttachmentReminder.mentions(it)) }
    }
}
