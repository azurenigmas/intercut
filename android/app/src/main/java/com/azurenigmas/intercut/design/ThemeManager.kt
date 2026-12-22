package com.azurenigmas.intercut.design

import android.content.Context
import android.content.res.Configuration
import java.util.concurrent.CopyOnWriteArrayList

/**
 * Reactive Light/Dark/System theme manager.
 * Drives seamless in-place theme updates without recreating MainActivity.
 */
class ThemeManager(context: Context) {
    private val prefs = context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
    private val listeners = CopyOnWriteArrayList<(ColorPalette) -> Unit>()

    var mode: ThemeMode = loadMode()
        private set

    private var systemDark: Boolean = isSystemDark(context.resources.configuration)

    val palette: ColorPalette
        get() = resolvePalette()

    fun setMode(newMode: ThemeMode) {
        if (mode == newMode) return
        val prev = palette
        mode = newMode
        prefs.edit().putString(KEY_THEME_MODE, newMode.name).apply()
        val next = palette
        if (prev.isDark != next.isDark) {
            dispatch(next)
        }
    }

    fun toggleLightDark() {
        setMode(if (palette.isDark) ThemeMode.LIGHT else ThemeMode.DARK)
    }

    fun onConfigurationChanged(config: Configuration) {
        val dark = isSystemDark(config)
        if (systemDark == dark) return
        systemDark = dark
        if (mode == ThemeMode.SYSTEM) {
            dispatch(palette)
        }
    }

    fun addListener(listener: (ColorPalette) -> Unit): () -> Unit {
        listeners.add(listener)
        listener(palette)
        return { listeners.remove(listener) }
    }

    private fun resolvePalette(): ColorPalette {
        val dark = when (mode) {
            ThemeMode.SYSTEM -> systemDark
            ThemeMode.LIGHT -> false
            ThemeMode.DARK -> true
        }
        return if (dark) ColorTokens.Dark else ColorTokens.Light
    }

    private fun dispatch(palette: ColorPalette) {
        for (listener in listeners) {
            listener(palette)
        }
    }

    private fun loadMode(): ThemeMode {
        val raw = prefs.getString(KEY_THEME_MODE, ThemeMode.SYSTEM.name)
        return runCatching { ThemeMode.valueOf(raw ?: ThemeMode.SYSTEM.name) }
            .getOrDefault(ThemeMode.SYSTEM)
    }

    private fun isSystemDark(config: Configuration): Boolean {
        return (config.uiMode and Configuration.UI_MODE_NIGHT_MASK) == Configuration.UI_MODE_NIGHT_YES
    }

    companion object {
        private const val PREFS_NAME = "intercut_theme"
        private const val KEY_THEME_MODE = "mode"
    }
}
