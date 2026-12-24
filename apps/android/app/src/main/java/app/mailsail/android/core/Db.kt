package app.mailsail.android.core

import android.content.Context
import androidx.room.ColumnInfo
import androidx.room.Dao
import androidx.room.Database
import androidx.room.Entity
import androidx.room.ForeignKey
import androidx.room.Index
import androidx.room.Insert
import androidx.room.OnConflictStrategy
import androidx.room.PrimaryKey
import androidx.room.Query
import androidx.room.Room
import androidx.room.RoomDatabase
import androidx.room.TypeConverter
import androidx.room.TypeConverters
import androidx.room.Upsert
import androidx.room.migration.Migration
import androidx.sqlite.db.SupportSQLiteDatabase
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.map
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.builtins.serializer
import net.zetetic.database.sqlcipher.SupportOpenHelperFactory
import java.io.File

@Entity(tableName = "mailbox", indices = [Index("accountId")])
data class Mailbox(
    @PrimaryKey val id: String,
    val accountId: String,
    val name: String,
    val role: String?,
    val parentId: String?,
    val sortOrder: Int,
    val totalEmails: Int,
    val unreadEmails: Int,
)

@Serializable
data class Address(val name: String? = null, val email: String) {
    val display get() = name?.takeIf { it.isNotEmpty() } ?: email
}

@Entity(tableName = "email", indices = [Index("receivedAt"), Index("accountId"), Index("threadId")])
data class Email(
    @PrimaryKey val id: String,
    val accountId: String,
    val threadId: String,
    /** Milliseconds since 1970. */
    val receivedAt: Long,
    val fromName: String?,
    val fromEmail: String?,
    val to: List<Address>,
    val cc: List<Address>,
    val subject: String,
    val preview: String,
    val hasAttachment: Boolean,
    val isUnread: Boolean,
    val isFlagged: Boolean,
    val mailboxIds: List<String>,
    /** Filled in the background for the last 30 days, so mail reads offline. */
    val bodyText: String? = null,
    val bodyHtml: String? = null,
    /** The keywords of the mailbox's labels it carries (not \$seen and the like). */
    @ColumnInfo(defaultValue = "[]") val labels: List<String> = emptyList(),
    /** Path on the server of the sender's picture (a contact photo or BIMI logo); null: draw initials. */
    val avatar: String? = null,
    /** Where the sender wants replies, when not at their own address. */
    @ColumnInfo(defaultValue = "[]") val replyTo: List<Address> = emptyList(),
    @ColumnInfo(defaultValue = "0") val isDraft: Boolean = false,
    /** Its attachments and inline images, known once its body is here. */
    val files: List<Part>? = null,
) {
    val from get() = fromEmail?.let { Address(fromName, it) }

    /** The files to offer for opening: not the images shown in the text. */
    val attachedFiles get() = files.orEmpty().filter { it.isFile }

    /** It carries a calendar part: ask for its [Invitation]. */
    val mayInvite get() = files.orEmpty().any { it.type.startsWith("text/calendar") || it.type == "application/ics" }
}

/** Every column of email but the bodies, which a list does not need. */
private const val LIGHT = "id, accountId, threadId, receivedAt, fromName, fromEmail, `to`, cc, subject, preview, hasAttachment, isUnread, isFlagged, " +
    "mailboxIds, NULL AS bodyText, NULL AS bodyHtml, labels, avatar, replyTo, isDraft, files"

/** A label of a mailbox: a name and colour for a keyword its messages carry. */
@Entity(tableName = "label", indices = [Index("accountId")])
data class Label(
    @PrimaryKey val id: String,
    val accountId: String,
    val name: String,
    val keyword: String,
    val color: String,
    /** Conversations with the label that have unread mail, outside Trash and Junk. */
    val unread: Int,
) {
    /** The id its mail is listed under, next to real mailboxes. */
    val listId get() = labelListId(accountId, keyword)

    /** The label as a mailbox to list. */
    fun asMailbox() = Mailbox(listId, accountId, name, "label", null, 0, 0, unread)
}

