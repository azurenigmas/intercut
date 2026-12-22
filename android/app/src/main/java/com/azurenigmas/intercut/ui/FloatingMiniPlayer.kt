package com.azurenigmas.intercut.ui

import android.annotation.SuppressLint
import android.content.Context
import android.graphics.Canvas
import android.graphics.LinearGradient
import android.graphics.Paint
import android.graphics.RectF
import android.graphics.Shader
import android.graphics.Typeface
import android.view.MotionEvent
import android.view.View
import androidx.annotation.ColorInt
import com.azurenigmas.intercut.design.AnimatedColor
import com.azurenigmas.intercut.design.ColorTokens
import com.azurenigmas.intercut.design.Haptics
import com.azurenigmas.intercut.design.IconName
import com.azurenigmas.intercut.design.Metrics
import com.azurenigmas.intercut.design.Motion
import com.azurenigmas.intercut.design.OKLCH
import com.azurenigmas.intercut.design.StrokeIconDrawable
import kotlin.math.abs
import kotlin.math.sin

/**
 * Floating obsidian broadcast mini-player anchored at the bottom of the Lobby
 * when the user swipes down from the active Stage to browse more casters.
 * Tap or swipe upward to expand seamlessly back into Stage.
 */
class FloatingMiniPlayer(context: Context) : View(context) {
    var onExpand: (() -> Unit)? = null
    var onTogglePause: (() -> Unit)? = null
    var onCutNext: (() -> Unit)? = null
    var onClose: (() -> Unit)? = null

    private val barHeightPx = Metrics.dpF(context, 62f)
    private val radiusPx = Metrics.dpF(context, Metrics.RADIUS_CARD)
    private val thumbRadiusPx = Metrics.dpF(context, Metrics.RADIUS_AVATAR)
    private val thumbW = Metrics.dpF(context, 46f)
    private val thumbH = Metrics.dpF(context, 34f)
    private val padHPx = Metrics.dpF(context, Metrics.SPACE_12)
    private val hitSizePx = Metrics.dpF(context, Metrics.MIN_TOUCH_TARGET_DP)

