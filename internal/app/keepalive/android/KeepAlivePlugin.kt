package dev.mygo

import android.Manifest
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.PowerManager
import android.provider.Settings
import org.json.JSONObject

/**
 * The background keep-alive plugin: starts and stops [KeepAliveService], an
 * Android foreground service (specialUse) that keeps the Go notification
 * poller running while the app is in the background. It also exposes the
 * battery-optimization exemption of the app.
 */
class KeepAlivePlugin : MyGoPlugin {
    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        val ctx = PluginHost.context
        when (method) {
            "start" -> start(ctx, args.optBoolean("requestPermission", false), reply)
            "stop" -> {
                KeepAliveService.requested = false
                KeepAliveService.running = false
                ctx.stopService(Intent(ctx, KeepAliveService::class.java))
                reply.success(state(ctx))
            }
            "state" -> reply.success(state(ctx))
            "requestIgnoreBattery" -> requestIgnoreBattery(ctx, reply)
            else -> reply.failure(PluginFailure("NoMethod", method))
        }
    }

    // start requests the notification permission first when asked to (the
    // user flipped the switch on); the service starts either way, because a
    // foreground service still runs when its notification is hidden.
    private fun start(ctx: Context, requestPermission: Boolean, reply: PluginReply) {
        if (requestPermission && Build.VERSION.SDK_INT >= 33 && !notificationGranted(ctx)) {
            PluginHost.requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS)) {
                startService(ctx, reply)
            }
            return
        }
        startService(ctx, reply)
    }

    private fun startService(ctx: Context, reply: PluginReply) {
        try {
            KeepAliveService.requested = true
            ctx.startForegroundService(Intent(ctx, KeepAliveService::class.java))
            reply.success(state(ctx))
        } catch (e: Exception) {
            KeepAliveService.requested = false
            reply.failure(PluginFailure("StartFailed", e.toString()))
        }
    }

    private fun state(ctx: Context): JSONObject {
        val o = JSONObject()
        o.put("running", KeepAliveService.running || KeepAliveService.requested)
        o.put("notificationGranted", notificationGranted(ctx))
        o.put("ignoringBattery", ignoringBattery(ctx))
        return o
    }

    private fun notificationGranted(ctx: Context): Boolean {
        if (Build.VERSION.SDK_INT < 33) return true
        return ctx.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED
    }

    private fun ignoringBattery(ctx: Context): Boolean {
        val pm = ctx.getSystemService(Context.POWER_SERVICE) as PowerManager
        return pm.isIgnoringBatteryOptimizations(ctx.packageName)
    }

    // requestIgnoreBattery opens the system dialog that exempts the app from
    // battery optimizations; when that activity is missing it opens the
    // list of apps instead.
    private fun requestIgnoreBattery(ctx: Context, reply: PluginReply) {
        if (ignoringBattery(ctx)) {
            reply.success(state(ctx))
            return
        }
        val direct = Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, Uri.parse("package:" + ctx.packageName))
        if (startSettings(direct)) {
            reply.success(state(ctx))
            return
        }
        val list = Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)
        if (startSettings(list)) {
            reply.success(state(ctx))
            return
        }
        reply.failure(PluginFailure("NoSettings", "battery optimization settings are not available"))
    }

    private fun startSettings(intent: Intent): Boolean {
        return try {
            val a = PluginHost.activity
            if (a != null) {
                a.startActivity(intent)
            } else {
                intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                PluginHost.context.startActivity(intent)
            }
            true
        } catch (e: Exception) {
            false
        }
    }
}
