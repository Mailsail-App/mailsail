package app.mailsail.android

import androidx.compose.ui.geometry.Rect
import app.mailsail.android.ui.canDrawWeb
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class HtmlBodyTest {
    @Test
    fun drawsOnlyWhatIsOnScreen() {
        assertTrue(canDrawWeb(Rect(47f, 967f, 1033f, 2424f)))
        // Nothing of it is on screen: below the viewport, not laid out yet, or a sliver that rounds to nothing.
        assertFalse(canDrawWeb(Rect.Zero))
        assertFalse(canDrawWeb(Rect(47f, 2424f, 1033f, 2424f)))
        assertFalse(canDrawWeb(Rect(47f, 5000f, 1033f, 2424f)))
        assertFalse(canDrawWeb(Rect(47f, 2423.6f, 1033f, 2424f)))
    }
}
