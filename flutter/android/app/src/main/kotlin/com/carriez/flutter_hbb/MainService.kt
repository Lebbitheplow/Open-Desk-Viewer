package com.carriez.flutter_hbb

import ffi.FFI

/**
 * Capture screen,get video and audio,send to rust.
 * Dispatch notifications
 *
 * Inspired by [droidVNC-NG] https://github.com/bk138/droidVNC-NG
 */

import android.Manifest
import android.annotation.SuppressLint
import android.app.*
import android.app.PendingIntent.FLAG_IMMUTABLE
import android.app.PendingIntent.FLAG_UPDATE_CURRENT
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.content.res.Configuration.ORIENTATION_LANDSCAPE
import android.graphics.Color
import android.graphics.PixelFormat
import android.hardware.display.DisplayManager.VIRTUAL_DISPLAY_FLAG_AUTO_MIRROR
import android.hardware.display.VirtualDisplay
import android.media.*
import android.media.projection.MediaProjection
import android.media.projection.MediaProjectionManager
import android.os.*
import android.util.DisplayMetrics
import android.util.Log
import android.view.Surface
import android.view.Surface.FRAME_RATE_COMPATIBILITY_DEFAULT
import android.view.WindowManager
import androidx.annotation.Keep
import androidx.annotation.RequiresApi
import androidx.core.app.ActivityCompat
import androidx.core.app.NotificationCompat
import androidx.core.content.ContextCompat
import io.flutter.embedding.android.FlutterActivity
import java.util.concurrent.Executors
import kotlin.concurrent.thread
import org.json.JSONException
import org.json.JSONObject
import java.nio.ByteBuffer
import kotlin.math.max
import kotlin.math.min

const val DEFAULT_NOTIFY_TITLE = "RustDesk"
const val DEFAULT_NOTIFY_TEXT = "Service is running"
const val DEFAULT_NOTIFY_ID = 1
const val NOTIFY_ID_OFFSET = 100

const val MIME_TYPE = MediaFormat.MIMETYPE_VIDEO_VP9

// video const

const val MAX_SCREEN_SIZE = 1200

const val VIDEO_KEY_BIT_RATE = 1024_000
const val VIDEO_KEY_FRAME_RATE = 30

class MainService : Service() {

    @Keep
    @RequiresApi(Build.VERSION_CODES.N)
    fun rustPointerInput(kind: Int, mask: Int, x: Int, y: Int) {
        // turn on screen with LEFT_DOWN when screen off
        if (!powerManager.isInteractive && (kind == 0 || mask == LEFT_DOWN)) {
            if (wakeLock.isHeld) {
                Log.d(logTag, "Turn on Screen, WakeLock release")
                wakeLock.release()
            }
            Log.d(logTag,"Turn on Screen")
            wakeLock.acquire(5000)
        } else {
            when (kind) {
                0 -> { // touch
                    InputService.ctx?.onTouchInput(mask, x, y)
                }
                1 -> { // mouse
                    InputService.ctx?.onMouseInput(mask, x, y)
                }
                else -> {
                }
            }
        }
    }

    @Keep
    @RequiresApi(Build.VERSION_CODES.N)
    fun rustKeyEventInput(input: ByteArray) {
        InputService.ctx?.onKeyEvent(input)
    }

    @Keep
    fun rustGetByName(name: String): String {
        return when (name) {
            "screen_size" -> {
                JSONObject().apply {
                    put("width",SCREEN_INFO.width)
                    put("height",SCREEN_INFO.height)
                    put("scale",SCREEN_INFO.scale)
                }.toString()
            }
            "is_start" -> {
                isStart.toString()
            }
            "readiness" -> {
                val mode = when {
                    !isStart -> ""
                    usingFallbackCapture -> "screenshot"
                    else -> "projection"
                }
                UnattendedSetup.readiness(this, mediaProjection != null, mode).toString()
            }
            else -> ""
        }
    }

    @Keep
    fun rustSetByName(name: String, arg1: String, arg2: String) {
        when (name) {
            "add_connection" -> {
                try {
                    val jsonObject = JSONObject(arg1)
                    val id = jsonObject["id"] as Int
                    val username = jsonObject["name"] as String
                    val peerId = jsonObject["peer_id"] as String
                    val authorized = jsonObject["authorized"] as Boolean
                    val isFileTransfer = jsonObject["is_file_transfer"] as Boolean
                    val type = if (isFileTransfer) {
                        translate("Transfer file")
                    } else {
                        translate("Share screen")
                    }
                    if (authorized) {
                        if (!isFileTransfer && !isStart) {
                            startCapture()
                        }
                        onClientAuthorizedNotification(id, type, username, peerId)
                    } else {
                        loginRequestNotification(id, type, username, peerId)
                    }
                } catch (e: JSONException) {
                    e.printStackTrace()
                }
            }
            "update_voice_call_state" -> {
                try {
                    val jsonObject = JSONObject(arg1)
                    val id = jsonObject["id"] as Int
                    val username = jsonObject["name"] as String
                    val peerId = jsonObject["peer_id"] as String
                    val inVoiceCall = jsonObject["in_voice_call"] as Boolean
                    val incomingVoiceCall = jsonObject["incoming_voice_call"] as Boolean
                    if (!inVoiceCall) {
                        if (incomingVoiceCall) {
                            voiceCallRequestNotification(id, "Voice Call Request", username, peerId)
                        } else {
                            if (!audioRecordHandle.switchOutVoiceCall(mediaProjection)) {
                                Log.e(logTag, "switchOutVoiceCall fail")
                                MainActivity.flutterMethodChannel?.invokeMethod("msgbox", mapOf(
                                    "type" to "custom-nook-nocancel-hasclose-error",
                                    "title" to "Voice call",
                                    "text" to "Failed to switch out voice call."))
                            }
                        }
                    } else {
                        if (!audioRecordHandle.switchToVoiceCall(mediaProjection)) {
                            Log.e(logTag, "switchToVoiceCall fail")
                            MainActivity.flutterMethodChannel?.invokeMethod("msgbox", mapOf(
                                "type" to "custom-nook-nocancel-hasclose-error",
                                "title" to "Voice call",
                                "text" to "Failed to switch to voice call."))
                        }
                    }
                } catch (e: JSONException) {
                    e.printStackTrace()
                }
            }
            "stop_capture" -> {
                Log.d(logTag, "from rust:stop_capture")
                stopCapture()
            }
            "remove_connection" -> {
                // The app's own window clears this too, but on a device started
                // by a boot there is no window, and the notice that somebody is
                // connected outlived the session it was about.
                arg1.toIntOrNull()?.let { cancelNotification(it) }
            }
            "half_scale" -> {
                val halfScale = arg1.toBoolean()
                if (isHalfScale != halfScale) {
                    isHalfScale = halfScale
                    updateScreenInfo(resources.configuration.orientation)
                }
                
            }
            else -> {
            }
        }
    }

