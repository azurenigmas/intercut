package com.azurenigmas.intercut.ui

import android.annotation.SuppressLint
import android.content.Context
import android.content.res.Configuration
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.LinearGradient
import android.graphics.Paint
import android.graphics.RadialGradient
import android.graphics.Rect
import android.graphics.RectF
import android.graphics.Shader
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.media.AudioManager
import android.view.Gravity
import android.view.MotionEvent
import android.view.VelocityTracker
import android.view.View
import android.view.ViewConfiguration
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import androidx.core.graphics.Insets
import androidx.dynamicanimation.animation.FloatValueHolder
import androidx.dynamicanimation.animation.SpringAnimation
import com.azurenigmas.intercut.data.KplBoardSnapshot
import com.azurenigmas.intercut.design.AnimatedColor
import com.azurenigmas.intercut.design.AppVersion
import com.azurenigmas.intercut.design.ColorPalette
import com.azurenigmas.intercut.design.ColorTokens
import com.azurenigmas.intercut.design.Haptics
import com.azurenigmas.intercut.design.IconName
import com.azurenigmas.intercut.design.Metrics
import com.azurenigmas.intercut.design.Motion
import com.azurenigmas.intercut.design.MotionFrameLocker
import com.azurenigmas.intercut.design.OKLCH
import com.azurenigmas.intercut.design.Sfx
import com.azurenigmas.intercut.design.StrokeIconDrawable
import com.azurenigmas.intercut.design.ThemeMode
import com.azurenigmas.intercut.design.Typography
import com.azurenigmas.intercut.engine.CasterSource
import com.azurenigmas.intercut.engine.DelayTier
import com.azurenigmas.intercut.engine.Platform
import com.azurenigmas.intercut.engine.PreferenceWeight
import com.azurenigmas.intercut.engine.NativeBridge
import com.azurenigmas.intercut.engine.RoomVerification
import com.azurenigmas.intercut.media.DualSurfaceStageView
import kotlin.math.abs
import com.azurenigmas.intercut.data.RoomResolver
import kotlinx.coroutines.*
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit

/**
 * Two-tier flagship Intercut mobile architecture (Direction A):
 * - Base layer: Editorial LobbyView (Intercut signature, live KPL Hero Card, Group cards, Grouped live casters)
 * - Floating Mini-Player when an active Stage is minimized to Lobby
 * - Draggable Stage layer (16:9 hardware DualSurfaceStageView + Caster console + Quick-add strip + Monochrome dock)
 * - Strict Z-layer stack: Lobby (0dp) < MiniPlayer (12dp) < Stage (16dp) < LinkBar (19dp) < LiquidDelay (22dp) < Sheets (26dp)
 */
