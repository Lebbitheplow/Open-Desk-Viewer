package com.carriez.flutter_hbb

import android.app.Activity
import android.content.Intent
import android.media.projection.MediaProjectionManager
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.util.Log
import java.lang.ref.WeakReference

class PermissionRequestTransparentActivity: Activity() {
    private val logTag = "permissionRequest"

    companion object {
        // Whether a remote session still wants the projection it asked for.
        // Android can hold the request back, behind a lock screen for example,
        // and show it long after the session is over.
        @Volatile
        var sessionWaiting = false
            private set

        private var showing: WeakReference<PermissionRequestTransparentActivity>? = null

        fun expectForSession() {
            sessionWaiting = true
        }

        // Takes the question off the screen when the session that raised it
        // ends. Without this whoever picks the device up next finds a dialog
        // about a session that no longer exists.
        fun cancelForSession() {
            sessionWaiting = false
            Handler(Looper.getMainLooper()).post { showing?.get()?.withdrawIfUnwanted() }
        }
    }

    private val forSession: Boolean
        get() = intent.getBooleanExtra(EXT_FOR_SESSION, false)

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        Log.d(logTag, "onCreate PermissionRequestTransparentActivity: intent.action: ${intent.action}")

        if (withdrawIfUnwanted()) return
        when (intent.action) {
            ACT_REQUEST_MEDIA_PROJECTION -> {
                showing = WeakReference(this)
                // Recreated with the dialog already up: it still answers to us.
                if (savedInstanceState != null) return
                val mediaProjectionManager =
                    getSystemService(MEDIA_PROJECTION_SERVICE) as MediaProjectionManager
                val intent = mediaProjectionManager.createScreenCaptureIntent()
                startActivityForResult(intent, REQ_REQUEST_MEDIA_PROJECTION)
            }
            else -> finish()
        }
    }

    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode == REQ_REQUEST_MEDIA_PROJECTION) {
            if (resultCode == RESULT_OK && data != null) {
                launchService(data)
            } else {
                setResult(RES_FAILED)
            }
        }

        close()
    }

    override fun onDestroy() {
        if (showing?.get() === this) showing = null
        super.onDestroy()
    }

    private fun withdrawIfUnwanted(): Boolean {
        if (!forSession || sessionWaiting) return false
        Log.i(logTag, "the session ended, withdrawing the capture request")
        finishActivity(REQ_REQUEST_MEDIA_PROJECTION)
        close()
        return true
    }

    // Not finishAndRemoveTask(): Android tells MainService a task was removed,
    // which it takes to mean the app was swiped away, and it hangs up every
    // session made from this device.
    private fun close() {
        finish()
        overridePendingTransition(0, 0)
    }

    private fun launchService(mediaProjectionResultIntent: Intent) {
        Log.d(logTag, "Launch MainService")
        val serviceIntent = Intent(this, MainService::class.java)
        serviceIntent.action = ACT_INIT_MEDIA_PROJECTION_AND_SERVICE
        serviceIntent.putExtra(EXT_MEDIA_PROJECTION_RES_INTENT, mediaProjectionResultIntent)

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            startForegroundService(serviceIntent)
        } else {
            startService(serviceIntent)
        }
    }

}