    private var serviceLooper: Looper? = null
    private var serviceHandler: Handler? = null

    private val powerManager: PowerManager by lazy { applicationContext.getSystemService(Context.POWER_SERVICE) as PowerManager }
    private val wakeLock: PowerManager.WakeLock by lazy { powerManager.newWakeLock(PowerManager.ACQUIRE_CAUSES_WAKEUP or PowerManager.SCREEN_BRIGHT_WAKE_LOCK, "rustdesk:wakelock")}
    // Held while a session is watching. A screen that is off draws nothing, so
    // a technician connecting to a sleeping device got no picture at all, and
    // one that went to sleep halfway froze. ON_AFTER_RELEASE leaves the device
    // to its own timeout afterwards rather than going dark in somebody's hand.
    private val sessionWakeLock: PowerManager.WakeLock by lazy {
        @Suppress("DEPRECATION")
        powerManager.newWakeLock(
            PowerManager.SCREEN_BRIGHT_WAKE_LOCK or PowerManager.ACQUIRE_CAUSES_WAKEUP or
                PowerManager.ON_AFTER_RELEASE,
            "rustdesk:session"
        ).apply { setReferenceCounted(false) }
    }
    private val keyguardManager: KeyguardManager by lazy { applicationContext.getSystemService(Context.KEYGUARD_SERVICE) as KeyguardManager }

    companion object {
        private var _isReady = false // media permission ready status
        private var _isStart = false // screen capture start status
        private var _isAudioStart = false // audio capture start status
        val isReady: Boolean
            get() = _isReady
        val isStart: Boolean
            get() = _isStart
        val isAudioStart: Boolean
            get() = _isAudioStart
    }

    private val logTag = "LOG_SERVICE"
    private val useVP9 = false
    private val binder = LocalBinder()

    private var reuseVirtualDisplay = Build.VERSION.SDK_INT > 33

    // video
    private var mediaProjection: MediaProjection? = null
    private var surface: Surface? = null
    private val sendVP9Thread = Executors.newSingleThreadExecutor()
    private var videoEncoder: MediaCodec? = null
    private var imageReader: ImageReader? = null
    private var virtualDisplay: VirtualDisplay? = null

    // audio
    private val audioRecordHandle = AudioRecordHandle(this, { isStart }, { isAudioStart })

