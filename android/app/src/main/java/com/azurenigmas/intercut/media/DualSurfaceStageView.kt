package com.azurenigmas.intercut.media

import android.content.Context
import com.azurenigmas.intercut.engine.CasterSource
import kotlinx.coroutines.*
import android.net.Uri
import android.os.SystemClock
import android.os.Looper
import android.os.Handler
import java.util.concurrent.Executors
import android.view.TextureView
import android.view.View
import android.widget.FrameLayout
import androidx.annotation.OptIn
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.MimeTypes
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.VideoSize
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.DefaultHttpDataSource
import androidx.media3.exoplayer.DefaultLoadControl
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.upstream.DefaultAllocator
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import com.azurenigmas.intercut.design.ColorTokens

/**
 * Telegram VideoPlayer's TextureView + first-frame contract, with two reusable
 * slots so an unsuccessful tune never takes down the current programme.
 */
@OptIn(UnstableApi::class)
class DualSurfaceStageView(context: Context) : FrameLayout(context) {
    val playingId: String? get() = active?.sourceId
    /** Committed tier and measured local media headroom, not wall-clock live latency. */
    val appliedDelaySeconds: Int get() = active?.delaySeconds ?: 0
    val actualDelayMs: Long get() = active?.bufferedMs ?: 0L
    val pendingBufferedMs: Long get() = pending?.bufferedMs ?: 0L
    var onPlaying: ((String) -> Unit)? = null
    var onFailure: ((String) -> Unit)? = null
    private var sampler: StageLumaSampler? = null

    fun requestClockEdgeBurst() {
        sampler?.requestEdgeBurst()
    }

    /** Called off-main with the latest submitted video PTS and 426x240 unsigned luma. */
    var onLumaFrame: ((id: String, ptsUs: Long, luma: ByteArray) -> Unit)? = null
        set(value) {
            if (field === value) return
            sampler?.stop()
            field = value
            syncSampling()
        }

    private val monitorScope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private var candidate: CasterSource? = null
    private var observing: AudioMonitor? = null
    private var observingTargetId: String? = null
    private var monitorJob: Job? = null
    private var monitorToken = 0L
    private var monitorAttempts = 0
    private var monitorRetryAt = 0L
    private val exhaustedCandidates = mutableSetOf<String>()
    private var clockAt = 0L
    private var clock: AlignedClockSnapshot? = null
    private val monitorRetry = Runnable { syncMonitor() }
    var onMonitorExhausted: ((String) -> Unit)? = null
    var onAcousticUpdate: ((AlignedClockSnapshot?) -> Unit)? = null
    var cookieProvider: (suspend (CasterSource) -> String?)? = null

    fun alignedClock(id: String): AlignedClockSnapshot? {
        val snap = clock ?: return null
        val refId = playingId ?: return null
        val activeMonitor = active?.monitor ?: return null
        if (snap.targetId != id || candidate?.id != id || snap.referenceId != refId) return null
        if (snap.monitorToken != monitorToken || activeMonitor !== observing) return null
        if (snap.refConnectionEpoch != activeMonitor.currentRefConnectionEpoch) return null
        if (snap.residualUs > MAX_RELAY_RESIDUAL_US) return null
        if (SystemClock.elapsedRealtime() - snap.observedAtMs >= 4_000L) return null
        return snap
    }

    fun alignedOffsetUs(id: String): Long? = alignedClock(id)?.offsetUs

    fun monitorCandidate(next: CasterSource?) {
        if (next?.id == candidate?.id) return
        candidate = next
        removeCallbacks(monitorRetry)
        monitorAttempts = 0
        monitorRetryAt = 0L
        if (monitorJob?.isActive == true || observing != null) {
            observing = null
            observingTargetId = null
        }
        syncMonitor()
    }

    private fun cancelMonitor() {
        removeCallbacks(monitorRetry)
        monitorToken++
        monitorJob?.cancel()
        monitorJob = null
        observing = null
        observingTargetId = null
        clock = null
    }

