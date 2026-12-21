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

@Entity(tableName = "email", indices = [Index("receivedAt"), Index("accountId")])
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
) {
    val from get() = fromEmail?.let { Address(fromName, it) }
}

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

/** A message written in the app, waiting to be sent. */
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
) {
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
) {
    fun copy(outboxId: String = this.outboxId, position: Int = this.position, blobId: String? = this.blobId) =
        OutboxAttachment(id, outboxId, position, name, type, size, data, blobId)

    companion object {
        /** The most a message's files may add up to: the server takes messages up to 25 MB, and base64 makes files about a third larger. */
        const val MAX_TOTAL_SIZE = 18L * 1024 * 1024

        /** A file of another message, forwarded without downloading it. */
        fun forwarding(part: Part) = OutboxAttachment(name = part.name, type = part.type, size = part.size, blobId = part.blobId)
    }
}

/** An attachment of a message on the server. */
data class Part(val blobId: String, val type: String, val name: String, val cid: String?, val disposition: String?, val size: Long)

@Entity(tableName = "syncState")
data class SyncState(@PrimaryKey val key: String, val value: String)

private val addressList = ListSerializer(Address.serializer())
private val stringList = ListSerializer(String.serializer())

class Converters {
    @TypeConverter fun fromAddresses(v: List<Address>): String = plainJson.encodeToString(addressList, v)
    @TypeConverter fun toAddresses(v: String): List<Address> = plainJson.decodeFromString(addressList, v)
    @TypeConverter fun fromStrings(v: List<String>): String = plainJson.encodeToString(stringList, v)
    @TypeConverter fun toStrings(v: String): List<String> = plainJson.decodeFromString(stringList, v)
}

data class Bodies(val id: String, val bodyText: String?, val bodyHtml: String?)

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

    @Query("SELECT id, bodyText, bodyHtml FROM email WHERE id IN (:ids)")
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
        """SELECT id FROM email WHERE accountId = :account AND bodyText IS NULL AND bodyHtml IS NULL
           AND receivedAt >= :since ORDER BY receivedAt DESC LIMIT :limit""",
    )
    suspend fun missingBodies(account: String, since: Long, limit: Int): List<String>

    @Query("UPDATE email SET bodyText = :text, bodyHtml = :html WHERE id = :id")
    suspend fun setBody(id: String, text: String, html: String?)

    @Query("UPDATE email SET isUnread = :unread WHERE id = :id")
    suspend fun setUnread(id: String, unread: Boolean)

    @Query(
        """UPDATE email SET isUnread = 0 WHERE accountId = :account AND isUnread
           AND id IN (SELECT emailId FROM emailMailbox WHERE mailboxId = :mailbox)""",
    )
    suspend fun markMailboxRead(account: String, mailbox: String)

    @Query("UPDATE email SET isFlagged = :flagged WHERE id = :id")
    suspend fun setFlagged(id: String, flagged: Boolean)

    @Query("SELECT COUNT(*) FROM email")
    suspend fun emailCount(): Int

    @Query("SELECT value FROM syncState WHERE `key` = :key")
    suspend fun state(key: String): String?

    /** Every stored state whose key starts with [prefix]. */
    @Query("SELECT * FROM syncState WHERE `key` LIKE :prefix || '%' ORDER BY value, `key`")
    fun states(prefix: String): Flow<List<SyncState>>

    @Query("SELECT accountId FROM mailbox UNION SELECT accountId FROM email UNION SELECT accountId FROM label")
    suspend fun storedAccounts(): List<String>

    @Upsert
    suspend fun putState(s: SyncState)

    @Query("DELETE FROM syncState WHERE `key` = :key")
    suspend fun clearState(key: String)

    @Insert
    suspend fun enqueue(o: OutboxItem)

    @Query("SELECT * FROM outbox ORDER BY createdAt")
    suspend fun outbox(): List<OutboxItem>

    @Query("SELECT COUNT(*) FROM outbox")
    fun outboxCount(): Flow<Int>

    @Query("DELETE FROM outbox WHERE id = :id")
    suspend fun sent(id: String)

    @Insert
    suspend fun addAttachments(a: List<OutboxAttachment>)

    @Query("SELECT * FROM outboxAttachment WHERE outboxId = :id ORDER BY position")
    suspend fun attachments(id: String): List<OutboxAttachment>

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

@Database(entities = [Mailbox::class, Email::class, EmailMailbox::class, OutboxItem::class, SyncState::class, Label::class, OutboxAttachment::class], version = 4)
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
                .addMigrations(LABELS, AVATAR, ATTACHMENTS)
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

        fun delete(file: File) {
            for (suffix in listOf("", "-wal", "-shm", "-journal")) File(file.path + suffix).delete()
        }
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
    deleteMailboxes(id)
    deleteLabels(id)
    for (key in listOf("account", "mailbox", "email", "identity", "identityEmail", "identityName", "backfilled", "labels")) {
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
        if (e.bodyText == null && e.bodyHtml == null && o != null) e.copy(bodyText = o.bodyText, bodyHtml = o.bodyHtml) else e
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