fun labelListId(account: String, keyword: String) = "label:$account:$keyword"

@Entity(tableName = "emailMailbox", primaryKeys = ["mailboxId", "emailId"], indices = [Index("emailId")])
data class EmailMailbox(val emailId: String, val mailboxId: String)

/** Ids of drafts the server does not have yet, in the list of emails. */
const val LOCAL_DRAFT = "draft:"

/** A message written in the app: a draft, or one waiting to be sent. */
@Entity(tableName = "outbox")
data class OutboxItem(
    @PrimaryKey val id: String,
    val accountId: String,
    val to: List<Address>,
    val cc: List<Address>,
    val subject: String,
    val body: String,
    val inReplyTo: String?,
    val createdAt: Long,
    val attempts: Int = 0,
    val lastError: String? = null,
    @ColumnInfo(defaultValue = "[]") val bcc: List<Address> = emptyList(),
    val bodyHtml: String? = null,
    /** The email this answers: the reply joins its thread. */
    val replyEmailId: String? = null,
    /** Still being written: kept, not sent. */
    @ColumnInfo(defaultValue = "0") val isDraft: Boolean = false,
    /** Its copy in the server's Drafts mailbox. */
    val draftEmailId: String? = null,
    /** Counts the saves of a draft; the server has [pushedRevision]. */
    @ColumnInfo(defaultValue = "0") val revision: Int = 0,
    @ColumnInfo(defaultValue = "0") val pushedRevision: Int = 0,
    /** Seconds the server waits before sending, in which it can be undone. */
    @ColumnInfo(defaultValue = "0") val hold: Int = 0,
    /** When to send it, in milliseconds since 1970; null: now. */
    val sendAt: Long? = null,
    /** What compose showed, as JSON of [ComposeState]. */
    val compose: String? = null,
) {
    val composeState: ComposeState? get() = compose?.let { runCatching { plainJson.decodeFromString(ComposeState.serializer(), it) }.getOrNull() }

    /** The id it is listed under in Drafts. */
    val rowId: String get() = draftEmailId ?: (LOCAL_DRAFT + id)

    /** The Message-ID it is sent with: lets a retry find a send that went through although the answer was lost. */
    val messageId get() = "$id@app.mailsail"
}

/**
 * A file sent with an outbox message. A file picked on the device is kept
 * here, in the encrypted store, until it is sent; one forwarded from another
 * message only names that message's part by its blobId.
 */
@Entity(
    tableName = "outboxAttachment",
    foreignKeys = [ForeignKey(entity = OutboxItem::class, parentColumns = ["id"], childColumns = ["outboxId"], onDelete = ForeignKey.CASCADE)],
    indices = [Index("outboxId")],
)
class OutboxAttachment(
    @PrimaryKey val id: String = java.util.UUID.randomUUID().toString(),
    val outboxId: String = "",
    val position: Int = 0,
    val name: String,
    val type: String,
    val size: Long,
    /** The file, for one picked on the device. */
    val data: ByteArray? = null,
    /** The server's blob: set once uploaded, or from the start for a forwarded file. */
    val blobId: String? = null,
    /** The Content-ID the HTML shows it by; null: an attachment. */
    val cid: String? = null,
) {
    fun copy(outboxId: String = this.outboxId, position: Int = this.position, blobId: String? = this.blobId) =
        OutboxAttachment(id, outboxId, position, name, type, size, data, blobId, cid)

    fun withCid(cid: String?) = OutboxAttachment(id, outboxId, position, name, type, size, data, blobId, cid)

    companion object {
        /** The most a message's files may add up to: the server takes messages up to 25 MB, and base64 makes files about a third larger. */
        const val MAX_TOTAL_SIZE = 18L * 1024 * 1024

        /** A file of another message, forwarded without downloading it. */
        fun forwarding(part: Part) = OutboxAttachment(name = part.name, type = part.type, size = part.size, blobId = part.blobId)

        fun of(f: QuoteFile) = OutboxAttachment(id = f.id, name = f.name, type = f.type, size = f.size, blobId = f.blobId, cid = f.cid)
    }
}

