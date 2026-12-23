package app.mailsail.android

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.BitmapShader
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Matrix
import android.graphics.Paint
import android.graphics.Shader
import android.graphics.Typeface
import androidx.compose.ui.graphics.toArgb
import app.mailsail.android.ui.avatarInitial
import app.mailsail.android.ui.avatarTint

/** Sender pictures for notifications, round as in the app. */
object SenderPicture {
    private const val EDGE = 192

    /** A picture cropped to a circle, on white; null when it cannot be read. */
    fun round(data: ByteArray): Bitmap? {
        val size = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeByteArray(data, 0, data.size, size)
        var sample = 1
        // Photos of contacts can be large.
        while (minOf(size.outWidth, size.outHeight) / (sample * 2) >= EDGE) sample *= 2
        val image = BitmapFactory.decodeByteArray(data, 0, data.size, BitmapFactory.Options().apply { inSampleSize = sample }) ?: return null
        val scale = EDGE / minOf(image.width, image.height).toFloat()
        val shader = BitmapShader(image, Shader.TileMode.CLAMP, Shader.TileMode.CLAMP).apply {
            setLocalMatrix(Matrix().apply {
                setScale(scale, scale)
                postTranslate((EDGE - image.width * scale) / 2, (EDGE - image.height * scale) / 2)
            })
        }
        return circle(Color.WHITE) { drawCircle(EDGE / 2f, EDGE / 2f, EDGE / 2f, Paint(Paint.ANTI_ALIAS_FLAG or Paint.FILTER_BITMAP_FLAG).apply { this.shader = shader }) }
    }

    /** The sender's initial, as the app draws it for one without a picture. */
    fun initial(name: String, email: String): Bitmap {
        val (background, letter) = avatarTint(name, email)
        return circle(background.toArgb()) {
            val paint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
                color = letter.toArgb()
                textAlign = Paint.Align.CENTER
                textSize = EDGE * 0.43f
                typeface = Typeface.create(Typeface.DEFAULT, Typeface.BOLD)
            }
            drawText(avatarInitial(name, email), EDGE / 2f, EDGE / 2f - (paint.ascent() + paint.descent()) / 2, paint)
        }
    }

    private fun circle(background: Int, body: Canvas.() -> Unit): Bitmap {
        val out = Bitmap.createBitmap(EDGE, EDGE, Bitmap.Config.ARGB_8888)
        Canvas(out).apply {
            drawCircle(EDGE / 2f, EDGE / 2f, EDGE / 2f, Paint(Paint.ANTI_ALIAS_FLAG).apply { color = background })
            body()
        }
        return out
    }
}
