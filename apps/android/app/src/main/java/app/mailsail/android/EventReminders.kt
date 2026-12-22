package app.mailsail.android

import android.Manifest
import android.app.AlarmManager
import android.app.PendingIntent
import android.app.job.JobInfo
import android.app.job.JobParameters
import android.app.job.JobScheduler
import android.app.job.JobService
import android.content.BroadcastReceiver
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import app.mailsail.android.core.Account
import app.mailsail.android.core.AccountModel
import app.mailsail.android.core.EventReminder
import app.mailsail.android.core.eventReminders
import app.mailsail.android.core.readRemindedEvents
import app.mailsail.android.core.remindedEvents
import app.mailsail.android.ui.eventTime
import java.time.Instant
import java.time.ZoneId
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

/**
 * Notifies of events before they start. The device does this itself from the
 * events it has read, so reminders come without a network, and the server and
 * Google have no part in them. One alarm waits at a time, for the next one.
 */
class EventReminders(private val context: Context, private val model: AccountModel) {
    private val prefs = context.getSharedPreferences("settings", Context.MODE_PRIVATE)
    private val alarms = context.getSystemService(AlarmManager::class.java)
    /** Held while the server is asked: a slow answer must not hold up a reminder that is due. */
    private val reading = Mutex()
    private val lock = Mutex()
    /** When each account's events were last read. */
    private val read = HashMap<String, Long>()

    val enabled = MutableStateFlow(prefs.getBoolean("reminders.enabled", true))

    /** Reminders up to this time were shown, or were not wanted. */
    private var shown: Instant
        get() = prefs.getLong("reminders.shown", 0).let { if (it == 0L) Instant.now().also { now -> shown = now } else Instant.ofEpochMilli(it).coerceAtMost(Instant.now()) }
        set(value) = prefs.edit().putLong("reminders.shown", value.toEpochMilli()).apply()

    /** Without this the system may deliver them some minutes late. */
    val exact get() = Build.VERSION.SDK_INT < Build.VERSION_CODES.S || alarms.canScheduleExactAlarms()

    fun setEnabled(on: Boolean) {
        prefs.edit().putBoolean("reminders.enabled", on).apply()
        if (on) shown = Instant.now()
        enabled.value = on
        model.scope.launch { refresh(now = true) }
    }

    /** Reads now, when an account is added or removed, and a few times a day. */
    fun start() {
        model.scope.launch { model.accounts.map { list -> list.map { it.id } }.distinctUntilChanged().collect { refresh() } }
        val jobs = context.getSystemService(JobScheduler::class.java)
        if (jobs.getPendingJob(JOB) == null) {
            jobs.schedule(
                JobInfo.Builder(JOB, ComponentName(context, ReminderJob::class.java)).setPeriodic(TimeUnit.HOURS.toMillis(4))
                    .setRequiredNetworkType(JobInfo.NETWORK_TYPE_ANY).setPersisted(true).build(),
            )
        }
    }

    /**
     * Reads the coming events, unless that was just done, and sets the alarm.
     * What was read before stays when the server cannot be reached.
     */
    suspend fun refresh(now: Boolean = false) {
        if (enabled.value) reading.withLock {
            for (a in model.accounts.value) {
                val last = read[a.id]
                if (!now && last != null && System.currentTimeMillis() - last < 600_000) continue
                try {
                    a.readRemindedEvents()
                    read[a.id] = System.currentTimeMillis()
                } catch (e: CancellationException) {
                    throw e
                } catch (_: Exception) {
                    // An older server, or none: the next refresh tries again.
                }
            }
        }
        lock.withLock { arm() }
    }

    /** Shows what is due, and waits for the next. */
    suspend fun show() = lock.withLock {
        val now = Instant.now()
        for (r in coming()) {
            if (r.fire > now) break
            if (r.matters(now)) notify(r)
        }
        shown = now
        arm()
    }

    private suspend fun coming(): List<EventReminder> {
        if (!enabled.value) return emptyList()
        val after = shown
        return model.accounts.value.flatMap { a -> eventReminders(eventsOf(a), a.id, after, ZoneId.systemDefault()) }.sortedBy { it.fire }
    }

    /** None once its store is closed, as it is when the account goes. */
    private suspend fun eventsOf(a: Account) = try {
        a.remindedEvents()
    } catch (e: CancellationException) {
        throw e
    } catch (_: Exception) {
        emptyList()
    }

    private suspend fun arm() {
        val next = coming().firstOrNull()
        val alarm = PendingIntent.getBroadcast(context, 0, Intent(context, ReminderReceiver::class.java), PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        if (next == null) {
            alarms.cancel(alarm)
            return
        }
        // One that has passed goes off at once.
        val at = next.fire.toEpochMilli()
        try {
            if (exact) {
                alarms.setExactAndAllowWhileIdle(AlarmManager.RTC_WAKEUP, at, alarm)
                return
            }
        } catch (_: SecurityException) {
            // Taken back just now.
        }
        alarms.setAndAllowWhileIdle(AlarmManager.RTC_WAKEUP, at, alarm)
    }

    private fun notify(r: EventReminder) {
        if (ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED && Build.VERSION.SDK_INT >= 33) return
        val e = r.event
        val zone = ZoneId.systemDefault()
        // The day too, when it is not the day of the reminder.
        val sameDay = !e.allDay && r.fire.atZone(zone).toLocalDate() == e.start.atZone(zone).toLocalDate()
        val text = listOf(eventTime(context, e, zone, full = !sameDay), e.location).filter { it.isNotEmpty() }.joinToString(" · ")
        val open = Intent(context, MainActivity::class.java).apply {
            flags = Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP
            putExtra(MainActivity.EXTRA_EVENT, e.id)
            putExtra(MainActivity.EXTRA_LOGIN, r.accountId)
        }
        val id = r.id.hashCode()
        val n = NotificationCompat.Builder(context, CHANNEL)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(e.summary.ifEmpty { context.getString(R.string.no_title) })
            .setContentText(text)
            .setCategory(NotificationCompat.CATEGORY_REMINDER)
            .setAutoCancel(true)
            .setContentIntent(PendingIntent.getActivity(context, id, open, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT))
            // On the lock screen: that there is one, not what.
            .setVisibility(NotificationCompat.VISIBILITY_PRIVATE)
            .setPublicVersion(
                NotificationCompat.Builder(context, CHANNEL).setSmallIcon(R.drawable.ic_notification)
                    .setContentTitle(context.getString(R.string.app_name)).setContentText(context.getString(R.string.reminders_title)).build(),
            )
            .build()
        try {
            NotificationManagerCompat.from(context).notify("event", id, n)
        } catch (_: SecurityException) {
        }
    }

    companion object {
        const val CHANNEL = "events"
        private const val JOB = 7301
    }
}

/**
 * The alarm for the next reminder. Also after a restart, an update, a change
 * of the clock or time zone, or exact alarms being allowed: alarms do not
 * outlive the first two, and the others can move them.
 */
class ReminderReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val done = goAsync()
        val app = context.mailsail
        app.model.scope.launch { try { app.reminders.show() } finally { done.finish() } }
    }
}

/** Reads the events added elsewhere, so they get their reminders without opening the app. */
class ReminderJob : JobService() {
    private var work: Job? = null

    override fun onStartJob(params: JobParameters): Boolean {
        work = mailsail.model.scope.launch {
            mailsail.reminders.refresh(now = true)
            jobFinished(params, false)
        }
        return true
    }

    override fun onStopJob(params: JobParameters): Boolean {
        work?.cancel()
        return true
    }
}