/** An attachment of a message on the server. */
@Serializable
data class Part(val blobId: String, val type: String, val name: String, val cid: String? = null, val disposition: String? = null, val size: Long = 0) {
    /** A file to open or save, rather than an image shown in the text. */
    val isFile get() = cid == null || disposition == "attachment"
}

@Entity(tableName = "syncState")
data class SyncState(@PrimaryKey val key: String, val value: String)

private val addressList = ListSerializer(Address.serializer())
private val stringList = ListSerializer(String.serializer())
private val partList = ListSerializer(Part.serializer())

class Converters {
    @TypeConverter fun fromAddresses(v: List<Address>): String = plainJson.encodeToString(addressList, v)
    @TypeConverter fun toAddresses(v: String): List<Address> = plainJson.decodeFromString(addressList, v)
    @TypeConverter fun fromStrings(v: List<String>): String = plainJson.encodeToString(stringList, v)
    @TypeConverter fun toStrings(v: String): List<String> = plainJson.decodeFromString(stringList, v)
    @TypeConverter fun fromParts(v: List<Part>?): String? = v?.let { plainJson.encodeToString(partList, it) }
    @TypeConverter fun toParts(v: String?): List<Part>? = v?.let { plainJson.decodeFromString(partList, it) }
}

data class Bodies(val id: String, val bodyText: String?, val bodyHtml: String?, val files: List<Part>?)

/** How much mail someone sent. */
data class SenderCount(val name: String?, val email: String, val n: Int)

@Dao
interface MailDao {
    @Query("SELECT * FROM mailbox ORDER BY accountId, sortOrder, name")
    fun mailboxes(): Flow<List<Mailbox>>

    /** Unread mail in the inboxes of this store: its part of the count on the app icon. */
    @Query("SELECT COALESCE(SUM(unreadEmails), 0) FROM mailbox WHERE role = 'inbox'")
    fun inboxUnread(): Flow<Int>

    @Query("SELECT * FROM mailbox WHERE id = :id")
    suspend fun mailbox(id: String): Mailbox?

    @Query("SELECT COUNT(*) FROM mailbox WHERE accountId = :account")
    suspend fun mailboxCount(account: String): Int

    @Query("SELECT id FROM mailbox WHERE accountId = :account AND role = :role LIMIT 1")
    suspend fun roleId(account: String, role: String): String?

    @Upsert
    suspend fun upsertMailboxes(m: List<Mailbox>)

    @Query("DELETE FROM mailbox WHERE accountId = :account")
    suspend fun deleteMailboxes(account: String)

    @Query(
        """SELECT email.* FROM email JOIN emailMailbox ON emailMailbox.emailId = email.id
           WHERE emailMailbox.mailboxId = :mailbox ORDER BY email.receivedAt DESC LIMIT :limit""",
    )
    fun emails(mailbox: String, limit: Int): Flow<List<Email>>

    /** [emails] from [since] on without their bodies, and drafts only on this device, for a list. */
    @Query(
        "SELECT $LIGHT FROM email WHERE id IN (SELECT emailId FROM emailMailbox WHERE mailboxId = :mailbox) " +
            "AND (receivedAt >= :since OR id LIKE 'draft:%') ORDER BY receivedAt DESC LIMIT :limit",
    )
    fun listed(mailbox: String, since: Long, limit: Int): Flow<List<Email>>

    /** The newest mail of every inbox in this store. */
    @Query(
        "SELECT $LIGHT FROM email WHERE id IN (SELECT em.emailId FROM emailMailbox em JOIN mailbox m ON m.id = em.mailboxId WHERE m.role = 'inbox') " +
            "AND receivedAt >= :since ORDER BY receivedAt DESC LIMIT :limit",
    )
    fun listedInboxes(since: Long, limit: Int): Flow<List<Email>>

