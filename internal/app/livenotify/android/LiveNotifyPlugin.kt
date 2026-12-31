package dev.mygo

import android.annotation.SuppressLint
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.Bundle
import org.json.JSONArray
import org.json.JSONObject

/**
 * The live-activity notification plugin (实况通知): one ongoing, silently
 * updating notification per device while a task runs. It exists because
 * mygo.NewNotification cannot express setOngoing, ProgressStyle or the
 * Android 16 live-update fields.
 *
 * On Android 16+ the notification asks the system to promote it to a live
 * update (status bar chip and lock screen card): an indeterminate
 * ProgressStyle, the short critical text and the promotion extra. The extra
 * uses the literal key "android.requestPromotedOngoing" because the SDK
 * constant only exists from Android 16 QPR1 (SDK 36.1), and the manifest
 * declares the normal permission POST_PROMOTED_NOTIFICATIONS. A system that
 * does not promote simply shows a normal ongoing notification.
 *
 * A tap reuses the host's notification-click path: the PendingIntent carries
 * the mygo.notification extra into MyGoActivity, which sends
 * Event.notificationClicked(id) to Go (HandleNotificationClick).
 */
class LiveNotifyPlugin : MyGoPlugin {
    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        val ctx = PluginHost.context
        when (method) {
            "show" -> show(ctx, args, reply)
            "close" -> {
                cancel(ctx, args.optString("id", ""))
                reply.success(null)
            }
            "active" -> reply.success(active(ctx))
            else -> reply.failure(PluginFailure("NoMethod", method))
        }
    }

    private fun show(ctx: Context, args: JSONObject, reply: PluginReply) {
        val id = args.optString("id", "").trim()
        if (id.isEmpty()) {
            reply.failure(PluginFailure("BadRequest", "missing notification id"))
            return
        }
        try {
            ensureChannel(ctx)
            val n = build(ctx, id, args)
            val nm = ctx.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
            nm.notify(id, NOTIFICATION_ID, n)
            reply.success(JSONObject().put("promoted", promoted(ctx, id)))
        } catch (e: Exception) {
            reply.failure(PluginFailure("ShowFailed", e.toString()))
        }
    }

    // ensureChannel creates the silent, low-importance channel once. Its
    // importance is LOW (not MIN) so Android 16 may promote notifications
    // posted on it.
    private fun ensureChannel(ctx: Context) {
        val nm = ctx.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        if (nm.getNotificationChannel(CHANNEL_ID) != null) return
        val ch = NotificationChannel(CHANNEL_ID, "实况通知", NotificationManager.IMPORTANCE_LOW)
        ch.description = "任务运行中在通知栏与锁屏实时显示进度"
        ch.setShowBadge(false)
        ch.setSound(null, null)
        ch.enableVibration(false)
        nm.createNotificationChannel(ch)
    }

    private fun build(ctx: Context, id: String, args: JSONObject): Notification {
        val title = args.optString("title", "")
        val body = args.optString("body", "")
        val chip = args.optString("chip", "").trim()
        val open = Intent(ctx, MyGoActivity::class.java)
            .putExtra("mygo.notification", id)
            .addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP)
        val pi = PendingIntent.getActivity(ctx, 0, open, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        val b = Notification.Builder(ctx, CHANNEL_ID)
            .setSmallIcon(ctx.applicationInfo.icon)
            .setContentTitle(title)
            .setContentText(body)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setShowWhen(false)
            .setAutoCancel(false)
            .setContentIntent(pi)
            .setCategory(Notification.CATEGORY_PROGRESS)
        if (Build.VERSION.SDK_INT >= 36) {
            liveUpdate(b, body, chip)
        } else {
            b.setStyle(Notification.BigTextStyle().bigText(body))
        }
        return b.build()
    }

    // liveUpdate applies the Android 16 live-update structure: an
    // indeterminate ProgressStyle, the short critical text (the status bar
    // chip, at most 7 characters shows in full) and the promotion request.
    @SuppressLint("NewApi")
    private fun liveUpdate(b: Notification.Builder, body: String, chip: String) {
        val style = Notification.ProgressStyle().setProgressIndeterminate(true)
        b.setStyle(style)
        if (body.isNotEmpty()) b.setContentText(body)
        if (chip.isNotEmpty()) b.setShortCriticalText(chip)
        b.addExtras(Bundle().apply { putBoolean(PROMOTED_ONGOING_EXTRA, true) })
    }

    private fun cancel(ctx: Context, id: String) {
        if (id.trim().isEmpty()) return
        val nm = ctx.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        nm.cancel(id, NOTIFICATION_ID)
    }

    // active lists the tags of the live notifications the system currently
    // shows, so the App can tell a user-dismissed notification from a shown
    // one (a dismissed id is missing from the list).
    private fun active(ctx: Context): JSONObject {
        val nm = ctx.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        val out = JSONArray()
        try {
            for (sbn in nm.activeNotifications) {
                if (sbn.id == NOTIFICATION_ID && !sbn.tag.isNullOrEmpty()) out.put(sbn.tag)
            }
        } catch (_: Exception) {
        }
        return JSONObject().put("ids", out)
    }

    // promoted reports whether the system actually promoted the notification
    // (FLAG_PROMOTED_ONGOING); best effort, for logging only.
    @SuppressLint("NewApi")
    private fun promoted(ctx: Context, id: String): Boolean {
        if (Build.VERSION.SDK_INT < 36) return false
        return try {
            val nm = ctx.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
            nm.activeNotifications.any {
                it.tag == id && it.id == NOTIFICATION_ID &&
                    (it.notification.flags and Notification.FLAG_PROMOTED_ONGOING) != 0
            }
        } catch (_: Exception) {
            false
        }
    }

    companion object {
        private const val CHANNEL_ID = "mygo.live"
        private const val NOTIFICATION_ID = 0x6c76
        private const val PROMOTED_ONGOING_EXTRA = "android.requestPromotedOngoing"
    }
}
