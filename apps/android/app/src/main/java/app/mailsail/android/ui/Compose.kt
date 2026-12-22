package app.mailsail.android.ui

import android.content.Context
import android.net.Uri
import android.text.format.DateUtils
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.Send
import androidx.compose.material.icons.filled.AttachFile
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.KeyboardArrowUp
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material.icons.filled.Schedule
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.LifecycleEventEffect
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import androidx.navigation.NavHostController
import app.mailsail.android.R
import app.mailsail.android.core.Account
import app.mailsail.android.core.AccountModel
import app.mailsail.android.core.Address
import app.mailsail.android.core.ComposeBody
import app.mailsail.android.core.ComposeOriginal
import app.mailsail.android.core.ComposeState
import app.mailsail.android.core.ComposeText
import app.mailsail.android.core.Email
import app.mailsail.android.core.EmailHtml
import app.mailsail.android.core.InlineImage
import app.mailsail.android.core.OutboxAttachment
import app.mailsail.android.core.OutboxDraft
import app.mailsail.android.core.OutboxItem
import app.mailsail.android.core.Reply
import app.mailsail.android.core.discardDraft
import app.mailsail.android.core.draft
import app.mailsail.android.core.htmlSource
import app.mailsail.android.core.plainJson
import app.mailsail.android.core.replyRecipients
import app.mailsail.android.core.signatureBlock
import java.util.UUID
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** What compose starts from: at most one of these. */
data class ComposeStart(
    val reply: String? = null,
    val replyAll: Boolean = false,
    val forward: String? = null,
    /** A draft's row in Drafts. */
    val draft: String? = null,
    val mailto: String? = null,
) {
    /** [owner] is the signed-in account to write from, when not the one shown. */
    fun route(account: String, owner: String? = null): String {
        val q = listOf("reply" to reply, "all" to if (replyAll) "1" else null, "forward" to forward, "draft" to draft, "mailto" to mailto, "owner" to owner)
            .filter { it.second != null }.joinToString("&") { (k, v) -> "$k=${Uri.encode(v)}" }
        return "compose/${Uri.encode(account)}" + if (q.isEmpty()) "" else "?$q"
    }
}

/** A message being written. It outlives turning the phone, and is kept as a draft when compose closes. */
class ComposeModel : ViewModel() {
    var to by mutableStateOf("")
    var cc by mutableStateOf("")
    var bcc by mutableStateOf("")
    var subject by mutableStateOf("")
    /** The text, in pieces around [images]: one more piece than there are images. */
    val pieces = mutableStateListOf(TextFieldValue(""))
    val images = mutableStateListOf<InlineImage>()
    /** The piece the cursor is in. */
    var at = 0
    val attachments = mutableStateListOf<OutboxAttachment>()
    var original by mutableStateOf<ComposeOriginal?>(null)
    var ready by mutableStateOf(false)
    var error by mutableStateOf<String?>(null)
    var id: String = UUID.randomUUID().toString()
        private set

    private var createdAt = System.currentTimeMillis()
    private var replyEmailId: String? = null
    private var draftEmailId: String? = null
    private var inReplyTo: String? = null
    private var saved: Snapshot? = null
    private var saving: Job? = null
    private var closed = false
    private var loading: Job? = null
    private lateinit var model: AccountModel
    private lateinit var account: Account
    private lateinit var accountId: String

    val body get() = ComposeText.join(pieces.map { it.text })

    private fun write(text: String) {
        pieces.clear()
        images.clear()
        at = 0
        pieces += TextFieldValue(text)
    }

    /** Puts an image at the cursor. */
    fun insert(file: OutboxAttachment, width: Int) {
        val i = at.coerceIn(0, pieces.lastIndex)
        val f = pieces[i]
        pieces[i] = TextFieldValue(f.text.substring(0, f.selection.min).removeSuffix("\n"))
        pieces.add(i + 1, TextFieldValue(f.text.substring(f.selection.max).removePrefix("\n")))
        images.add(i, InlineImage(file, width))
        at = i + 1
    }

    /** Takes an image out of the text, joining the text around it. */
    fun remove(image: InlineImage) {
        val i = images.indexOfFirst { it.id == image.id }
        if (i < 0) return
        val before = pieces[i].text
        val after = pieces[i + 1].text
        val joined = if (before.isEmpty() || after.isEmpty()) before + after else before + "\n" + after
        pieces[i] = TextFieldValue(joined, TextRange(before.length))
        pieces.removeAt(i + 1)
        images.removeAt(i)
        if (at > i) at--
    }