    @Query("SELECT $LIGHT FROM email WHERE threadId IN (:threads) ORDER BY receivedAt")
    suspend fun threads(threads: List<String>): List<Email>

    @Query("SELECT * FROM email WHERE accountId = :account AND threadId = :threadId ORDER BY receivedAt")
    fun threadFlow(account: String, threadId: String): Flow<List<Email>>

    /** Mail stored here that has [like] in it, newest first: in [folder], or anywhere but Trash and Junk. */
    @Query(
        "SELECT $LIGHT FROM email WHERE accountId = :account AND " +
            "CASE WHEN :folder IS NULL THEN NOT EXISTS (SELECT 1 FROM emailMailbox em JOIN mailbox m ON m.id = em.mailboxId " +
            "WHERE em.emailId = email.id AND m.role IN ('trash', 'junk')) " +
            "ELSE EXISTS (SELECT 1 FROM emailMailbox em WHERE em.emailId = email.id AND em.mailboxId = :folder) END " +
            "AND (subject LIKE :like ESCAPE '\\' OR fromName LIKE :like ESCAPE '\\' OR fromEmail LIKE :like ESCAPE '\\' OR `to` LIKE :like ESCAPE '\\' " +
            "OR cc LIKE :like ESCAPE '\\' OR preview LIKE :like ESCAPE '\\' OR bodyText LIKE :like ESCAPE '\\') ORDER BY receivedAt DESC LIMIT 100",
    )
    suspend fun search(account: String, like: String, folder: String?): List<Email>

    @Query("SELECT $LIGHT FROM email WHERE id IN (:ids) ORDER BY receivedAt DESC")
    suspend fun light(ids: List<String>): List<Email>

    @Query("SELECT MAX(fromName) AS name, fromEmail AS email, COUNT(*) AS n FROM email WHERE fromEmail IS NOT NULL GROUP BY LOWER(fromEmail) ORDER BY n DESC LIMIT 2000")
    suspend fun senders(): List<SenderCount>

    @Query("SELECT $LIGHT FROM email WHERE id IN (SELECT emailId FROM emailMailbox em JOIN mailbox m ON m.id = em.mailboxId WHERE m.role = 'sent') ORDER BY receivedAt DESC LIMIT 1000")
    suspend fun sentMail(): List<Email>

    @Query("SELECT value FROM syncState WHERE `key` LIKE 'identityEmail:%'")
    suspend fun myAddresses(): List<String>

    @Query("SELECT * FROM mailbox WHERE accountId = :account")
    suspend fun mailboxesNow(account: String): List<Mailbox>

    @Query("UPDATE email SET isUnread = :unread WHERE id IN (:ids)")
    suspend fun setUnread(ids: List<String>, unread: Boolean)

    @Query("UPDATE email SET isFlagged = :flagged WHERE id IN (:ids)")
    suspend fun setFlagged(ids: List<String>, flagged: Boolean)

    @Query("SELECT * FROM email WHERE id = :id")
    fun email(id: String): Flow<Email?>

    @Query("SELECT * FROM label ORDER BY name COLLATE NOCASE")
    fun labels(): Flow<List<Label>>

    @Query("DELETE FROM label WHERE accountId = :account")
    suspend fun deleteLabels(account: String)

    @Insert(onConflict = OnConflictStrategy.REPLACE)
    suspend fun insertLabels(l: List<Label>)

    @Query("SELECT * FROM email WHERE accountId = :account AND threadId = :threadId ORDER BY receivedAt")
    suspend fun thread(account: String, threadId: String): List<Email>

    @Query("SELECT id FROM email WHERE accountId = :account")
    suspend fun emailIds(account: String): List<String>

    @Query("SELECT * FROM email WHERE id IN (:ids)")
    suspend fun emailsNow(ids: List<String>): List<Email>

