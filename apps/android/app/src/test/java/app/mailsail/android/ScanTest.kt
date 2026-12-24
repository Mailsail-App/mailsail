package app.mailsail.android

import app.mailsail.android.core.ScanPdf
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class ScanTest {
    @Test
    fun makesOnePdfOfAllPages() {
        val pdf = String(ScanPdf.make(listOf(ScanPdf.Page("one".toByteArray(), 100, 200), ScanPdf.Page("two".toByteArray(), 200, 100))), Charsets.ISO_8859_1)
        assertTrue(pdf.startsWith("%PDF-1.4\n") && pdf.endsWith("%%EOF\n"))
        assertTrue(pdf.contains("/Count 2 /Kids [3 0 R 6 0 R]") && pdf.contains("[0 0 595 1190]") && pdf.contains("[0 0 595 297]"))
        // The table points at every object.
        val table = pdf.substringAfter("xref\n0 9\n").lines().drop(1).take(8)
        table.forEachIndexed { i, line -> assertTrue(pdf.substring(line.take(10).toInt()).startsWith("${i + 1} 0 obj\n")) }
        assertEquals(pdf.indexOf("xref\n"), pdf.substringAfter("startxref\n").lines().first().toInt())
    }
}
