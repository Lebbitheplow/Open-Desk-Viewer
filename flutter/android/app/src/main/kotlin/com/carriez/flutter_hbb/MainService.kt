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
    // One projection-upgrade request per fallback session, reset when capture
    // stops, so a session never raises the consent dialog more than once.
    private var projectionUpgradeRequested = false
    private var fallbackCaptureBuffer: ByteBuffer? = null
    // The OS rejects screenshots taken closer together than roughly this; asking
    // a little faster than the floor keeps the rate near the cap without a busy
    // loop of rejections.
    private val fallbackCaptureIntervalMs = 250L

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
                    isStart && usingFallbackCapture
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
                    stopCapture()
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
                mediaProjection =
                    mediaProjectionManager.getMediaProjection(Activity.RESULT_OK, it)
                checkMediaPermission()
                _isReady = true
                // If this token arrived to upgrade a screenshot-fallback session
                // (the consent dialog the accessibility service just accepted),
                // switch that session to full-rate capture now.
                if (isStart && usingFallbackCapture) {
                    swapToProjectionCapture()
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

    private fun requestMediaProjection() {
        // Open the auto-accept window before the dialog can appear, so the
        // accessibility service answers this consent dialog -- the one we are
        // about to raise -- and only this one. The instance path also polls for
        // the dialog; the companion fallback just sets the deadline when the
        // service is not connected.
        InputService.ctx?.beginConsentAutoAccept() ?: InputService.expectMediaProjectionConsent()
        val intent = Intent(this, PermissionRequestTransparentActivity::class.java).apply {
            action = ACT_REQUEST_MEDIA_PROJECTION
            flags = Intent.FLAG_ACTIVITY_NEW_TASK
        }
        startActivity(intent)
    }

    // Ask for a real projection while a screenshot-fallback session is running,
    // so an unattended device can be upgraded from a few frames a second to
    // full rate. Guarded so a session does not raise the dialog repeatedly:
    // only when the accessibility service is present to auto-accept it, and not
    // while a projection is already held or a request is already in flight.
    private fun upgradeFallbackToProjection() {
        if (mediaProjection != null || !usingFallbackCapture) return
        if (!InputService.isOpen) return
        if (projectionUpgradeRequested) return
        projectionUpgradeRequested = true
        Log.i(logTag, "requesting a MediaProjection to upgrade the screenshot fallback")
        requestMediaProjection()
    }

    // Replace a running screenshot-fallback session with the full-rate
    // MediaProjection pipeline, without dropping _isStart, so the remote side
    // sees the stream sharpen rather than cut out and resume.
    private fun swapToProjectionCapture() {
        val mp = mediaProjection ?: return
        if (!isStart || !usingFallbackCapture) return
        Log.i(logTag, "swapping screenshot fallback to full-rate MediaProjection")
        // Stop the screenshot loop first; its next tick sees this and returns.
        usingFallbackCapture = false
        updateScreenInfo(resources.configuration.orientation)
        surface = createSurface()
        if (useVP9) {
            startVP9VideoRecorder(mp)
        } else {
            startRawVideoRecorder(mp)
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

    fun startCapture(): Boolean {
        if (isStart) {
            return true
        }

        updateScreenInfo(resources.configuration.orientation)
        Log.d(logTag, "Start Capture")

        // No projection: fall back to accessibility screenshots if we can, so an
        // unattended or just-rebooted device is still viewable instead of black.
        val useFallback = mediaProjection == null
        if (useFallback) {
            if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R || !InputService.isOpen) {
                Log.w(logTag, "startCapture fail: no MediaProjection, and no accessibility screenshot fallback (sdk=${Build.VERSION.SDK_INT}, input=${InputService.isOpen})")
                return false
            }
            Log.i(logTag, "startCapture: no MediaProjection, using accessibility screenshot fallback")
            prepareFallbackBuffer()
            usingFallbackCapture = true
        } else {
            surface = createSurface()

            if (useVP9) {
                startVP9VideoRecorder(mediaProjection!!)
            } else {
                startRawVideoRecorder(mediaProjection!!)
            }

            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                if (!audioRecordHandle.createAudioRecorder(false, mediaProjection)) {
                    Log.d(logTag, "createAudioRecorder fail")
                } else {
                    Log.d(logTag, "audio recorder start")
                    audioRecordHandle.startAudioRecorder()
                }
            }
        }

        checkMediaPermission()
        _isStart = true
        FFI.setFrameRawEnable("video",true)
        MainActivity.rdClipboardManager?.setCaptureStarted(_isStart)
        if (usingFallbackCapture && Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            scheduleFallbackScreenshot()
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
    private fun scheduleFallbackScreenshot() {
        if (!isStart || !usingFallbackCapture) return
        val svc = InputService.ctx
        if (svc == null) {
            Log.w(logTag, "fallback capture: accessibility service gone, stopping")
            return
        }
        svc.requestScreenshot { bmp ->
            if (bmp != null && isStart && usingFallbackCapture) {
                pushFallbackFrame(bmp)
            }
            bmp?.recycle()
            if (isStart && usingFallbackCapture) {
                serviceHandler?.postDelayed({ scheduleFallbackScreenshot() }, fallbackCaptureIntervalMs)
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

    @Synchronized
    fun stopCapture() {
        Log.d(logTag, "Stop Capture")
        FFI.setFrameRawEnable("video",false)
        _isStart = false
        MainActivity.rdClipboardManager?.setCaptureStarted(_isStart)
        // stop the fallback screenshot loop; its next tick sees this and returns
        usingFallbackCapture = false
        // a later fallback session may upgrade again
        projectionUpgradeRequested = false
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

    private fun startRawVideoRecorder(mp: MediaProjection) {
        Log.d(logTag, "startRawVideoRecorder,screen info:$SCREEN_INFO")
        if (surface == null) {
            Log.d(logTag, "startRawVideoRecorder failed,surface is null")
            return
        }
        createOrSetVirtualDisplay(mp, surface!!)
    }

    private fun startVP9VideoRecorder(mp: MediaProjection) {
        createMediaCodec()
        videoEncoder?.let {
            surface = it.createInputSurface()
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                surface!!.setFrameRate(1F, FRAME_RATE_COMPATIBILITY_DEFAULT)
            }
            it.setCallback(cb)
            it.start()
            createOrSetVirtualDisplay(mp, surface!!)
        }
    }

    // https://github.com/bk138/droidVNC-NG/blob/b79af62db5a1c08ed94e6a91464859ffed6f4e97/app/src/main/java/net/christianbeier/droidvnc_ng/MediaProjectionService.java#L250
    // Reuse virtualDisplay if it exists, to avoid media projection confirmation dialog every connection.
    private fun createOrSetVirtualDisplay(mp: MediaProjection, s: Surface) {
        try {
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
        } catch (e: SecurityException) {
            Log.w(logTag, "createOrSetVirtualDisplay: got SecurityException, re-requesting confirmation");
            // This initiates a prompt dialog for the user to confirm screen projection.
            requestMediaProjection()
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