    @Query("SELECT id FROM mailbox WHERE role IN ('trash', 'junk')")
    suspend fun awayIds(): List<String>

    @Query("SELECT * FROM email WHERE id = :id")
    suspend fun emailNow(id: String): Email?

    @Query("SELECT id, bodyText, bodyHtml, files FROM email WHERE id IN (:ids)")
    suspend fun bodies(ids: List<String>): List<Bodies>

    @Upsert
    suspend fun upsertEmails(e: List<Email>)

    @Query("DELETE FROM emailMailbox WHERE emailId IN (:ids)")
    suspend fun unlink(ids: List<String>)

    @Insert(onConflict = OnConflictStrategy.IGNORE)
    suspend fun link(l: List<EmailMailbox>)

    @Query("DELETE FROM email WHERE id IN (:ids)")
    suspend fun deleteEmailRows(ids: List<String>)

    @Query("DELETE FROM emailMailbox WHERE emailId IN (SELECT id FROM email WHERE accountId = :account)")
    suspend fun unlinkAccount(account: String)

    @Query("DELETE FROM email WHERE accountId = :account")
    suspend fun deleteAccountEmails(account: String)

    @Query(
        """SELECT id FROM email WHERE accountId = :account AND ((bodyText IS NULL AND bodyHtml IS NULL) OR files IS NULL)
           AND id NOT LIKE 'draft:%' AND receivedAt >= :since ORDER BY receivedAt DESC LIMIT :limit""",
    )
    suspend fun missingBodies(account: String, since: Long, limit: Int): List<String>

    @Query("UPDATE email SET bodyText = :text, bodyHtml = :html, files = :files WHERE id = :id")
    suspend fun setBody(id: String, text: String, html: String?, files: List<Part>?)

    @Query("UPDATE email SET isUnread = :unread WHERE id = :id")
    suspend fun setUnread(id: String, unread: Boolean)

    @Query(
        """UPDATE email SET isUnread = 0 WHERE accountId = :account AND isUnread
           AND id IN (SELECT emailId FROM emailMailbox WHERE mailboxId = :mailbox)""",
    )
    suspend fun markMailboxRead(account: String, mailbox: String)

    @Query("UPDATE email SET isFlagged = :flagged WHERE id = :id")
    suspend fun setFlagged(id: String, flagged: Boolean)

    // Clearing the cache: drafts only on this device stay.

    @Query("DELETE FROM emailMailbox WHERE emailId NOT LIKE 'draft:%'")
    suspend fun unlinkCached()

    @Query("DELETE FROM email WHERE id NOT LIKE 'draft:%'")
    suspend fun deleteCached()

    @Query("DELETE FROM syncState WHERE `key` LIKE 'email:%' OR `key` LIKE 'backfilled:%' OR `key` LIKE 'older:%' OR `key` LIKE 'calendar:%'")
    suspend fun forgetSynced()

    /** Drops the stored calendar months before a key. */
    @Query("DELETE FROM syncState WHERE `key` LIKE 'calendar:month:%' AND `key` < :before")
    suspend fun forgetMonths(before: String)

    @Query("SELECT COUNT(*) FROM email")
    suspend fun emailCount(): Int

    @Query("SELECT value FROM syncState WHERE `key` = :key")
    suspend fun state(key: String): String?

    /** Senders whose remote images are shown without asking; see [showsImages]. */
    @Query("SELECT SUBSTR(`key`, 8) FROM syncState WHERE `key` LIKE 'images:%' ORDER BY `key`")
    fun imageSenders(): Flow<List<String>>

    /** Every stored state whose key starts with [prefix]. */
    @Query("SELECT * FROM syncState WHERE `key` LIKE :prefix || '%' ORDER BY value, `key`")
    fun states(prefix: String): Flow<List<SyncState>>

    /** How far back each mailbox and account was downloaded. */
    @Query("SELECT * FROM syncState WHERE `key` LIKE 'older:%' OR `key` LIKE 'backfilled:%'")
    fun edges(): Flow<List<SyncState>>

