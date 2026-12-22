package com.azurenigmas.intercut.ui

import android.content.Context
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.RectF
import android.graphics.Typeface
import android.os.SystemClock
import android.view.View
import androidx.annotation.ColorInt
import com.azurenigmas.intercut.design.AnimatedColor
import com.azurenigmas.intercut.design.AnimatedFloat
import com.azurenigmas.intercut.design.ColorTokens
import com.azurenigmas.intercut.design.IconName
import com.azurenigmas.intercut.design.Metrics
import com.azurenigmas.intercut.design.Motion
import com.azurenigmas.intercut.design.OKLCH
import com.azurenigmas.intercut.design.StrokeIconDrawable
import kotlin.math.ceil
import kotlin.math.max
import kotlin.math.sin

/**
 * Top-left floating translucent stage pill (30dp height).
 * Morphs width smoothly via AnimatedFloat and rolls caster name / delay label
 * with Telegram-style AnimatedTextView EASE_OUT_QUINT sequentialFade (no ghosting, zero onDraw allocations).
 */
class OnAirMorphPill(context: Context) : View(context) {
    private val pillHeightPx = Metrics.dpF(context, 30f)
    private val padHPx = Metrics.dpF(context, 10f)
    private val dotRadiusPx = Metrics.dpF(context, 3.2f)
    private val dotGapPx = Metrics.dpF(context, 7f)
    private val sepGapPx = Metrics.dpF(context, 6f)
    private val lockSizePx = Metrics.dp(context, 11f)
    private val lockGapPx = Metrics.dpF(context, 5f)
    private val maxTextWidthPx = Metrics.dpF(context, 148f)

