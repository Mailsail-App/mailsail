package app.mailsail.android.ui

import android.content.Context
import android.net.Uri
import android.provider.OpenableColumns
import android.text.format.Formatter
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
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
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.mailsail.android.R
import app.mailsail.android.core.OutboxAttachment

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
 */
@Composable
fun rememberAttachmentPickers(
    current: () -> List<OutboxAttachment>,
    onAdd: (OutboxAttachment) -> Unit,
    onError: (String) -> Unit,
): Pair<() -> Unit, () -> Unit> {
    val context = LocalContext.current
    fun take(uris: List<Uri>) {
        var total = current().sumOf { it.size }
        val tooBig = context.getString(R.string.attach_too_big, Formatter.formatShortFileSize(context, OutboxAttachment.MAX_TOTAL_SIZE))
        for (uri in uris) {
            // A file too big is turned down before it is read into memory.
            if (total + (fileSize(context, uri) ?: 0) > OutboxAttachment.MAX_TOTAL_SIZE) {
                onError(tooBig)
                return
            }
            val a = readAttachment(context, uri)
            if (a == null) {
                onError(context.getString(R.string.attach_unreadable))
                continue
            }
            if (total + a.size > OutboxAttachment.MAX_TOTAL_SIZE) {
                onError(tooBig)
                return
            }
            total += a.size
            onAdd(a)
        }
    }
    val media = rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia()) { take(it) }
    val files = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { take(it) }
    return Pair(
        { media.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageAndVideo)) },
        { files.launch(arrayOf("*/*")) },
    )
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