    @Query("SELECT * FROM syncState WHERE `key` IN ('older:' || :mailbox, 'backfilled:' || :account)")
    suspend fun edgesNow(mailbox: String, account: String): List<SyncState>

    @Query("DELETE FROM syncState WHERE `key` IN (SELECT 'older:' || id FROM mailbox WHERE accountId = :account) OR `key` LIKE 'older:label:' || :account || ':%'")
    suspend fun forgetOlder(account: String)

    @Query("SELECT accountId FROM mailbox UNION SELECT accountId FROM email UNION SELECT accountId FROM label")
    suspend fun storedAccounts(): List<String>

    @Upsert
    suspend fun putState(s: SyncState)

    @Query("DELETE FROM syncState WHERE `key` = :key")
    suspend fun clearState(key: String)

    @Upsert
    suspend fun enqueue(o: OutboxItem)

    @Query("SELECT * FROM outbox WHERE id = :id")
    suspend fun outboxItem(id: String): OutboxItem?

    @Query("SELECT * FROM outbox WHERE isDraft AND draftEmailId = :emailId LIMIT 1")
    suspend fun draftOf(emailId: String): OutboxItem?

    @Query("SELECT * FROM outbox WHERE isDraft AND accountId = :account")
    suspend fun drafts(account: String): List<OutboxItem>

    /** Drafts with changes the server does not have. */
    @Query("SELECT id FROM outbox WHERE isDraft AND revision <> pushedRevision ORDER BY createdAt")
    suspend fun unsavedDrafts(): List<String>

    @Query("SELECT * FROM outbox WHERE NOT isDraft ORDER BY createdAt")
    suspend fun outbox(): List<OutboxItem>

    @Query("SELECT COUNT(*) FROM outbox WHERE NOT isDraft")
    fun outboxCount(): Flow<Int>

    @Query("DELETE FROM outbox WHERE id = :id")
    suspend fun forget(id: String)

    @Query("DELETE FROM outbox WHERE id = :id AND NOT isDraft")
    suspend fun sent(id: String)

    @Insert
    suspend fun addAttachments(a: List<OutboxAttachment>)

    @Query("SELECT * FROM outboxAttachment WHERE outboxId = :id ORDER BY position")
    suspend fun attachments(id: String): List<OutboxAttachment>

    @Query("SELECT id FROM outboxAttachment WHERE outboxId = :id")
    suspend fun attachmentIds(id: String): List<String>

    @Query("DELETE FROM outboxAttachment WHERE id IN (:ids)")
    suspend fun removeAttachments(ids: List<String>)

    @Query("UPDATE outboxAttachment SET position = :position, cid = :cid WHERE id = :id")
    suspend fun placeAttachment(id: String, position: Int, cid: String?)

    @Query("UPDATE outboxAttachment SET blobId = :blobId WHERE id = :id")
    suspend fun uploaded(id: String, blobId: String)

    /** Uploads the server no longer keeps: the files go up again on the next try. */
    @Query("UPDATE outboxAttachment SET blobId = NULL WHERE outboxId = :id AND data IS NOT NULL")
    suspend fun forgetUploads(id: String)

    @Query("DELETE FROM outboxAttachment WHERE outboxId = :id")
    suspend fun dropAttachments(id: String)

    @Query("UPDATE outbox SET attempts = attempts + 1, lastError = :error WHERE id = :id")
    suspend fun failed(id: String, error: String?)
}

@Database(entities = [Mailbox::class, Email::class, EmailMailbox::class, OutboxItem::class, SyncState::class, Label::class, OutboxAttachment::class], version = 5)
@TypeConverters(Converters::class)
abstract class MailDb : RoomDatabase() {
    abstract fun mail(): MailDao