    private val bgPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.FILL
        color = ColorTokens.STAGE_PILL_BG
    }
    private val rimPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = Metrics.dpF(context, 0.75f)
        color = ColorTokens.Dark.glassStrokeTop
    }
    private val dotPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.FILL
    }
    private val namePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 12f)
        typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
        color = ColorTokens.Dark.inkOnStage
        fontFeatureSettings = "tnum"
    }
    private val delayPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 12f)
        typeface = Typeface.create("sans-serif", Typeface.NORMAL)
        color = OKLCH.withAlpha(ColorTokens.Dark.inkOnStage, 0.72f)
        fontFeatureSettings = "tnum"
    }
    private val lockIcon = StrokeIconDrawable(IconName.LOCK, OKLCH.withAlpha(ColorTokens.Dark.inkOnStage, 0.85f))

    private val rect = RectF()
    private val pillWidth = AnimatedFloat(this, initialValue = Metrics.dpF(context, 96f), durationMs = Motion.DURATION_PILL_WIDTH_MS)
    private val dotColor = AnimatedColor(this, initialColor = ColorTokens.Dark.liveDot, durationMs = Motion.DURATION_AURA_BLEND_MS)

    private var currentName: String = "Intercut"
    private var oldName: String = ""
    private var nameAnimStart: Long = 0L // -1 = pending lock on first draw
    private var nameDurationScale: Float = 1f

    private var currentDelay: String = "30s"
    private var oldDelay: String = ""
    private var delayAnimStart: Long = 0L
    private var delayDurationScale: Float = 1f

    private var isLive: Boolean = true
    private var isLocked: Boolean = false
    private val breathStartMs = SystemClock.elapsedRealtime()
    private val pulseTask = Runnable { if (isLive && isAttachedToWindow && visibility == VISIBLE) invalidate() }

    private val textBaselineOffset: Float

    init {
        val fm = namePaint.fontMetrics
        textBaselineOffset = -(fm.ascent + fm.descent) * 0.5f
    }

    fun updateState(
        casterName: String,
        delayLabel: String,
        @ColorInt auraColor: Int,
        live: Boolean,
        locked: Boolean,
        animate: Boolean = true,
    ) {
        isLive = live
        isLocked = locked
        contentDescription = if (locked) "$casterName $delayLabel 锁定" else "$casterName $delayLabel"
        dotColor.set(auraColor, instant = !animate)

        val scale = if (animate) Motion.durationScale(context) else 0f
        if (casterName != currentName) {
            if (scale > 0f) {
                oldName = currentName
                nameDurationScale = scale
                nameAnimStart = -1L
            } else {
                oldName = ""
                nameAnimStart = 0L
            }
            currentName = casterName
        }
        if (delayLabel != currentDelay) {
            if (scale > 0f) {
                oldDelay = currentDelay
                delayDurationScale = scale
                delayAnimStart = -1L
            } else {
                oldDelay = ""
                delayAnimStart = 0L
            }
            currentDelay = delayLabel
        }
        val targetW = computeTargetWidth()
        pillWidth.set(targetW, instant = !animate)
        requestLayout()
        invalidate()
    }

    private fun computeTargetWidth(): Float {
        val nameW = namePaint.measureText(currentName).coerceAtMost(maxTextWidthPx)
        val sepW = delayPaint.measureText("·")
        val delayW = delayPaint.measureText(currentDelay)
        val lockExtra = if (isLocked) lockGapPx + lockSizePx else 0f
        return padHPx * 2f + dotRadiusPx * 2f + dotGapPx + nameW + sepGapPx * 2f + sepW + delayW + lockExtra
    }

    override fun onDetachedFromWindow() {
        removeCallbacks(pulseTask)
        super.onDetachedFromWindow()
    }

    override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
        val maxW = ceil(max(pillWidth.get(), computeTargetWidth())).toInt()
        setMeasuredDimension(maxW + 2, ceil(pillHeightPx).toInt())
    }

    override fun onDraw(canvas: Canvas) {
        val now = SystemClock.elapsedRealtime()
        if (nameAnimStart == -1L) nameAnimStart = now
        if (delayAnimStart == -1L) delayAnimStart = now

        val w = pillWidth.get().coerceAtLeast(pillHeightPx)
        val h = pillHeightPx
        val r = h * 0.5f

        rect.set(0.5f, 0.5f, w - 0.5f, h - 0.5f)
        canvas.drawRoundRect(rect, r, r, bgPaint)
        canvas.drawRoundRect(rect, r, r, rimPaint)

        canvas.save()
        canvas.clipRect(0f, 0f, w, h)

        // Breathing speaker aura dot
        val dotX = padHPx + dotRadiusPx
        val cy = h * 0.5f
        val pulsePeriod = Motion.DURATION_PILL_PULSE_MS
        val pulse = if (isLive) {
            0.92f + 0.08f * sin(((now - breathStartMs) % pulsePeriod) / pulsePeriod.toDouble() * Math.PI * 2.0).toFloat()
        } else {
            1f
        }
        dotPaint.color = when {
            isLive -> ColorTokens.Dark.liveDot
            currentDelay == "核验中" || currentDelay == "缓冲中" -> ColorTokens.Dark.warning
            else -> ColorTokens.Dark.inkSecondary
        }
        dotPaint.alpha = (255 * pulse).toInt().coerceIn(210, 255)
        canvas.drawCircle(dotX, cy, dotRadiusPx, dotPaint)

        val textStartX = dotX + dotRadiusPx + dotGapPx
        val baseY = cy + textBaselineOffset

        // Rolling caster name with Telegram sequentialFade (no ghost overlap)
        val nameMoving = drawRollingText(
            canvas = canvas,
            oldText = oldName,
            newText = currentName,
            startMs = nameAnimStart,
            durationScale = nameDurationScale,
            nowMs = now,
            x = textStartX,
            baseY = baseY,
            paint = namePaint,
            baseAlpha = 255,
        )

        val nameW = namePaint.measureText(currentName).coerceAtMost(maxTextWidthPx)
        val sepX = textStartX + nameW + sepGapPx
        delayPaint.alpha = 0x70
        canvas.drawText("·", sepX, baseY, delayPaint)

        val delayX = sepX + delayPaint.measureText("·") + sepGapPx
        val delayMoving = drawRollingText(
            canvas = canvas,
            oldText = oldDelay,
            newText = currentDelay,
            startMs = delayAnimStart,
            durationScale = delayDurationScale,
            nowMs = now,
            x = delayX,
            baseY = baseY,
            paint = delayPaint,
            baseAlpha = 0xC8,
        )

        if (isLocked) {
            val lockLeft = (delayX + delayPaint.measureText(currentDelay) + lockGapPx).toInt()
            val lockTop = (cy - lockSizePx * 0.5f).toInt()
            lockIcon.setBounds(lockLeft, lockTop, lockLeft + lockSizePx, lockTop + lockSizePx)
            lockIcon.draw(canvas)
        }

        canvas.restore()

        removeCallbacks(pulseTask)
        if (pillWidth.isRunning || nameMoving || delayMoving) {
            postInvalidateOnAnimation()
        } else if (isLive && visibility == VISIBLE) {
            // Subtle 2.4s dot breath does not justify spinning the GPU at 120Hz.
            postDelayed(pulseTask, 48L)
        }
    }

    private fun drawRollingText(
        canvas: Canvas,
        oldText: String,
        newText: String,
        startMs: Long,
        durationScale: Float,
        nowMs: Long,
        x: Float,
        baseY: Float,
        paint: Paint,
        baseAlpha: Int,
    ): Boolean {
        if (startMs <= 0L || oldText.isEmpty() || durationScale <= 0f) {
            paint.alpha = baseAlpha
            canvas.drawText(newText, x, baseY, paint)
            return false
        }
        val effective = (Motion.DURATION_PILL_TEXT_ROLL_MS * durationScale).coerceAtLeast(1f)
        val rawT = ((nowMs - startMs).toFloat() / effective).coerceIn(0f, 1f)
        val k = Motion.EaseOutQuint.getInterpolation(rawT)
        // Exact Telegram AnimatedTextView geometry: moveAmplitude = 0.3, 50%/50% sequentialFade.
        val shift = paint.textSize * 0.3f

        if (k < 0.50f) {
            val outT = k * 2f
            paint.alpha = (baseAlpha * (1f - outT)).toInt().coerceIn(0, 255)
            canvas.drawText(oldText, x, baseY - shift * outT, paint)
        } else {
            val inT = (k - 0.50f) * 2f
            paint.alpha = (baseAlpha * inT).toInt().coerceIn(0, 255)
            canvas.drawText(newText, x, baseY + shift * (1f - inT), paint)
        }

        return rawT < 1f
    }
}
