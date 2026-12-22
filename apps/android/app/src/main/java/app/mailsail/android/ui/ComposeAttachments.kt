package app.mailsail.android.ui

import android.content.Context
import android.graphics.Bitmap
import android.graphics.ImageDecoder
import android.net.Uri
import android.provider.OpenableColumns
import android.text.format.Formatter
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.AttachFile
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Image
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.mailsail.android.R
import app.mailsail.android.core.InlineImage
import app.mailsail.android.core.OutboxAttachment
import java.io.ByteArrayOutputStream
import java.nio.ByteBuffer
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** The files on a message being written, each with a button to take it off. */
@Composable
fun AttachmentChips(attachments: List<OutboxAttachment>, onRemove: (OutboxAttachment) -> Unit) {
    val context = LocalContext.current
    Row(
        Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(horizontal = 16.dp, vertical = 10.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        attachments.forEach { a ->
            Surface(
                shape = RoundedCornerShape(50),
                color = MaterialTheme.colorScheme.surfaceContainerHigh,
                modifier = Modifier.testTag("attachment"),
            ) {
                Row(Modifier.padding(start = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                    Icon(
                        if (a.type.startsWith("image/")) Icons.Default.Image else Icons.Default.AttachFile,
                        null,
                        Modifier.size(18.dp),
                        tint = MaterialTheme.colorScheme.primary,
                    )
                    Column(Modifier.padding(start = 8.dp).widthIn(max = 160.dp)) {
                        Text(a.name, style = MaterialTheme.typography.bodyMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        Text(
                            Formatter.formatShortFileSize(context, a.size),
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                    IconButton({ onRemove(a) }) {
                        Icon(Icons.Default.Close, stringResource(R.string.attach_remove, a.name), Modifier.size(18.dp))
                    }
                }
            }
        }
    }
}

/**
 * The photo and file pickers of compose. Each file picked is read into
 * memory; together they may come to at most [OutboxAttachment.MAX_TOTAL_SIZE].
 * Returns the two ways to open them: photos and videos, and any file.
 * Photos that every mail app shows come with their width, to go into the text.
 */
@Composable
fun rememberAttachmentPickers(
    scope: CoroutineScope,
    current: () -> List<OutboxAttachment>,
    onAdd: (OutboxAttachment, Int?) -> Unit,
    onError: (String) -> Unit,
): Pair<() -> Unit, () -> Unit> {
    val context = LocalContext.current
    fun take(uris: List<Uri>, photos: Boolean) = scope.launch {
        var total = current().sumOf { it.size }
        val tooBig = context.getString(R.string.attach_too_big, Formatter.formatShortFileSize(context, OutboxAttachment.MAX_TOTAL_SIZE))
        for (uri in uris) {
            // A file too big is turned down before it is read into memory.
            if (total + (fileSize(context, uri) ?: 0) > OutboxAttachment.MAX_TOTAL_SIZE) {
                onError(tooBig)
                return@launch
            }
            val (a, width) = withContext(Dispatchers.IO) {
                val file = readAttachment(context, uri)?.let { if (photos) InlinePhotos.asJpeg(it) else it }
                file to file?.takeIf { photos }?.let(InlinePhotos::width)
            }
            if (a == null) {
                onError(context.getString(R.string.attach_unreadable))
                continue
            }
            if (total + a.size > OutboxAttachment.MAX_TOTAL_SIZE) {
                onError(tooBig)
                return@launch
            }
            total += a.size
            onAdd(a, width)
        }
    }
    val media = rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia()) { take(it, true) }
    val files = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { take(it, false) }
    return Pair(
        { media.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageAndVideo)) },
        { files.launch(arrayOf("*/*")) },
    )
}

/** Images shown among the text of a message being written. */
object InlinePhotos {
    /** The formats every mail app shows. */
    private val shown = setOf("image/jpeg", "image/png", "image/gif")

    /** An image the right way up, no larger than [max] pixels, and its full width. */
    fun decode(data: ByteArray, max: Int): Pair<Bitmap, Int>? = runCatching {
        var full = android.util.Size(1, 1)
        val b = ImageDecoder.decodeBitmap(ImageDecoder.createSource(ByteBuffer.wrap(data))) { d, info, _ ->
            full = info.size
            d.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
            d.setTargetSampleSize((maxOf(info.size.width, info.size.height) / max).coerceAtLeast(1))
        }
        // The size given may be that before a photo is turned.
        val turned = (full.width > full.height) != (b.width > b.height) && b.width != b.height
        b to if (turned) full.height else full.width
    }.getOrNull()

    /** Its width in pixels; null when it cannot be shown in the text. */
    fun width(a: OutboxAttachment): Int? = if (a.type in shown) a.data?.let { decode(it, 64) }?.second else null

    /** HEIC photos are sent as JPEG, which every mail app opens. */
    fun asJpeg(a: OutboxAttachment): OutboxAttachment {
        if (a.type != "image/heic" && a.type != "image/heif") return a
        val (bitmap, _) = a.data?.let { decode(it, 8192) } ?: return a
        val out = ByteArrayOutputStream()
        bitmap.compress(Bitmap.CompressFormat.JPEG, 85, out)
        val data = out.toByteArray()
        return OutboxAttachment(name = a.name.substringBeforeLast('.') + ".jpg", type = "image/jpeg", size = data.size.toLong(), data = data)
    }
}

/** An image among the text. A tap offers to attach it instead, or to take it out. */
@Composable
fun InlineImageView(image: InlineImage, onAttach: () -> Unit, onRemove: () -> Unit) {
    var menu by remember { mutableStateOf(false) }
    val picture by produceState<Bitmap?>(null, image.id) {
        value = withContext(Dispatchers.IO) { image.file.data?.let { InlinePhotos.decode(it, 1200) }?.first }
    }
    Box(Modifier.padding(vertical = 6.dp).testTag("inlineImage")) {
        val b = picture
        val tap = Modifier.clickable(onClickLabel = stringResource(R.string.more)) { menu = true }
        if (b != null) {
            Image(
                b.asImageBitmap(), image.file.name,
                Modifier.widthIn(max = image.width.coerceAtLeast(48).dp).fillMaxWidth().aspectRatio(b.width.toFloat() / b.height).then(tap),
            )
        } else {
            Text(image.file.name, Modifier.then(tap).padding(12.dp), color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        DropdownMenu(menu, { menu = false }) {
            DropdownMenuItem({ Text(stringResource(R.string.image_attach)) }, { menu = false; onAttach() }, Modifier.testTag("imageAttach"))
            DropdownMenuItem({ Text(stringResource(R.string.image_remove)) }, { menu = false; onRemove() }, Modifier.testTag("imageRemove"))
        }
    }
}

/** A picked file's size, when its provider says. */
fun fileSize(context: Context, uri: Uri): Long? = runCatching {
    context.contentResolver.query(uri, arrayOf(OpenableColumns.SIZE), null, null, null)?.use { c ->
        if (c.moveToFirst() && !c.isNull(0)) c.getLong(0) else null
    }
}.getOrNull()

/** Reads a picked file, with its name and type. Null when it cannot be read. */
fun readAttachment(context: Context, uri: Uri): OutboxAttachment? = runCatching {
    val resolver = context.contentResolver
    var name: String? = null
    resolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { c ->
        if (c.moveToFirst()) name = c.getString(0)
    }
    val data = resolver.openInputStream(uri)?.use { it.readBytes() } ?: return@runCatching null
    OutboxAttachment(
        name = name ?: uri.lastPathSegment ?: "attachment",
        type = resolver.getType(uri) ?: "application/octet-stream",
        size = data.size.toLong(),
        data = data,
    )
}.getOrNull()
