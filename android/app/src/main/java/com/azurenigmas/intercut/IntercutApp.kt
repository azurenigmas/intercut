package com.azurenigmas.intercut

import android.app.Application
import com.azurenigmas.intercut.design.PlatformBadgePainter
import com.azurenigmas.intercut.design.ThemeManager

class IntercutApp : Application() {
    lateinit var themeManager: ThemeManager
        private set

    override fun onCreate() {
        super.onCreate()
        PlatformBadgePainter.init(this)
        themeManager = ThemeManager(this)
    }
}