    // Fallback screen capture via the accessibility service.
    //
    // When no MediaProjection is held -- the service was never granted the
    // PROJECT_MEDIA op, or the token did not survive a reboot, or nobody tapped
    // the consent dialog -- an authorized connection would otherwise see a black
    // screen. If the accessibility service is enabled we instead poll
    // AccessibilityService.takeScreenshot and feed the same raw-frame pipeline.
    // It is a low frame rate (the OS throttles it), so it is strictly a fallback
    // the real projection path hot-swaps over when it becomes available, but it
    // means an unattended device is viewable with nothing but the accessibility
    // grant the product already requires for input.
    private var usingFallbackCapture = false
    // Set from the moment a session wants a picture until it ends, across the
    // restarts a resize causes and whether or not capture could start.
    private var captureWanted = false
    // One projection request per session, reset when the session ends, so it
    // never raises the consent dialog more than once.
    private var projectionUpgradeRequested = false
    private var fallbackCaptureBuffer: ByteBuffer? = null
    // Which screenshot loop is the current one. A restart leaves the old loop's
    // next tick pending, and without this it carried on beside the new one.
    @Volatile
    private var fallbackLoop = 0
    // The OS refuses a screenshot asked for within 333 ms of the last one, or
    // within a second on Android 11.
    private val fallbackCaptureIntervalMs =
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) 340L else 1010L

    // notification
    private lateinit var notificationManager: NotificationManager
    private lateinit var notificationChannel: String
    private lateinit var notificationBuilder: NotificationCompat.Builder

    // After a reboot a PIN-protected device runs no third-party app until it is
    // first unlocked, and the capture-consent dialog cannot be answered over the
    // keyguard. So a session that arrives while the device is locked can only
    // get the screenshot fallback; the moment the device is unlocked we retry
    // the projection upgrade, which is when the consent dialog can finally be
    // auto-accepted.
    private var userPresentReceiver: BroadcastReceiver? = null

    override fun onCreate() {
        super.onCreate()
        Log.d(logTag,"MainService onCreate, sdk int:${Build.VERSION.SDK_INT} reuseVirtualDisplay:$reuseVirtualDisplay")
        FFI.init(this)
        HandlerThread("Service", Process.THREAD_PRIORITY_BACKGROUND).apply {
            start()
            serviceLooper = looper
            serviceHandler = Handler(looper)
        }
        updateScreenInfo(resources.configuration.orientation)
        initNotification()

        // keep the config dir same with flutter
        val prefs = applicationContext.getSharedPreferences(KEY_SHARED_PREFERENCES, FlutterActivity.MODE_PRIVATE)
        val configPath = prefs.getString(KEY_APP_DIR_CONFIG_PATH, "") ?: ""
        FFI.startServer(configPath, "")

        createForegroundNotification()
        registerUserPresentReceiver()
    }

    private fun registerUserPresentReceiver() {
        if (userPresentReceiver != null) return
        userPresentReceiver = object : BroadcastReceiver() {
            override fun onReceive(context: Context?, intent: Intent?) {
                if (intent?.action == Intent.ACTION_USER_PRESENT &&
                    captureWanted && mediaProjection == null
                ) {
                    Log.i(logTag, "device unlocked; retrying the projection upgrade")
                    // Allow one more consent attempt now that the keyguard is gone.
                    projectionUpgradeRequested = false
                    upgradeFallbackToProjection()
                }
            }
        }
        registerReceiver(userPresentReceiver, IntentFilter(Intent.ACTION_USER_PRESENT))
    }

    override fun onDestroy() {
        checkMediaPermission()
        PermissionRequestTransparentActivity.cancelForSession()
        releaseSessionWakeLock()
        userPresentReceiver?.let {
            try {
                unregisterReceiver(it)
            } catch (e: Exception) {
                Log.w(logTag, "userPresentReceiver already unregistered: $e")
            }
            userPresentReceiver = null
        }
        stopService(Intent(this, FloatingWindowService::class.java))
        super.onDestroy()
    }

    // Swiping the app away from recents destroys the UI but this service keeps
    // the process alive, so outgoing sessions would stay connected with no way
    // to close them. Incoming connections are unaffected: the service keeps
    // running so the device stays reachable.
    override fun onTaskRemoved(rootIntent: Intent?) {
        Log.d(logTag, "onTaskRemoved, closing outgoing sessions")
        FFI.closeAllSessions()
        super.onTaskRemoved(rootIntent)
    }

    private var isHalfScale: Boolean? = null;
    private fun updateScreenInfo(orientation: Int) {
        var w: Int
        var h: Int
        var dpi: Int
        val windowManager = getSystemService(Context.WINDOW_SERVICE) as WindowManager

        @Suppress("DEPRECATION")
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            val m = windowManager.maximumWindowMetrics
            w = m.bounds.width()
            h = m.bounds.height()
            dpi = resources.configuration.densityDpi
        } else {
            val dm = DisplayMetrics()
            windowManager.defaultDisplay.getRealMetrics(dm)
            w = dm.widthPixels
            h = dm.heightPixels
            dpi = dm.densityDpi
        }

        val max = max(w,h)
        val min = min(w,h)
        if (orientation == ORIENTATION_LANDSCAPE) {
            w = max
            h = min
        } else {
            w = min
            h = max
        }
        Log.d(logTag,"updateScreenInfo:w:$w,h:$h")
        var scale = 1
        if (w != 0 && h != 0) {
            if (isHalfScale == true && (w > MAX_SCREEN_SIZE || h > MAX_SCREEN_SIZE)) {
                scale = 2
                w /= scale
                h /= scale
                dpi /= scale
            }
            if (SCREEN_INFO.width != w) {
                SCREEN_INFO.width = w
                SCREEN_INFO.height = h
                SCREEN_INFO.scale = scale
                SCREEN_INFO.dpi = dpi
                if (isStart) {
                    // The same session at a new size, so not stopCapture():
                    // that ends the session's claim on the projection, and the
                    // restart then asked for it a second time.
                    stopPipeline()
                    FFI.refreshScreen()
                    startCapture()
                } else {
                    FFI.refreshScreen()
                }
            }

        }
    }

    override fun onBind(intent: Intent): IBinder {
        Log.d(logTag, "service onBind")
        return binder
    }

    inner class LocalBinder : Binder() {
        init {
            Log.d(logTag, "LocalBinder init")
        }

        fun getService(): MainService = this@MainService
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        Log.d("whichService", "this service: ${Thread.currentThread()}")
        super.onStartCommand(intent, flags, startId)
        // A sticky restart, after Android has killed the service for power on a
        // screen lock or in doze, hands back a null intent. Treat it as a boot:
        // come back up and, where the op allows, retake the projection with
        // nobody present. Without this the restart did nothing at all, because
        // the action did not match and every branch below was skipped.
        val restarted = intent == null
        if (restarted || intent?.action == ACT_INIT_MEDIA_PROJECTION_AND_SERVICE) {
            createForegroundNotification()

            val fromBoot = restarted || intent?.getBooleanExtra(EXT_INIT_FROM_BOOT, false) == true
            val allowConsentPrompt =
                !restarted && intent?.getBooleanExtra(EXT_ALLOW_CONSENT_PROMPT, false) == true
            if (fromBoot) {
                FFI.startService()
            }
            Log.d(logTag, "service starting: ${startId}:${Thread.currentThread()}")
            val mediaProjectionManager =
                getSystemService(MEDIA_PROJECTION_SERVICE) as MediaProjectionManager

            // Nullable now: a sticky restart arrives with no intent at all, so
            // there is no projection token on it and the branch below applies.
            intent?.getParcelableExtra<Intent>(EXT_MEDIA_PROJECTION_RES_INTENT)?.let {
                val projection =
                    mediaProjectionManager.getMediaProjection(Activity.RESULT_OK, it)
                mediaProjection = projection
                projection?.registerCallback(object : MediaProjection.Callback() {
                    override fun onStop() = onProjectionStopped(projection)
                }, Handler(Looper.getMainLooper()))
                _isReady = true
                checkMediaPermission()
                // If this token arrived for a running session (the consent
                // dialog the accessibility service just accepted), give that
                // session the full-rate picture now.
                if (isStart && usingFallbackCapture) {
                    swapToProjectionCapture()
                } else if (captureWanted && !isStart) {
                    startCapture()
                }
            } ?: let {
                if (fromBoot && (isProjectMediaAllowed() || allowConsentPrompt)) {
                    // The PROJECT_MEDIA app op is granted, so the consent
                    // activity returns RESULT_OK without drawing anything.
                    // Requesting here is what makes capture survive a reboot on
                    // a provisioned device: the op lives in appops.xml, the
                    // token does not survive at all.
                    // With the op granted the consent activity returns
                    // immediately and nothing is drawn. Without it, and only
                    // when a person launched the app, the dialog is shown once;
                    // the alternative is a client that can never capture at all.
                    Log.i(logTag, "requesting a projection (op allowed=${isProjectMediaAllowed()}, user present=$allowConsentPrompt)")
                    requestMediaProjection()
                } else if (fromBoot) {
                    // A boot start carries no projection token, and asking for
                    // one puts the system consent dialog in front of whoever
                    // happens to be holding the device -- on every reboot, on a
                    // fleet whose whole premise is that the customer is not
                    // involved. Nobody is standing there to answer it either, so
                    // the dialog would sit on screen until somebody dismissed it.
                    //
                    // Screen capture on a device with no user is a property of
                    // the image, not of this code: it needs the app installed as
                    // a privileged or device-owner app, which is what
                    // platform/README.md's deployment spec requires. The device
                    // still reports in and is manageable; it is capture that is
                    // unavailable, so this says so where an operator will find
                    // it rather than failing silently.
                    Log.w(logTag, "started from boot with no MediaProjection token, and not asking for one: a consent dialog needs somebody at the device. Screen capture stays unavailable until this package is granted the PROJECT_MEDIA app op (appops set <package> PROJECT_MEDIA allow, which persists across reboots), or is installed as a privileged or device-owner app. Input control is separate and needs the accessibility service enabled in the image.")
                } else {
                    Log.d(logTag, "getParcelableExtra intent null, invoke requestMediaProjection")
                    requestMediaProjection()
                }
            }
        }
        // Upstream returns START_NOT_STICKY, and that was right while a restarted
        // service could never regain a projection: it would come back alive but
        // blind, which is worse than being plainly gone.
        //
        // With the PROJECT_MEDIA op granted that no longer holds. A restart can
        // take a projection silently, so a device Android kills for power comes
        // back able to capture instead of staying dark until somebody reboots
        // it -- which is the entire point of an unattended fleet. Sticky exactly
        // when it can recover, and not otherwise.
        //
        // Superseded reasoning, kept because it is still true without the op:
        //
        // A restarted service is handed no projection token, so a sticky restart
        // produces exactly the state above: a running service that cannot
        // capture, and now without the boot path's reason for existing. It would
        // look alive in the notification tray while being useless, which is
        // worse for an unattended fleet than being plainly gone: the platform
        // already notices a device that stops heartbeating
        // (device_connectivity_events, and the notification targets that
        // watch them), and the boot receiver brings it back at the next restart.
        // A WorkManager keepalive was considered and rejected for the same
        // reason -- it could restart the process, not the consent it lost.
        // Always sticky. Gating this on the op was wrong: a device whose
        // service Android killed stayed dead until a reboot, so it fell out of
        // the portal and could not be reached at all. Coming back and
        // re-registering is strictly better, and where the op is granted the
        // projection comes back with it.
        return START_STICKY
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        updateScreenInfo(newConfig.orientation)
    }

    // Whether this package may take a MediaProjection without the system
    // consent dialog.
    //
    // The op is stored in /data/system/appops.xml, so a device granted it at
    // provisioning keeps it across reboots, which is the only reason capture
    // from boot is possible: the projection token itself does not survive.
    // Reading one's own op needs no permission.
    private fun isProjectMediaAllowed(): Boolean {
        return try {
            val appOps = getSystemService(Context.APP_OPS_SERVICE) as AppOpsManager
            val uid = Process.myUid()
            val mode = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                appOps.unsafeCheckOpNoThrow(OPSTR_PROJECT_MEDIA, uid, packageName)
            } else {
                @Suppress("DEPRECATION")
                appOps.checkOpNoThrow(OPSTR_PROJECT_MEDIA, uid, packageName)
            }
            mode == AppOpsManager.MODE_ALLOWED
        } catch (e: Exception) {
            // AppOpsManager.OPSTR_PROJECT_MEDIA is @hide, so the string is
            // written out; an OEM that does not know it throws rather than
            // answering, and that is not a reason to bring the service down.
            Log.w(logTag, "could not read the PROJECT_MEDIA app op: $e")
            false
        }
    }

    private fun requestMediaProjection(forSession: Boolean = false) {
        // Open the auto-accept window before the dialog can appear, so the
        // accessibility service answers this consent dialog -- the one we are
        // about to raise -- and only this one. The instance path also polls for
        // the dialog; the companion fallback just sets the deadline when the
        // service is not connected.
        InputService.ctx?.beginConsentAutoAccept() ?: InputService.expectMediaProjectionConsent()
        val intent = Intent(this, PermissionRequestTransparentActivity::class.java).apply {
            action = ACT_REQUEST_MEDIA_PROJECTION
            putExtra(EXT_FOR_SESSION, forSession)
            // The activity has no task affinity, so this is a task of its own.
            // In ours, answering it brought the app to the front over whatever
            // the person at the device was doing, and left it there.
            flags = Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_NO_ANIMATION
        }
        startActivity(intent)
    }

    // Ask for a real projection while a session is running without one, so an
    // unattended device goes from a few frames a second to full rate. Only when
    // the accessibility service is there to answer the dialog, once per session,
    // and never behind a lock screen: the dialog cannot be answered there, and
    // it would be waiting for the owner when they next unlock the device.
    // userPresentReceiver tries again if that happens while the session lasts.
    private fun upgradeFallbackToProjection() {
        if (mediaProjection != null || !captureWanted) return
        if (!InputService.isOpen) return
        if (projectionUpgradeRequested) return
        if (keyguardManager.isKeyguardLocked) {
            Log.i(logTag, "device is locked; asking for a projection once it is unlocked")
            return
        }
        projectionUpgradeRequested = true
        Log.i(logTag, "requesting a MediaProjection for this session")
        PermissionRequestTransparentActivity.expectForSession()
        requestMediaProjection(forSession = true)
    }

    // Android ended the projection: another app started one, somebody stopped it
    // from the status bar, or (Android 15) the device was locked. The token is
    // dead, and using it again throws, so forget it here.
    @Synchronized
    private fun onProjectionStopped(projection: MediaProjection) {
        if (mediaProjection !== projection) return
        Log.i(logTag, "the MediaProjection was stopped by the system")
        dropProjection()
        if (!isStart || usingFallbackCapture) return
        // A lock is nobody's decision about this session, so it carries on with
        // screenshots. Otherwise somebody at the device, or an app they opened,
        // took the screen back, and that is not ours to work around.
        if (keyguardManager.isKeyguardLocked || !powerManager.isInteractive) {
            stopPipeline()
            startCapture()
        }
    }

    private fun dropProjection() {
        mediaProjection = null
        virtualDisplay?.release()
        virtualDisplay = null
        _isReady = false
        checkMediaPermission()
    }

    private fun holdSessionWakeLock() {
        // Same setting the app shows as "Keep screen on". "Never" still wakes the
        // screen once: a session that starts black is no use to anybody.
        if (FFI.getLocalOption("keep-screen-on") == "never") {
            sessionWakeLock.acquire(5000)
        } else {
            @SuppressLint("WakelockTimeout")
            sessionWakeLock.acquire()
            InputService.ctx?.keepScreenOn(true)
        }
    }

    private fun releaseSessionWakeLock() {
        InputService.ctx?.keepScreenOn(false)
        if (sessionWakeLock.isHeld) sessionWakeLock.release()
    }

    // Replace a running screenshot-fallback session with the full-rate
    // MediaProjection pipeline, without dropping _isStart, so the remote side
    // sees the stream sharpen rather than cut out and resume.
    @Synchronized
    private fun swapToProjectionCapture() {
        val mp = mediaProjection ?: return
        if (!isStart || !usingFallbackCapture) return
        Log.i(logTag, "swapping screenshot fallback to full-rate MediaProjection")
        // Stop the screenshot loop first; its next tick sees this and returns.
        usingFallbackCapture = false
        fallbackLoop++
        updateScreenInfo(resources.configuration.orientation)
        // A resize just now has already restarted capture on the projection.
        if (imageReader != null) return
        surface = createSurface()
        if (!startRecorder(mp)) {
            surface?.release()
            imageReader?.close()
            imageReader = null
            usingFallbackCapture = true
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) scheduleFallbackScreenshot(++fallbackLoop)
            return
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            if (audioRecordHandle.createAudioRecorder(false, mediaProjection)) {
                audioRecordHandle.startAudioRecorder()
            }
        }
        _isReady = true
        checkMediaPermission()
    }

    @SuppressLint("WrongConstant")
    private fun createSurface(): Surface? {
        return if (useVP9) {
            // TODO
            null
        } else {
            Log.d(logTag, "ImageReader.newInstance:INFO:$SCREEN_INFO")
            imageReader =
                ImageReader.newInstance(
                    SCREEN_INFO.width,
                    SCREEN_INFO.height,
                    PixelFormat.RGBA_8888,
                    4
                ).apply {
                    setOnImageAvailableListener({ imageReader: ImageReader ->
                        try {
                            // If not call acquireLatestImage, listener will not be called again
                            imageReader.acquireLatestImage().use { image ->
                                if (image == null || !isStart) return@setOnImageAvailableListener
                                val planes = image.planes
                                val buffer = planes[0].buffer
                                buffer.rewind()
                                FFI.onVideoFrameUpdate(buffer)
                            }
                        } catch (ignored: java.lang.Exception) {
                        }
                    }, serviceHandler)
                }
            Log.d(logTag, "ImageReader.setOnImageAvailableListener done")
            imageReader?.surface
        }
    }

    fun onVoiceCallStarted(): Boolean {
        return audioRecordHandle.onVoiceCallStarted(mediaProjection)
    }

    fun onVoiceCallClosed(): Boolean {
        return audioRecordHandle.onVoiceCallClosed(mediaProjection)
    }

    @Synchronized
    fun startCapture(): Boolean {
        if (isStart) {
            return true
        }
        captureWanted = true
        holdSessionWakeLock()

        updateScreenInfo(resources.configuration.orientation)
        Log.d(logTag, "Start Capture")

        // No projection: fall back to accessibility screenshots if we can, so an
        // unattended or just-rebooted device is still viewable instead of black.
        val projection = mediaProjection
        var recording = false
        if (projection != null) {
            surface = createSurface()
            recording = startRecorder(projection)
            if (!recording) {
                imageReader?.close()
                imageReader = null
                surface?.release()
            }
        }
        if (recording) {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                if (!audioRecordHandle.createAudioRecorder(false, mediaProjection)) {
                    Log.d(logTag, "createAudioRecorder fail")
                } else {
                    Log.d(logTag, "audio recorder start")
                    audioRecordHandle.startAudioRecorder()
                }
            }
        } else {
            if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R || !InputService.isOpen) {
                Log.w(logTag, "startCapture fail: no MediaProjection, and no accessibility screenshot fallback (sdk=${Build.VERSION.SDK_INT}, input=${InputService.isOpen})")
                // Before Android 11 there are no screenshots, but the
                // accessibility service can still answer the consent dialog.
                upgradeFallbackToProjection()
                return false
            }
            Log.i(logTag, "startCapture: no MediaProjection, using accessibility screenshot fallback")
            prepareFallbackBuffer()
            usingFallbackCapture = true
        }

        checkMediaPermission()
        _isStart = true
        FFI.setFrameRawEnable("video",true)
        MainActivity.rdClipboardManager?.setCaptureStarted(_isStart)
        if (usingFallbackCapture && Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            scheduleFallbackScreenshot(++fallbackLoop)
            // The screenshot fallback is only a few frames a second, so try to
            // upgrade to a full-rate MediaProjection in the background: request
            // one and let the accessibility service auto-accept the consent
            // dialog. If it lands, onStartCommand hot-swaps the capture; if it
            // does not (no accessibility, an OEM dialog we cannot click), the
            // session simply stays on the fallback.
            upgradeFallbackToProjection()
        }
        return true
    }

    private fun prepareFallbackBuffer() {
        val size = SCREEN_INFO.width * SCREEN_INFO.height * 4
        if (size <= 0) return
        val buf = fallbackCaptureBuffer
        if (buf == null || buf.capacity() != size) {
            fallbackCaptureBuffer = ByteBuffer.allocateDirect(size)
        }
    }

    // Poll one screenshot, push it, then schedule the next from the callback so
    // we never outrun the OS rate limit. Stops as soon as capture stops or the
    // accessibility service goes away.
    @RequiresApi(Build.VERSION_CODES.R)
    private fun scheduleFallbackScreenshot(loop: Int) {
        if (!isStart || !usingFallbackCapture || loop != fallbackLoop) return
        val svc = InputService.ctx
        if (svc == null) {
            Log.w(logTag, "fallback capture: accessibility service gone, stopping")
            return
        }
        val asked = SystemClock.uptimeMillis()
        svc.requestScreenshot { bmp ->
            if (bmp != null && isStart && usingFallbackCapture) {
                pushFallbackFrame(bmp)
            }
            bmp?.recycle()
            if (isStart && usingFallbackCapture) {
                // Android counts from one request to the next, so the time this
                // one took is part of the wait. A refusal means it was asked a
                // moment early, and costs only that moment.
                val taken = SystemClock.uptimeMillis() - asked
                val wait = if (bmp == null) 100L else (fallbackCaptureIntervalMs - taken).coerceAtLeast(0L)
                serviceHandler?.postDelayed({ scheduleFallbackScreenshot(loop) }, wait)
            }
        }
    }

    private fun pushFallbackFrame(src: android.graphics.Bitmap) {
        try {
            val w = SCREEN_INFO.width
            val h = SCREEN_INFO.height
            if (w <= 0 || h <= 0) return
            // The Rust side infers row stride from len/height and takes width
            // from SCREEN_INFO, so the bitmap must be exactly SCREEN_INFO-sized.
            val scaled = if (src.width != w || src.height != h) {
                android.graphics.Bitmap.createScaledBitmap(src, w, h, false)
            } else {
                src
            }
            prepareFallbackBuffer()
            val buf = fallbackCaptureBuffer ?: return
            buf.rewind()
            scaled.copyPixelsToBuffer(buf)
            buf.rewind()
            FFI.onVideoFrameUpdate(buf)
            if (scaled !== src) {
                scaled.recycle()
            }
        } catch (e: Exception) {
            Log.e(logTag, "pushFallbackFrame failed: $e")
        }
    }

    // The session is over. Whatever it asked of the person at the device goes
    // with it, so nothing is left on their screen.
    @Synchronized
    fun stopCapture() {
        Log.d(logTag, "Stop Capture")
        captureWanted = false
        // a later session may ask again
        projectionUpgradeRequested = false
        PermissionRequestTransparentActivity.cancelForSession()
        stopPipeline()
        releaseSessionWakeLock()
    }

    @Synchronized
    private fun stopPipeline() {
        FFI.setFrameRawEnable("video",false)
        _isStart = false
        MainActivity.rdClipboardManager?.setCaptureStarted(_isStart)
        // stop the fallback screenshot loop; its next tick sees this and returns
        usingFallbackCapture = false
        // release video
        if (reuseVirtualDisplay) {
            // The virtual display video projection can be paused by calling `setSurface(null)`.
            // https://developer.android.com/reference/android/hardware/display/VirtualDisplay.Callback
            // https://learn.microsoft.com/en-us/dotnet/api/android.hardware.display.virtualdisplay.callback.onpaused?view=net-android-34.0
            virtualDisplay?.setSurface(null)
        } else {
            virtualDisplay?.release()
        }
        // suface needs to be release after `imageReader.close()` to imageReader access released surface
        // https://github.com/rustdesk/rustdesk/issues/4118#issuecomment-1515666629
        imageReader?.close()
        imageReader = null
        videoEncoder?.let {
            it.signalEndOfInputStream()
            it.stop()
            it.release()
        }
        if (!reuseVirtualDisplay) {
            virtualDisplay = null
        }
        videoEncoder = null
        // suface needs to be release after `imageReader.close()` to imageReader access released surface
        // https://github.com/rustdesk/rustdesk/issues/4118#issuecomment-1515666629
        surface?.release()

        // release audio
        _isAudioStart = false
        audioRecordHandle.tryReleaseAudio()
    }

    fun destroy() {
        Log.d(logTag, "destroy service")
        _isReady = false
        _isAudioStart = false

        stopCapture()

        if (reuseVirtualDisplay) {
            virtualDisplay?.release()
            virtualDisplay = null
        }

        mediaProjection = null
        checkMediaPermission()
        stopForeground(true)
        stopService(Intent(this, FloatingWindowService::class.java))
        stopSelf()
    }

    fun checkMediaPermission(): Boolean {
        Handler(Looper.getMainLooper()).post {
            MainActivity.flutterMethodChannel?.invokeMethod(
                "on_state_changed",
                mapOf("name" to "media", "value" to isReady.toString())
            )
        }
        Handler(Looper.getMainLooper()).post {
            MainActivity.flutterMethodChannel?.invokeMethod(
                "on_state_changed",
                mapOf("name" to "input", "value" to InputService.isOpen.toString())
            )
        }
        return isReady
    }

    // False when Android refuses the projection we hold.
    private fun startRecorder(mp: MediaProjection): Boolean {
        return if (useVP9) startVP9VideoRecorder(mp) else startRawVideoRecorder(mp)
    }

    private fun startRawVideoRecorder(mp: MediaProjection): Boolean {
        Log.d(logTag, "startRawVideoRecorder,screen info:$SCREEN_INFO")
        val target = surface
        if (target == null) {
            Log.d(logTag, "startRawVideoRecorder failed,surface is null")
            return false
        }
        return createOrSetVirtualDisplay(mp, target)
    }

    private fun startVP9VideoRecorder(mp: MediaProjection): Boolean {
        createMediaCodec()
        return videoEncoder?.let {
            surface = it.createInputSurface()
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                surface!!.setFrameRate(1F, FRAME_RATE_COMPATIBILITY_DEFAULT)
            }
            it.setCallback(cb)
            it.start()
            createOrSetVirtualDisplay(mp, surface!!)
        } ?: false
    }

    // https://github.com/bk138/droidVNC-NG/blob/b79af62db5a1c08ed94e6a91464859ffed6f4e97/app/src/main/java/net/christianbeier/droidvnc_ng/MediaProjectionService.java#L250
    // Reuse virtualDisplay if it exists, to avoid media projection confirmation dialog every connection.
    private fun createOrSetVirtualDisplay(mp: MediaProjection, s: Surface): Boolean {
        return try {
            virtualDisplay?.let {
                it.resize(SCREEN_INFO.width, SCREEN_INFO.height, SCREEN_INFO.dpi)
                it.setSurface(s)
            } ?: let {
                virtualDisplay = mp.createVirtualDisplay(
                    "RustDeskVD",
                    SCREEN_INFO.width, SCREEN_INFO.height, SCREEN_INFO.dpi, VIRTUAL_DISPLAY_FLAG_AUTO_MIRROR,
                    s, null, null
                )
            }
            true
        } catch (e: SecurityException) {
            // The token is no longer good. Upstream asks the person at the
            // device for another here. The caller goes on with screenshots
            // instead, and the session asks for a new one the same way as a
            // session that never had one.
            Log.w(logTag, "createOrSetVirtualDisplay: the projection was refused: $e")
            dropProjection()
            false
        }
    }

    private val cb: MediaCodec.Callback = object : MediaCodec.Callback() {
        override fun onInputBufferAvailable(codec: MediaCodec, index: Int) {}
        override fun onOutputFormatChanged(codec: MediaCodec, format: MediaFormat) {}

        override fun onOutputBufferAvailable(
            codec: MediaCodec,
            index: Int,
            info: MediaCodec.BufferInfo
        ) {
            codec.getOutputBuffer(index)?.let { buf ->
                sendVP9Thread.execute {
                    val byteArray = ByteArray(buf.limit())
                    buf.get(byteArray)
                    // sendVp9(byteArray)
                    codec.releaseOutputBuffer(index, false)
                }
            }
        }

        override fun onError(codec: MediaCodec, e: MediaCodec.CodecException) {
            Log.e(logTag, "MediaCodec.Callback error:$e")
        }
    }

    private fun createMediaCodec() {
        Log.d(logTag, "MediaFormat.MIMETYPE_VIDEO_VP9 :$MIME_TYPE")
        videoEncoder = MediaCodec.createEncoderByType(MIME_TYPE)
        val mFormat =
            MediaFormat.createVideoFormat(MIME_TYPE, SCREEN_INFO.width, SCREEN_INFO.height)
        mFormat.setInteger(MediaFormat.KEY_BIT_RATE, VIDEO_KEY_BIT_RATE)
        mFormat.setInteger(MediaFormat.KEY_FRAME_RATE, VIDEO_KEY_FRAME_RATE)
        mFormat.setInteger(
            MediaFormat.KEY_COLOR_FORMAT,
            MediaCodecInfo.CodecCapabilities.COLOR_FormatYUV420Flexible
        )
        mFormat.setInteger(MediaFormat.KEY_I_FRAME_INTERVAL, 5)
        try {
            videoEncoder!!.configure(mFormat, null, null, MediaCodec.CONFIGURE_FLAG_ENCODE)
        } catch (e: Exception) {
            Log.e(logTag, "mEncoder.configure fail!")
        }
    }

    private fun initNotification() {
        notificationManager = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        notificationChannel = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val channelId = "RustDesk"
            val channelName = "RustDesk Service"
            val channel = NotificationChannel(
                channelId,
                channelName, NotificationManager.IMPORTANCE_HIGH
            ).apply {
                description = "RustDesk Service Channel"
            }
            channel.lightColor = Color.BLUE
            channel.lockscreenVisibility = Notification.VISIBILITY_PRIVATE
            notificationManager.createNotificationChannel(channel)
            channelId
        } else {
            ""
        }
        notificationBuilder = NotificationCompat.Builder(this, notificationChannel)
    }

    @SuppressLint("UnspecifiedImmutableFlag")
    private fun createForegroundNotification() {
        val intent = Intent(this, MainActivity::class.java).apply {
            flags = Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_RESET_TASK_IF_NEEDED
            action = Intent.ACTION_MAIN
            addCategory(Intent.CATEGORY_LAUNCHER)
            putExtra("type", type)
        }
        val pendingIntent = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
            PendingIntent.getActivity(this, 0, intent, FLAG_UPDATE_CURRENT or FLAG_IMMUTABLE)
        } else {
            PendingIntent.getActivity(this, 0, intent, FLAG_UPDATE_CURRENT)
        }
        val notification = notificationBuilder
            .setOngoing(true)
            .setSmallIcon(R.mipmap.ic_stat_logo)
            .setDefaults(Notification.DEFAULT_ALL)
            .setAutoCancel(true)
            .setPriority(NotificationCompat.PRIORITY_DEFAULT)
            .setContentTitle(DEFAULT_NOTIFY_TITLE)
            .setContentText(translate(DEFAULT_NOTIFY_TEXT))
            .setOnlyAlertOnce(true)
            .setContentIntent(pendingIntent)
            .setColor(ContextCompat.getColor(this, R.color.primary))
            .setWhen(System.currentTimeMillis())
            .build()
        startForeground(DEFAULT_NOTIFY_ID, notification)
    }

    private fun loginRequestNotification(
        clientID: Int,
        type: String,
        username: String,
        peerId: String
    ) {
        val notification = notificationBuilder
            .setOngoing(false)
            .setPriority(NotificationCompat.PRIORITY_MAX)
            .setContentTitle(translate("Do you accept?"))
            .setContentText("$type:$username-$peerId")
            // .setStyle(MediaStyle().setShowActionsInCompactView(0, 1))
            // .addAction(R.drawable.check_blue, "check", genLoginRequestPendingIntent(true))
            // .addAction(R.drawable.close_red, "close", genLoginRequestPendingIntent(false))
            .build()
        notificationManager.notify(getClientNotifyID(clientID), notification)
    }

    private fun onClientAuthorizedNotification(
        clientID: Int,
        type: String,
        username: String,
        peerId: String
    ) {
        cancelNotification(clientID)
        val notification = notificationBuilder
            .setOngoing(false)
            .setPriority(NotificationCompat.PRIORITY_MAX)
            .setContentTitle("$type ${translate("Established")}")
            .setContentText("$username - $peerId")
            .build()
        notificationManager.notify(getClientNotifyID(clientID), notification)
    }

    private fun voiceCallRequestNotification(
        clientID: Int,
        type: String,
        username: String,
        peerId: String
    ) {
        val notification = notificationBuilder
            .setOngoing(false)
            .setPriority(NotificationCompat.PRIORITY_MAX)
            .setContentTitle(translate("Do you accept?"))
            .setContentText("$type:$username-$peerId")
            .build()
        notificationManager.notify(getClientNotifyID(clientID), notification)
    }

    private fun getClientNotifyID(clientID: Int): Int {
        return clientID + NOTIFY_ID_OFFSET
    }

    fun cancelNotification(clientID: Int) {
        notificationManager.cancel(getClientNotifyID(clientID))
    }

    @SuppressLint("UnspecifiedImmutableFlag")
    private fun genLoginRequestPendingIntent(res: Boolean): PendingIntent {
        val intent = Intent(this, MainService::class.java).apply {
            action = ACT_LOGIN_REQ_NOTIFY
            putExtra(EXT_LOGIN_REQ_NOTIFY, res)
        }
        return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
            PendingIntent.getService(this, 111, intent, FLAG_IMMUTABLE)
        } else {
            PendingIntent.getService(this, 111, intent, FLAG_UPDATE_CURRENT)
        }
    }

    private fun setTextNotification(_title: String?, _text: String?) {
        val title = _title ?: DEFAULT_NOTIFY_TITLE
        val text = _text ?: translate(DEFAULT_NOTIFY_TEXT)
        val notification = notificationBuilder
            .clearActions()
            .setStyle(null)
            .setContentTitle(title)
            .setContentText(text)
            .build()
        notificationManager.notify(DEFAULT_NOTIFY_ID, notification)
    }
}
