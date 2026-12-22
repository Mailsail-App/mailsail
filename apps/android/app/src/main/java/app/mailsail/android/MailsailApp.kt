package app.mailsail.android

import android.app.Application
import android.app.NotificationChannel
import android.app.NotificationManager
import android.content.Context
import android.os.Build
import android.provider.Settings
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.ProcessLifecycleOwner
import app.mailsail.android.core.AccountModel
import app.mailsail.android.core.DeviceInput
import app.mailsail.android.core.KeystoreSecrets
import com.google.firebase.FirebaseApp
import com.google.firebase.FirebaseOptions
import com.google.firebase.messaging.FirebaseMessaging
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import java.io.File

class MailsailApp : Application() {
    lateinit var model: AccountModel
        private set
    lateinit var lock: AppLock
    lateinit var swipe: SwipeSettings
        private set
    lateinit var secrets: KeystoreSecrets
        private set
    lateinit var badge: UnreadBadge
        private set
    lateinit var reminders: EventReminders
        private set

    override fun onCreate() {
        super.onCreate()
        secrets = KeystoreSecrets(this)
        // The mail cache lives in no-backup storage: it is a cache, and its key stays on this device.
        model = AccountModel(this, deviceInput(this), secrets, File(noBackupFilesDir, "mail"))
        lock = AppLock(this)
        swipe = SwipeSettings(this)
        createChannel()
        // Attachments opened before: decrypted copies nobody needs any more.
        model.scope.launch { app.mailsail.android.ui.OpenedFiles.clear(this@MailsailApp) }
        badge = UnreadBadge(this)
        badge.keep(model)
        reminders = EventReminders(this, model)
        reminders.start()
        ProcessLifecycleOwner.get().lifecycle.addObserver(object : DefaultLifecycleObserver {
            override fun onStart(owner: LifecycleOwner) {
                model.scope.launch { model.refreshAll() }
                model.scope.launch { reminders.refresh() }
            }
            override fun onStop(owner: LifecycleOwner) = lock.lock()
        })
        startPush()
    }

    /** FCM, when this build has a Firebase project (see README.md); without one the app works but gets no pushes. */
    private fun startPush() {
        if (BuildConfig.FCM_PROJECT_ID.isEmpty()) return
        val options = FirebaseOptions.Builder()
            .setProjectId(BuildConfig.FCM_PROJECT_ID)
            .setApplicationId(BuildConfig.FCM_APP_ID)
            .setApiKey(BuildConfig.FCM_API_KEY)
            .setGcmSenderId(BuildConfig.FCM_SENDER_ID)
            .build()
        FirebaseApp.initializeApp(this, options)
        FirebaseMessaging.getInstance().isAutoInitEnabled = true
        FirebaseMessaging.getInstance().token.addOnSuccessListener { model.pushToken = it }
    }

    private fun createChannel() {
        val nm = getSystemService(NotificationManager::class.java)
        nm.createNotificationChannel(NotificationChannel(CHANNEL, getString(R.string.channel_mail), NotificationManager.IMPORTANCE_HIGH))
        nm.createNotificationChannel(NotificationChannel(EventReminders.CHANNEL, getString(R.string.reminders_title), NotificationManager.IMPORTANCE_HIGH))
    }

    companion object {
        const val CHANNEL = "mail"

        fun deviceInput(context: Context): DeviceInput {
            val name = Settings.Global.getString(context.contentResolver, Settings.Global.DEVICE_NAME) ?: Build.MODEL
            val version = context.packageManager.getPackageInfo(context.packageName, 0).versionName ?: "1.0"
            return DeviceInput(name, "android", "${Build.MANUFACTURER} ${Build.MODEL}", version)
        }
    }
}

val Context.mailsail get() = applicationContext as MailsailApp

/** Biometric or screen-lock check before mail shows. Off until the user turns it on. */
class AppLock(context: Context) {
    private val prefs = context.getSharedPreferences("settings", Context.MODE_PRIVATE)
    val enabled = MutableStateFlow(prefs.getBoolean("lock.enabled", false))
    val locked = MutableStateFlow(enabled.value)

    fun setEnabled(on: Boolean) {
        prefs.edit().putBoolean("lock.enabled", on).apply()
        enabled.value = on
        if (!on) locked.value = false
    }

    /** Locks when the app leaves the screen. */
    fun lock() {
        if (enabled.value) locked.value = true
    }

    fun unlocked() {
        locked.value = false
    }
}

/** What swiping a message in the list does; each direction is chosen in Settings. */
enum class SwipeAction { ARCHIVE, TRASH, READ_UNREAD, STAR, NONE }

/** The swipe actions chosen in Settings: left archives and right marks read or unread until changed. */
class SwipeSettings(context: Context) {
    private val prefs = context.getSharedPreferences("settings", Context.MODE_PRIVATE)
    val left = MutableStateFlow(read("swipe.left", SwipeAction.ARCHIVE))
    val right = MutableStateFlow(read("swipe.right", SwipeAction.READ_UNREAD))

    fun setLeft(action: SwipeAction) {
        prefs.edit().putString("swipe.left", action.name).apply()
        left.value = action
    }

    fun setRight(action: SwipeAction) {
        prefs.edit().putString("swipe.right", action.name).apply()
        right.value = action
    }

    private fun read(key: String, default: SwipeAction) =
        prefs.getString(key, null)?.let { name -> SwipeAction.entries.firstOrNull { it.name == name } } ?: default
}
