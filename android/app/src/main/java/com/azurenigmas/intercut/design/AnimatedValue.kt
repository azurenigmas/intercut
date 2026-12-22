package com.azurenigmas.intercut.design

import android.animation.TimeInterpolator
import android.os.SystemClock
import android.view.View
import androidx.annotation.ColorInt
import androidx.core.graphics.ColorUtils

/**
 * Allocation-free, draw-driven float interpolator inspired by Telegram's AnimatedFloat.
 * Calling set(target) inside onDraw seamlessly redirects from the current visual value
 * whenever state flips mid-transition.
 */
class AnimatedFloat(
    private val parent: View,
    initialValue: Float = 0f,
    private val durationMs: Long = 220L,
    private val interpolator: TimeInterpolator = Motion.EaseOutQuint,
) {
    private var value: Float = initialValue
    private var startValue: Float = initialValue
    private var targetValue: Float = initialValue
    private var startTime: Long = 0L
    private var durationScale: Float = 1f
    private var animating: Boolean = false
    private var initialized: Boolean = true

    fun force(v: Float): Float {
        value = v
        startValue = v
        targetValue = v
        animating = false
        initialized = true
        return v
    }

    fun set(target: Float, instant: Boolean = false): Float {
        if (instant || durationMs <= 0L || !initialized) {
            return force(target)
        }
        val scale = Motion.durationScale(parent.context)
        if (scale <= 0f) {
            return force(target)
        }
        if (kotlin.math.abs(targetValue - target) > 0.0001f) {
            startValue = value
            targetValue = target
            durationScale = scale
            startTime = 0L // Lock clock on first actual draw frame (Telegram pattern)
            animating = true
        }
        return get()
    }

    fun set(flag: Boolean, instant: Boolean = false): Float = set(if (flag) 1f else 0f, instant)

    fun get(): Float {
        if (!animating) return value
        val now = SystemClock.elapsedRealtime()
        if (startTime == 0L) startTime = now
        val elapsed = now - startTime
        val effective = (durationMs * durationScale).coerceAtLeast(1f)
        val t = (elapsed.toFloat() / effective).coerceIn(0f, 1f)
        val k = interpolator.getInterpolation(t)
        value = Motion.lerp(startValue, targetValue, k)
        if (t >= 1f) {
            value = targetValue
            animating = false
        } else {
            parent.postInvalidateOnAnimation()
        }
        return value
    }

    val isRunning: Boolean
        get() = animating
}

/**
 * Allocation-free, draw-driven ARGB color interpolator inspired by Telegram's AnimatedColor.
 */
class AnimatedColor(
    private val parent: View,
    @ColorInt initialColor: Int = 0,
    private val durationMs: Long = Motion.DURATION_AURA_BLEND_MS,
    private val interpolator: TimeInterpolator = Motion.EaseOutQuint,
) {
    @ColorInt
    private var value: Int = initialColor
    @ColorInt
    private var startValue: Int = initialColor
    @ColorInt
    private var targetValue: Int = initialColor
    private var startTime: Long = 0L
    private var durationScale: Float = 1f
    private var animating: Boolean = false
    private var initialized: Boolean = initialColor != 0

    @ColorInt
    fun force(@ColorInt color: Int): Int {
        value = color
        startValue = color
        targetValue = color
        animating = false
        initialized = true
        return color
    }

    @ColorInt
    fun set(@ColorInt target: Int, instant: Boolean = false): Int {
        if (instant || durationMs <= 0L || !initialized) {
            return force(target)
        }
        val scale = Motion.durationScale(parent.context)
        if (scale <= 0f) {
            return force(target)
        }
        if (targetValue != target) {
            startValue = value
            targetValue = target
            durationScale = scale
            startTime = 0L // Lock clock on first actual draw frame (Telegram pattern)
            animating = true
        }
        return get()
    }

    @ColorInt
    fun get(): Int {
        if (!animating) return value
        val now = SystemClock.elapsedRealtime()
        if (startTime == 0L) startTime = now
        val elapsed = now - startTime
        val effective = (durationMs * durationScale).coerceAtLeast(1f)
        val t = (elapsed.toFloat() / effective).coerceIn(0f, 1f)
        val k = interpolator.getInterpolation(t)
        value = ColorUtils.blendARGB(startValue, targetValue, k)
        if (t >= 1f) {
            value = targetValue
            animating = false
        } else {
            parent.postInvalidateOnAnimation()
        }
        return value
    }
}