    companion object {
        init {
            System.loadLibrary("sqlcipher")
        }

        /**
         * The local cache: an SQLCipher database, so mail on the device is
         * encrypted at rest with a key kept by the Keystore. The key is 32
         * random bytes, so it is given raw (x'…'): no passphrase derivation
         * on every open.
         */
        fun open(context: Context, file: File, key: ByteArray): MailDb {
            require(key.size == 32) { "the store key is 32 bytes" }
            val raw = "x'" + key.joinToString("") { "%02x".format(it) } + "'"
            return Room.databaseBuilder(context, MailDb::class.java, file.path)
                .openHelperFactory(SupportOpenHelperFactory(raw.toByteArray()))
                .addMigrations(LABELS, AVATAR, ATTACHMENTS, DRAFTS)
                .build()
        }

        /** Version 2: labels, and the label keywords of each email. */
        val LABELS = object : Migration(1, 2) {
            override fun migrate(db: SupportSQLiteDatabase) {
                db.execSQL(
                    "CREATE TABLE IF NOT EXISTS `label` (`id` TEXT NOT NULL, `accountId` TEXT NOT NULL, `name` TEXT NOT NULL, " +
                        "`keyword` TEXT NOT NULL, `color` TEXT NOT NULL, `unread` INTEGER NOT NULL, PRIMARY KEY(`id`))",
                )
                db.execSQL("CREATE INDEX IF NOT EXISTS `index_label_accountId` ON `label` (`accountId`)")
                db.execSQL("ALTER TABLE `email` ADD COLUMN `labels` TEXT NOT NULL DEFAULT '[]'")
            }
        }

        /** Version 3: the sender's picture of each email. */
        val AVATAR = object : Migration(2, 3) {
            override fun migrate(db: SupportSQLiteDatabase) {
                db.execSQL("ALTER TABLE `email` ADD COLUMN `avatar` TEXT")
            }
        }

        /** Version 4: the files of outbox messages. */
        val ATTACHMENTS = object : Migration(3, 4) {
            override fun migrate(db: SupportSQLiteDatabase) {
                db.execSQL(
                    "CREATE TABLE IF NOT EXISTS `outboxAttachment` (`id` TEXT NOT NULL, `outboxId` TEXT NOT NULL, `position` INTEGER NOT NULL, " +
                        "`name` TEXT NOT NULL, `type` TEXT NOT NULL, `size` INTEGER NOT NULL, `data` BLOB, `blobId` TEXT, PRIMARY KEY(`id`), " +
                        "FOREIGN KEY(`outboxId`) REFERENCES `outbox`(`id`) ON UPDATE NO ACTION ON DELETE CASCADE )",
                )
                db.execSQL("CREATE INDEX IF NOT EXISTS `index_outboxAttachment_outboxId` ON `outboxAttachment` (`outboxId`)")
            }
        }

        /** Version 5: drafts, and what replies and conversations need. */
        val DRAFTS = object : Migration(4, 5) {
            override fun migrate(db: SupportSQLiteDatabase) {
                db.execSQL("ALTER TABLE `email` ADD COLUMN `replyTo` TEXT NOT NULL DEFAULT '[]'")
                db.execSQL("ALTER TABLE `email` ADD COLUMN `isDraft` INTEGER NOT NULL DEFAULT 0")
                db.execSQL("ALTER TABLE `email` ADD COLUMN `files` TEXT")
                db.execSQL("CREATE INDEX IF NOT EXISTS `index_email_threadId` ON `email` (`threadId`)")
                db.execSQL("UPDATE email SET isDraft = 1 WHERE id IN (SELECT emailId FROM emailMailbox em JOIN mailbox m ON m.id = em.mailboxId WHERE m.role = 'drafts')")
                db.execSQL("ALTER TABLE `outbox` ADD COLUMN `bcc` TEXT NOT NULL DEFAULT '[]'")
                db.execSQL("ALTER TABLE `outbox` ADD COLUMN `bodyHtml` TEXT")
                db.execSQL("ALTER TABLE `outbox` ADD COLUMN `replyEmailId` TEXT")
                db.execSQL("ALTER TABLE `outbox` ADD COLUMN `isDraft` INTEGER NOT NULL DEFAULT 0")
                db.execSQL("ALTER TABLE `outbox` ADD COLUMN `draftEmailId` TEXT")
                db.execSQL("ALTER TABLE `outbox` ADD COLUMN `revision` INTEGER NOT NULL DEFAULT 0")
                db.execSQL("ALTER TABLE `outbox` ADD COLUMN `pushedRevision` INTEGER NOT NULL DEFAULT 0")
                db.execSQL("ALTER TABLE `outbox` ADD COLUMN `hold` INTEGER NOT NULL DEFAULT 0")
                db.execSQL("ALTER TABLE `outbox` ADD COLUMN `sendAt` INTEGER")
                db.execSQL("ALTER TABLE `outbox` ADD COLUMN `compose` TEXT")
                db.execSQL("ALTER TABLE `outboxAttachment` ADD COLUMN `cid` TEXT")
            }
        }

        private fun files(file: File) = listOf("", "-wal", "-shm", "-journal").map { File(file.path + it) }

        fun delete(file: File) = files(file).forEach { it.delete() }

        /** The space a store takes, in bytes. */
        fun size(file: File) = files(file).sumOf { it.length() }
    }
}