    private fun syncMonitor() {
        val target = candidate
        val monitor = active?.monitor?.takeIf {
            !released && !paused && !gate.holdingActive && target != null && target.id != playingId
        }
        if (monitor == null || target == null) {
            if (active?.monitor == null) exhaustedCandidates.clear()
            cancelMonitor()
            return
        }
        if (monitor === observing && target.id == observingTargetId && monitorJob?.isActive == true) return
        if (monitor !== observing && target.id != observingTargetId) {
            monitorAttempts = 0
            monitorRetryAt = 0L
        }
        if (target.id in exhaustedCandidates) {
            cancelMonitor()
            return
        }
        val waitMs = monitorRetryAt - SystemClock.elapsedRealtime()
        if (waitMs > 0L) {
            removeCallbacks(monitorRetry)
            postDelayed(monitorRetry, waitMs)
            return
        }
        removeCallbacks(monitorRetry)
        monitorJob?.cancel()
        val token = ++monitorToken
        observing = monitor
        observingTargetId = target.id
        clock = null
        val fetchCookie = cookieProvider
        monitorJob = monitorScope.launch {
            try {
                val cookie = withContext(Dispatchers.IO) { fetchCookie?.invoke(target) }
                monitor.observeReport(context.applicationContext, target, cookie) { report ->
                    launch(Dispatchers.Main.immediate) {
                        if (token != monitorToken || observing !== monitor || candidate?.id != target.id) return@launch
                        val refId = playingId ?: return@launch
                        val obs = report?.observation
                        if (obs != null && obs.state == 1 && obs.scorePPM > 0) {
                            monitorAttempts = 0
                            monitorRetryAt = 0L
                        }
                        val nowMs = SystemClock.elapsedRealtime()
                        clock = if (
                            report != null &&
                            obs != null &&
                            obs.state == 1 &&
                            obs.scorePPM > 0 &&
                            report.refConnectionEpoch == monitor.currentRefConnectionEpoch
                        ) {
                            AlignedClockSnapshot(
                                targetId = target.id,
                                referenceId = refId,
                                monitorToken = token,
                                refConnectionEpoch = report.refConnectionEpoch,
                                sigConnectionEpoch = report.sigConnectionEpoch,
                                refPtsStartUs = report.refPtsStartUs,
                                sigPtsStartUs = report.sigPtsStartUs,
                                offsetUs = obs.offsetUs,
                                residualUs = obs.residualUs,
                                scorePPM = obs.scorePPM,
                                observedAtMs = nowMs,
                                refDeadAir = report.refDeadAir,
                                sigDeadAir = report.sigDeadAir,
                                refSpeaking = report.refSpeaking,
                                sigSpeaking = report.sigSpeaking,
                                refMeterLevel = report.refMeterLevel,
                                sigMeterLevel = report.sigMeterLevel,
                                outQuiet = report.outQuiet,
                                inQuiet = report.inQuiet,
                                outPauseRisk = report.outPauseRisk,
                                inPauseRisk = report.inPauseRisk,
                            )
                        } else {
                            null
                        }
                        clockAt = nowMs
                        onAcousticUpdate?.invoke(clock)
                    }
                }
                if (token == monitorToken) {
                    handleMonitorFailure(target.id)
                }
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                if (token == monitorToken) {
                    handleMonitorFailure(target.id)
                }
            }
        }
    }

    private fun handleMonitorFailure(targetId: String) {
        clock = null
        monitorJob = null
        observing = null
        observingTargetId = null
        monitorAttempts++
        if (monitorAttempts >= MAX_MONITOR_ATTEMPTS) {
            exhaustedCandidates.add(targetId)
            monitorAttempts = 0
            monitorRetryAt = 0L
            onMonitorExhausted?.invoke(targetId)
            return
        }
        val backoff = MONITOR_BACKOFF_MS[minOf(monitorAttempts - 1, MONITOR_BACKOFF_MS.lastIndex)]
        monitorRetryAt = SystemClock.elapsedRealtime() + backoff
        if (!released && !paused && candidate?.id == targetId) {
            removeCallbacks(monitorRetry)
            postDelayed(monitorRetry, backoff)
        }
    }

