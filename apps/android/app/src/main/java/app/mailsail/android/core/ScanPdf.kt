package app.mailsail.android.core

import java.io.ByteArrayOutputStream

/** Photographed pages as one PDF: each JPEG as it is, on a page as wide as A4. */
object ScanPdf {
    class Page(val jpeg: ByteArray, val width: Int, val height: Int)

    fun make(pages: List<Page>): ByteArray {
        val out = ByteArrayOutputStream()
        val offsets = mutableListOf<Int>()
        fun write(s: String) = out.write(s.toByteArray(Charsets.ISO_8859_1))
        fun obj(body: () -> Unit) {
            offsets += out.size()
            write("${offsets.size} 0 obj\n")
            body()
            write("\nendobj\n")
        }
        write("%PDF-1.4\n")
        obj { write("<< /Type /Catalog /Pages 2 0 R >>") }
        // Each page has three objects: itself, its drawing and its image.
        obj { write("<< /Type /Pages /Count ${pages.size} /Kids [${pages.indices.joinToString(" ") { "${3 + it * 3} 0 R" }}] >>") }
        pages.forEachIndexed { i, p ->
            val id = 3 + i * 3
            val height = 595 * p.height / p.width
            obj { write("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 $height] /Contents ${id + 1} 0 R /Resources << /XObject << /I ${id + 2} 0 R >> >> >>") }
            val draw = "q 595 0 0 $height 0 0 cm /I Do Q"
            obj { write("<< /Length ${draw.length} >>\nstream\n$draw\nendstream") }
            obj {
                write("<< /Type /XObject /Subtype /Image /Width ${p.width} /Height ${p.height} /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length ${p.jpeg.size} >>\nstream\n")
                out.write(p.jpeg)
                write("\nendstream")
            }
        }
        val start = out.size()
        write("xref\n0 ${offsets.size + 1}\n0000000000 65535 f \n")
        offsets.forEach { write("%010d 00000 n \n".format(java.util.Locale.ROOT, it)) }
        write("trailer\n<< /Size ${offsets.size + 1} /Root 1 0 R >>\nstartxref\n$start\n%%EOF\n")
        return out.toByteArray()
    }
}
