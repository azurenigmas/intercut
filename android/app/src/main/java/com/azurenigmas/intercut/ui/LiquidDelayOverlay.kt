package com.azurenigmas.intercut.ui

import android.annotation.SuppressLint
import android.content.Context
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.Path
import android.graphics.RectF
import android.graphics.Typeface
import android.os.SystemClock
import android.view.MotionEvent
import android.view.View
import android.view.animation.AnimationUtils
import com.azurenigmas.intercut.design.ColorPalette
import com.azurenigmas.intercut.design.ColorTokens
import com.azurenigmas.intercut.design.Haptics
import com.azurenigmas.intercut.design.IconName
import com.azurenigmas.intercut.design.Metrics
import com.azurenigmas.intercut.design.Motion
import com.azurenigmas.intercut.design.MotionFrameLocker
import com.azurenigmas.intercut.design.StrokeIconDrawable
import com.azurenigmas.intercut.engine.DelayTier
import kotlin.math.max
import kotlin.math.min

/**
 * Liquid glass pill-to-menu morph overlay ported directly from Telegram's
 * SimpleActionBarMenuOverlay & GlassPillMenuHost.
 *
 * - Dual-axis analytic springs (width leads z=0.78 T=0.30s; height lags 20ms z=0.80 T=0.34s)
 * - Leading-edge velocity bulge while growing upward from the dock pill
 * - Smoothstep collapse + liquid wobble settle on dismiss
 * - Locks MotionFrameLocker during animation for zero 120Hz frame drops
 */
class LiquidDelayOverlay(context: Context) : View(context) {
    var onSelectTier: ((DelayTier) -> Unit)? = null
    var onAnchorVisibilityChanged: ((Boolean) -> Unit)? = null

    private val font = Paint.FontMetrics()
    private val tiers = arrayOf(DelayTier.DIRECT, DelayTier.LOW, DelayTier.BALANCED, DelayTier.SENTENCE)
    private val menuWidthPx = Metrics.dpF(context, 136f)
    private val rowHeightPx = Metrics.dpF(context, Metrics.MIN_TOUCH_TARGET_DP)
    private val menuPadVPx = Metrics.dpF(context, 6f)
    private val menuRadiusPx = Metrics.dpF(context, Metrics.RADIUS_MENU)
    private val bulgeScalePx = Metrics.dpF(context, 4.5f)
    private val risePx = Metrics.dpF(context, 8f)

    private var palette: ColorPalette = ColorTokens.Dark
    private var selectedTier: DelayTier = DelayTier.BALANCED
    private var hoveredIndex: Int = -1

    private val startRect = RectF()
    private val endRect = RectF()
    private val shapeRect = RectF()
    private val bulgedRect = RectF()
    private val rowRect = RectF()
    private val radii = FloatArray(8)
    private val clipPath = Path()