    private val bgPaint = Paint(Paint.ANTI_ALIAS_FLAG)
    private val rimPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = Metrics.dpF(context, 0.85f)
        color = ColorTokens.Dark.glassStrokeTop
    }
    private val thumbBgPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.FILL
        color = ColorTokens.Dark.stageWell
    }
    private val auraPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val titlePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 15f)
        typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
        color = ColorTokens.Dark.inkOnStage
    }
    private val metaPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 12f)
        typeface = Typeface.create("sans-serif", Typeface.NORMAL)
        color = OKLCH.withAlpha(ColorTokens.Dark.inkOnStage, 0.62f)
        fontFeatureSettings = "tnum"
    }

    private val playIcon = StrokeIconDrawable(IconName.PLAY, ColorTokens.Dark.inkOnStage)
    private val pauseIcon = StrokeIconDrawable(IconName.PAUSE, ColorTokens.Dark.inkOnStage)
    private val cutIcon = StrokeIconDrawable(IconName.CUT, ColorTokens.Dark.inkOnStage)
    private val closeIcon = StrokeIconDrawable(IconName.CLOSE, OKLCH.withAlpha(ColorTokens.Dark.inkOnStage, 0.66f))
    private val auraColor = AnimatedColor(this, ColorTokens.Dark.accent, Motion.DURATION_AURA_BLEND_MS)

    private val rect = RectF()
    private val thumbRect = RectF()
    private val barRect = RectF()
    private var lastW = -1
    private var lastH = -1
    private var casterName = "Intercut"
    private var clippedName = "Intercut"
    private var metaLabel = ""
    private var showCut = true
    private var isPaused = false
    private var downY = 0f
    private val pauseActionId = View.generateViewId()
    private val cutActionId = View.generateViewId()
    private val closeActionId = View.generateViewId()

    init {
        elevation = Metrics.dpF(context, Metrics.SPACE_12)
        isClickable = true
        isFocusable = true
    }

    fun update(name: String, meta: String, @ColorInt aura: Int, multiCaster: Boolean, paused: Boolean = false) {
        contentDescription = "$name $meta"
        casterName = name
        metaLabel = meta
        showCut = multiCaster
        isPaused = paused
        recomputeClippedName()
        auraColor.set(aura)
        invalidate()
    }

    private fun recomputeClippedName() {
        val actionSlots = if (showCut) 3 else 2
        val textRight = width - hitSizePx * actionSlots - Metrics.dpF(context, 4f)
        val tx = padHPx + thumbW + Metrics.dpF(context, Metrics.SPACE_12)
        val avail = (textRight - tx).coerceAtLeast(40f)
        clippedName = if (width <= 0) casterName else clipText(casterName, titlePaint, avail)
    }

    override fun onSizeChanged(w: Int, h: Int, oldw: Int, oldh: Int) {
        super.onSizeChanged(w, h, oldw, oldh)
        recomputeClippedName()
    }

    override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
        val w = MeasureSpec.getSize(widthMeasureSpec)
        setMeasuredDimension(w, barHeightPx.toInt())
    }

    override fun onDraw(canvas: Canvas) {
        val w = width.toFloat()
        val h = height.toFloat()
        if (w <= 0f || h <= 0f) return

        if (w.toInt() != lastW || h.toInt() != lastH) {
            lastW = w.toInt()
            lastH = h.toInt()
            bgPaint.shader = LinearGradient(
                0f, 0f, w, h,
                ColorTokens.Dark.surfaceElevated,
                ColorTokens.Dark.sheetBackground,
                Shader.TileMode.CLAMP,
            )
        }

        val aura = auraColor.get()
        rect.set(0f, 0f, w, h)
        canvas.drawRoundRect(rect, radiusPx, radiusPx, bgPaint)

        // Subtle left aura glow wash
        auraPaint.color = OKLCH.withAlpha(aura, 0.14f)
        canvas.drawRoundRect(rect, radiusPx, radiusPx, auraPaint)

        val inset = rimPaint.strokeWidth * 0.5f
        rect.set(inset, inset, w - inset, h - inset)
        canvas.drawRoundRect(rect, radiusPx - inset, radiusPx - inset, rimPaint)

        // Left miniature dark broadcast thumbnail with reactive 3-bar equalizer
        val thumbTop = (h - thumbH) * 0.5f
        thumbRect.set(padHPx, thumbTop, padHPx + thumbW, thumbTop + thumbH)
        canvas.drawRoundRect(thumbRect, thumbRadiusPx, thumbRadiusPx, thumbBgPaint)
        auraPaint.color = OKLCH.withAlpha(aura, 0.28f)
        canvas.drawRoundRect(thumbRect, thumbRadiusPx, thumbRadiusPx, auraPaint)

        // Static waveform mark, independent of audio activity.
        val elapsed = 0.0
        val bw = Metrics.dpF(context, 2.4f)
        val gap = Metrics.dpF(context, 2.6f)
        val totalW = bw * 3f + gap * 2f
        val bx0 = thumbRect.centerX() - totalW * 0.5f
        val maxBarH = Metrics.dpF(context, 13f)
        auraPaint.color = aura
        for (i in 0..2) {
            val k = 0.35f + 0.65f * abs(sin(elapsed + i * 1.4)).toFloat()
            val bh = maxBarH * k
            val x = bx0 + i * (bw + gap)
            barRect.set(x, thumbRect.centerY() - bh * 0.5f, x + bw, thumbRect.centerY() + bh * 0.5f)
            canvas.drawRoundRect(barRect, bw * 0.5f, bw * 0.5f, auraPaint)
        }

        // Right action icons (each gets a full 48dp hit slot)
        val iconSz = Metrics.dp(context, 18f)
        val closeCx = (w - hitSizePx * 0.5f).toInt()
        val cy = (h * 0.5f).toInt()
        closeIcon.setBounds(closeCx - iconSz / 2, cy - iconSz / 2, closeCx + iconSz / 2, cy + iconSz / 2)
        closeIcon.draw(canvas)

        if (showCut) {
            val cutCx = (w - hitSizePx * 1.5f).toInt()
            cutIcon.setBounds(cutCx - iconSz / 2, cy - iconSz / 2, cutCx + iconSz / 2, cy + iconSz / 2)
            cutIcon.draw(canvas)
        }

        val pauseCx = (w - hitSizePx * (if (showCut) 2.5f else 1.5f)).toInt()
        val pIcon = if (isPaused) playIcon else pauseIcon
        pIcon.setBounds(pauseCx - iconSz / 2, cy - iconSz / 2, pauseCx + iconSz / 2, cy + iconSz / 2)
        pIcon.draw(canvas)

        // Caster name + meta (pre-clipped off onDraw)
        val tx = thumbRect.right + Metrics.dpF(context, Metrics.SPACE_12)
        canvas.drawText(clippedName, tx, h * 0.5f - Metrics.dpF(context, 3.5f), titlePaint)
        canvas.drawText(metaLabel, tx, h * 0.5f + Metrics.dpF(context, 13.5f), metaPaint)
    }

    override fun onInitializeAccessibilityNodeInfo(info: android.view.accessibility.AccessibilityNodeInfo) {
        super.onInitializeAccessibilityNodeInfo(info)
        info.addAction(android.view.accessibility.AccessibilityNodeInfo.AccessibilityAction(pauseActionId, if (isPaused) "播放" else "暂停"))
        if (showCut) info.addAction(android.view.accessibility.AccessibilityNodeInfo.AccessibilityAction(cutActionId, "切镜"))
        info.addAction(android.view.accessibility.AccessibilityNodeInfo.AccessibilityAction(closeActionId, "关闭"))
    }

    override fun performAccessibilityAction(action: Int, arguments: android.os.Bundle?): Boolean = when (action) {
        pauseActionId -> { onTogglePause?.invoke(); true }
        cutActionId -> { onCutNext?.invoke(); true }
        closeActionId -> { onClose?.invoke(); true }
        else -> super.performAccessibilityAction(action, arguments)
    }

    override fun performClick(): Boolean {
        super.performClick()
        onExpand?.invoke()
        return true
    }

    @SuppressLint("ClickableViewAccessibility")
    override fun onTouchEvent(event: MotionEvent): Boolean {
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                downY = event.y
                return true
            }
            MotionEvent.ACTION_UP -> {
                val dy = event.y - downY
                if (dy < -Metrics.dpF(context, 18f)) {
                    Haptics.tick(this)
                    performClick()
                    return true
                }
                val x = event.x
                val pauseSlotLeft = width - hitSizePx * (if (showCut) 3f else 2f)
                when {
                    x >= width - hitSizePx -> {
                        Haptics.tick(this)
                        onClose?.invoke()
                    }
                    showCut && x >= width - hitSizePx * 2f -> {
                        Haptics.tick(this)
                        onCutNext?.invoke()
                    }
                    x >= pauseSlotLeft -> {
                        Haptics.tick(this)
                        onTogglePause?.invoke()
                    }
                    else -> {
                        Haptics.tick(this)
                        performClick()
                    }
                }
                return true
            }
        }
        return super.onTouchEvent(event)
    }

    private fun clipText(text: String, paint: Paint, maxW: Float): String {
        if (paint.measureText(text) <= maxW) return text
        var end = text.length
        val ellW = paint.measureText("…")
        while (end > 1 && paint.measureText(text, 0, end) + ellW > maxW) end--
        return text.substring(0, end) + "…"
    }
}