class RootStageContainer(
    context: Context,
    private val scope: CoroutineScope,
    private val currentThemeMode: () -> ThemeMode,
    private val onThemeModeSelected: (ThemeMode) -> Unit,
    private val onToggleLightDark: () -> Unit,
    private val onRequestPiP: () -> Unit,
    private val onToggleLandscape: () -> Unit,
    private val currentBrightness: () -> Float,
    private val onAdjustBrightness: (Float) -> Unit,
    private val onChromeStateChanged: (stageExpanded: Boolean, hasBackTarget: Boolean) -> Unit,
) : FrameLayout(context) {

    val stageView = DualSurfaceStageView(context)

    // Layer 0: Lobby + Floating Mini-Player
    val lobbyView: LobbyView
    private val miniPlayer = FloatingMiniPlayer(context)

    // Layer 1: Full-screen draggable Stage container
    private val stageLayer = FrameLayout(context)
    private val stageWrapper = FrameLayout(context)
    private val stageAuraCanvas = StageAmbientCanvas(context)
    private val onAirPill = OnAirMorphPill(context)
    private val collapseBtn: ImageView
    private val collapseIcon = StrokeIconDrawable(IconName.CHEVRON_DOWN, ColorTokens.Dark.inkOnStage)
    private val stageControlsBar = LinearLayout(context)
    private val cutIcon = StrokeIconDrawable(IconName.CUT, ColorTokens.Dark.inkOnStage)
    private val pipIcon = StrokeIconDrawable(IconName.PIP, ColorTokens.Dark.inkOnStage)
    private val fullIcon = StrokeIconDrawable(IconName.FULLSCREEN, ColorTokens.Dark.inkOnStage)
    private val exitFullIcon = StrokeIconDrawable(IconName.EXIT_FULLSCREEN, ColorTokens.Dark.inkOnStage)
    private lateinit var fullscreenButton: ImageView
    private val playIcon = StrokeIconDrawable(IconName.PLAY, ColorTokens.Dark.inkOnStage)
    private val pauseIcon = StrokeIconDrawable(IconName.PAUSE, ColorTokens.Dark.inkOnStage)
    private val volumeIcon = StrokeIconDrawable(IconName.VOLUME, ColorTokens.Dark.inkOnStage)
    private val mutedIcon = StrokeIconDrawable(IconName.MUTED, ColorTokens.Dark.inkOnStage)
    private val playbackButton = makeStageIconButton(pauseIcon) {
        val target = activeCasterId
        if (stageView.userPaused && playingId == null && target != null && failedId == target) {
            cutToCaster(target)
        } else {
            stageView.setPlaybackPaused(!stageView.userPaused)
        }
    }
    private val audioButton = makeStageIconButton(volumeIcon) {
        stageView.muted = !stageView.muted
        syncPlaybackButtons()
        updateSfxGate()
        scheduleControlsHide()
    }
    private val refreshButton = makeStageIconButton(StrokeIconDrawable(IconName.REFRESH, ColorTokens.Dark.inkOnStage)) {
        stageView.playSelection { requestPlayback(force = true) }
        syncStageChrome(true)
        scheduleControlsHide()
    }
    private val landscapeDrawerButton = makeStageIconButton(StrokeIconDrawable(IconName.PANEL_RIGHT, ColorTokens.Dark.inkOnStage)) {
        Haptics.tick(it)
        setLandscapeDrawerOpen(!landscapeDrawerOpen)
        setStageControlsVisible(false)
    }
    private val stageGestureIndicator = VerticalMeterBar(context)

    private val divider = View(context)
    private val consoleScroll = ScrollView(context)
    private val consoleList = LinearLayout(context)
    private val quickRows = mutableListOf<LobbyCasterRow>()
    private val quickBackground = GradientDrawable().apply { cornerRadius = Metrics.dpF(context, Metrics.RADIUS_CARD) }
    private val quickAddRow = LinearLayout(context)
    private val emptyAddBtn = TextView(context)
    private val emptyAddBg = GradientDrawable().apply {
        shape = GradientDrawable.RECTANGLE
        cornerRadius = Metrics.dpF(context, Metrics.RADIUS_PILL)
    }
    private val floatingDock: FloatingStageDock
    private val dockBottomFade = View(context)
    private val dockBottomFadeBg = GradientDrawable().apply {
        orientation = GradientDrawable.Orientation.TOP_BOTTOM
    }
    private val miniBottomFade = View(context).apply {
        visibility = GONE
        importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO
    }
    private val miniBottomFadeBg = GradientDrawable().apply {
        orientation = GradientDrawable.Orientation.TOP_BOTTOM
    }

    // Layer 2+: Floating overlays (strictly elevated above Stage)
    private val linkBar = GlassLinkBar(context)
    private val delayOverlay = LiquidDelayOverlay(context)
    // Low-frequency sheets are built and attached on first use so cold start
    // and the Lobby first frame do not pay for their view hierarchies.
    private var rosterSheetRef: RosterBottomSheet? = null
    private var groupEditorSheetRef: GroupEditorSheet? = null
    private var settingsSheetRef: SettingsSheet? = null
    private var loginSheetRef: PlatformLoginSheet? = null
    private val rosterSheet: RosterBottomSheet
        get() = rosterSheetRef ?: buildRosterBottomSheet().also { rosterSheetRef = it }
    private val groupEditorSheet: GroupEditorSheet
        get() = groupEditorSheetRef ?: buildGroupEditorSheet().also { groupEditorSheetRef = it }
    private val settingsSheet: SettingsSheet
        get() = settingsSheetRef ?: buildSettingsSheet().also { settingsSheetRef = it }
    private val loginSheet: PlatformLoginSheet
        get() = loginSheetRef ?: buildPlatformLoginSheet().also { loginSheetRef = it }

    // Selection may lead the committed decoder while its first frame buffers.
    private val catalog = mutableListOf<RosterEntry>()
    private val groups = SystemRoster.loadGroups(context).toMutableList()
    private val stageSources = mutableListOf<CasterSource>()
    private val rowPool = mutableListOf<CasterConsoleRow>()
    private var activeCasterId: String? = null
    private var activeGroupId: String? = null
    private var delayTier: DelayTier = DelayTier.DIRECT
    private var requestedDelay = 0
    private var qualityIndex: Int = 0
    private var cutHapticEnabled: Boolean = true
    private var soundFxEnabled: Boolean = true
    private var lastRemoved: Pair<Int, CasterSource>? = null

    private var palette: ColorPalette = ColorTokens.Dark
    private var systemInsets: Insets = Insets.NONE
    private var inPiP: Boolean = false
    private var isLandscape: Boolean = false
    private var controlsVisible: Boolean = true
    private var landscapeDrawerOpen: Boolean = false
    private var landscapeDrawerProgress: Float = 0f
    private val landscapeDrawerWidthPx = Metrics.dp(context, 332f)
    private val landscapeDrawerBg = GradientDrawable().apply {
        setColor(ColorTokens.Dark.sheetBackground)
    }
    private val landscapeDrawerScrim = View(context).apply {
        setBackgroundColor(ColorTokens.Dark.scrimSheet)
        alpha = 0f
        visibility = GONE
        elevation = Metrics.dpF(context, 17f)
        setOnClickListener { setLandscapeDrawerOpen(false) }
    }
    private val landscapeDrawerSpring = SpringAnimation(FloatValueHolder(0f)).apply {
        spring = Motion.SheetSettle.createForce(0f)
        minimumVisibleChange = 0.002f
        addUpdateListener { _, value, _ ->
            landscapeDrawerProgress = value.coerceIn(0f, 1f)
            applyLandscapeDrawerPosition()
        }
        addEndListener { _, _, _, _ ->
            MotionFrameLocker.release(landscapeDrawerTag)
            applyLandscapeDrawerPosition()
        }
    }
    private val landscapeDrawerTag = Any()

    // Stage presentation state:
    // hasSession = user has an active viewing session (either expanded or docked as Mini-Player)
    // stageExpand = 0f (Lobby visible, Stage parked offscreen) .. 1f (Stage fully expanded)
    private var hasSession: Boolean = false
    private var stageExpand: Float = 0f
    private var probe: NativeBridge? = null
    private var epoch = 0L
    private val expireVerification = Runnable {
        playingId?.let { setVerification(it, RoomVerification.UNKNOWN) }
    }

    private fun setVerification(id: String, status: RoomVerification) {
        val i = stageSources.indexOfFirst { it.id == id }
        if (i < 0 || stageSources[i].verification == status) return
        stageSources[i] = stageSources[i].copy(verification = status)
        rebuildConsoleRows(true)
    }

    private var lastKplClockSec: Int = -1
    private var lastKplClockConf: Float = 0f
    private var lastKplClockPtsUs: Long = Long.MIN_VALUE
    private var lastClockBurstMs: Long = 0L
    private fun loadPreference(id: String): PreferenceWeight = when (prefs.getString("pref_$id", null)) {
        PreferenceWeight.LESS.name -> PreferenceWeight.LESS
        PreferenceWeight.MORE.name -> PreferenceWeight.MORE
        else -> PreferenceWeight.DEFAULT
    }
    private fun savePreference(id: String, weight: PreferenceWeight) {
        prefs.edit().putString("pref_$id", weight.name).apply()
    }
    private fun RosterEntry.toSavedCasterSource(): CasterSource =
        toCasterSource().copy(preference = loadPreference(id))
    private val relayDirector = com.azurenigmas.intercut.engine.RelayDirector()
    private val relayTick = object : Runnable {
        override fun run() {
            if (!isAttachedToWindow || !hasSession) return
            evaluateAutoRelay()
            postDelayed(this, 1_000L)
        }
    }

    private fun evaluateAutoRelay() {
        val currentId = playingId ?: return
        if (delayTier == DelayTier.DIRECT || stageSources.size < 2) return
        if (stageView.userPaused || stageView.isHoldingActive) return
        if (stageSources.any { it.isPinned }) return
        val nowMs = android.os.SystemClock.elapsedRealtime()
        val candidates = stageSources.mapNotNull { src ->
            if (src.id == currentId) return@mapNotNull null
            val clk = stageView.alignedClock(src.id) ?: return@mapNotNull null
            com.azurenigmas.intercut.engine.RelayDirector.CandidateState(
                source = src,
                clock = clk,
                deadAir = clk.sigDeadAir,
                outgoingQuiet = clk.outQuiet,
                incomingQuiet = clk.inQuiet,
                outgoingPauseRisk = clk.outPauseRisk,
                incomingPauseRisk = clk.inPauseRisk,
                speechScore = if (clk.sigSpeaking) 3.2 else 2.2,
            )
        }
        val decision = relayDirector.selectNext(delayTier, nowMs, currentId, candidates) ?: return
        relayDirector.recordCut(decision.targetCasterId, nowMs)
        cutToCaster(decision.targetCasterId)
    }

    private fun resetProbe(id: String?) {
        val generation = ++epoch
        lastKplClockSec = -1
        lastKplClockConf = 0f
        lastKplClockPtsUs = Long.MIN_VALUE
        removeCallbacks(expireVerification)
        stageView.onLumaFrame = null
        if (id == null) {
            probe?.close()
            probe = null
            return
        }
        val worker = probe ?: NativeBridge(context).also { probe = it }
        setVerification(id, RoomVerification.UNKNOWN)
        stageView.onLumaFrame = { source, pts, pixels ->
            val result = worker.inspectFrame(generation, pts, pixels)
            val rawStatus = result.verification
            // Mirror ARCHITECTURE.md §7.1: a confirmed OUTSIDE KPL schedule blocks replay co-stream admission
            // while never stopping direct viewing of the current stream.
            val window = com.azurenigmas.intercut.data.KplScheduleClient.currentWindow()
            val entry = stageSources.find { it.id == source }
            val status = if (entry != null && !entry.isOfficial &&
                rawStatus == RoomVerification.MATCH_COSTREAM &&
                window == com.azurenigmas.intercut.data.KplMatchWindow.OUTSIDE
            ) RoomVerification.NON_MATCH else rawStatus
            post {
                if (generation == epoch && playingId == source) {
                    if (result.hasClock && result.clockConfidence >= 0.72f) {
                        lastKplClockSec = result.clockSec
                        lastKplClockConf = result.clockConfidence
                        lastKplClockPtsUs = pts
                        val nowMs = android.os.SystemClock.elapsedRealtime()
                        if (!result.isClockEdge && delayTier != DelayTier.DIRECT && stageSources.size >= 2 && nowMs - lastClockBurstMs >= 15_000L) {
                            lastClockBurstMs = nowMs
                            stageView.requestClockEdgeBurst()
                        }
                    }
                    setVerification(source, status)
                    removeCallbacks(expireVerification)
                    postDelayed(expireVerification, 12_000)
                }
            }
        }
    }

    private val prefs by lazy { context.getSharedPreferences("stage", Context.MODE_PRIVATE) }
    private val refreshLists = Runnable {
        refreshListsQueued = false
        if (isAttachedToWindow) {
            syncLobbyAndRoster()
            if (hasSession) refreshQuickAdd()
        }
    }
    private var refreshListsQueued = false
    private fun scheduleRefreshLists() {
        if (refreshListsQueued) return
        refreshListsQueued = true
        postDelayed({
            if (refreshListsQueued) MotionFrameLocker.runOrDefer(refreshLists)
        }, 120L)
    }
    private var resolveJob: Job? = null
    private var retries = 0
    private var selectedId: String? = null
    private var playingId: String? = null
    private var failedId: String? = null
    private val exhaustedAudioCandidates = mutableSetOf<String>()
    private val catalogLoaded = CompletableDeferred<Unit>()
    private var awaitingOfficial = false
    private var firstPresencePending = true

    suspend fun loadCatalog() {
        catalog.addAll(withContext(Dispatchers.IO) { SystemRoster.load(context) })
        qualityIndex = prefs.getInt("quality", 0).coerceIn(0, 3)
        cutHapticEnabled = prefs.getBoolean("haptics", true)
        for ((key, value) in prefs.all) {
            if (!key.startsWith("room.") || value !is String || catalog.any { it.id == key.removePrefix("room.") }) continue
            val source = RoomResolver.parse(value) ?: continue
            if (source.id == key.removePrefix("room.")) catalog.add(RosterEntry(
                source.id, source.name, source.platform, source.roomUrl, isFavorite = true))
        }
        catalogLoaded.complete(Unit)
        syncLobbyAndRoster()
    }

    private var manualRefreshJob: Job? = null

    private suspend fun refreshOnlineOnce() {
        val permits = Semaphore(4)
        val officials = catalog.filter { it.isOfficial }
        val others = catalog.filterNot { it.isOfficial }.sortedByDescending { it.isFavorite }
        val ordered = officials + others
        var officialsRemaining = officials.size
        if (officialsRemaining == 0) firstPresencePending = false
        // Stream each result as it arrives so a single slow room never stalls the lobby.
        coroutineScope {
            for (entry in ordered) {
                launch(Dispatchers.IO) {
                    val online = permits.withPermit {
                        withTimeoutOrNull(8_000L) { RoomResolver.online(entry.toCasterSource()) }
                    }
                    withContext(Dispatchers.Main.immediate) {
                        val live = online == true || entry.id == playingId
                        val changed = entry.checked != (online != null) || entry.isOnline != live
                        entry.checked = online != null
                        entry.isOnline = live
                        if (entry.isOfficial) {
                            officialsRemaining--
                            if (online == true || officialsRemaining <= 0) {
                                firstPresencePending = false
                            }
                            if (awaitingOfficial && hasSession && stageSources.isEmpty()) {
                                if (online == true) {
                                    awaitingOfficial = false
                                    toggleCasterInStage(entry)
                                } else if (officialsRemaining <= 0) {
                                    awaitingOfficial = false
                                }
                            }
                        }
                        if (changed) scheduleRefreshLists()
                    }
                }
            }
        }
    }

    suspend fun monitorRooms() {
        while (currentCoroutineContext().isActive) {
            refreshOnlineOnce()
            delay(60_000)
        }
    }

    private fun requestPlayback(force: Boolean = false, retry: Boolean = false) {
        val target = stageSources.find { it.id == activeCasterId }
        if (stageSources.size < 2) delayTier = DelayTier.DIRECT
        val seconds = delayTier.seconds
        if (!force && selectedId == target?.id && requestedDelay == seconds &&
            (playingId == null || stageSources.any { it.id == playingId })) return
        requestedDelay = seconds
        if (!retry) retries = 0
        resolveJob?.cancel()
        stageView.cancelPending()
        selectedId = target?.id
        failedId = null
        if (target == null || stageSources.none { it.id == playingId }) {
            playingId = null
            resetProbe(null)
            stageView.stop()
            if (isAttachedToWindow) notifyChromeState()
        }
        if (target == null) return
        stageView.selectSource(target.id)
        if (!force && playingId == target.id && stageView.appliedDelaySeconds == seconds) {
            rebuildConsoleRows(true)
            return
        }
        // On auto cap long queues to the desktop medium ladder. A 60s
        // original feed at 8 Mb/s alone exceeds the per-decoder 48 MiB cap.
        rebuildConsoleRows(true)
        val quality = if (seconds == DelayTier.SENTENCE.seconds && qualityIndex == 0) "medium"
            else listOf("auto", "low", "medium", "high")[qualityIndex]
        resolveJob = scope.launch {
            val jar = if (target.platform == Platform.BILIBILI) runCatching { PlatformLoginSheet.biliCookies(context) }.getOrNull() else null
            val stream = withContext(Dispatchers.IO) {
                val cookie = runCatching { jar?.getCookie("https://api.live.bilibili.com/") }.getOrNull()
                RoomResolver.resolve(target, quality, cookie)
            }
            if (selectedId != target.id) return@launch
            if (stream == null) playbackFailed(target.id)
            else stageView.play(target.id, stream.url, stream.headers, seconds)
        }
    }

    private fun playbackFailed(id: String) {
        if (id != selectedId && id != playingId) return
        playingId = stageView.playingId
        if (playingId == null) {
            resetProbe(null)
            notifyChromeState()
        }
        if (id == selectedId) {
            // Re-resolve a transiently failed direct feed, retaining the old
            // decoder. Never repeat a full delayed warmup on a budget failure.
            if (requestedDelay == 0 && retries < 2 && hasSession && !stageView.userPaused) {
                val backoff = 1_000L shl retries
                retries++
                resolveJob = scope.launch {
                    delay(backoff)
                    if (selectedId == id && hasSession && !stageView.userPaused)
                        requestPlayback(force = true, retry = true)
                    else if (selectedId == id) playbackFailed(id)
                }
                syncStageChrome(true)
                rebuildConsoleRows(true)
                return
            }
            failedId = id
            val attempted = delayTier
            delayTier = DelayTier.entries.first { it.seconds == stageView.appliedDelaySeconds }
            requestedDelay = delayTier.seconds
            if (playingId != null) {
                for (i in stageSources.indices) if (stageSources[i].isPinned && stageSources[i].id != playingId) stageSources[i] = stageSources[i].copy(isPinned = false)
                activeCasterId = playingId
                selectedId = playingId
                stageView.restoreAfterFailure()
            }
            val source = stageSources.find { it.id == id } ?: return
            val notice = if (playingId == id && attempted != delayTier) "${attempted.label} · ${delayTier.label}"
                else if (playingId == id) "${source.name} · 清晰度" else "${source.name} · 断流"
            linkBar.show(notice, "刷新") {
                if (stageSources.any { it.id == id }) {
                    stageView.playSelection {
                        activeCasterId = id
                        delayTier = attempted
                        requestPlayback(force = true)
                    }
                    syncStageChrome(true)
                }
            }
        }
        syncStageChrome(true)
        rebuildConsoleRows(true)
    }

    fun release() {
        resolveJob?.cancel()
        manualRefreshJob?.cancel()
        refreshListsQueued = false
        stageExpandSpring.cancel()
        delayOverlay.close(false)
        loginSheetRef?.teardownWebView()
        removeCallbacks(autoHideControls)
        resetProbe(null)
        stageView.release()
    }

    private val stageExpandSpring = SpringAnimation(FloatValueHolder(0f)).apply {
        spring = Motion.SheetSettle.createForce(0f)
        minimumVisibleChange = 0.002f
        addUpdateListener { _, value, _ ->
            stageExpand = value.coerceIn(0f, 1f)
            applyStageTransition()
        }
        addEndListener { _, _, _, _ ->
            MotionFrameLocker.release(this@RootStageContainer)
            applyStageTransition()
            notifyChromeState()
        }
    }

    private val rootBgAnim = AnimatedColor(this, ColorTokens.Dark.background, Motion.DURATION_THEME_CROSSFADE_MS, Motion.EaseInOutCubic)
    private val flingThresholdPx = Motion.flingThresholdPx(context, 1000f)
    private val rootBgPaint = Paint()
    private val touchSlop = ViewConfiguration.get(context).scaledTouchSlop
    private val audioManager = context.getSystemService(Context.AUDIO_SERVICE) as? AudioManager
    private val autoHideControls = Runnable { setStageControlsVisible(false) }

    init {
        setWillNotDraw(false)
        Sfx.init(context)
        soundFxEnabled = Sfx.isEnabled(context)
        isLandscape = resources.configuration.orientation == Configuration.ORIENTATION_LANDSCAPE

        stageView.onPlaying = { id ->
            if (selectedId == id) {
                if (playingId != null && playingId != id && cutHapticEnabled) Haptics.cut(this)
                if (playingId != id) exhaustedAudioCandidates.clear()
                playingId = id
                retries = 0
                resetProbe(id)
                failedId = null
                if (!isStageExpanded()) syncLobbyAndRoster()
                notifyChromeState()
                syncStageChrome(true)
                rebuildConsoleRows(true)
            }
        }
        stageView.onFailure = ::playbackFailed
        stageView.onBufferingChange = {
            if (hasSession) {
                syncStageChrome(true)
                rebuildConsoleRows(true)
            }
        }
        stageView.onMonitorExhausted = { id ->
            exhaustedAudioCandidates.add(id)
            if (hasSession) rebuildConsoleRows(true)
        }
        stageView.onAcousticUpdate = { snap ->
            if (hasSession) {
                var changed = false
                for (i in stageSources.indices) {
                    val item = stageSources[i]
                    val speaking = when {
                        snap != null && item.id == snap.referenceId -> snap.refSpeaking
                        snap != null && item.id == snap.targetId -> snap.sigSpeaking
                        else -> false
                    }
                    if (item.isSpeaking != speaking) {
                        stageSources[i] = item.copy(isSpeaking = speaking)
                        changed = true
                    }
                }
                if (changed) rebuildConsoleRows(animate = false)
            }
        }
        stageView.cookieProvider = { source ->
            val jar = runCatching { PlatformLoginSheet.cookiesFor(context, source.platform) }.getOrNull()
            val url = when (source.platform) {
                Platform.BILIBILI -> "https://api.live.bilibili.com/"
                Platform.DOUYU -> "https://www.douyu.com/"
                Platform.HUYA -> "https://www.huya.com/"
                Platform.DOUYIN -> "https://live.douyin.com/"
            }
            runCatching { jar?.getCookie(url) }.getOrNull()
        }
        // 0. Build Flagship Lobby
        lobbyView = LobbyView(
            context = context,
            onToggleLightDark = {
                Sfx.tick()
                onToggleLightDark()
            },
            onOpenSettings = { openSettingsSheet() },
            onLaunchOfficial = { launchDefaultOrOfficialStage() },
            onLaunchGroup = { group -> launchGroupIntoStage(group) },
            onWatchCaster = { entry -> handleLobbyCasterTap(entry) },
            onToggleFavorite = ::toggleFavorite,
            onPasteLink = {
                val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? android.content.ClipboardManager
                val clip = cm?.primaryClip?.getItemAt(0)?.coerceToText(context)?.toString()?.trim().orEmpty()
                if (clip.isNotEmpty()) presentSharedLink(clip)
                else linkBar.show("剪贴板为空", "", 2000L) {}
            },
            onCreateGroup = { openGroupCreate() },
            onEditGroup = { group -> openGroupEdit(group) },
        )
        addView(lobbyView, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))

        // Mini-Player floating above Lobby bottom when Stage is minimized
        miniPlayer.apply {
            visibility = GONE
            onExpand = {
                Sfx.fold()
                expandStage(true)
            }
            onTogglePause = {
                stageView.setPlaybackPaused(!stageView.userPaused)
                syncPlaybackButtons()
                syncStageChrome(true)
            }
            onCutNext = { triggerNextCut(fromUserTap = true) }
            onClose = { closeSession() }
        }
        miniBottomFade.background = miniBottomFadeBg
        miniBottomFade.elevation = Metrics.dpF(context, 10f)
        addView(miniBottomFade)
        addView(miniPlayer)

        // 1. Build Stage Layer (elevated cleanly above Lobby & Mini-Player)
        stageLayer.elevation = Metrics.dpF(context, 16f)
        stageLayer.isClickable = true
        stageLayer.visibility = GONE

        stageLayer.importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS
        stageWrapper.setBackgroundColor(ColorTokens.Dark.stageWell)
        stageWrapper.clipChildren = true
        stageWrapper.addView(stageView, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
        stageWrapper.addView(stageAuraCanvas, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
        stageWrapper.addView(onAirPill, LayoutParams(LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT))

        collapseBtn = makeStageIconButton(collapseIcon) {
            Haptics.tick(it)
            Sfx.fold()
            if (isLandscape) onToggleLandscape() else expandStage(false)
        }
        collapseBtn.contentDescription = "收起"
        stageWrapper.addView(collapseBtn, LayoutParams(Metrics.dp(context, 48f), Metrics.dp(context, 48f)))

        stageControlsBar.orientation = LinearLayout.HORIZONTAL
        stageControlsBar.gravity = Gravity.CENTER_VERTICAL
        stageControlsBar.addView(makeStageIconButton(cutIcon) {
            triggerNextCut(fromUserTap = true)
            scheduleControlsHide()
        })
        stageControlsBar.addView(makeStageIconButton(pipIcon) {
            Haptics.tick(it)
            onRequestPiP()
        })
        fullscreenButton = makeStageIconButton(fullIcon) {
            Haptics.tick(it)
            onToggleLandscape()
        }
        stageControlsBar.addView(fullscreenButton)
        stageControlsBar.getChildAt(0).contentDescription = "切镜"
        stageControlsBar.getChildAt(1).contentDescription = "画中画"
        fullscreenButton.contentDescription = "全屏"
        playbackButton.contentDescription = "播放或暂停预览"
        audioButton.contentDescription = "静音切换"
        refreshButton.contentDescription = "刷新直播"
        landscapeDrawerButton.contentDescription = "导播栏"
        landscapeDrawerButton.visibility = GONE
        stageControlsBar.addView(playbackButton)
        stageControlsBar.addView(audioButton)
        stageControlsBar.addView(refreshButton)
        stageControlsBar.addView(landscapeDrawerButton)
        stageView.onPauseChange = {
            if (hasSession) rebuildConsoleRows(true)
            syncPlaybackButtons()
            syncStageChrome(true)
            setStageControlsVisible(true)
            notifyChromeState()
        }
        stageWrapper.addView(stageControlsBar, LayoutParams(LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT))
        stageWrapper.addView(stageGestureIndicator, LayoutParams(LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT))
        attachStageGestures()
        stageLayer.addView(stageWrapper)

        stageLayer.addView(divider)

        // Stage Console Rail + Quick-Add Online Strip
        consoleList.orientation = LinearLayout.VERTICAL
        val padH = Metrics.dp(context, Metrics.SPACE_16)
        consoleList.setPadding(padH, Metrics.dp(context, 14f), padH, Metrics.dp(context, 112f))

        quickAddRow.orientation = LinearLayout.VERTICAL
        quickAddRow.background = quickBackground

        Typography.control(emptyAddBtn)
        emptyAddBtn.text = "+ 主播"
        emptyAddBtn.gravity = Gravity.CENTER
        emptyAddBtn.background = emptyAddBg
        emptyAddBtn.setPadding(Metrics.dp(context, 22f), 0, Metrics.dp(context, 22f), 0)
        emptyAddBtn.setOnClickListener {
            Haptics.tick(it)
            openRosterSheet()
        }

        consoleScroll.overScrollMode = View.OVER_SCROLL_NEVER
        consoleScroll.isVerticalScrollBarEnabled = false
        consoleScroll.addView(consoleList, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT))
        stageLayer.addView(landscapeDrawerScrim)
        stageLayer.addView(consoleScroll)

        floatingDock = FloatingStageDock(
            context = context,
            onTapDelay = { rect ->
                delayOverlay.openFrom(rect, delayTier)
                notifyChromeState()
            },
            onTapRoster = { openRosterSheet() },
            onTapSettings = { openSettingsSheet() },
        )
        dockBottomFade.background = dockBottomFadeBg
        dockBottomFade.elevation = Metrics.dpF(context, 5f)
        dockBottomFade.importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO
        stageLayer.addView(dockBottomFade)
        stageLayer.addView(floatingDock)
        addView(stageLayer, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))

        // 2. Elevated overlays strictly above StageLayer (16dp)
        linkBar.elevation = Metrics.dpF(context, 19f)
        addView(linkBar)

        delayOverlay.elevation = Metrics.dpF(context, 22f)
        delayOverlay.onAnchorVisibilityChanged = { visible ->
            floatingDock.setDelayAnchorVisible(visible)
            notifyChromeState()
        }
        delayOverlay.onSelectTier = { next ->
            if (next != delayTier) Sfx.tick()
            delayTier = next
            syncStageChrome(animate = true)
        }
        addView(delayOverlay, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))

        // Sheets are attached lazily through the accessors above.

        syncLobbyAndRoster()
    }

    private fun buildRosterBottomSheet(): RosterBottomSheet {
        val sheet = RosterBottomSheet(
            context = context,
            onToggleStageCaster = { entry -> toggleCasterInStage(entry) },
            onToggleFavorite = ::toggleFavorite,
            onApplyGroup = { group -> applyCasterGroup(group) },
            onRefreshOnline = {
                if (manualRefreshJob?.isActive != true) {
                    manualRefreshJob = scope.launch { refreshOnlineOnce() }
                }
            },
            onPasteLink = {
                val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? android.content.ClipboardManager
                val clip = cm?.primaryClip?.getItemAt(0)?.coerceToText(context)?.toString()?.trim().orEmpty()
                if (clip.isNotEmpty()) {
                    rosterSheet.dismiss()
                    presentSharedLink(clip)
                } else {
                    linkBar.show("剪贴板为空", "", 2000L) {}
                }
            },
            onCreateGroup = {
                rosterSheet.dismiss()
                openGroupCreate()
            },
            onEditGroup = { group ->
                rosterSheet.dismiss()
                openGroupEdit(group)
            },
            onCreateGroupFromStage = {
                if (stageSources.size >= 2) {
                    val memberIds = stageSources.map { it.id }
                    val initialPrefs = stageSources
                        .filter { it.preference != PreferenceWeight.DEFAULT }
                        .associate { it.id to it.preference }
                    rosterSheet.dismiss()
                    groupEditorSheet.openCreate(catalog, SystemRoster.nextGroupName(groups), memberIds, initialPrefs)
                    notifyChromeState()
                }
            },
            onDeleteGroup = { target -> deleteGroupWithUndo(target) },
        ).apply {
            elevation = Metrics.dpF(context, 26f)
            onDismissed = {
                clearSearch()
                notifyChromeState()
            }
        }
        addView(sheet, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
        sheet.applyPalette(palette)
        sheet.setBottomInset(systemInsets.bottom)
        sheet.setData(catalog, groups, stageSources.mapTo(HashSet()) { it.id })
        return sheet
    }

    private fun buildGroupEditorSheet(): GroupEditorSheet {
        val sheet = GroupEditorSheet(
            context = context,
            onSaveGroup = { editingId, rawName, memberIds, prefsMap ->
                saveGroupFromEditor(editingId, rawName, memberIds, prefsMap)
            },
            onDeleteGroup = { target -> deleteGroupWithUndo(target) },
        ).apply {
            elevation = Metrics.dpF(context, 28f)
            onDismissed = {
                hideKeyboard()
                notifyChromeState()
            }
        }
        addView(sheet, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
        sheet.applyPalette(palette)
        sheet.setBottomInset(systemInsets.bottom)
        return sheet
    }


    private fun buildSettingsSheet(): SettingsSheet {
        val sheet = SettingsSheet(
            context = context,
            onThemeModeChanged = { mode -> onThemeModeSelected(mode) },
            onQualityChanged = { q ->
                if (qualityIndex != q) {
                    qualityIndex = q
                    prefs.edit().putInt("quality", q).apply()
                    requestPlayback(force = true)
                }
            },
            onCutHapticChanged = { enabled ->
                cutHapticEnabled = enabled
                prefs.edit().putBoolean("haptics", enabled).apply()
                Sfx.tick()
            },
            onSoundFxChanged = { enabled ->
                soundFxEnabled = enabled
                Sfx.setEnabled(context, enabled)
                Sfx.setMuted(stageView.muted || !enabled)
                if (enabled) Sfx.tick()
            },
            onOpenPlatformLogin = { platform ->
                settingsSheet.dismiss()
                if (loginSheet.signedIn(platform)) {
                    linkBar.show("退出${PlatformLabels.shortName(platform)}？", "退出", cancelLabel = "取消") {
                        loginSheet.logout(platform) {
                            settingsSheet.setPlatformSignedIn(platform, loginSheet.signedIn(platform), palette)
                        }
                    }
                } else loginSheet.openPlatform(platform)
                notifyChromeState()
            },
            onCheckUpdate = {
                linkBar.show("当前 ${AppVersion.label(context)}", "", 2200L) {}
            },
            onExportTimeline = {
                settingsSheet.dismiss()
                val turns = relayDirector.snapshotHistory()
                if (turns.isEmpty()) {
                    linkBar.show("暂无切镜记录", "", 2200L) {}
                } else {
                    val shots = com.azurenigmas.intercut.engine.TimelineExporter.fromTurns(turns, { id ->
                        stageSources.find { it.id == id }?.name ?: catalog.find { it.id == id }?.name ?: id
                    })
                    val xml = com.azurenigmas.intercut.engine.TimelineExporter.toPremiereXml("Intercut KPL", shots)
                    val send = android.content.Intent(android.content.Intent.ACTION_SEND).apply {
                        type = "text/xml"
                        putExtra(android.content.Intent.EXTRA_TITLE, "intercut-timeline.xml")
                        putExtra(android.content.Intent.EXTRA_TEXT, xml)
                    }
                    context.startActivity(android.content.Intent.createChooser(send, "导出时间线"))
                }
            },
        ).apply {
            elevation = Metrics.dpF(context, 26f)
            onDismissed = { notifyChromeState() }
        }
        addView(sheet, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
        sheet.applyPalette(palette)
        sheet.setBottomInset(systemInsets.bottom)
        return sheet
    }


    private fun buildPlatformLoginSheet(): PlatformLoginSheet {
        val sheet = PlatformLoginSheet(
            context = context,
            onLoginDetected = { platform ->
                settingsSheet.setPlatformSignedIn(platform, true, palette)
                linkBar.show("${PlatformLabels.shortName(platform)}已登录", "", 2400L) {}
            },
        ).apply {
            elevation = Metrics.dpF(context, 28f)
            onDismissed = { teardownWebView(); notifyChromeState() }
        }
        addView(sheet, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
        sheet.applyPalette(palette)
        sheet.setBottomInset(systemInsets.bottom)
        return sheet
    }

    fun canEnterPiP() = isStageExpanded() && playingId != null && !stageView.userPaused && loginSheetRef?.isOpened != true

    fun syncPlaybackButtons() {
        playbackButton.setImageDrawable(if (stageView.userPaused) playIcon else pauseIcon)
        audioButton.setImageDrawable(if (stageView.muted) mutedIcon else volumeIcon)
        playbackButton.visibility = if (playingId != null ||
            (stageView.userPaused && activeCasterId != null)) VISIBLE else GONE
        audioButton.visibility = if (playingId != null) VISIBLE else GONE
        refreshButton.visibility = if (activeCasterId != null) VISIBLE else GONE
        stageControlsBar.requestLayout()
    }

    fun isStageExpanded(): Boolean = stageExpand > 0.5f || inPiP

    fun setKplBoard(board: KplBoardSnapshot?) {
        lobbyView.setKplBoard(board)
    }

    fun setKplCrests(teamAUrl: String, bmpA: Bitmap?, teamBUrl: String, bmpB: Bitmap?) {
        lobbyView.heroCard.setCrests(teamAUrl, bmpA, teamBUrl, bmpB)
    }

    fun applyPalette(newPalette: ColorPalette) {
        palette = newPalette
        rootBgAnim.set(newPalette.background)
        stageLayer.setBackgroundColor(newPalette.background)
        landscapeDrawerBg.setColor(newPalette.sheetBackground)
        landscapeDrawerScrim.setBackgroundColor(newPalette.scrimSheet)
        dockBottomFadeBg.colors = intArrayOf(
            OKLCH.withAlpha(newPalette.background, 0f),
            newPalette.background,
            newPalette.background,
        )
        miniBottomFadeBg.colors = intArrayOf(
            OKLCH.withAlpha(newPalette.background, 0f),
            newPalette.background,
            newPalette.background,
        )
        divider.setBackgroundColor(newPalette.divider)
        emptyAddBg.setColor(newPalette.primaryActionBg)
        emptyAddBtn.setTextColor(newPalette.primaryActionInk)

        lobbyView.applyPalette(newPalette)
        floatingDock.applyPalette(newPalette)
        linkBar.applyPalette(newPalette)
        delayOverlay.applyPalette(newPalette)
        rosterSheetRef?.applyPalette(newPalette)
        groupEditorSheetRef?.applyPalette(newPalette)
        settingsSheetRef?.applyPalette(newPalette)
        loginSheetRef?.applyPalette(newPalette)
        rowPool.forEach { it.applyPalette(newPalette) }
        quickBackground.setColor(newPalette.surface)
        quickRows.forEach { it.applyPalette(newPalette) }
        syncStageChrome(animate = true)
        invalidate()
    }

    fun applySystemInsets(insets: Insets) {
        systemInsets = insets
        lobbyView.setSystemPadding(insets.top, insets.bottom)
        rosterSheetRef?.setBottomInset(insets.bottom)
        groupEditorSheetRef?.setBottomInset(insets.bottom)
        settingsSheetRef?.setBottomInset(insets.bottom)
        loginSheetRef?.setBottomInset(insets.bottom)
        requestLayout()
    }

    fun setInPictureInPicture(enabled: Boolean) {
        if (inPiP == enabled) return
        inPiP = enabled
        if (enabled) {
            delayOverlay.close(false)
            rosterSheetRef?.dismiss()
            groupEditorSheetRef?.dismiss()
            settingsSheetRef?.dismiss()
            loginSheetRef?.dismiss()
            if (hasSession) {
                stageExpandSpring.cancel()
                stageExpand = 1f
                applyStageTransition()
            }
        }
        updateStageChromeVisibility()
        updateSfxGate()
        requestLayout()
    }

    fun setLandscape(landscape: Boolean) {
        if (isLandscape == landscape) return
        isLandscape = landscape
        landscapeDrawerSpring.cancel()
        landscapeDrawerOpen = false
        landscapeDrawerProgress = 0f
        consoleScroll.translationX = 0f
        if (landscape) {
            delayOverlay.close(false)
            consoleScroll.background = landscapeDrawerBg
            consoleScroll.elevation = Metrics.dpF(context, 18f)
            if (hasSession) {
                stageExpandSpring.cancel()
                stageExpand = 1f
                applyStageTransition()
            }
        } else {
            landscapeDrawerScrim.visibility = GONE
            landscapeDrawerScrim.alpha = 0f
            consoleScroll.background = null
            consoleScroll.elevation = 0f
        }
        updateStageChromeVisibility()
        notifyChromeState()
        requestLayout()
    }

    private fun setLandscapeDrawerOpen(open: Boolean, velocity: Float = 0f) {
        if (!isLandscape || inPiP) return
        if (landscapeDrawerOpen != open) Sfx.fold()
        landscapeDrawerOpen = open
        consoleScroll.visibility = VISIBLE
        landscapeDrawerSpring.cancel()
        MotionFrameLocker.acquire(landscapeDrawerTag)
        landscapeDrawerSpring.setStartValue(landscapeDrawerProgress)
        landscapeDrawerSpring.setStartVelocity(velocity)
        landscapeDrawerSpring.animateToFinalPosition(if (open) 1f else 0f)
        notifyChromeState()
    }

    private fun applyLandscapeDrawerPosition() {
        if (!isLandscape || inPiP) return
        val w = landscapeDrawerWidthPx.toFloat()
        consoleScroll.translationX = (1f - landscapeDrawerProgress) * w
        val openVis = if (landscapeDrawerProgress > 0.002f || landscapeDrawerOpen) VISIBLE else GONE
        consoleScroll.visibility = openVis
        landscapeDrawerScrim.alpha = landscapeDrawerProgress
        landscapeDrawerScrim.visibility = openVis
    }

    fun getStageRect(outRect: Rect) {
        if (hasSession && stageExpand > 0.5f) {
            stageView.getGlobalVisibleRect(outRect)
        } else {
            outRect.setEmpty()
        }
    }

    fun presentSharedLink(rawText: String) {
        scope.launch {
            catalogLoaded.await()
            val source = RoomResolver.parse(rawText) ?: return@launch
            val entry = catalog.find { it.id == source.id }
                ?: RosterEntry(source.id, source.name, source.platform, source.roomUrl)
            if (!entry.isOnline && stageSources.none { it.id == entry.id }) {
                val presence = RoomResolver.online(source)
                if (presence != true) {
                    linkBar.show(if (presence == false) "未开播" else "核验中", "刷新") { presentSharedLink(rawText) }
                    return@launch
                }
                entry.checked = true
                entry.isOnline = true
            }
            linkBar.show(entry.name, "加入") {
                if (stageSources.none { it.id == entry.id }) {
                    if (stageSources.size >= 4) {
                        linkBar.show("最多 4 路", "进入舞台") { expandStage(true) }
                        return@show
                    }
                    if (catalog.none { it.id == entry.id }) catalog.add(entry)
                    toggleCasterInStage(entry)
                    Sfx.confirm()
                } else cutToCaster(entry.id)
                expandStage(true)
            }
        }
    }

    fun hasActiveBackTarget(): Boolean {
        return delayOverlay.isOpened ||
            loginSheetRef?.isOpened == true ||
            groupEditorSheetRef?.isOpened == true ||
            settingsSheetRef?.isOpened == true ||
            rosterSheetRef?.isOpened == true ||
            landscapeDrawerOpen ||
            stageExpand > 0.5f
    }

    fun handleBack(): Boolean {
        return when {
            delayOverlay.isOpened -> {
                delayOverlay.close(true); true
            }
            loginSheetRef?.isOpened == true -> {
                Sfx.fold(); loginSheetRef?.dismiss(); true
            }
            groupEditorSheetRef?.isOpened == true -> {
                Sfx.fold(); groupEditorSheetRef?.dismiss(); true
            }
            settingsSheetRef?.isOpened == true -> {
                Sfx.fold(); settingsSheetRef?.dismiss(); true
            }
            rosterSheetRef?.isOpened == true -> {
                Sfx.fold(); rosterSheetRef?.dismiss(); true
            }
            isLandscape && landscapeDrawerOpen -> {
                setLandscapeDrawerOpen(false); true
            }
            isLandscape && isStageExpanded() -> {
                onToggleLandscape(); true
            }
            stageExpand > 0.5f -> {
                expandStage(false); true
            }
            else -> false
        }
    }

    private fun launchDefaultOrOfficialStage() {
        if (stageSources.isEmpty()) {
            activeGroupId = null
            awaitingOfficial = firstPresencePending
            catalog.firstOrNull { it.isOfficial && it.isOnline }?.let {
                stageSources.add(it.toSavedCasterSource())
                activeCasterId = it.id
            }
        }
        hasSession = true
        rebuildConsoleRows(animate = false)
        syncStageChrome(animate = false)
        syncLobbyAndRoster()
        expandStage(true)
    }

    private fun launchGroupIntoStage(group: CasterGroup) {
        applyCasterGroup(group)
        if (!hasSession) return
        expandStage(true)
    }

    private fun handleLobbyCasterTap(entry: RosterEntry) {
        if (!hasSession || stageSources.isEmpty()) {
            activeGroupId = null
            stageSources.clear()
            stageSources.add(entry.toSavedCasterSource())
            activeCasterId = entry.id
            hasSession = true
            rebuildConsoleRows(animate = false)
            syncStageChrome(animate = false)
            syncLobbyAndRoster()
            expandStage(true)
        } else {
            val idx = stageSources.indexOfFirst { it.id == entry.id }
            if (idx >= 0) {
                cutToCaster(entry.id)
                expandStage(true)
            } else if (stageSources.size < 4) {
                stageSources.add(entry.toSavedCasterSource())
                rebuildConsoleRows(animate = true)
                syncStageChrome(animate = true)
                syncLobbyAndRoster()
                linkBar.show("已加入 ${entry.name}", "进入舞台", 2800L) { expandStage(true) }
            } else {
                linkBar.show("最多 4 路", "进入舞台", 2400L) { expandStage(true) }
            }
        }
    }

    private fun expandStage(expand: Boolean, velocity: Float = 0f) {
        if (expand && !hasSession) return
        if (!expand) {
            awaitingOfficial = false
            if (stageSources.isEmpty()) hasSession = false
            syncLobbyAndRoster()
        }
        if (expand) {
            stageLayer.visibility = VISIBLE
            setStageControlsVisible(true)
        } else {
            delayOverlay.close(false)
        }
        val target = if (expand) 1f else 0f
        if (abs(stageExpand - target) < 0.002f && velocity == 0f) {
            stageExpand = target
            applyStageTransition()
            notifyChromeState()
            return
        }
        stageExpandSpring.cancel()
        MotionFrameLocker.acquire(this)
        stageExpandSpring.setStartValue(stageExpand)
        stageExpandSpring.setStartVelocity(velocity)
        stageExpandSpring.animateToFinalPosition(target)
        notifyChromeState()
    }

    private fun closeSession() {
        removeCallbacks(relayTick)
        relayDirector.reset(null, android.os.SystemClock.elapsedRealtime())
        awaitingOfficial = false
        hasSession = false
        stageSources.clear()
        exhaustedAudioCandidates.clear()
        activeCasterId = null
        activeGroupId = null
        requestPlayback()
        stageView.setPlaybackPaused(false)
        linkBar.dismiss()
        lastRemoved = null
        stageExpandSpring.cancel()
        stageExpand = 0f
        applyStageTransition()
        syncLobbyAndRoster()
        notifyChromeState()
    }

    private fun applyStageTransition() {
        updateSfxGate()
        val h = height.toFloat()
        if (h <= 0f) return
        if ((lobbyView.visibility == INVISIBLE) != (stageExpand >= 1f)) invalidate()
        lobbyView.visibility = if (stageExpand >= 1f) INVISIBLE else VISIBLE
        stageLayer.importantForAccessibility = if (stageExpand <= 0.002f) IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS else IMPORTANT_FOR_ACCESSIBILITY_AUTO
        if (stageExpand <= 0.002f) {
            stageLayer.visibility = if (hasSession && stageSources.isNotEmpty()) VISIBLE else GONE
            stageLayer.translationY = h
            lobbyView.scaleX = 1f
            lobbyView.scaleY = 1f
            lobbyView.alpha = 1f
        } else {
            stageLayer.visibility = VISIBLE
            stageLayer.translationY = (1f - stageExpand) * h
            // Subtle iOS/Telegram depth recession on the Lobby behind the rising Stage
            val scale = Motion.lerp(1f, 0.96f, stageExpand)
            lobbyView.scaleX = scale
            lobbyView.scaleY = scale
            lobbyView.alpha = Motion.lerp(1f, 0.55f, stageExpand)
        }
        val showMini = hasSession && stageExpand < 0.25f && !inPiP
        miniPlayer.visibility = if (showMini) VISIBLE else GONE
        miniBottomFade.visibility = if (showMini) VISIBLE else GONE
        miniPlayer.alpha = (1f - stageExpand * 4f).coerceIn(0f, 1f)
        miniBottomFade.alpha = miniPlayer.alpha
    }

    private fun notifyChromeState() {
        onChromeStateChanged(isStageExpanded(), hasActiveBackTarget())
    }

    private fun openRosterSheet() {
        delayOverlay.close(true)
        Sfx.fold()
        rosterSheet.setData(catalog, groups, stageSources.mapTo(HashSet()) { it.id })
        rosterSheet.open()
        notifyChromeState()
    }

    private fun openSettingsSheet() {
        delayOverlay.close(true)
        Sfx.fold()
        Platform.entries.forEach {
            settingsSheet.setPlatformSignedIn(it, PlatformLoginSheet.signedIn(context, it), palette)
        }
        settingsSheet.syncState(currentThemeMode(), qualityIndex, cutHapticEnabled, soundFxEnabled)
        settingsSheet.open()
        notifyChromeState()
    }

    private fun toggleCasterInStage(entry: RosterEntry) {
        awaitingOfficial = false
        val existingIdx = stageSources.indexOfFirst { it.id == entry.id }
        if (existingIdx >= 0) {
            removeCasterAt(existingIdx, offerUndo = false)
            return
        }
        if (stageSources.size >= 4) {
            linkBar.show("最多 4 路", "", 2200L) {}
            return
        }
        stageSources.add(entry.toSavedCasterSource())
        if (activeCasterId == null) activeCasterId = entry.id
        hasSession = true
        rebuildConsoleRows(animate = true)
        syncStageChrome(animate = true)
        syncLobbyAndRoster()
    }

    private fun openGroupCreate() {
        delayOverlay.close(true)
        Sfx.fold()
        groupEditorSheet.openCreate(catalog, SystemRoster.nextGroupName(groups))
        notifyChromeState()
    }

    private fun openGroupEdit(group: CasterGroup) {
        delayOverlay.close(true)
        Sfx.fold()
        groupEditorSheet.openEdit(catalog, group)
        notifyChromeState()
    }

    private fun saveGroupFromEditor(
        editingId: String?,
        rawName: String,
        memberIds: List<String>,
        prefsMap: Map<String, PreferenceWeight>,
    ): String? {
        val nameErr = SystemRoster.validateGroupName(rawName, groups, editingId)
        if (nameErr != null) return nameErr
        if (memberIds.isEmpty()) return "请至少选择一位主播"
        val res = SystemRoster.upsertGroup(groups, editingId, rawName, memberIds, prefsMap) ?: return "保存失败"
        val (nextList, saved) = res
        groups.clear()
        groups.addAll(nextList)
        SystemRoster.saveGroups(context, groups)
        if (activeGroupId == saved.id) {
            var changed = false
            for (i in stageSources.indices) {
                val src = stageSources[i]
                if (src.id in saved.memberIds) {
                    val nextPref = saved.preferences[src.id] ?: PreferenceWeight.DEFAULT
                    if (src.preference != nextPref) {
                        stageSources[i] = src.copy(preference = nextPref)
                        changed = true
                    }
                }
            }
            if (changed) rebuildConsoleRows(animate = true)
        }
        syncLobbyAndRoster()
        Sfx.confirm()
        linkBar.show("已保存 ${saved.name}", "", 2400L) {}
        return null
    }

    private fun deleteGroupWithUndo(target: CasterGroup) {
        val idx = groups.indexOfFirst { it.id == target.id }
        if (idx < 0) return
        groups.removeAt(idx)
        if (activeGroupId == target.id) activeGroupId = null
        SystemRoster.saveGroups(context, groups)
        syncLobbyAndRoster()
        linkBar.show("已删除 ${target.name}", "撤销", 6_000L) {
            val restored = SystemRoster.restoreGroup(groups, target, idx)
            if (restored == null) {
                linkBar.show("组名已存在", "", 2200L) {}
                return@show
            }
            groups.clear()
            groups.addAll(restored)
            SystemRoster.saveGroups(context, groups)
            syncLobbyAndRoster()
        }
    }

    private fun applyCasterGroup(group: CasterGroup) {
        val next = group.memberIds
            .mapNotNull { id ->
                val entry = catalog.find { it.id == id && it.isOnline } ?: return@mapNotNull null
                entry.toCasterSource().copy(preference = group.preferences[id] ?: PreferenceWeight.DEFAULT)
            }
            .take(4)
        if (next.isEmpty()) {
            linkBar.show("组内暂无开播主播", "", 2200L) {}
            return
        }
        activeGroupId = group.id
        awaitingOfficial = false
        lastRemoved = null
        stageSources.clear()
        stageSources.addAll(next)
        activeCasterId = stageSources.firstOrNull { !it.isOfficial }?.id ?: stageSources.firstOrNull()?.id
        hasSession = true
        rebuildConsoleRows(animate = true)
        syncStageChrome(animate = true)
        syncLobbyAndRoster()
    }

    private fun removeCasterAt(index: Int, offerUndo: Boolean) {
        if (index !in stageSources.indices) return
        val removed = stageSources.removeAt(index)
        if (activeCasterId == removed.id) {
            activeCasterId = stageSources.firstOrNull()?.id
        }
        rebuildConsoleRows(animate = true)
        syncStageChrome(animate = true)
        syncLobbyAndRoster()

        if (offerUndo) {
            lastRemoved = index to removed
            linkBar.show("已移出 ${removed.name}", "撤销", 4000L) {
                val (idx, item) = lastRemoved ?: return@show
                if (stageSources.none { it.id == item.id } && stageSources.size < 4) {
                    stageSources.add(idx.coerceIn(0, stageSources.size), item)
                    if (activeCasterId == null) activeCasterId = item.id
                    hasSession = true
                    rebuildConsoleRows(animate = true)
                    syncStageChrome(animate = true)
                    syncLobbyAndRoster()
                }
            }
        }
    }

    private fun triggerNextCut(fromUserTap: Boolean) {
        if (stageSources.size < 2) return
        val pinned = stageSources.firstOrNull { it.isPinned }
        if (pinned != null && !fromUserTap) return
        val curIdx = stageSources.indexOfFirst { it.id == activeCasterId }.coerceAtLeast(0)
        val nextIdx = (curIdx + 1) % stageSources.size
        cutToCaster(stageSources[nextIdx].id)
    }

    private fun cutToCaster(targetId: String) {
        if (stageSources.none { it.id == targetId }) return
        stageView.playSelection {
            if (activeCasterId != targetId) {
                relayDirector.recordCut(targetId, android.os.SystemClock.elapsedRealtime())
                for (i in stageSources.indices) {
                    if (stageSources[i].isPinned) stageSources[i] = stageSources[i].copy(isPinned = false)
                }
                activeCasterId = targetId
            }
            // Cancels obsolete slots before resume can publish their first frame.
            requestPlayback(force = failedId == targetId)
        }
        rebuildConsoleRows(animate = true)
        syncStageChrome(animate = true)
    }

    private fun updateSfxGate() {
        Sfx.setMuted(stageView.muted || !soundFxEnabled)
        // Playback continues in the floating mini-player above the lobby.
        Sfx.setProgramAudible(playingId != null && !stageView.userPaused && !stageView.muted)
    }

    private fun syncStageChrome(animate: Boolean) {
        updateSfxGate()
        requestPlayback()
        val singleDirect = stageSources.size <= 1
        val pillTargetId = if (stageView.isHoldingActive && !stageView.userPaused) {
            selectedId ?: playingId ?: activeCasterId
        } else {
            playingId ?: activeCasterId
        }
        val activeIdx = stageSources.indexOfFirst { it.id == pillTargetId }.coerceAtLeast(0)
        val active = stageSources.getOrNull(activeIdx)
        val aura = if (active != null) palette.auraFor(palette.stableSlotFor(active.id)) else palette.accent
        val name = active?.name ?: "Intercut"
        val delayLabel = when {
            stageView.userPaused -> "暂停"
            stageView.isHoldingActive -> "核验中"
            playingId != null && stageView.isBuffering -> "缓冲中"
            playingId != null -> DelayTier.entries.first { it.seconds == stageView.appliedDelaySeconds }.label
            failedId != null -> "断流"
            else -> "核验中"
        }
        val summary = delayLabel
        onAirPill.visibility = if (active != null && !inPiP && controlsVisible) VISIBLE else GONE
        stageAuraCanvas.visibility = if (playingId == null) VISIBLE else GONE
        syncPlaybackButtons()
        stageView.keepScreenOn = (playingId != null || stageView.isHoldingActive) && !stageView.userPaused
        stageControlsBar.getChildAt(1).visibility = if (playingId == null) GONE else VISIBLE
        stageControlsBar.getChildAt(0).visibility = if (singleDirect) GONE else VISIBLE
        onAirPill.updateState(
            casterName = name,
            delayLabel = delayLabel,
            auraColor = aura,
            live = playingId != null && !stageView.userPaused && !stageView.isHoldingActive && !stageView.isBuffering,
            locked = active?.isPinned == true,
            animate = animate,
        )
        stageAuraCanvas.setAura(aura, "", false, animate)
        floatingDock.setDelayState(delayTier, singleDirect, palette, delayTier.seconds != stageView.appliedDelaySeconds)
        val miniMeta = if (!singleDirect && delayTier.seconds != stageView.appliedDelaySeconds && !stageView.userPaused) {
            "${delayTier.label}…"
        } else {
            summary
        }
        miniPlayer.update(name, miniMeta, aura, multiCaster = !singleDirect, paused = stageView.userPaused)
    }

    private fun syncLobbyAndRoster() {
        val stageIds = stageSources.mapTo(HashSet()) { it.id }
        lobbyView.updateData(catalog, groups, stageIds, hasSession, playingId ?: activeCasterId)
        rosterSheetRef?.setData(catalog, groups, stageIds)
    }

    private fun rebuildConsoleRows(animate: Boolean) {
        val reference = stageSources.find { it.id == playingId }
        stageView.monitorCandidate(
            if (reference?.verification == RoomVerification.MATCH_COSTREAM &&
                stageView.appliedDelaySeconds > 0 && selectedId == playingId
            ) stageSources.firstOrNull {
                it.id != playingId && it.verification != RoomVerification.NON_MATCH && it.id !in exhaustedAudioCandidates
            } else null
        )
        val sameRows = stageSources.isNotEmpty() && consoleList.childCount >= stageSources.size &&
            stageSources.indices.all { rowPool.getOrNull(it) === consoleList.getChildAt(it) } &&
            consoleList.getChildAt(stageSources.size) !is CasterConsoleRow
        if (!sameRows) consoleList.removeAllViews()
        if (stageSources.isEmpty()) {
            refreshQuickAdd()
            consoleList.addView(
                emptyAddBtn,
                LinearLayout.LayoutParams(LayoutParams.WRAP_CONTENT, Metrics.dp(context, 44f)).apply {
                    gravity = Gravity.CENTER_HORIZONTAL
                    topMargin = Metrics.dp(context, 40f)
                },
            )
            return
        }

        // Enable real preference weighting once multi-source delayed relay mode is active.
        val canWeight = delayTier != DelayTier.DIRECT && stageSources.size >= 2
        removeCallbacks(relayTick)
        if (canWeight && hasSession) postDelayed(relayTick, 1_000L)
        val gapPx = Metrics.dp(context, 10f)

        for (i in stageSources.indices) {
            val caster = stageSources[i]
            val row = if (i < rowPool.size) {
                rowPool[i]
            } else {
                CasterConsoleRow(context).also { rowPool.add(it) }
            }
            val isActive = caster.id == playingId
            row.bind(
                caster = caster,
                slot = palette.stableSlotFor(caster.id),
                active = isActive,
                playbackStatus = when {
                    isActive && (stageView.userPaused || stageView.isHoldingActive) -> "暂停"
                    isActive && stageView.isBuffering -> "缓冲中"
                    isActive -> null
                    caster.id == failedId -> "断流"
                    caster.id == selectedId -> "核验中"
                    else -> null
                },
                canAdjustWeight = canWeight,
                currentPalette = palette,
                animate = animate,
            )
            if (sameRows) continue
            row.onWeightChanged = { target, weight ->
                val idx = stageSources.indexOfFirst { it.id == target.id }
                if (idx >= 0) {
                    stageSources[idx] = stageSources[idx].copy(preference = weight)
                    val gid = activeGroupId
                    if (gid != null && groups.any { it.id == gid && target.id in it.memberIds }) {
                        val next = SystemRoster.withGroupPreference(groups, gid, target.id, weight)
                        groups.clear()
                        groups.addAll(next)
                        SystemRoster.saveGroups(context, groups)
                        syncLobbyAndRoster()
                    } else {
                        savePreference(target.id, weight)
                    }
                }
            }
            row.onTapCutTo = { target -> cutToCaster(target.id) }
            row.onTogglePin = { target ->
                val willPin = !target.isPinned
                for (k in stageSources.indices) {
                    val item = stageSources[k]
                    stageSources[k] = item.copy(isPinned = willPin && item.id == target.id)
                }
                if (willPin) activeCasterId = target.id
                rebuildConsoleRows(animate = true)
                syncStageChrome(animate = true)
            }
            row.onSwipeRemove = { target ->
                val idx = stageSources.indexOfFirst { it.id == target.id }
                if (idx >= 0) removeCasterAt(idx, offerUndo = true)
            }
            consoleList.addView(
                row,
                LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT).apply {
                    bottomMargin = gapPx
                },
            )
        }

        if (!sameRows || quickAddRow.tag != stageSources.map { it.id }) refreshQuickAdd()
    }

    private fun refreshQuickAdd() {
        quickAddRow.tag = stageSources.map { it.id }
        val candidates = if (stageSources.size < 4) catalog.asSequence()
            .filter { entry -> entry.isOnline && stageSources.none { it.id == entry.id } }
            .sortedByDescending { it.isFavorite }
            .take(8).toList() else emptyList()
        if (candidates.isEmpty()) {
            if (quickAddRow.parent != null) consoleList.removeView(quickAddRow)
            return
        }
        if (quickAddRow.parent == null) consoleList.addView(quickAddRow,
            LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT))
        candidates.forEachIndexed { index, entry ->
            val row = quickRows.getOrNull(index) ?: LobbyCasterRow(context).also {
                quickRows.add(it)
                it.onTapRow = ::toggleCasterInStage
                it.onTapStar = ::toggleFavorite
                quickAddRow.addView(it, LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, Metrics.dp(context, 64f)))
            }
            row.bind(entry, palette.stableSlotFor(entry.id), false, true, palette)
        }
        quickRows.forEachIndexed { i, row -> row.visibility = if (i < candidates.size) VISIBLE else GONE }
    }

    private fun toggleFavorite(entry: RosterEntry) {
        entry.isFavorite = !entry.isFavorite
        if (entry.isFavorite) Sfx.confirm()
        val saved = prefs.edit().putBoolean(entry.id, entry.isFavorite)
        if (entry.isFavorite) saved.putString("room.${entry.id}", entry.roomUrl)
        else saved.remove("room.${entry.id}")
        saved.apply()
        syncLobbyAndRoster()
        if (hasSession) refreshQuickAdd()
    }

    private fun updateStageChromeVisibility() {
        val stageOnly = inPiP || isLandscape
        val vis = if (stageOnly) GONE else VISIBLE
        consoleScroll.visibility = if (isLandscape && !inPiP && (landscapeDrawerOpen || landscapeDrawerProgress > 0.002f)) VISIBLE else vis
        landscapeDrawerButton.visibility = if (isLandscape && !inPiP) VISIBLE else GONE
        fullscreenButton.setImageDrawable(if (isLandscape) exitFullIcon else fullIcon)
        fullscreenButton.contentDescription = if (isLandscape) "退出全屏" else "全屏"
        divider.visibility = vis
        dockBottomFade.visibility = vis
        floatingDock.visibility = vis
        onAirPill.visibility = if (inPiP || !controlsVisible || activeCasterId == null) GONE else VISIBLE
        collapseBtn.visibility = if (inPiP || !controlsVisible) GONE else VISIBLE
        stageControlsBar.visibility = if (inPiP || !controlsVisible) GONE else VISIBLE
    }

    private fun setStageControlsVisible(visible: Boolean) {
        controlsVisible = visible
        if (inPiP) {
            stageControlsBar.visibility = GONE
            return
        }
        for (control in listOf(collapseBtn, onAirPill, stageControlsBar)) {
            control.animate().cancel()
            if (visible && (control !== onAirPill || activeCasterId != null)) control.visibility = VISIBLE
            control.animate().alpha(if (visible) 1f else 0f)
                .setDuration(Motion.DURATION_THEME_CROSSFADE_MS)
                .setInterpolator(Motion.EaseOutQuint)
                .withEndAction { if (!controlsVisible) control.visibility = GONE }.start()
        }
        if (visible) scheduleControlsHide()
    }

    private fun scheduleControlsHide() {
        removeCallbacks(autoHideControls)
        if (!stageView.userPaused) postDelayed(autoHideControls, Motion.DURATION_CONTROLS_HIDE_MS)
    }

    override fun onDetachedFromWindow() {
        removeCallbacks(relayTick)
        landscapeDrawerSpring.cancel()
        MotionFrameLocker.release(landscapeDrawerTag)
        MotionFrameLocker.release(this)
        super.onDetachedFromWindow()
    }

    @SuppressLint("ClickableViewAccessibility")
    private fun attachStageGestures() {
        var downX = 0f
        var downY = 0f
        var startExpand = 1f
        var mode = 0 // 0=none, 1=dragMinimize, 2=brightness, 3=volume, 4=landscapeDrawer
        var startDrawer = 0f
        var startMeterVal = 0.5f
        var vt: VelocityTracker? = null

        stageWrapper.setOnTouchListener { _, ev ->
            if (inPiP) return@setOnTouchListener false
            when (ev.actionMasked) {
                MotionEvent.ACTION_DOWN -> {
                    downX = ev.x
                    downY = ev.y
                    startExpand = stageExpand
                    startDrawer = landscapeDrawerProgress
                    mode = 0
                    vt?.recycle()
                    vt = VelocityTracker.obtain().apply { addMovement(ev) }
                    true
                }
                MotionEvent.ACTION_MOVE -> {
                    vt?.addMovement(ev)
                    val dx = ev.x - downX
                    val dy = ev.y - downY
                    if (mode == 0 && isLandscape && abs(dx) > touchSlop && abs(dx) > abs(dy) * 3f) {
                        // Keep swipe-to-open clear of the OS back-gesture edge bezel.
                        val inRightZone = downX > stageWrapper.width * 0.55f && downX < stageWrapper.width - Metrics.dpF(context, 36f)
                        if ((inRightZone && dx < 0f) || (landscapeDrawerOpen && dx > 0f)) {
                            mode = 4
                            landscapeDrawerSpring.cancel()
                            MotionFrameLocker.acquire(landscapeDrawerTag)
                        }
                    }
                    if (mode == 0 && abs(dy) > touchSlop && abs(dy) > abs(dx) * 3f) {
                        if (isLandscape && !landscapeDrawerOpen) {
                            mode = when {
                                downX < stageWrapper.width / 3f -> 2
                                downX > stageWrapper.width * 2f / 3f -> 3
                                else -> return@setOnTouchListener true
                            }
                            startMeterVal = if (mode == 2) currentBrightness() else currentVolumeFraction()
                            stageGestureIndicator.show(startMeterVal)
                        } else if (!isLandscape && dy > 0f) {
                            mode = 1
                            stageExpandSpring.cancel()
                            MotionFrameLocker.acquire(this)
                        }
                    }
                    when (mode) {
                        1 -> {
                            val h = height.toFloat().coerceAtLeast(1f)
                            stageExpand = (startExpand - dy / h).coerceIn(0f, 1f)
                            applyStageTransition()
                        }
                        2 -> {
                            val span = (stageWrapper.height * 0.65f).coerceAtLeast(1f)
                            val next = (startMeterVal - dy / span).coerceIn(0.05f, 1f)
                            onAdjustBrightness(next)
                            stageGestureIndicator.show(next)
                        }
                        3 -> {
                            val span = (stageWrapper.height * 0.65f).coerceAtLeast(1f)
                            val next = (startMeterVal - dy / span).coerceIn(0f, 1f)
                            setVolumeFraction(next)
                            stageGestureIndicator.show(next)
                        }
                        4 -> {
                            val dw = landscapeDrawerWidthPx.toFloat().coerceAtLeast(1f)
                            landscapeDrawerProgress = (startDrawer - dx / dw).coerceIn(0f, 1f)
                            applyLandscapeDrawerPosition()
                        }
                    }
                    true
                }
                MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> {
                    val vx = vt?.let {
                        it.computeCurrentVelocity(1000)
                        it.xVelocity
                    } ?: 0f
                    val vy = vt?.let {
                        it.computeCurrentVelocity(1000)
                        it.yVelocity
                    } ?: 0f
                    vt?.recycle()
                    vt = null

                    when (mode) {
                        0 -> if (ev.actionMasked == MotionEvent.ACTION_UP && abs(ev.y - downY) < touchSlop && abs(ev.x - downX) < touchSlop) {
                            if (isLandscape && landscapeDrawerOpen) setLandscapeDrawerOpen(false)
                            else setStageControlsVisible(!controlsVisible)
                        }
                        1 -> {
                            MotionFrameLocker.release(this)
                            val h = height.toFloat().coerceAtLeast(1f)
                            val shouldMinimize = ev.actionMasked == MotionEvent.ACTION_UP && (vy > flingThresholdPx || (stageExpand < 0.72f && vy > -flingThresholdPx * 0.25f))
                            if (shouldMinimize) Haptics.tick(this)
                            expandStage(!shouldMinimize, if (ev.actionMasked == MotionEvent.ACTION_CANCEL) 0f else -vy / h)
                        }
                        2, 3 -> stageGestureIndicator.hideDelayed()
                        4 -> {
                            MotionFrameLocker.release(landscapeDrawerTag)
                            val dw = landscapeDrawerWidthPx.toFloat().coerceAtLeast(1f)
                            val open = ev.actionMasked == MotionEvent.ACTION_UP && (vx < -flingThresholdPx * 0.5f || (landscapeDrawerProgress > 0.35f && vx < flingThresholdPx * 0.4f))
                            if (open != landscapeDrawerOpen) Haptics.tick(this)
                            setLandscapeDrawerOpen(open, if (ev.actionMasked == MotionEvent.ACTION_CANCEL) 0f else -vx / dw)
                        }
                    }
                    mode = 0
                    true
                }
                else -> false
            }
        }
    }

    private fun currentVolumeFraction(): Float {
        val am = audioManager ?: return 0.5f
        val max = am.getStreamMaxVolume(AudioManager.STREAM_MUSIC).coerceAtLeast(1)
        return am.getStreamVolume(AudioManager.STREAM_MUSIC).toFloat() / max.toFloat()
    }

    private fun setVolumeFraction(fraction: Float) {
        val am = audioManager ?: return
        val max = am.getStreamMaxVolume(AudioManager.STREAM_MUSIC).coerceAtLeast(1)
        val index = (fraction * max).toInt().coerceIn(0, max)
        if (am.getStreamVolume(AudioManager.STREAM_MUSIC) != index) am.setStreamVolume(AudioManager.STREAM_MUSIC, index, 0)
    }

    private fun makeStageIconButton(icon: StrokeIconDrawable, onClick: (View) -> Unit): ImageView {
        val btnBg = GradientDrawable().apply {
            shape = GradientDrawable.OVAL
            setColor(ColorTokens.STAGE_BUTTON_BG)
        }
        return ImageView(context).apply {
            setImageDrawable(icon)
            background = android.graphics.drawable.InsetDrawable(btnBg, Metrics.dp(context, 7f))
            scaleType = ImageView.ScaleType.CENTER_INSIDE
            val p = Metrics.dp(context, 15.5f)
            setPadding(p, p, p, p)
            setOnClickListener(onClick)
            layoutParams = LinearLayout.LayoutParams(Metrics.dp(context, 48f), Metrics.dp(context, 48f))
        }
    }

    override fun onDraw(canvas: Canvas) {
        if (stageExpand == 1f && stageLayer.visibility == VISIBLE) return
        rootBgPaint.color = rootBgAnim.get()
        canvas.drawRect(0f, 0f, width.toFloat(), height.toFloat(), rootBgPaint)
    }

    override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
        val w = MeasureSpec.getSize(widthMeasureSpec)
        val h = MeasureSpec.getSize(heightMeasureSpec)
        setMeasuredDimension(w, h)

        val fullW = MeasureSpec.makeMeasureSpec(w, MeasureSpec.EXACTLY)
        val fullH = MeasureSpec.makeMeasureSpec(h, MeasureSpec.EXACTLY)

        lobbyView.measure(fullW, fullH)
        miniBottomFade.measure(
            fullW,
            MeasureSpec.makeMeasureSpec(systemInsets.bottom + Metrics.dp(context, 92f), MeasureSpec.EXACTLY),
        )
        miniPlayer.measure(
            MeasureSpec.makeMeasureSpec(w - Metrics.dp(context, 32f), MeasureSpec.EXACTLY),
            MeasureSpec.makeMeasureSpec(Metrics.dp(context, 62f), MeasureSpec.EXACTLY),
        )

        // Stage internal measure
        val stageOnly = inPiP || isLandscape
        val topInset = if (stageOnly) 0 else systemInsets.top
        val stageH = if (stageOnly) h else (w * 9f / 16f).toInt() + topInset

        stageLayer.measure(fullW, fullH)
        stageWrapper.measure(fullW, MeasureSpec.makeMeasureSpec(stageH.coerceAtMost(h), MeasureSpec.EXACTLY))
        stageView.measure(fullW, MeasureSpec.makeMeasureSpec((stageH.coerceAtMost(h) - topInset).coerceAtLeast(0), MeasureSpec.EXACTLY))
        if (!stageOnly) {
            divider.measure(fullW, MeasureSpec.makeMeasureSpec(1, MeasureSpec.EXACTLY))
            consoleScroll.measure(fullW, MeasureSpec.makeMeasureSpec((h - stageH - 1).coerceAtLeast(0), MeasureSpec.EXACTLY))
            val dockW = (w - Metrics.dp(context, 32f)).coerceAtMost(Metrics.dp(context, 348f))
            dockBottomFade.measure(fullW, MeasureSpec.makeMeasureSpec(systemInsets.bottom + Metrics.dp(context, 84f), MeasureSpec.EXACTLY))
            floatingDock.measure(
                MeasureSpec.makeMeasureSpec(dockW, MeasureSpec.EXACTLY),
                MeasureSpec.makeMeasureSpec(Metrics.dp(context, Metrics.DOCK_HEIGHT_DP), MeasureSpec.EXACTLY),
            )
        } else if (isLandscape && !inPiP) {
            landscapeDrawerScrim.measure(fullW, fullH)
            consoleScroll.measure(
                MeasureSpec.makeMeasureSpec(landscapeDrawerWidthPx.coerceAtMost(w), MeasureSpec.EXACTLY),
                fullH,
            )
        }

        linkBar.measure(
            MeasureSpec.makeMeasureSpec(w - Metrics.dp(context, 32f), MeasureSpec.EXACTLY),
            MeasureSpec.makeMeasureSpec(Metrics.dp(context, 60f), MeasureSpec.EXACTLY),
        )
        delayOverlay.measure(fullW, fullH)
        rosterSheetRef?.measure(fullW, fullH)
        groupEditorSheetRef?.measure(fullW, fullH)
        settingsSheetRef?.measure(fullW, fullH)
        loginSheetRef?.measure(fullW, fullH)
    }

    override fun onLayout(changed: Boolean, left: Int, top: Int, right: Int, bottom: Int) {
        val w = right - left
        val h = bottom - top

        lobbyView.layout(0, 0, w, h)

        val miniBottom = h - systemInsets.bottom - Metrics.dp(context, 12f)
        val miniLeft = (w - miniPlayer.measuredWidth) / 2
        miniBottomFade.layout(0, h - miniBottomFade.measuredHeight, w, h)
        miniPlayer.layout(miniLeft, miniBottom - miniPlayer.measuredHeight, miniLeft + miniPlayer.measuredWidth, miniBottom)

        stageLayer.layout(0, 0, w, h)
        val stageOnly = inPiP || isLandscape
        val topInset = if (stageOnly) 0 else systemInsets.top
        val stageH = stageWrapper.measuredHeight
        stageWrapper.layout(0, 0, w, stageH)
        stageView.layout(0, topInset, w, stageH)

        val margin = Metrics.dp(context, Metrics.SPACE_12)
        val topBarY = topInset + margin
        onAirPill.layout(
            margin + systemInsets.left,
            topBarY,
            margin + systemInsets.left + onAirPill.measuredWidth,
            topBarY + onAirPill.measuredHeight,
        )
        val collapseRight = w - margin - systemInsets.right
        collapseBtn.layout(
            collapseRight - collapseBtn.measuredWidth,
            topBarY,
            collapseRight,
            topBarY + collapseBtn.measuredHeight,
        )

        val ctrlTop = stageH - margin - stageControlsBar.measuredHeight
        val ctrlLeft = ((w - stageControlsBar.measuredWidth) / 2).coerceAtLeast(margin + systemInsets.left)
        stageControlsBar.layout(
            ctrlLeft,
            ctrlTop,
            (ctrlLeft + stageControlsBar.measuredWidth).coerceAtMost(w - margin - systemInsets.right),
            ctrlTop + stageControlsBar.measuredHeight,
        )

        val indL = (w - stageGestureIndicator.measuredWidth) / 2
        val indT = (stageH - stageGestureIndicator.measuredHeight) / 2
        stageGestureIndicator.layout(indL, indT, indL + stageGestureIndicator.measuredWidth, indT + stageGestureIndicator.measuredHeight)

        if (!stageOnly) {
            divider.layout(0, stageH, w, stageH + 1)
            consoleScroll.layout(0, stageH + 1, w, h)

            val dockBottom = h - systemInsets.bottom - Metrics.dp(context, 12f)
            val dockTop = dockBottom - floatingDock.measuredHeight
            val dockLeft = (w - floatingDock.measuredWidth) / 2
            dockBottomFade.layout(0, h - dockBottomFade.measuredHeight, w, h)
            floatingDock.layout(dockLeft, dockTop, dockLeft + floatingDock.measuredWidth, dockBottom)

            val barBottom = dockTop - Metrics.dp(context, 10f)
            val barLeft = (w - linkBar.measuredWidth) / 2
            linkBar.layout(barLeft, barBottom - linkBar.measuredHeight, barLeft + linkBar.measuredWidth, barBottom)
        } else {
            if (isLandscape && !inPiP) {
                landscapeDrawerScrim.layout(0, 0, w, h)
                consoleScroll.layout(w - consoleScroll.measuredWidth, 0, w, h)
                applyLandscapeDrawerPosition()
            }
            val bottomY = h - systemInsets.bottom - margin
            linkBar.layout(margin, bottomY - linkBar.measuredHeight, margin + linkBar.measuredWidth, bottomY)
        }

        delayOverlay.layout(0, 0, w, h)
        rosterSheetRef?.layout(0, 0, w, h)
        groupEditorSheetRef?.layout(0, 0, w, h)
        settingsSheetRef?.layout(0, 0, w, h)
        loginSheetRef?.layout(0, 0, w, h)
        applyStageTransition()
    }
}

