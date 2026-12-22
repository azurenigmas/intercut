package com.azurenigmas.intercut.design

import android.animation.ValueAnimator
import android.content.Context
import android.os.Build
import android.provider.Settings
import android.view.animation.PathInterpolator
import androidx.dynamicanimation.animation.SpringForce
import java.util.concurrent.CopyOnWriteArrayList
import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.exp
import kotlin.math.sin
import kotlin.math.sqrt

/**
 * Physical motion system derived from Telegram Android's CubicBezierInterpolator,
 * SimpleActionBarMenuOverlay, BottomSheet, and Bulletin.
 */
object Motion {
    val Default = PathInterpolator(0.25f, 0.1f, 0.25f, 1f)
    val EaseOutQuint = PathInterpolator(0.23f, 1f, 0.32f, 1f)
    val EaseOutBack = PathInterpolator(0.34f, 1.56f, 0.64f, 1f)
    val EaseInOutCubic = PathInterpolator(0.65f, 0f, 0.35f, 1f)

    data class SpringSpec(
        val stiffness: Float,
        val dampingRatio: Float,
    ) {
        fun createForce(finalPosition: Float = 0f): SpringForce {
            return SpringForce(finalPosition)
                .setStiffness(stiffness)
                .setDampingRatio(dampingRatio)
        }
    }

    val ControlSnap = SpringSpec(stiffness = 700f, dampingRatio = 0.86f)
    val SheetSettle = SpringSpec(stiffness = 420f, dampingRatio = 0.90f)
    val BulletinOffset = SpringSpec(stiffness = 900f, dampingRatio = 1.0f)

    const val DURATION_SHEET_OPEN_MS = 400L
    const val DURATION_PILL_TEXT_ROLL_MS = 320L
    const val DURATION_PILL_WIDTH_MS = 300L
    const val DURATION_PILL_PULSE_MS = 2400L
    const val DURATION_AURA_BLEND_MS = 260L
    const val DURATION_THEME_CROSSFADE_MS = 220L
    const val DURATION_LONG_PRESS_LOCK_MS = 260L
    const val DURATION_SIGNATURE_MS = 760L
    const val DURATION_LINK_BAR_MS = 3500L
    const val DURATION_CONTROLS_HIDE_MS = 3000L
    const val DURATION_CONTROLS_FADE_MS = 200L
    const val DURATION_METER_SHOW_MS = 120L
    const val DURATION_METER_HIDE_MS = 600L
    const val DURATION_REPEATED_TAP_MS = 280L

    fun flingThresholdPx(context: Context, dpPerSec: Float = 1000f): Float {
        return Metrics.dpF(context, dpPerSec)
    }

    fun scaledDurationMs(context: Context, baseMs: Long): Long {
        val scale = durationScale(context)
        return if (scale <= 0f) 0L else (baseMs * scale).toLong()
    }

    // Exact analytic damped spring from Telegram SimpleActionBarMenuOverlay.java
    fun springStep(t: Double, z: Double, period: Double): Double {
        if (t <= 0.0) return 0.0
        val w0 = 2.0 * PI / period
        val root = sqrt(1.0 - z * z)
        val wd = w0 * root
        return 1.0 - exp(-z * w0 * t) * (cos(wd * t) + (z / root) * sin(wd * t))
    }

    fun smoothstep(u: Float): Float {
        val c = u.coerceIn(0f, 1f)
        return c * c * (3f - 2f * c)
    }

    // Subtle liquid squash-and-settle after a pill menu pours back into its anchor pill.
    fun pillCloseWobble(tw: Float, fromProgress: Float): Float {
        if (tw <= 0f) return 0f
        return (0.07 * fromProgress * exp(-tw / 0.11) * sin(2.0 * PI * tw / 0.17)).toFloat()
    }

    fun lerp(a: Float, b: Float, t: Float): Float = a + (b - a) * t

    fun durationScale(context: Context): Float {
        return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            ValueAnimator.getDurationScale()
        } else {
            runCatching {
                Settings.Global.getFloat(
                    context.contentResolver,
                    Settings.Global.ANIMATOR_DURATION_SCALE,
                    1f,
                )
            }.getOrDefault(1f)
        }
    }
}

/**
 * Defers non-critical background UI refreshes while high-frequency 120 Hz gestures
 * or morph animations are active, mirroring Telegram's AnimationNotificationsLocker.
 */
object MotionFrameLocker {
    private val owners = java.util.Collections.newSetFromMap(java.util.IdentityHashMap<Any, Boolean>())
    private var legacyCount = 0
    private val pending = CopyOnWriteArrayList<Runnable>()

    val isLocked: Boolean
        get() = synchronized(owners) { owners.isNotEmpty() || legacyCount > 0 }

    fun acquire(owner: Any) {
        synchronized(owners) { owners.add(owner) }
    }

    fun release(owner: Any) {
        val flush = synchronized(owners) {
            owners.remove(owner) && owners.isEmpty() && legacyCount == 0
        }
        if (flush) flushPending()
    }

    fun lock() {
        synchronized(owners) { legacyCount++ }
    }

    fun unlock() {
        val flush = synchronized(owners) {
            if (legacyCount <= 0) return
            legacyCount--
            legacyCount == 0 && owners.isEmpty()
        }
        if (flush) flushPending()
    }

    private fun flushPending() {
        if (pending.isEmpty()) return
        val batch = ArrayList(pending)
        pending.clear()
        for (r in batch) {
            r.run()
        }
    }

    fun runOrDefer(task: Runnable) {
        if (!isLocked) {
            task.run()
        } else {
            pending.remove(task)
            pending.add(task)
        }
    }
}
