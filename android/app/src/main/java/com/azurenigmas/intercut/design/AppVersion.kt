package com.azurenigmas.intercut.design

import android.content.Context

/** Single source for the installed app version label shown in settings and notices. */
object AppVersion {
    fun label(context: Context): String {
        val name = runCatching {
            context.packageManager.getPackageInfo(context.packageName, 0).versionName
        }.getOrNull().orEmpty()
        if (name.isEmpty()) return ""
        return if (name.startsWith("v", ignoreCase = true)) name else "v$name"
    }
}
