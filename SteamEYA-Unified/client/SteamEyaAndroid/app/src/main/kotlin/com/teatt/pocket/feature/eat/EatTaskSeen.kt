package com.teatt.pocket.feature.eat

import android.content.Context
import com.teatt.pocket.core.Api

/** Server and user isolation; do not reuse the legacy cross-account marker. */
object EatTaskSeen {
    internal fun accountKey(account: Int) = "${Api.BASE}:$account"
    private fun prefs(c:Context)=c.applicationContext.getSharedPreferences("pocket_eat",Context.MODE_PRIVATE)
    fun isSeen(context:Context,account:Int,taskId:Int)=account>0 && taskId>0 && prefs(context).getInt(accountKey(account),0)==taskId
    fun markSeen(context:Context,account:Int,taskId:Int){if(account>0 && taskId>0) prefs(context).edit().putInt(accountKey(account),taskId).apply()}
}