    private fun syncSampling() {
        syncMonitor()
        val slot = active
        val player = slot?.player
        val callback = onLumaFrame
        if (released || paused || slot == null || player == null || callback == null) {
            sampler?.stop()
            return
        }
        val reader = sampler ?: StageLumaSampler().also { sampler = it }
        reader.start(player, slot.texture, slot.sourceId, callback)
    }

    var muted = false
        set(value) {
            field = value
            active?.updateAudio()
        }

    // An alpha-zero TextureView can skip surface creation. Draw the preparing
    // decoder behind this opaque layer, including in the letterbox margins.
    private val curtain = View(context).apply { setBackgroundColor(ColorTokens.Dark.stageWell) }
    private val main = Handler(Looper.getMainLooper())
    private val initializer = Executors.newSingleThreadExecutor { r ->
        Thread(r, "IntercutPlayerInit").apply { priority = Thread.NORM_PRIORITY - 1 }
    }
    private val first = Slot()
    private val second = Slot()
    private var active: Slot? = null
    private var pending: Slot? = null
    var onPauseChange: (() -> Unit)? = null
    var onBufferingChange: (() -> Unit)? = null
    private val gate = PlaybackGate(::suspendPlayback, ::continuePlayback) { onPauseChange?.invoke() }
    val userPaused get() = gate.userPaused
    val isHoldingActive get() = gate.holdingActive
    val isBuffering get() = active?.buffering == true
    private val paused get() = gate.paused
    private var released = false

    init {
        addView(curtain)
    }

    fun warmPlayer() {
        if (!released) first.preparePlayer()
    }

    fun play(
        id: String,
        url: String,
        headers: Map<String, String> = emptyMap(),
        delaySeconds: Int = 0,
    ) {
        if (released) return
        cancelPending()
        if (delaySeconds != 0 && delaySeconds != 12 && delaySeconds != 30 && delaySeconds != 60) {
            onFailure?.invoke(id)
            return
        }
        val uri = Uri.parse(url)
        if (uri.scheme !in listOf("http", "https") || uri.host.isNullOrEmpty() || uri.userInfo != null) {
            onFailure?.invoke(id)
            return
        }
        val slot = if (active === first) second else first
        pending = slot
        slot.load(id, uri, headers, delaySeconds)
    }

    fun cancelPending() {
        val slot = pending
        pending = null
        slot?.reset()
    }

    fun selectSource(id: String) {
        gate.selectReplacement(playingId != null && playingId != id)
        if (gate.holdingActive) {
            active?.freezeRebufferTimeout()
            cancelMonitor()
        } else if (!paused) {
            active?.restoreRebufferTimeout()
            syncMonitor()
        }
    }

    fun restoreAfterFailure() = gate.finishReplacement(failed = true)

    fun setPlaybackPaused(value: Boolean) = gate.setUserPaused(value)

    fun playSelection(select: () -> Unit) = gate.playSelection(select)

    fun pause() = gate.setBackground(true)

    private fun suspendPlayback() {
        active?.freezeRebufferTimeout()
        pending?.freezeTimeout()
        syncSampling()
        active?.player?.pause()
        pending?.player?.pause()
        pending?.scheduleTimeout()
    }

    fun resume() = gate.setBackground(false)

    private fun continuePlayback() {
        active?.restoreRebufferTimeout()
        pending?.restoreTimeout()
        syncSampling()
        if (!gate.holdingActive) active?.player?.play()
        pending?.takeIf { it.delaySeconds == 0 }?.player?.play()
        pending?.scheduleTimeout()
        pending?.commitIfReady()
    }

    fun stop() {
        gate.finishReplacement()
        cancelPending()
        val slot = active
        active = null
        exhaustedCandidates.clear()
        syncSampling()
        slot?.reset()
        curtain.bringToFront()
    }