/**
 * A mail account the user can open (their own or a shared mailbox), as of the
 * last sync: kept in syncState so the drawer can name it offline.
 */
data class MailAccount(val id: String, val address: String)

private const val ACCOUNT = "account:"

/** The accounts the user can open, the primary one first, then by address. */
fun MailDao.mailAccounts(): Flow<List<MailAccount>> = states(ACCOUNT).map { list ->
    // The value starts with the account's place in that order.
    list.map { MailAccount(it.key.removePrefix(ACCOUNT), it.value.substringAfter(' ')) }
}

suspend fun MailDao.saveMailAccounts(list: List<MailAccount>) =
    list.forEachIndexed { i, a -> setState(ACCOUNT + a.id, "%04d %s".format(java.util.Locale.ROOT, i, a.address)) }

/**
 * Drops the stored mail of a mailbox the user can no longer open. Messages
 * waiting to be sent stay: they exist nowhere else.
 */
suspend fun MailDao.forgetAccount(id: String) {
    unlinkAccount(id)
    deleteAccountEmails(id)
    forgetOlder(id)
    deleteMailboxes(id)
    deleteLabels(id)
    for (key in listOf("account", "mailbox", "email", "identity", "identityEmail", "identityName", "signature", "backfilled", "labels")) {
        clearState("$key:$id")
    }
}

suspend fun MailDao.setState(key: String, value: String?) {
    if (value == null) clearState(key) else putState(SyncState(key, value))
}

/** Saves emails from the server, keeping bodies already downloaded. */
suspend fun MailDao.save(emails: List<Email>) {
    if (emails.isEmpty()) return
    val ids = emails.map { it.id }
    val old = ids.chunked(500).flatMap { bodies(it) }.associateBy { it.id }
    upsertEmails(emails.map { e ->
        val o = old[e.id]
        when {
            o == null -> e
            e.bodyText == null && e.bodyHtml == null -> e.copy(bodyText = o.bodyText, bodyHtml = o.bodyHtml, files = e.files ?: o.files)
            else -> if (e.files == null) e.copy(files = o.files) else e
        }
    })
    ids.chunked(500).forEach { unlink(it) }
    // Labelled mail in Trash or Junk is not listed under its labels.
    val away = awayIds().toSet()
    link(emails.flatMap { e ->
        val labels = if (e.mailboxIds.any { it in away }) emptyList() else e.labels.map { EmailMailbox(e.id, labelListId(e.accountId, it)) }
        e.mailboxIds.map { EmailMailbox(e.id, it) } + labels
    })
}

suspend fun MailDao.deleteEmails(ids: List<String>) {
    ids.chunked(500).forEach {
        unlink(it)
        deleteEmailRows(it)
    }
}