private class StageAmbientCanvas(context: Context) : View(context) {
    private val auraColor = AnimatedColor(this, ColorTokens.Dark.accent, Motion.DURATION_AURA_BLEND_MS)
    private val glowPaint = Paint(Paint.ANTI_ALIAS_FLAG)
    private val bottomFadePaint = Paint(Paint.ANTI_ALIAS_FLAG)
    private val gridPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = ColorTokens.STAGE_GRID_LINE
        strokeWidth = Metrics.dpF(context, 0.75f)
    }
    private val titlePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 13f)
        textAlign = Paint.Align.CENTER
        color = ColorTokens.STAGE_HINT_INK
        letterSpacing = 0.14f
        typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
    }
    private val dotPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private var lastW = -1
    private var lastH = -1
    private var lastColor = 0
    private var lastBottomH = -1
    private var hasActive = true
    private var activeLabel = ""

    fun setAura(color: Int, label: String, active: Boolean, animate: Boolean) {
        hasActive = active
        activeLabel = label
        auraColor.set(color, instant = !animate)
        invalidate()
    }

    override fun onDraw(canvas: Canvas) {
        val w = width
        val h = height
        if (w <= 0 || h <= 0) return
        val c = auraColor.get()
        if (w != lastW || h != lastH || c != lastColor) {
            lastW = w
            lastH = h
            lastColor = c
            glowPaint.shader = RadialGradient(
                w * 0.5f, h * 1.05f, maxOf(w, h) * 0.78f,
                OKLCH.withAlpha(c, if (hasActive) 0.28f else 0.08f),
                0,
                Shader.TileMode.CLAMP,
            )
        }
        if (h != lastBottomH) {
            lastBottomH = h
            bottomFadePaint.shader = LinearGradient(
                0f, h - Metrics.dpF(context, 24f), 0f, h.toFloat(),
                0, OKLCH.withAlpha(ColorTokens.Dark.stageWell, 0.27f), Shader.TileMode.CLAMP,
            )
        }
        canvas.drawRect(0f, 0f, w.toFloat(), h.toFloat(), glowPaint)

        if (activeLabel.isNotEmpty() && h > Metrics.dp(context, 110f)) {
            val insetX = Metrics.dpF(context, 22f)
            val insetY = Metrics.dpF(context, 52f)
            val tick = Metrics.dpF(context, 8f)
            canvas.drawLine(insetX, h - insetY, insetX + tick, h - insetY, gridPaint)
            canvas.drawLine(insetX, h - insetY, insetX, h - insetY - tick, gridPaint)
            canvas.drawLine(w - insetX, h - insetY, w - insetX - tick, h - insetY, gridPaint)
            canvas.drawLine(w - insetX, h - insetY, w - insetX, h - insetY - tick, gridPaint)

            val cy = h * 0.56f
            dotPaint.color = OKLCH.withAlpha(c, 0.55f)
            val textW = titlePaint.measureText(activeLabel)
            canvas.drawCircle(w * 0.5f - textW * 0.5f - Metrics.dpF(context, 8f), cy - Metrics.dpF(context, 4f), Metrics.dpF(context, 2.5f), dotPaint)
            canvas.drawText(activeLabel, w * 0.5f + Metrics.dpF(context, 3f), cy, titlePaint)
        }

        canvas.drawRect(0f, h - Metrics.dpF(context, 24f), w.toFloat(), h.toFloat(), bottomFadePaint)
    }
}

