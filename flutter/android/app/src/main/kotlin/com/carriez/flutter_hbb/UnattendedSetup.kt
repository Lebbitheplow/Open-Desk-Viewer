package com.carriez.flutter_hbb

import android.annotation.SuppressLint
import android.app.Activity
import android.app.KeyguardManager
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.PowerManager
import android.provider.Settings
import android.util.Log
import androidx.core.app.NotificationManagerCompat
import org.json.JSONObject

/**
 * OpenDeskViewer: what this device has to allow, once, to be reachable with
 * nobody at it.
 *
 * Read by the app's "Set up this device" card, which has a button per line, and
 * by the heartbeat, which is how the portal knows a device is not ready before
 * a technician tries to connect to it.
 */
object UnattendedSetup {
    private const val TAG = "unattendedSetup"

    const val STEP_NOTIFICATIONS = "notifications"
    const val STEP_BATTERY = "battery"
    const val STEP_OVERLAY = "overlay"
    const val STEP_ACCESSIBILITY = "accessibility"
    const val STEP_APP_INFO = "app_info"

    private var askedForNotifications = false

    // Whether our accessibility service is in the enabled list. Read from
    // Settings.Secure rather than AccessibilityManager: the latter reports
    // services that are enabled and running, and we want to know whether the
    // grant exists at all before the service has had a chance to start.
    fun accessibility(context: Context): Boolean {
        return try {
            val ours = ComponentName(context, InputService::class.java)
            Settings.Secure.getString(
                context.contentResolver, Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES
            ).orEmpty().split(':').any { ComponentName.unflattenFromString(it) == ours }
        } catch (e: Exception) {
            Log.w(TAG, "could not read the accessibility service list: $e")
            false
        }
    }

    fun batteryExempt(context: Context): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.M) return true
        val power = context.getSystemService(Context.POWER_SERVICE) as PowerManager
        return power.isIgnoringBatteryOptimizations(context.packageName)
    }

    fun overlay(context: Context): Boolean =
        Build.VERSION.SDK_INT < Build.VERSION_CODES.M || Settings.canDrawOverlays(context)

    fun notifications(context: Context): Boolean =
        NotificationManagerCompat.from(context).areNotificationsEnabled()

    // Android 13 and later grey out the accessibility switch of an app that was
    // installed from a file, until somebody allows it on the app info page. The
    // allowance itself cannot be read by the app it is about, so this answers
    // whether the restriction was put there, not whether it has been lifted.
    private fun restricted(context: Context): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) return false
        return try {
            val source =
                context.packageManager.getInstallSourceInfo(context.packageName).packageSource
            source == PackageInstaller.PACKAGE_SOURCE_LOCAL_FILE ||
                source == PackageInstaller.PACKAGE_SOURCE_DOWNLOADED_FILE
        } catch (e: Exception) {
            Log.d(TAG, "could not read the install source: $e")
            false
        }
    }

    fun status(context: Context): Map<String, Any> = mapOf(
        STEP_NOTIFICATIONS to notifications(context),
        STEP_BATTERY to batteryExempt(context),
        STEP_OVERLAY to overlay(context),
        STEP_ACCESSIBILITY to accessibility(context),
        "restricted" to restricted(context),
        "service_name" to context.getString(R.string.input_service_name),
    )

    @SuppressLint("BatteryLife")
    fun open(activity: Activity, step: String) {
        val self = Uri.parse("package:${activity.packageName}")
        val intent = when (step) {
            STEP_NOTIFICATIONS -> {
                // Android shows its own question once. After a refusal only the
                // settings page can change the answer.
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU && !askedForNotifications) {
                    askedForNotifications = true
                    requestPermission(activity, android.Manifest.permission.POST_NOTIFICATIONS)
                    return
                }
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                    Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
                        .putExtra(Settings.EXTRA_APP_PACKAGE, activity.packageName)
                } else {
                    Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, self)
                }
            }
            STEP_BATTERY -> Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, self)
            STEP_OVERLAY -> Intent(Settings.ACTION_MANAGE_OVERLAY_PERMISSION, self)
            STEP_ACCESSIBILITY -> Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS).apply {
                // Scrolls to and highlights our entry where Settings supports
                // it, and is ignored where it does not.
                val key = ComponentName(activity, InputService::class.java).flattenToString()
                putExtra(":settings:fragment_args_key", key)
                putExtra(
                    ":settings:show_fragment_args",
                    Bundle().apply { putString(":settings:fragment_args_key", key) }
                )
            }
            STEP_APP_INFO -> Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, self)
            else -> return
        }
        try {
            activity.startActivity(intent)
        } catch (e: Exception) {
            Log.w(TAG, "no settings page for $step: $e")
        }
    }

    // The heartbeat's `readiness` object. The field names are the platform's.
    fun readiness(context: Context, projection: Boolean, captureMode: String): JSONObject {
        val keyguard = context.getSystemService(Context.KEYGUARD_SERVICE) as KeyguardManager
        return JSONObject().apply {
            put("accessibility", accessibility(context))
            put("battery_exempt", batteryExempt(context))
            put("overlay", overlay(context))
            put("notifications", notifications(context))
            put("projection", projection)
            put("locked", keyguard.isKeyguardLocked)
            put("capture_mode", captureMode)
            put("manufacturer", Build.MANUFACTURER)
            put("model", Build.MODEL)
            put("os_version", Build.VERSION.RELEASE)
        }
    }
}
