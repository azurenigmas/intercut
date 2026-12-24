package com.azurenigmas.intercut

import android.app.PictureInPictureParams
import android.content.Intent
import android.content.pm.ActivityInfo
import android.content.res.Configuration
import android.graphics.Rect
import android.os.Build
import android.os.Bundle
import android.util.Rational
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.core.view.ViewCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.lifecycle.lifecycleScope
import com.azurenigmas.intercut.data.KplScheduleClient
import com.azurenigmas.intercut.design.ColorPalette
import com.azurenigmas.intercut.design.Sfx
import com.azurenigmas.intercut.design.ThemeManager
import com.azurenigmas.intercut.ui.RootStageContainer
import kotlinx.coroutines.isActive
import kotlinx.coroutines.async
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.repeatOnLifecycle
import kotlinx.coroutines.launch

class MainActivity : ComponentActivity() {
    private lateinit var themeManager: ThemeManager
    private lateinit var rootView: RootStageContainer
    private lateinit var backCallback: OnBackPressedCallback
    private var unsubscribeTheme: (() -> Unit)? = null
    private val stageRect = Rect()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        WindowCompat.setDecorFitsSystemWindows(window, false)
        preferHighestRefreshRate()

        themeManager = (application as IntercutApp).themeManager
        val silentTest = applicationInfo.flags and android.content.pm.ApplicationInfo.FLAG_DEBUGGABLE != 0 &&
            intent.getBooleanExtra("silent_test", false)
        Sfx.setSilent(silentTest)
        backCallback = object : OnBackPressedCallback(false) {
            override fun handleOnBackPressed() {
                if (!rootView.handleBack()) {
                    isEnabled = false
                    onBackPressedDispatcher.onBackPressed()
                }
            }
        }
        onBackPressedDispatcher.addCallback(this, backCallback)

        rootView = RootStageContainer(
            context = this,
            scope = lifecycleScope,
            currentThemeMode = { themeManager.mode },
            onThemeModeSelected = { mode -> themeManager.setMode(mode) },
            onToggleLightDark = { themeManager.toggleLightDark() },
            onRequestPiP = { enterStagePiP() },
            onToggleLandscape = { toggleLandscape() },
            currentBrightness = {
                val value = window.attributes.screenBrightness
                if (value >= 0f) value else android.provider.Settings.System.getInt(
                    contentResolver, android.provider.Settings.System.SCREEN_BRIGHTNESS, 128
                ) / 255f
            },
            onAdjustBrightness = { fraction ->
                val lp = window.attributes
                lp.screenBrightness = fraction.coerceIn(0.05f, 1f)
                window.attributes = lp
            },
            onChromeStateChanged = { _, hasBack ->
                backCallback.isEnabled = hasBack
                applyWindowBars(themeManager.palette)
                updateAutoPiPParams()
            },
        )
        setContentView(rootView)

        ViewCompat.setOnApplyWindowInsetsListener(rootView) { _, windowInsets ->
            val bars = windowInsets.getInsets(
                WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout(),
            )
            rootView.applySystemInsets(bars)
            windowInsets
        }

        rootView.addOnLayoutChangeListener { _, _, _, _, _, _, _, _, _ ->
            updateAutoPiPParams()
        }

        unsubscribeTheme = themeManager.addListener { palette ->
            applyWindowBars(palette)
            rootView.applyPalette(palette)
        }

