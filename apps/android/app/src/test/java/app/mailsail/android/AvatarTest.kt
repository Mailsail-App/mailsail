package app.mailsail.android

import app.mailsail.android.core.AvatarLoader
import app.mailsail.android.core.JmapClient
import app.mailsail.android.core.JmapError
import kotlinx.coroutines.test.runTest
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okio.Buffer
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.fail
import org.junit.Test
import java.io.IOException

class AvatarLoaderTest {
    @Test fun cachesPicturesAndMisses() = runTest {
        val pic = byteArrayOf(1, 2, 3)
        val counts = mutableMapOf<String, Int>()
        var clock = 0L
        val loader = AvatarLoader({ clock }) { path ->
            counts[path] = (counts[path] ?: 0) + 1
            when {
                path.contains("broken") -> throw IOException("down")
                path.contains("contact") -> pic
                else -> null
            }
        }

        assertNull(loader.cached("/jmap/avatar/contact/1"))
        assertSame(pic, loader.image("/jmap/avatar/contact/1"))
        assertSame(pic, loader.image("/jmap/avatar/contact/1"))
        assertSame(pic, loader.cached("/jmap/avatar/contact/1"))
        assertEquals(1, counts["/jmap/avatar/contact/1"])

        // A miss or a failure is not asked for again for an hour.
        repeat(2) {
            assertNull(loader.image("/jmap/avatar/bimi/none.example"))
            assertNull(loader.image("/jmap/avatar/bimi/broken.example"))
        }
        assertEquals(1, counts["/jmap/avatar/bimi/none.example"])
        assertEquals(1, counts["/jmap/avatar/bimi/broken.example"])
        clock += AvatarLoader.MISSING_FOR_MS + 1
        loader.image("/jmap/avatar/bimi/none.example")
        assertEquals(2, counts["/jmap/avatar/bimi/none.example"])
    }

    @Test fun keepsAtMostMaxImages() = runTest {
        val loader = AvatarLoader { byteArrayOf(9) }
        for (i in 0..AvatarLoader.MAX_IMAGES) loader.image("/jmap/avatar/contact/$i")
        assertNull(loader.cached("/jmap/avatar/contact/0"))
        assertArrayEquals(byteArrayOf(9), loader.cached("/jmap/avatar/contact/${AvatarLoader.MAX_IMAGES}"))
    }
}

class JmapAvatarTest {
    @Test fun fetchesWithTheDeviceKey() = runTest {
        val server = MockWebServer()
        server.enqueue(MockResponse().setBody(Buffer().write(byteArrayOf(7, 8))).setHeader("Content-Type", "image/png"))
        server.enqueue(MockResponse().setResponseCode(404))
        server.start()
        try {
            val client = JmapClient(server.url("/.well-known/jmap").toString(), "device-key")
            assertArrayEquals(byteArrayOf(7, 8), client.avatar("/jmap/avatar/contact/1?v=2"))
            val req = server.takeRequest()
            assertEquals("/jmap/avatar/contact/1?v=2", req.path)
            assertEquals("Bearer device-key", req.getHeader("Authorization"))
            assertNull(client.avatar("/jmap/avatar/bimi/none.example?s=x"))
            for (bad in listOf("https://evil.example/jmap/avatar/contact/1", "//evil.example/jmap/avatar/contact/1", "/jmap/download/x")) {
                try {
                    client.avatar(bad)
                    fail("$bad accepted")
                } catch (_: JmapError) {
                }
            }
        } finally {
            server.shutdown()
        }
    }
}
