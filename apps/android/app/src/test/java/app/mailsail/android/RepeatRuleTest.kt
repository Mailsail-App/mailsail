package app.mailsail.android

import app.mailsail.android.core.CalendarEvent
import app.mailsail.android.core.EventDraft
import app.mailsail.android.core.matchingRepeat
import app.mailsail.android.core.repeatKind
import java.time.Instant
import java.time.ZoneId
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/** Ported from MailsailKit's RepeatNameTests (iOS 1.0.7, #37). */
class RepeatRuleTest {
    /** Monday 28 December 2026, 09:30 in Los Angeles (17:30 UTC). */
    private val monday = Instant.parse("2026-12-28T17:30:00Z")
    private val la = ZoneId.of("America/Los_Angeles")

    private fun kind(rule: String, zone: ZoneId = la) = matchingRepeat(rule, monday, zone)

    @Test fun readsRulesThatSpellOutWhatIsImplied() {
        assertEquals("FREQ=WEEKLY", kind("FREQ=WEEKLY"))
        assertEquals("FREQ=WEEKLY", kind("FREQ=WEEKLY;BYDAY=MO"))
        assertEquals("FREQ=WEEKLY", kind("FREQ=WEEKLY;WKST=SU;INTERVAL=1;BYDAY=MO"))
        assertEquals("FREQ=WEEKLY", kind("freq=weekly;byday=mo"))
        assertEquals("FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR", kind("FREQ=WEEKLY;BYDAY=FR,MO,TU,WE,TH"))
        assertEquals("FREQ=DAILY", kind("FREQ=DAILY;INTERVAL=1"))
        assertEquals("FREQ=MONTHLY", kind("FREQ=MONTHLY;BYMONTHDAY=28"))
        assertEquals("FREQ=YEARLY", kind("FREQ=YEARLY;BYMONTH=12;BYMONTHDAY=28"))
        assertEquals("", kind(""))
    }

    @Test fun keepsOtherRulesCustom() {
        assertNull(kind("FREQ=WEEKLY;BYDAY=TU"))
        assertNull(kind("FREQ=WEEKLY;BYDAY=MO,WE"))
        assertNull(kind("FREQ=WEEKLY;INTERVAL=2;BYDAY=MO"))
        assertNull(kind("FREQ=WEEKLY;BYDAY=MO;COUNT=10"))
        assertNull(kind("FREQ=MONTHLY;BYMONTHDAY=1"))
        assertNull(kind("FREQ=MONTHLY;BYDAY=-1MO"))
        assertNull(kind("FREQ=DAILY;UNTIL=20270101T000000Z"))
        // In Tokyo the same moment is already Tuesday.
        assertNull(kind("FREQ=WEEKLY;BYDAY=MO", ZoneId.of("Asia/Tokyo")))
    }

    @Test fun anEventKnowsItsRepeat() {
        val e = CalendarEvent("c", "n", "n", start = monday, end = monday.plusSeconds(900), timeZone = "America/Los_Angeles",
            summary = "Standup", recurring = true, rrule = "FREQ=WEEKLY;BYDAY=MO")
        assertEquals("FREQ=WEEKLY", e.repeatKind())
        // The rule is kept as it was.
        val d = EventDraft.of(e)
        assertEquals("FREQ=WEEKLY;BYDAY=MO", d.rule)
        assertEquals("FREQ=WEEKLY", d.repeatKind)
        // A custom rule stays custom; no rule is none.
        assertNull(e.copy(rrule = "FREQ=WEEKLY;BYDAY=TU").repeatKind())
        assertNull(e.copy(rrule = null).repeatKind())
    }
}
