package com.teatt.pocket.feature.chat.notification

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import androidx.core.app.NotificationCompat
import androidx.core.content.ContextCompat
import com.teatt.pocket.MainActivity
import com.teatt.pocket.R
import com.teatt.pocket.data.chat.*

data class ChatTarget(val uid: Int, val room: String, val message: Long) {
    companion object {
        fun parse(intent: Intent?): ChatTarget? {
            if (intent?.action != ACTION_OPEN_CHAT) return null
            val uid = intent.getIntExtra("account", 0)
            val room = intent.getStringExtra("room") ?: return null
            val id = intent.getLongExtra("message", 0)
            if (uid <= 0 || !room.visibleTo(uid) || id <= 0) return null
            return ChatTarget(uid, room, id)
        }
    }
}

private const val ACTION_OPEN_CHAT = "com.teatt.pocket.OPEN_CHAT"
private const val CHANNEL = "messages"

class ChatAlerts(private val context: Context, private val uid: Int) {
    private val manager = context.getSystemService(NotificationManager::class.java)
    private val prefix = "chat.$uid."
    private fun tag(room: String) = prefix + room

    fun dismiss(room: String) = manager?.cancel(tag(room), 1)
    fun clear() {
        manager?.activeNotifications?.filter { it.tag?.startsWith(prefix) == true }
            ?.forEach { manager.cancel(it.tag, it.id) }
    }

    fun show(message: ChatMessage, title: String, hidden: Boolean) {
        if (Build.VERSION.SDK_INT >= 33 && ContextCompat.checkSelfPermission(context,
                Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) return
        val channel = NotificationChannel(CHANNEL, "聊天消息", NotificationManager.IMPORTANCE_HIGH)
        manager?.createNotificationChannel(channel)
        val intent = Intent(context, MainActivity::class.java).apply {
            action = ACTION_OPEN_CHAT
            flags = Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP
            putExtra("account", uid)
            putExtra("room", message.room)
            putExtra("message", message.id)
        }
        val open = PendingIntent.getActivity(context, tag(message.room).hashCode(), intent,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        val notification = NotificationCompat.Builder(context, CHANNEL)
            .setSmallIcon(R.drawable.ic_chat_notification)
            .setContentTitle(title)
            .setContentText(if (hidden) "收到一条新消息" else message.preview().take(150))
            .setVisibility(if (hidden) Notification.VISIBILITY_PRIVATE else Notification.VISIBILITY_PUBLIC)
            .setCategory(NotificationCompat.CATEGORY_MESSAGE)
            .setAutoCancel(true)
            .setContentIntent(open)
            .build()
        manager?.notify(tag(message.room), 1, notification)
    }
}