    fun release() {
        if (released) return
        released = true
        cancelMonitor()
        monitorScope.cancel()
        initializer.shutdown()
        onMonitorExhausted = null
        onAcousticUpdate = null
        cookieProvider = null
        onBufferingChange = null
        onLumaFrame = null
        sampler?.release()
        sampler = null
        onPauseChange = null
        onPlaying = null
        onFailure = null
        stop()
        first.player?.release()
        second.player?.release()
    }

    private inner class Slot {
        var monitor: AudioMonitor? = null
        var renderers: StageRenderersFactory? = null
        val texture = TextureView(context).also { addView(it) }
        var player: ExoPlayer? = null
        private var listener: Player.Listener? = null
        private var firstFrame = false
        var sourceId = ""
            private set
        private var aspect = 0f
        private var warmupDeadline = 0L
        private var frozenAt = 0L
        var buffering = false
            private set
        private var rebufferDeadline = 0L
        private var rebufferFrozenAt = 0L

        fun freezeTimeout() { frozenAt = SystemClock.elapsedRealtime() }

        fun restoreTimeout() {
            if (frozenAt != 0L) warmupDeadline += SystemClock.elapsedRealtime() - frozenAt
            frozenAt = 0
        }

        fun freezeRebufferTimeout() {
            removeCallbacks(rebufferTimeout)
            if (buffering && rebufferFrozenAt == 0L) rebufferFrozenAt = SystemClock.elapsedRealtime()
        }

        fun restoreRebufferTimeout() {
            if (rebufferFrozenAt != 0L) {
                rebufferDeadline += SystemClock.elapsedRealtime() - rebufferFrozenAt
                rebufferFrozenAt = 0L
            }
            if (buffering && active === this && !paused && !gate.holdingActive) {
                removeCallbacks(rebufferTimeout)
                postDelayed(rebufferTimeout, (rebufferDeadline - SystemClock.elapsedRealtime()).coerceAtLeast(0L))
            }
        }

        private val rebufferTimeout = Runnable { if (active === this && !paused && !gate.holdingActive) fail() }
        private val timeout = Runnable { if (pending === this) fail() }
        private val checkBuffer = Runnable { commitIfReady() }
        private val allocator = DefaultAllocator(true, C.DEFAULT_BUFFER_SEGMENT_SIZE)
        // Each of the two queues gets at most 1/8 of the app heap. Leave
        // headroom for an in-flight HLS segment, codec and UI allocations.
        private val queueBudget = minOf(Runtime.getRuntime().maxMemory() / 8, 48L * 1024 * 1024).toInt()
        var delaySeconds = 0
            private set
        val bufferedMs: Long get() {
            val p = player ?: return 0L
            return minOf(p.totalBufferedDuration, p.bufferedPosition - p.currentPosition).coerceAtLeast(0L)
        }

        private fun loadControl(): DefaultLoadControl = DefaultLoadControl.Builder()
            .setAllocator(allocator)
            .setBufferDurationsMsForStreaming(
                62_000, 65_000,
                DefaultLoadControl.DEFAULT_BUFFER_FOR_PLAYBACK_MS,
                DefaultLoadControl.DEFAULT_BUFFER_FOR_PLAYBACK_AFTER_REBUFFER_MS,
            )
            .setTargetBufferBytes(queueBudget)
            .setPrioritizeTimeOverSizeThresholdsForStreaming(false)
            .setBackBuffer(0, false)
            .build()

        private var building = false
        private var deferredLoad: (() -> Unit)? = null

        // Follow Telegram VideoPlayer's explicit application looper. Construct
        // renderers off-main, bind the TextureView only on the application thread.
        fun preparePlayer() {
            if (player != null || building || released) return
            building = true
            val app = context.applicationContext
            initializer.execute {
                val ready = try {
                    val factory = StageRenderersFactory(app)
                    renderers = factory
                    ExoPlayer.Builder(app, factory)
                        .setLooper(Looper.getMainLooper())
                        .setLoadControl(loadControl())
                        .setHandleAudioBecomingNoisy(true)
                        .build()
                } catch (_: RuntimeException) { null }
                main.post {
                    building = false
                    if (released) {
                        ready?.release()
                        return@post
                    }
                    val start = deferredLoad
                    deferredLoad = null
                    if (ready == null) {
                        if (pending === this) fail()
                        return@post
                    }
                    player = ready
                    ready.setVideoTextureView(texture)
                    if (pending === this) start?.invoke()
                }
            }
        }

        fun load(id: String, uri: Uri, headers: Map<String, String>, delaySeconds: Int) {
            sourceId = id
            val playback = player
            if (playback == null) {
                deferredLoad = { load(id, uri, headers, delaySeconds) }
                preparePlayer()
                return
            }
            this.delaySeconds = delaySeconds
            frozenAt = if (paused) SystemClock.elapsedRealtime() else 0L
            // Match the delayed warmup deadline in internal/live/quality.go.
            warmupDeadline = SystemClock.elapsedRealtime() + delaySeconds * 1_000L + WARMUP_MARGIN_MS
            val http = DefaultHttpDataSource.Factory().setDefaultRequestProperties(
                headers.filterKeys { key ->
                    key.lowercase() in MEDIA_HEADERS
                }
            )
            val item = MediaItem.Builder().setUri(uri).setMediaId(id).apply {
                if (delaySeconds > 0) {
                    // Do not let HLS live-edge speed correction consume the held audio/video.
                    setLiveConfiguration(MediaItem.LiveConfiguration.Builder()
                        .setMinPlaybackSpeed(1f).setMaxPlaybackSpeed(1f).build())
                }
                if (uri.path?.endsWith(".m3u8", ignoreCase = true) == true) {
                    setMimeType(MimeTypes.APPLICATION_M3U8)
                }
            }.build()
            val events = object : Player.Listener {
                override fun onPlayWhenReadyChanged(playWhenReady: Boolean, reason: Int) {
                    if (listener !== this || active !== this@Slot || playWhenReady) return
                    if (reason == Player.PLAY_WHEN_READY_CHANGE_REASON_AUDIO_BECOMING_NOISY ||
                        reason == Player.PLAY_WHEN_READY_CHANGE_REASON_AUDIO_FOCUS_LOSS
                    ) setPlaybackPaused(true)
                }

                override fun onVideoSizeChanged(videoSize: VideoSize) {
                    if (listener !== this || videoSize.height == 0) return
                    aspect = videoSize.width * videoSize.pixelWidthHeightRatio / videoSize.height
                    fit()
                }

                override fun onRenderedFirstFrame() {
                    if (listener !== this) return
                    firstFrame = true
                    commitIfReady()
                }

                override fun onPlaybackStateChanged(playbackState: Int) {
                    if (listener !== this) return
                    when (playbackState) {
                        Player.STATE_BUFFERING -> if (active === this@Slot) {
                            buffering = true
                            rebufferDeadline = SystemClock.elapsedRealtime() + REBUFFER_TIMEOUT_MS
                            rebufferFrozenAt = if (paused || gate.holdingActive) SystemClock.elapsedRealtime() else 0L
                            removeCallbacks(rebufferTimeout)
                            if (!paused && !gate.holdingActive) postDelayed(rebufferTimeout, REBUFFER_TIMEOUT_MS)
                            onBufferingChange?.invoke()
                        }
                        Player.STATE_READY -> {
                            if (active === this@Slot && buffering) {
                                buffering = false
                                rebufferFrozenAt = 0L
                                removeCallbacks(rebufferTimeout)
                                onBufferingChange?.invoke()
                            }
                            commitIfReady()
                        }
                        Player.STATE_ENDED -> fail()
                    }
                }

                override fun onPlayerError(error: PlaybackException) {
                    if (listener === this) fail()
                }
            }
            listener = events
            playback.addListener(events)
            playback.volume = 0f
            monitor = if (delaySeconds > 0) AudioMonitor(http) else null
            playback.setMediaSource(DefaultMediaSourceFactory(monitor ?: http).createMediaSource(item))
            // Paused preparation renders a first frame but does not consume
            // programme samples while the delayed candidate is filling.
            playback.playWhenReady = !paused && delaySeconds == 0
            scheduleTimeout()
            playback.prepare()
        }

        fun scheduleTimeout() {
            removeCallbacks(timeout)
            removeCallbacks(checkBuffer)
            if (paused) return
            if (delaySeconds > 0) {
                postDelayed(checkBuffer, CHECK_BUFFER_MS)
                postDelayed(timeout, (warmupDeadline - SystemClock.elapsedRealtime()).coerceAtLeast(0L))
            } else {
                postDelayed(timeout, FIRST_FRAME_TIMEOUT_MS)
            }
        }

        fun updateAudio() {
            player?.setAudioAttributes(AudioAttributes.DEFAULT, !muted)
            player?.volume = if (muted) 0f else 1f
        }

        fun commitIfReady() {
            if (paused || pending !== this) return
            removeCallbacks(checkBuffer)
            val ready = firstFrame && player?.playbackState == Player.STATE_READY
            if (delaySeconds > 0) {
                val bytes = allocator.totalBytesAllocated
                val enough = bufferedMs >= delaySeconds * 1_000L
                if (SystemClock.elapsedRealtime() >= warmupDeadline ||
                    bytes > queueBudget || (!enough && bytes == queueBudget)
                ) {
                    fail()
                    return
                }
                if (!ready || !enough) {
                    postDelayed(checkBuffer, CHECK_BUFFER_MS)
                    return
                }
            } else if (!ready) return
            removeCallbacks(timeout)
            val old = active
            pending = null
            active = this
            buffering = false
            rebufferFrozenAt = 0L
            removeCallbacks(rebufferTimeout)
            if (old !== this) exhaustedCandidates.clear()
            gate.finishReplacement()
            syncSampling()
            old?.renderers?.armFadeOut()
            renderers?.armFadeIn()
            old?.reset()
            curtain.bringToFront()
            texture.bringToFront()
            updateAudio()
            if (delaySeconds > 0) player?.play()
            onPlaying?.invoke(sourceId)
        }

        fun fit() {
            if (aspect <= 0f || height == 0 || width == 0) return
            val ratio = aspect * height / width
            texture.scaleX = minOf(1f, ratio)
            texture.scaleY = minOf(1f, 1f / ratio)
        }

        private fun fail() {
            if (active === this) {
                active = null
                exhaustedCandidates.clear()
                gate.finishReplacement(failed = false)
                syncSampling()
                curtain.bringToFront()
            } else if (pending === this) {
                pending = null
            } else return
            reset()
            onFailure?.invoke(sourceId)
        }

        fun reset() {
            monitor = null
            deferredLoad = null
            buffering = false
            rebufferFrozenAt = 0L
            removeCallbacks(rebufferTimeout)
            removeCallbacks(timeout)
            removeCallbacks(checkBuffer)
            firstFrame = false
            val playback = player ?: return
            listener?.let { playback.removeListener(it) }
            listener = null
            playback.volume = 0f
            playback.pause()
            playback.setAudioAttributes(AudioAttributes.DEFAULT, false)
            playback.stop()
            playback.clearMediaItems()
        }
    }

    override fun onSizeChanged(w: Int, h: Int, oldw: Int, oldh: Int) {
        super.onSizeChanged(w, h, oldw, oldh)
        first.fit()
        second.fit()
    }

    private companion object {
        val MEDIA_HEADERS = setOf("user-agent", "referer", "origin")
        const val CHECK_BUFFER_MS = 250L
        const val WARMUP_MARGIN_MS = 40_000L
        const val FIRST_FRAME_TIMEOUT_MS = 15_000L
        const val REBUFFER_TIMEOUT_MS = 15_000L
        const val MAX_MONITOR_ATTEMPTS = 3
        const val MAX_RELAY_RESIDUAL_US = 33_333L
        val MONITOR_BACKOFF_MS = longArrayOf(5_000L, 15_000L, 30_000L)
    }
}