    fun attachInstead(image: InlineImage) {
        remove(image)
        attachments += image.file.withCid(null)
    }

    /** Everything that is sent from this device. */
    val chosen get() = attachments + images.map { it.file }

    /** What is saved: when it differs from [saved] there is something to save. */
    data class Snapshot(
        val to: String, val cc: String, val bcc: String, val subject: String, val body: String,
        val files: List<String>, val original: ComposeOriginal?,
    )

    fun snapshot() = Snapshot(to, cc, bcc, subject, body, attachments.map { it.id } + images.map { it.id }, original)

    /** Fills in the message once. [storedId] names one kept before the system closed the app. */
    suspend fun start(context: Context, model: AccountModel, account: Account, accountId: String, from: ComposeStart, storedId: String?) {
        // Goes on when the screen is turned meanwhile.
        val job = loading ?: viewModelScope.launch { load(context.applicationContext, model, account, accountId, from, storedId) }.also { loading = it }
        job.join()
    }

    private suspend fun load(context: Context, model: AccountModel, account: Account, accountId: String, from: ComposeStart, storedId: String?) {
        this.model = model
        this.account = account
        this.accountId = accountId
        try {
            val stored = storedId?.let { account.mail.outboxItem(it) }?.takeIf { it.isDraft }
            when {
                stored != null -> take(OutboxDraft(stored, account.mail.attachments(stored.id)))
                from.draft != null -> {
                    val row = account.mail.emailNow(from.draft)
                    if (row == null) fail(context.getString(R.string.draft_failed)) else take(account.sync.draft(row))
                }
                from.reply != null -> withBody(from.reply)?.let { reply(context, it, from.replyAll) }
                from.forward != null -> withBody(from.forward)?.let { forward(context, it) }
                else -> {
                    write((from.mailto?.let(::mailto) ?: "") + signature())
                }
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            if (from.draft != null) fail(context.getString(R.string.draft_failed)) else error = e.message
        }
        saved = snapshot()
        ready = !closed
    }

    /** A draft that did not open must not be saved over. */
    private fun fail(message: String) {
        error = message
        closed = true
    }

    private suspend fun signature() = signatureBlock(account.mail.state("signature:$accountId"))

    /** The message, with its text: from the server when it is not here. */
    private suspend fun withBody(id: String): Email? {
        val e = account.mail.emailNow(id) ?: return null
        if (e.bodyText != null || e.bodyHtml != null) return e
        try {
            account.sync.fetchBody(e)
        } catch (c: CancellationException) {
            throw c
        } catch (_: Exception) {
            // Offline: answered without all of its text.
        }
        return account.mail.emailNow(id) ?: e
    }

    private fun take(d: OutboxDraft) {
        val item = d.item
        id = item.id
        createdAt = item.createdAt
        replyEmailId = item.replyEmailId
        draftEmailId = item.draftEmailId
        inReplyTo = item.inReplyTo
        subject = item.subject
        val state = item.composeState
        to = state?.to ?: field(item.to)
        cc = state?.cc ?: field(item.cc)
        bcc = state?.bcc ?: field(item.bcc)
        val byId = d.attachments.associateBy { it.id }
        val placed = state?.images.orEmpty()
        write("")
        ComposeText.split(state?.text ?: item.body).forEachIndexed { i, piece ->
            val p = placed.getOrNull(i - 1)
            val file = p?.let { byId[it.id] }
            if (i == 0) {
                pieces[0] = TextFieldValue(piece)
            } else if (file != null) {
                images += InlineImage(file, p.width)
                pieces += TextFieldValue(piece)
            } else {
                // An image that is gone leaves no gap.
                val last = pieces.last().text
                pieces[pieces.lastIndex] = TextFieldValue(if (last.isEmpty() || piece.isEmpty()) last + piece else last + "\n" + piece)
            }
        }
        original = state?.original
        val quoted = original?.quote?.files.orEmpty().map { it.id }.toSet()
        attachments.clear()
        val shown = images.map { it.id }.toSet()
        attachments += d.attachments.filter { it.id !in quoted && it.id !in shown }.map { it.withCid(null) }
    }

    private suspend fun reply(context: Context, e: Email, all: Boolean) {
        val (first, copied) = e.replyRecipients(account.mail.myAddresses(), all)
        to = field(first)
        cc = field(copied)
        subject = if (e.subject.lowercase().startsWith("re:")) e.subject else "Re: ${e.subject}"
        replyEmailId = e.id
        write(signature())
        val date = DateUtils.formatDateTime(context, e.receivedAt, DateUtils.FORMAT_SHOW_DATE or DateUtils.FORMAT_SHOW_TIME or DateUtils.FORMAT_SHOW_YEAR or DateUtils.FORMAT_ABBREV_MONTH)
        val header = context.getString(R.string.wrote, date, e.from?.let { a -> if (a.name.isNullOrBlank()) a.email else "${a.name} <${a.email}>" } ?: "")
        original = quoting(e, listOf(header), barred = true, text = Reply.body(plain(e), header))
    }

    private suspend fun forward(context: Context, e: Email) {
        subject = forwardSubject(e.subject)
        write(signature())
        original = quoting(e, forwardHeader(e), barred = false, text = forwardBody(e))
        // The message's files go along; they stay on the server.
        try {
            attachments += account.sync.attachments(e).filter { it.isFile }.map(OutboxAttachment::forwarding)
        } catch (c: CancellationException) {
            throw c
        } catch (_: Exception) {
            error = context.getString(R.string.attach_forward_failed)
        }
    }

    private suspend fun quoting(e: Email, header: List<String>, barred: Boolean, text: String): ComposeOriginal = withContext(Dispatchers.Default) {
        val html = e.htmlSource() ?: ("<div style=\"white-space:pre-wrap\">" + ComposeBody.escape(plain(e)) + "</div>")
        ComposeOriginal(e.id, html, ComposeBody.quote(EmailHtml.sanitize(html), e.files.orEmpty(), header, barred, text))
    }

    /** Fills in the fields a link names; returns its text. */
    private fun mailto(link: String): String {
        var text = ""
        val rest = link.substringAfter(':')
        val people = mutableListOf(Uri.decode(rest.substringBefore('?')))
        for (pair in rest.substringAfter('?', "").split('&')) {
            val value = Uri.decode(pair.substringAfter('=', ""))
            when (pair.substringBefore('=').lowercase()) {
                "to" -> people += value
                "cc" -> cc = value
                "subject" -> subject = value
                "body" -> text = value.replace("\r\n", "\n")
            }
        }
        to = people.filter { it.isNotEmpty() }.joinToString(", ")
        return text
    }

    private fun field(list: List<Address>) = list.joinToString("") { it.email + ", " }

    val recipients get() = parseAddresses(to) + parseAddresses(cc) + parseAddresses(bcc)

    private fun item(sendAt: Long? = null) = OutboxItem(
        id = id, accountId = accountId, to = parseAddresses(to), cc = parseAddresses(cc), subject = subject,
        body = ComposeBody.text(body, original?.quote, images), inReplyTo = inReplyTo, createdAt = createdAt, bcc = parseAddresses(bcc),
        bodyHtml = ComposeBody.html(body, original?.quote, images), replyEmailId = replyEmailId, draftEmailId = draftEmailId, sendAt = sendAt,
        compose = plainJson.encodeToString(ComposeState.serializer(), ComposeState(to, cc, bcc, body, original, images.map { ComposeState.Placed(it.id, it.width) })),
    )

    private fun files() = chosen + original?.quote?.files.orEmpty().map(OutboxAttachment::of)

    /** Keeps what changed as a draft. It goes on when compose closes. */
    fun save() {
        val now = snapshot()
        if (!ready || closed || now == saved) return
        saved = now
        val item = item()
        val files = files()
        val before = saving
        saving = model.scope.launch {
            before?.join()
            model.saveDraft(item, files, account)
        }
    }

    fun send(at: Long? = null) {
        if (closed) return
        closed = true
        val item = item(at)
        val files = files()
        val before = saving
        model.scope.launch {
            // A save still running must not bring the draft back.
            before?.join()
            model.send(item, files, account)
        }
    }

    fun discard() {
        if (closed) return
        closed = true
        val item = item()
        val before = saving
        model.scope.launch {
            before?.join()
            try {
                account.sync.discardDraft(item)
            } catch (e: Throwable) {
                model.handle(e, account)
            }
        }
    }

    override fun onCleared() = save()
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ComposeScreen(account: Account, model: AccountModel, nav: NavHostController, accountId: String, start: ComposeStart) {
    val context = LocalContext.current
    val m = viewModel { ComposeModel() }
    var storedId by rememberSaveable { mutableStateOf<String?>(null) }
    var showCc by rememberSaveable { mutableStateOf(false) }
    var attachMenu by remember { mutableStateOf(false) }
    var moreMenu by remember { mutableStateOf(false) }
    var scheduling by remember { mutableStateOf(false) }
    var focused by remember { mutableStateOf("") }
    val sender by produceState("", accountId) { value = account.mail.state("identityEmail:$accountId") ?: account.user.email }
    val (pickMedia, pickFiles) = rememberAttachmentPickers(
        scope = m.viewModelScope,
        current = { m.chosen },
        onAdd = { file, width ->
            if (width != null) m.insert(file, width) else m.attachments += file
            m.error = null
        },
        onError = { m.error = it },
    )
    LaunchedEffect(Unit) {
        m.start(context, model, account, accountId, start, storedId)
        storedId = m.id
        if (m.cc.isNotBlank() || m.bcc.isNotBlank()) showCc = true
        // Saved a moment after the typing stops.
        snapshotFlow { m.snapshot() }.collectLatest {
            kotlinx.coroutines.delay(1500)
            m.save()
        }
    }
    LifecycleEventEffect(Lifecycle.Event.ON_STOP) { m.save() }

    val canSend = m.ready && m.recipients.isNotEmpty()
    Scaffold(
        containerColor = MaterialTheme.colorScheme.background,
        topBar = {
            TopAppBar(
                title = {
                    Text(
                        stringResource(if (start.reply != null) R.string.reply else if (start.forward != null) R.string.forward else R.string.compose),
                        maxLines = 1, overflow = TextOverflow.Ellipsis,
                    )
                },
                colors = TopAppBarDefaults.topAppBarColors(containerColor = MaterialTheme.colorScheme.background),
                navigationIcon = { BackButton(nav) },
                actions = {
                    Box {
                        IconButton({ attachMenu = true }, Modifier.testTag("attach")) {
                            Icon(Icons.Default.AttachFile, stringResource(R.string.attach))
                        }
                        DropdownMenu(attachMenu, { attachMenu = false }) {
                            DropdownMenuItem(
                                text = { Text(stringResource(R.string.attach_photos)) },
                                onClick = { attachMenu = false; pickMedia() },
                                modifier = Modifier.testTag("attachPhoto"),
                            )
                            DropdownMenuItem(
                                text = { Text(stringResource(R.string.attach_file)) },
                                onClick = { attachMenu = false; pickFiles() },
                                modifier = Modifier.testTag("attachFile"),
                            )
                        }
                    }
                    IconButton(onClick = { m.send(); nav.popBackStack() }, enabled = canSend, modifier = Modifier.testTag("send")) {
                        Icon(
                            Icons.AutoMirrored.Filled.Send,
                            stringResource(R.string.send),
                            tint = if (canSend) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.4f),
                        )
                    }
                    Box {
                        IconButton({ moreMenu = true }, Modifier.testTag("composeMore")) {
                            Icon(Icons.Default.MoreVert, stringResource(R.string.more))
                        }
                        DropdownMenu(moreMenu, { moreMenu = false }) {
                            DropdownMenuItem(
                                text = { Text(stringResource(R.string.schedule_send)) },
                                leadingIcon = { Icon(Icons.Default.Schedule, null) },
                                enabled = canSend,
                                onClick = { moreMenu = false; scheduling = true },
                                modifier = Modifier.testTag("scheduleSend"),
                            )
                            DropdownMenuItem(
                                text = { Text(stringResource(R.string.discard_draft), color = MaterialTheme.colorScheme.error) },
                                leadingIcon = { Icon(Icons.Default.Delete, null, tint = MaterialTheme.colorScheme.error) },
                                onClick = { moreMenu = false; m.discard(); nav.popBackStack() },
                                modifier = Modifier.testTag("discardDraft"),
                            )
                        }
                    }
                },
            )
        },
    ) { pad ->
        Column(Modifier.padding(pad).imePadding().verticalScroll(rememberScrollState())) {
            Row(
                Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 14.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                FieldLabel(R.string.from)
                Text(sender, style = MaterialTheme.typography.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)

            AddressField(R.string.to, "to", m.to, { m.to = it }, { focused = "to" }) {
                IconButton({ showCc = !showCc }, Modifier.testTag("showCc")) {
                    Icon(
                        if (showCc) Icons.Default.KeyboardArrowUp else Icons.Default.KeyboardArrowDown,
                        stringResource(R.string.cc_bcc),
                        tint = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
            if (focused == "to") RecipientSuggestions(account, m.to) { m.to = it }
            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)

            if (showCc) {
                AddressField(R.string.cc, "cc", m.cc, { m.cc = it }, { focused = "cc" })
                if (focused == "cc") RecipientSuggestions(account, m.cc) { m.cc = it }
                HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                AddressField(R.string.bcc, "bcc", m.bcc, { m.bcc = it }, { focused = "bcc" })
                if (focused == "bcc") RecipientSuggestions(account, m.bcc) { m.bcc = it }
                HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
            }

            Box(
                Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 14.dp),
                contentAlignment = Alignment.CenterStart,
            ) {
                if (m.subject.isEmpty()) {
                    Text(stringResource(R.string.subject), style = MaterialTheme.typography.bodyLarge, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                BasicTextField(
                    value = m.subject,
                    onValueChange = { m.subject = it },
                    textStyle = MaterialTheme.typography.bodyLarge.copy(color = MaterialTheme.colorScheme.onSurface),
                    cursorBrush = SolidColor(MaterialTheme.colorScheme.primary),
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth().onFocusChanged { if (it.isFocused) focused = "" }.testTag("subjectField"),
                )
            }
            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)

            m.error?.let {
                Text(
                    it,
                    Modifier.padding(horizontal = 16.dp, vertical = 8.dp),
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.error,
                )
            }

            Box(Modifier.fillMaxWidth().padding(16.dp), contentAlignment = Alignment.TopStart) {
                if (m.images.isEmpty() && m.body.isEmpty()) {
                    Text(stringResource(R.string.compose_hint), style = MaterialTheme.typography.bodyLarge, color = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.7f))
                }
                Column {
                    m.pieces.forEachIndexed { i, piece ->
                        val image = m.images.getOrNull(i - 1)
                        key(image?.id ?: "start") {
                            if (image != null) InlineImageView(image, { m.attachInstead(image) }, { m.remove(image) })
                            BasicTextField(
                                value = piece,
                                onValueChange = { v -> if (i < m.pieces.size) m.pieces[i] = v },
                                enabled = m.ready,
                                textStyle = MaterialTheme.typography.bodyLarge.copy(color = MaterialTheme.colorScheme.onSurface, lineHeight = 24.sp),
                                cursorBrush = SolidColor(MaterialTheme.colorScheme.primary),
                                modifier = Modifier.fillMaxWidth()
                                    .heightIn(min = if (i < m.pieces.lastIndex) 24.dp else if (m.original == null) 240.dp else 120.dp)
                                    .onFocusChanged { if (it.isFocused) { focused = ""; m.at = i } }.testTag(if (i == 0) "bodyField" else "bodyField$i"),
                            )
                        }
                    }
                }
            }

            m.original?.let { o -> QuotePreview(account, o) { m.original = null } }

            // At the end, below the text.
            if (m.attachments.isNotEmpty()) AttachmentChips(m.attachments) { m.attachments.remove(it) }
        }
    }
    if (scheduling) {
        TimeDialog(stringResource(R.string.schedule_send), { scheduling = false }) { time ->
            m.send(time)
            nav.popBackStack()
        }
    }
}

@Composable
private fun FieldLabel(label: Int) {
    Text(stringResource(label), Modifier.width(64.dp), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
}

@Composable
private fun AddressField(label: Int, tag: String, value: String, onChange: (String) -> Unit, onFocus: () -> Unit, trailing: @Composable () -> Unit = {}) {
    Row(
        Modifier.fillMaxWidth().padding(start = 16.dp, end = 6.dp, top = 6.dp, bottom = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        FieldLabel(label)
        BasicTextField(
            value = value,
            onValueChange = onChange,
            textStyle = MaterialTheme.typography.bodyLarge.copy(color = MaterialTheme.colorScheme.onSurface),
            cursorBrush = SolidColor(MaterialTheme.colorScheme.primary),
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Email, autoCorrectEnabled = false),
            singleLine = true,
            modifier = Modifier.weight(1f).padding(vertical = 8.dp).onFocusChanged { if (it.isFocused) onFocus() }.testTag(tag),
        )
        trailing()
    }
}

/** The message answered or forwarded, as it will be sent below the text. */
@Composable
private fun QuotePreview(account: Account, original: ComposeOriginal, onRemove: () -> Unit) {
    val email by produceState<Email?>(null, original.emailId) { value = account.mail.emailNow(original.emailId) }
    Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp).testTag("quote")) {
        original.quote.header.forEach { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
        Box(Modifier.padding(start = if (original.quote.barred) 10.dp else 0.dp, top = 8.dp)) {
            val e = email
            if (e != null) HtmlBody(account, e, original.html)
            else Text(original.quote.text.trim(), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        TextButton(onRemove, Modifier.testTag("removeQuote")) { Text(stringResource(R.string.remove_quote)) }
    }
}