        rootView.stageView.muted = silentTest
        rootView.postOnAnimation { rootView.stageView.warmPlayer() }
        lifecycleScope.launch {
            rootView.loadCatalog()
            repeatOnLifecycle(Lifecycle.State.STARTED) { rootView.monitorRooms() }
        }
        if (savedInstanceState == null) handleShareIntent(intent)
        loadLiveKplSchedule()
    }

    private fun loadLiveKplSchedule() {
        lifecycleScope.launch {
            repeatOnLifecycle(Lifecycle.State.STARTED) {
                while (kotlinx.coroutines.currentCoroutineContext().isActive) {
                    refreshSchedule()
                    val interval = when (KplScheduleClient.currentWindow()) {
                        com.azurenigmas.intercut.data.KplMatchWindow.LIVE,
                        com.azurenigmas.intercut.data.KplMatchWindow.NEAR -> 30_000L
                        else -> 180_000L
                    }
                    kotlinx.coroutines.delay(interval)
                }
            }
        }
    }

    private suspend fun refreshSchedule() = kotlinx.coroutines.coroutineScope {
            val board = KplScheduleClient.fetchBoard()
            rootView.setKplBoard(board)
            val featured = board?.featured ?: return@coroutineScope
            val dA = async { KplScheduleClient.loadCrest(featured.teamA.iconUrl) }
            val dB = async { KplScheduleClient.loadCrest(featured.teamB.iconUrl) }
            rootView.setKplCrests(
                featured.teamA.iconUrl, dA.await(),
                featured.teamB.iconUrl, dB.await(),
            )
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handleShareIntent(intent)
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        themeManager.onConfigurationChanged(newConfig)
        rootView.setLandscape(newConfig.orientation == Configuration.ORIENTATION_LANDSCAPE)
        applyWindowBars(themeManager.palette)
    }

    override fun onPictureInPictureModeChanged(
        isInPictureInPictureMode: Boolean,
        newConfig: Configuration,
    ) {
        super.onPictureInPictureModeChanged(isInPictureInPictureMode, newConfig)
        rootView.setInPictureInPicture(isInPictureInPictureMode)
        if (!isInPictureInPictureMode) {
            rootView.setLandscape(newConfig.orientation == Configuration.ORIENTATION_LANDSCAPE)
            applyWindowBars(themeManager.palette)
        }
    }

    override fun onStart() {
        super.onStart()
        Sfx.setForeground(true)
        rootView.stageView.resume()
    }

    override fun onStop() {
        Sfx.setForeground(false)
        rootView.stageView.pause()
        super.onStop()
    }

    override fun onDestroy() {
        Sfx.release()
        rootView.release()
        unsubscribeTheme?.invoke()
        unsubscribeTheme = null
        super.onDestroy()
    }

    private fun toggleLandscape() {
        val landscape = resources.configuration.orientation == Configuration.ORIENTATION_LANDSCAPE
        requestedOrientation = if (landscape) {
            ActivityInfo.SCREEN_ORIENTATION_PORTRAIT
        } else {
            ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
        }
    }

    private fun enterStagePiP() {
        if (rootView.canEnterPiP() && packageManager.hasSystemFeature(android.content.pm.PackageManager.FEATURE_PICTURE_IN_PICTURE))
            enterPictureInPictureMode(buildPiPParams(autoEnter = true))
    }

    private fun updateAutoPiPParams() {
        if (isInPictureInPictureMode || !packageManager.hasSystemFeature(android.content.pm.PackageManager.FEATURE_PICTURE_IN_PICTURE)) return
        // Only auto-enter PiP when the Stage is actually expanded (not when browsing Lobby).
        val auto = rootView.canEnterPiP()
        setPictureInPictureParams(buildPiPParams(autoEnter = auto))
    }

    private fun buildPiPParams(autoEnter: Boolean): PictureInPictureParams {
        rootView.getStageRect(stageRect)
        val builder = PictureInPictureParams.Builder()
            .setAspectRatio(Rational(16, 9))
            .setAutoEnterEnabled(autoEnter)
            .setSeamlessResizeEnabled(true)
        if (!stageRect.isEmpty) {
            builder.setSourceRectHint(stageRect)
        }
        return builder.build()
    }

    private fun applyWindowBars(palette: ColorPalette) {
        val controller = WindowInsetsControllerCompat(window, rootView)
        val landscape = resources.configuration.orientation == Configuration.ORIENTATION_LANDSCAPE
        val darkTop = rootView.isStageExpanded() || palette.isDark
        controller.isAppearanceLightStatusBars = !darkTop && !landscape
        controller.isAppearanceLightNavigationBars = !palette.isDark && !landscape
        if (landscape) {
            controller.systemBarsBehavior =
                WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
            controller.hide(WindowInsetsCompat.Type.systemBars())
        } else {
            controller.show(WindowInsetsCompat.Type.systemBars())
        }
    }

    private fun preferHighestRefreshRate() {
        val screen = display ?: return
        val mode = screen.mode
        val best = screen.supportedModes.filter {
            it.physicalWidth == mode.physicalWidth && it.physicalHeight == mode.physicalHeight
        }.maxByOrNull { it.refreshRate } ?: return
        val lp = window.attributes
        if (lp.preferredRefreshRate != best.refreshRate) {
            lp.preferredRefreshRate = best.refreshRate
            window.attributes = lp
        }
        if (Build.VERSION.SDK_INT >= 35) window.decorView.requestedFrameRate = best.refreshRate
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            window.attributes = window.attributes.apply {
                layoutInDisplayCutoutMode =
                    WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES
            }
        }
    }

    private fun handleShareIntent(intent: Intent?) {
        if (intent?.action != Intent.ACTION_SEND || intent.type != "text/plain") return
        val sharedText = intent.getStringExtra(Intent.EXTRA_TEXT)?.trim().orEmpty()
        if (sharedText.isEmpty()) return
        rootView.post { rootView.presentSharedLink(sharedText) }
    }
}