    private val dimPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val fillPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val strokePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = Metrics.dpF(context, 0.85f)
    }
    private val rowHoverPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val labelPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 15f)
        typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
        fontFeatureSettings = "tnum"
    }
    private val anchorTextPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 14f)
        typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
        textAlign = Paint.Align.CENTER
        fontFeatureSettings = "tnum"
    }
    private val checkIcon = StrokeIconDrawable(IconName.CHECK, ColorTokens.Dark.accent)

    private var opened = false
    private var animating = false
    private var animStartMs = 0L
    private var durationScale = 1f
    private var animFrom = 0f
    private var menuW = 0f
    private var menuH = 0f
    private var lastMenuH = 0f
    private var lastStepSec = 0f
    private var menuHVel = 0f
    private var wobble = 0f
    private var openedAtMs = 0L

    init {
        visibility = GONE
        // Sit strictly above FloatingStageDock (6dp) and GlassLinkBar (12dp).
        elevation = Metrics.dpF(context, 20f)
    }

    val isOpened: Boolean
        get() = opened

    fun applyPalette(newPalette: ColorPalette) {
        palette = newPalette
        invalidate()
    }

    fun openFrom(anchorInRoot: RectF, current: DelayTier) {
        selectedTier = current
        hoveredIndex = tiers.indexOf(current)
        startRect.set(anchorInRoot)

        val menuH = menuPadVPx * 2f + rowHeightPx * tiers.size
        val left = startRect.left.coerceAtLeast(Metrics.dpF(context, Metrics.SPACE_16))
        // Position menu cleanly above the floating dock so 60s is 100% unobstructed.
        val bottom = startRect.top - risePx
        val top = (bottom - menuH).coerceAtLeast(Metrics.dpF(context, 24f))
        endRect.set(left, top, left + menuWidthPx, top + menuH)

        visibility = VISIBLE
        bringToFront()
        opened = true
        openedAtMs = SystemClock.uptimeMillis()
        onAnchorVisibilityChanged?.invoke(false)
        beginAnimation()
    }

    fun close(animated: Boolean = true) {
        if (!opened && !animating) return
        if (opened) {
            opened = false
            if (animated && isAttachedToWindow) {
                beginAnimation()
                return
            }
        }
        finishClose()
    }

    private fun beginAnimation() {
        durationScale = Motion.durationScale(context)
        animFrom = max(menuW, menuH)
        lastMenuH = menuH
        lastStepSec = 0f
        animStartMs = 0L // Lock clock on the first actual draw frame (Telegram pattern)
        setAnimating(true)
        invalidate()
    }

    private fun setAnimating(active: Boolean) {
        if (animating == active) return
        animating = active
        if (active) MotionFrameLocker.acquire(this) else MotionFrameLocker.release(this)
    }

    override fun onDetachedFromWindow() {
        setAnimating(false)
        super.onDetachedFromWindow()
    }

    private fun finishClose() {
        setAnimating(false)
        opened = false
        menuW = 0f
        menuH = 0f
        wobble = 0f
        visibility = GONE
        onAnchorVisibilityChanged?.invoke(true)
    }

    private fun stepAnimation() {
        if (!animating) return
        val now = AnimationUtils.currentAnimationTimeMillis()
        if (animStartMs == 0L) animStartMs = now
        val scale = durationScale
        val t = if (scale <= 0f) 10f else (now - animStartMs) / 1000f / scale
        val f = animFrom

        if (opened) {
            wobble = 0f
            menuW = if (t > 0.7f) 1f else f + (1f - f) * Motion.springStep(t.toDouble(), 0.78, 0.30).toFloat()
            menuH = if (t > 0.7f) 1f else f + (1f - f) * Motion.springStep((t - 0.02f).toDouble(), 0.80, 0.34).toFloat()
            if (t > 0.7f) setAnimating(false)
        } else {
            val u = (t / 0.20f).coerceIn(0f, 1f)
            val uw = (t / 0.17f).coerceIn(0f, 1f)
            menuW = f * (1f - Motion.smoothstep(uw))
            menuH = f * (1f - Motion.smoothstep(u))
            val tw = t - 0.20f
            wobble = Motion.pillCloseWobble(tw, f)
            if (tw > 0.45f) {
                wobble = 0f
                post {
                    if (!opened && animating) finishClose()
                }
            }
        }

        val dt = if (lastStepSec == 0f) 0f else t - lastStepSec
        menuHVel = if (dt > 0.001f) (menuH - lastMenuH) / dt else 0f
        lastMenuH = menuH
        lastStepSec = max(t, 0.0001f)
    }

    override fun onDraw(canvas: Canvas) {
        stepAnimation()
        val pw = menuW
        val ph = menuH
        val dw = (endRect.width() - startRect.width()).coerceAtLeast(1f)
        val dh = (endRect.height() - startRect.height()).coerceAtLeast(1f)
        // Exact Telegram SimpleActionBarMenuOverlay weighted content progress.
        val m = ((dw * pw + dh * ph) / (dw + dh)).coerceIn(0f, 1f)

        shapeRect.set(
            Motion.lerp(startRect.left, endRect.left, pw),
            Motion.lerp(startRect.top, endRect.top, ph),
            Motion.lerp(startRect.right, endRect.right, pw),
            Motion.lerp(startRect.bottom, endRect.bottom, ph),
        )
        if (wobble != 0f) {
            val cx = shapeRect.centerX()
            val cy = shapeRect.centerY()
            val hw = shapeRect.width() * 0.5f * (1f + wobble * 0.5f)
            val hh = shapeRect.height() * 0.5f * (1f - wobble)
            shapeRect.set(cx - hw, cy - hh, cx + hw, cy + hh)
        }

        val baseRadius = min(
            min(shapeRect.width(), shapeRect.height()) * 0.5f,
            Motion.lerp(startRect.height() * 0.5f, menuRadiusPx, ph.coerceIn(0f, 1f)),
        )
        val bulge = 0.75f * bulgeScalePx * (menuHVel / 9f).coerceIn(0f, 1f)
        val topRadius = baseRadius + bulge
        radii[0] = topRadius; radii[1] = topRadius
        radii[2] = topRadius; radii[3] = topRadius
        radii[4] = baseRadius; radii[5] = baseRadius
        radii[6] = baseRadius; radii[7] = baseRadius
        bulgedRect.set(shapeRect.left, shapeRect.top - bulge, shapeRect.right, shapeRect.bottom)

        // Light scrim (10%/15% alpha, never heavy)
        dimPaint.color = palette.scrimMenu
        dimPaint.alpha = ((palette.scrimMenu ushr 24) * m).toInt()
        canvas.drawRect(0f, 0f, width.toFloat(), height.toFloat(), dimPaint)

        // 100% opaque elevated surface prevents underlying list text/avatars from bleeding through.
        clipPath.rewind()
        clipPath.addRoundRect(bulgedRect, radii, Path.Direction.CW)
        fillPaint.color = if (palette.isDark) palette.surfaceElevated else palette.surface
        fillPaint.alpha = 255
        fillPaint.setShadowLayer(
            Metrics.dpF(context, 20f) * m,
            0f,
            Metrics.dpF(context, 8f) * m,
            if (palette.isDark) ColorTokens.SHADOW_DARK else ColorTokens.SHADOW_LIGHT,
        )
        canvas.drawPath(clipPath, fillPaint)
        fillPaint.clearShadowLayer()
        strokePaint.color = palette.cardStroke
        canvas.drawPath(clipPath, strokePaint)

        canvas.save()
        canvas.clipPath(clipPath)

        // Anchor pill text fades out as glass grows
        if (m < 0.45f) {
            val a = 1f - (m / 0.45f)
            anchorTextPaint.color = palette.inkPrimary
            anchorTextPaint.alpha = (255 * a).toInt().coerceIn(0, 255)
            val fm = font.also { anchorTextPaint.getFontMetrics(it) }
            canvas.drawText(
                selectedTier.label,
                shapeRect.centerX(),
                shapeRect.centerY() - (fm.ascent + fm.descent) * 0.5f,
                anchorTextPaint,
            )
        }

        // Menu rows fade in once glass has visibly expanded
        if (m > 0.25f) {
            val contentAlpha = ((m - 0.25f) / 0.55f).coerceIn(0f, 1f)
            val padX = Metrics.dpF(context, 16f)
            val insetH = Metrics.dpF(context, 6f)
            val itemRadius = Metrics.dpF(context, 14f)
            val fm = font.also { labelPaint.getFontMetrics(it) }
            val checkSize = Metrics.dp(context, 17f)

            for (i in tiers.indices) {
                val tier = tiers[i]
                val top = endRect.top + menuPadVPx + i * rowHeightPx
                val bottom = top + rowHeightPx
                if (i == hoveredIndex) {
                    rowRect.set(endRect.left + insetH, top + 2f, endRect.right - insetH, bottom - 2f)
                    rowHoverPaint.color = palette.surfaceElevated
                    rowHoverPaint.alpha = (220 * contentAlpha).toInt()
                    canvas.drawRoundRect(rowRect, itemRadius, itemRadius, rowHoverPaint)
                }
                val isSelected = tier == selectedTier
                labelPaint.color = if (isSelected) palette.accent else palette.inkPrimary
                labelPaint.alpha = (255 * contentAlpha).toInt()
                val cy = (top + bottom) * 0.5f
                canvas.drawText(tier.label, endRect.left + padX, cy - (fm.ascent + fm.descent) * 0.5f, labelPaint)

                if (isSelected) {
                    val right = (endRect.right - padX).toInt()
                    val cTop = (cy - checkSize * 0.5f).toInt()
                    checkIcon.setColor(palette.accent)
                    checkIcon.alpha = (255 * contentAlpha).toInt()
                    checkIcon.setBounds(right - checkSize, cTop, right, cTop + checkSize)
                    checkIcon.draw(canvas)
                }
            }
        }
        canvas.restore()

        if (animating) {
            postInvalidateOnAnimation()
        }
    }

    @SuppressLint("ClickableViewAccessibility")
    override fun onTouchEvent(event: MotionEvent): Boolean {
        if (!opened) return false
        val x = event.x
        val y = event.y
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                val repeatedTap = SystemClock.uptimeMillis() - openedAtMs < Motion.DURATION_REPEATED_TAP_MS && startRect.contains(x, y)
                if (repeatedTap || !endRect.contains(x, y)) {
                    close(true)
                    return true
                }
                updateHovered(y)
                return true
            }
            MotionEvent.ACTION_MOVE -> {
                if (endRect.contains(x, y)) updateHovered(y) else hoveredIndex = -1
                invalidate()
                return true
            }
            MotionEvent.ACTION_UP -> {
                if (hoveredIndex in tiers.indices && endRect.contains(x, y)) {
                    val chosen = tiers[hoveredIndex]
                    selectedTier = chosen
                    Haptics.tick(this)
                    onSelectTier?.invoke(chosen)
                }
                close(true)
                return true
            }
            MotionEvent.ACTION_CANCEL -> {
                close(true)
                return true
            }
        }
        return true
    }

    private fun updateHovered(y: Float) {
        val idx = ((y - endRect.top - menuPadVPx) / rowHeightPx).toInt()
        val next = if (idx in tiers.indices) idx else -1
        if (next != hoveredIndex) {
            hoveredIndex = next
            if (next >= 0) Haptics.tick(this)
            invalidate()
        }
    }
}