private class VerticalMeterBar(context: Context) : View(context) {
    private val barW = Metrics.dpF(context, 4f)
    private val barH = Metrics.dpF(context, 112f)
    private val trackPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = OKLCH.withAlpha(ColorTokens.WHITE, 0.33f) }
    private val fillPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = ColorTokens.WHITE }
    private val rect = RectF()
    private var value = 0.5f
    private val hideTask = Runnable {
        animate().alpha(0f).setDuration(Motion.DURATION_CONTROLS_FADE_MS).withEndAction { visibility = GONE }.start()
    }

    init {
        visibility = GONE
        alpha = 0f
    }

    fun show(fraction: Float) {
        removeCallbacks(hideTask)
        value = fraction.coerceIn(0f, 1f)
        if (visibility != VISIBLE) {
            visibility = VISIBLE
            animate().cancel()
            animate().alpha(1f).setDuration(Motion.DURATION_METER_SHOW_MS).start()
        }
        invalidate()
    }

    fun hideDelayed() {
        removeCallbacks(hideTask)
        postDelayed(hideTask, Motion.DURATION_METER_HIDE_MS)
    }

    override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
        setMeasuredDimension(Metrics.dp(context, 16f), barH.toInt())
    }

    override fun onDraw(canvas: Canvas) {
        val left = (width - barW) * 0.5f
        val r = barW * 0.5f
        rect.set(left, 0f, left + barW, height.toFloat())
        canvas.drawRoundRect(rect, r, r, trackPaint)
        val fillTop = height * (1f - value)
        rect.set(left, fillTop, left + barW, height.toFloat())
        canvas.drawRoundRect(rect, r, r, fillPaint)
    }
}
