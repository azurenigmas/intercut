package com.azurenigmas.intercut.ui

import android.annotation.SuppressLint
import android.content.Context
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.RectF
import android.graphics.Typeface
import android.os.SystemClock
import android.view.MotionEvent
import android.view.VelocityTracker
import android.view.View
import android.view.ViewConfiguration
import androidx.annotation.ColorInt
import androidx.dynamicanimation.animation.FloatValueHolder
import androidx.dynamicanimation.animation.SpringAnimation
import com.azurenigmas.intercut.design.AnimatedColor
import com.azurenigmas.intercut.design.AnimatedFloat
import com.azurenigmas.intercut.design.ColorPalette
import com.azurenigmas.intercut.design.ColorTokens
import com.azurenigmas.intercut.design.Haptics
import com.azurenigmas.intercut.design.IconName
import com.azurenigmas.intercut.design.Metrics
import com.azurenigmas.intercut.design.Motion
import com.azurenigmas.intercut.design.MotionFrameLocker
import com.azurenigmas.intercut.design.OKLCH
import com.azurenigmas.intercut.design.Sfx
import com.azurenigmas.intercut.design.PlatformBadgePainter
import com.azurenigmas.intercut.design.StrokeIconDrawable
import com.azurenigmas.intercut.engine.CasterSource
import com.azurenigmas.intercut.engine.PreferenceWeight
import com.azurenigmas.intercut.engine.RoomVerification
import kotlin.math.abs
import kotlin.math.sin

/**
 * Single-handed caster console card (64dp height, 18dp radius).
 * Pure Canvas rendering (zero child View nesting overhead, zero onDraw allocations):
 * - OKLCH active aura border & soft ambient fill
 * - Subtle 3-bar reactive voice meter when speaking / on-air
 * - Built-in 3-segment tactile weight selector (低/中/高) with ControlSnap spring thumb
 * - 260ms long-press circular charge ring to lock (Pin) single caster
 * - Left-swipe with 3:1 axis lock to remove from current stage
 */
class CasterConsoleRow(context: Context) : View(context) {
    var onWeightChanged: ((CasterSource, PreferenceWeight) -> Unit)? = null
    var onTogglePin: ((CasterSource) -> Unit)? = null
    var onTapCutTo: ((CasterSource) -> Unit)? = null
    var onSwipeRemove: ((CasterSource) -> Unit)? = null

    private val rowHeightPx = Metrics.dpF(context, 68f)
    private val cardRadiusPx = Metrics.dpF(context, Metrics.RADIUS_CARD)
    private val padHPx = Metrics.dpF(context, 14f)
    private val avatarSizePx = Metrics.dpF(context, 40f)
    private val avatarRadiusPx = Metrics.dpF(context, 13f)
    private val hairlineStrokePx = Metrics.dpF(context, 0.75f)
    private val ringStrokePx = Metrics.dpF(context, 2.0f)

    // Right 3-segment weight pill dimensions
    private val segWidthPx = Metrics.dpF(context, 96f)
    private val segHeightPx = Metrics.dpF(context, 32f)
    private val segPadPx = Metrics.dpF(context, 3f)
    private val segOuterRadiusPx = Metrics.dpF(context, Metrics.RADIUS_TRACK)
    private val segInnerRadiusPx = Metrics.dpF(context, Metrics.innerRadiusDp(Metrics.RADIUS_TRACK, 3f))
    private val touchSlop = ViewConfiguration.get(context).scaledTouchSlop

    private var palette: ColorPalette = ColorTokens.Dark
    private var source: CasterSource? = null
    private var slotIndex: Int = 0
    private var isActive: Boolean = false
    private var showWeightControl: Boolean = true

    // Allocation-free draw-driven interpolators (ThemeFade uses EaseInOutCubic per spec §3.4)
    private val activeProgress = AnimatedFloat(this, 0f, Motion.DURATION_AURA_BLEND_MS)
    private val cardBgColor = AnimatedColor(this, ColorTokens.Dark.surface, Motion.DURATION_THEME_CROSSFADE_MS, Motion.EaseInOutCubic)
    private val segTrackColor = AnimatedColor(this, ColorTokens.Dark.surfaceTrack, Motion.DURATION_THEME_CROSSFADE_MS, Motion.EaseInOutCubic)
    private val segThumbColor = AnimatedColor(this, ColorTokens.Dark.surface, Motion.DURATION_THEME_CROSSFADE_MS, Motion.EaseInOutCubic)
    private val auraColorAnim = AnimatedColor(this, ColorTokens.Dark.accent, Motion.DURATION_AURA_BLEND_MS)
    private val titleColorAnim = AnimatedColor(this, ColorTokens.Dark.inkPrimary, Motion.DURATION_THEME_CROSSFADE_MS, Motion.EaseInOutCubic)
    private val metaColorAnim = AnimatedColor(this, ColorTokens.Dark.inkSecondary, Motion.DURATION_THEME_CROSSFADE_MS, Motion.EaseInOutCubic)
    private val flingThresholdPx = Motion.flingThresholdPx(context, 1000f)
    private val removeActionId = View.generateViewId()
    private var cachedName = ""
    private var cachedStatus = ""
    private var cachedTextKey = ""
    private var cachedAvailTextW = -1f

    // Physical spring for weight thumb (0f = LESS, 1f = DEFAULT, 2f = MORE)
    private var weightThumbPos = 1f
    private val weightSpring = SpringAnimation(FloatValueHolder(1f)).apply {
        spring = Motion.ControlSnap.createForce(1f)
        minimumVisibleChange = 0.004f
        addUpdateListener { _, value, _ ->
            weightThumbPos = value
            invalidate()
        }
    }

    // Physical spring for horizontal swipe-to-remove
    private var swipeOffsetX = 0f
    private val swipeSpring = SpringAnimation(FloatValueHolder(0f)).apply {
        spring = Motion.SheetSettle.createForce(0f)
        minimumVisibleChange = 0.5f
        addUpdateListener { _, value, _ ->
            swipeOffsetX = value
            invalidate()
        }
    }

    // Reusable paints & rects (zero allocations in onDraw)
    private val bgPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val auraFillPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val cardBorderPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = hairlineStrokePx
    }
    private val indicatorPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val thumbPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val removeBgPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val avatarPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val ringPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeCap = Paint.Cap.ROUND
        strokeWidth = ringStrokePx
    }
    private val titlePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 15f)
        typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
    }
    private val metaPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 12f)
        typeface = Typeface.create("sans-serif", Typeface.NORMAL)
        fontFeatureSettings = "tnum"
    }
    private val avatarTextPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 14f)
        typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
        textAlign = Paint.Align.CENTER
    }
    private val segTextPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 11.5f)
        typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
        textAlign = Paint.Align.CENTER
    }
    private val removeTextPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 13f)
        typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
        textAlign = Paint.Align.RIGHT
        color = ColorTokens.WHITE
    }
    private val meterPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }

    private val lockIcon = StrokeIconDrawable(IconName.LOCK, ColorTokens.Dark.inkPrimary)

    private val cardRect = RectF()
    private val segRect = RectF()
    private val thumbRect = RectF()
    private val avatarRect = RectF()
    private val ringRect = RectF()
    private val barRect = RectF()
    private val indicatorRect = RectF()

    // Touch state
    private var downX = 0f
    private var downY = 0f
    private var activeTouchMode = TouchMode.NONE
    private var longPressStartMs = 0L
    private var longPressTriggered = false
    private var velocityTracker: VelocityTracker? = null
    private val longPressCheck = Runnable {
        val src = source ?: return@Runnable
        if (activeTouchMode == TouchMode.CARD_HOLD && !longPressTriggered) {
            longPressTriggered = true
            Haptics.confirm(this)
            onTogglePin?.invoke(src)
            invalidate()
        }
    }

    private enum class TouchMode {
        NONE,
        WEIGHT_DRAG,
        CARD_HOLD,
        SWIPE_REMOVE,
    }

    private val metricsCache = Paint.FontMetrics()
    private var monogram = ""
    private var boundStatus = ""
    private val segLabels = arrayOf("低", "中", "高")
    private val meterPhaseStart = SystemClock.elapsedRealtime()

    fun bind(
        caster: CasterSource,
        slot: Int,
        active: Boolean,
        playbackStatus: String?,
        canAdjustWeight: Boolean,
        currentPalette: ColorPalette,
        animate: Boolean = true,
    ) {
        val changedCaster = source?.id != caster.id
        source = caster
        if (changedCaster) monogram = caster.name.take(1)
        isClickable = true
        isLongClickable = true
        boundStatus = playbackStatus ?: statusText(caster, active)
        contentDescription = "${caster.name} ${PlatformLabels.shortName(caster.platform)} $boundStatus"
        slotIndex = slot
        isActive = active
        showWeightControl = canAdjustWeight && !caster.isOfficial
        palette = currentPalette

        val instant = !animate || changedCaster
        activeProgress.set(active, instant)
        cardBgColor.set(palette.surface, instant)
        segTrackColor.set(palette.surfaceTrack, instant)
        segThumbColor.set(segThumbColorFor(palette), instant)
        auraColorAnim.set(palette.auraFor(slot), instant)
        titleColorAnim.set(palette.inkPrimary, instant)
        metaColorAnim.set(palette.inkSecondary, instant)

        val targetWeightIdx = weightIndex(caster.preference).toFloat()
        if (instant) {
            weightSpring.cancel()
            weightThumbPos = targetWeightIdx
        } else if (activeTouchMode != TouchMode.WEIGHT_DRAG && weightThumbPos != targetWeightIdx) {
            weightSpring.setStartValue(weightThumbPos)
            weightSpring.animateToFinalPosition(targetWeightIdx)
        }
        if (changedCaster) {
            swipeSpring.cancel()
            swipeOffsetX = 0f
        }
        invalidate()
    }

    fun applyPalette(newPalette: ColorPalette) {
        palette = newPalette
        cardBgColor.set(newPalette.surface)
        segTrackColor.set(newPalette.surfaceTrack)
        // Keep the slider thumb's dark lift identical to a fresh bind after a theme switch.
        segThumbColor.set(segThumbColorFor(newPalette))
        auraColorAnim.set(newPalette.auraFor(slotIndex))
        titleColorAnim.set(newPalette.inkPrimary)
        metaColorAnim.set(newPalette.inkSecondary)
        invalidate()
    }

    private fun segThumbColorFor(p: ColorPalette): Int =
        if (p.isDark) androidx.core.graphics.ColorUtils.blendARGB(p.surfaceElevated, p.inkPrimary, 0.10f)
        else p.surface

    override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
        val w = MeasureSpec.getSize(widthMeasureSpec)
        setMeasuredDimension(w, rowHeightPx.toInt())
    }

    override fun onDraw(canvas: Canvas) {
        val caster = source ?: return
        val w = width.toFloat()
        val h = height.toFloat()
        if (w <= 0f || h <= 0f) return

        val aura = auraColorAnim.get()
        val activeF = activeProgress.get()

        // Swipe-to-remove red reveal underneath card
        if (swipeOffsetX < -1f) {
            removeBgPaint.color = palette.danger
            cardRect.set(0f, 0f, w, h)
            canvas.drawRoundRect(cardRect, cardRadiusPx, cardRadiusPx, removeBgPaint)
            val fm = metricsCache.also { removeTextPaint.getFontMetrics(it) }
            val textY = h * 0.5f - (fm.ascent + fm.descent) * 0.5f
            val alpha = ((-swipeOffsetX) / Metrics.dpF(context, 72f)).coerceIn(0f, 1f)
            removeTextPaint.alpha = (255 * alpha).toInt()
            canvas.drawText("移出", w - Metrics.dpF(context, 18f), textY, removeTextPaint)
        }

        canvas.save()
        canvas.translate(swipeOffsetX, 0f)

        // Base surface card with restrained elevation feel and crisp hairline border
        cardRect.set(0f, 0f, w, h)
        bgPaint.color = cardBgColor.get()
        canvas.drawRoundRect(cardRect, cardRadiusPx, cardRadiusPx, bgPaint)

        // Subtle OKLCH ambient tint wash when active (4.5% Light / 8% Dark, never garish)
        if (activeF > 0.005f) {
            auraFillPaint.color = OKLCH.withAlpha(aura, palette.speakerAuraFillAlpha * activeF)
            canvas.drawRoundRect(cardRect, cardRadiusPx, cardRadiusPx, auraFillPaint)
        }

        // Always draw a razor-thin 0.75dp hairline rim (no ugly thick blue focus box)
        val inset = hairlineStrokePx * 0.5f
        cardRect.set(inset, inset, w - inset, h - inset)
        cardBorderPaint.color = if (activeF > 0.05f) {
            androidx.core.graphics.ColorUtils.blendARGB(
                palette.cardStroke,
                OKLCH.withAlpha(aura, if (palette.isDark) 0.42f else 0.28f),
                activeF,
            )
        } else {
            palette.cardStroke
        }
        canvas.drawRoundRect(cardRect, cardRadiusPx - inset, cardRadiusPx - inset, cardBorderPaint)

        // Left luminous vertical indicator pill (3dp x 24dp) flush near card edge (zero avatar shift)
        if (activeF > 0.02f) {
            val indW = Metrics.dpF(context, 3f)
            val indH = Metrics.dpF(context, 24f) * activeF
            val indX = Metrics.dpF(context, 3.5f)
            val indY = (h - indH) * 0.5f
            indicatorRect.set(indX, indY, indX + indW, indY + indH)
            indicatorPaint.color = OKLCH.withAlpha(aura, activeF)
            canvas.drawRoundRect(indicatorRect, indW * 0.5f, indW * 0.5f, indicatorPaint)
        }

        // Squircle avatar (40dp, 13dp radius) — exact same x-gutter as LobbyCasterRow
        val avLeft = padHPx
        val avTop = (h - avatarSizePx) * 0.5f
        val avCx = avLeft + avatarSizePx * 0.5f
        val avCy = h * 0.5f
        avatarRect.set(avLeft, avTop, avLeft + avatarSizePx, avTop + avatarSizePx)
        avatarPaint.color = OKLCH.withAlpha(aura, if (palette.isDark) 0.20f else 0.13f)
        canvas.drawRoundRect(avatarRect, avatarRadiusPx, avatarRadiusPx, avatarPaint)

        avatarTextPaint.color = aura
        val avFm = metricsCache.also { avatarTextPaint.getFontMetrics(it) }
        canvas.drawText(monogram, avCx, avCy - (avFm.ascent + avFm.descent) * 0.5f, avatarTextPaint)

        // Long-press 260ms lock charge ring OR pinned subtle squircle halo (drawn beneath platform badge cutout)
        val avHalf = avatarSizePx * 0.5f
        if (activeTouchMode == TouchMode.CARD_HOLD && longPressStartMs > 0L && !longPressTriggered) {
            val holdProgress = ((SystemClock.elapsedRealtime() - longPressStartMs).toFloat() / Motion.DURATION_LONG_PRESS_LOCK_MS.toFloat()).coerceIn(0f, 1f)
            ringRect.set(
                avCx - avHalf - ringStrokePx,
                avCy - avHalf - ringStrokePx,
                avCx + avHalf + ringStrokePx,
                avCy + avHalf + ringStrokePx,
            )
            ringPaint.color = aura
            canvas.drawArc(ringRect, -90f, 360f * holdProgress, false, ringPaint)
            invalidate()
        } else if (caster.isPinned) {
            ringRect.set(
                avLeft - ringStrokePx * 0.5f,
                avTop - ringStrokePx * 0.5f,
                avLeft + avatarSizePx + ringStrokePx * 0.5f,
                avTop + avatarSizePx + ringStrokePx * 0.5f,
            )
            ringPaint.color = aura
            canvas.drawRoundRect(ringRect, avatarRadiusPx + 1f, avatarRadiusPx + 1f, ringPaint)
        }

        // Authentic platform emblem pinned to avatar bottom-right corner (cutout cleanly clears ring)
        PlatformBadgePainter.drawBadge(
            canvas = canvas,
            cx = avLeft + avatarSizePx - Metrics.dpF(context, 2f),
            cy = avTop + avatarSizePx - Metrics.dpF(context, 2f),
            radius = Metrics.dpF(context, 7.2f),
            platform = caster.platform,
            cutoutColor = cardBgColor.get(),
        )

        // Right 3-segment weight control
        val rightEdge = w - padHPx
        val contentRight = if (showWeightControl) {
            val segLeft = rightEdge - segWidthPx
            val segTop = (h - segHeightPx) * 0.5f
            segRect.set(segLeft, segTop, rightEdge, segTop + segHeightPx)
            drawWeightControl(canvas, aura)
            segLeft - Metrics.dpF(context, 10f)
        } else {
            rightEdge - Metrics.dpF(context, 8f)
        }

        // Text block: Caster name + compact meta status (ellipsized off steady-state onDraw)
        val textX = avLeft + avatarSizePx + Metrics.dpF(context, 12f)
        val availTextW = (contentRight - textX).coerceAtLeast(Metrics.dpF(context, 48f))
        val textKey = "${caster.name}|${caster.isPinned}|$boundStatus"
        if (textKey != cachedTextKey || availTextW != cachedAvailTextW) {
            cachedTextKey = textKey
            cachedAvailTextW = availTextW
            cachedName = ellipsizeText(caster.name, titlePaint, availTextW - if (caster.isPinned) Metrics.dpF(context, 20f) else 0f)
            cachedStatus = ellipsizeText(boundStatus, metaPaint, availTextW)
        }

        titlePaint.color = titleColorAnim.get()
        val titleY = h * 0.5f - Metrics.dpF(context, 4f)
        canvas.drawText(cachedName, textX, titleY, titlePaint)

        // Lock icon right next to pinned caster name
        if (caster.isPinned) {
            val iconSize = Metrics.dp(context, 14f)
            val iconLeft = (textX + titlePaint.measureText(cachedName) + Metrics.dpF(context, 5f)).toInt()
            val iconTop = (titleY - iconSize + Metrics.dpF(context, 2f)).toInt()
            lockIcon.setColor(aura)
            lockIcon.setBounds(iconLeft, iconTop, iconLeft + iconSize, iconTop + iconSize)
            lockIcon.draw(canvas)
        }

        val metaText = boundStatus
        metaPaint.color = when {
            boundStatus == "非比赛" -> palette.warning
            boundStatus == "缓冲中" || boundStatus == "核验中" -> if (isActive) palette.warning else metaColorAnim.get()
            isActive -> aura
            else -> metaColorAnim.get()
        }
        val metaY = h * 0.5f + Metrics.dpF(context, 14f)
        canvas.drawText(cachedStatus, textX, metaY, metaPaint)

        // Subtle 3-bar reactive meter next to active status
        if (caster.isSpeaking) {
            val meterX = textX + metaPaint.measureText(metaText) + Metrics.dpF(context, 7f)
            if (meterX + Metrics.dpF(context, 14f) < contentRight) {
                drawVoiceMeter(canvas, meterX, metaY - Metrics.dpF(context, 4f), aura, isActive)
                postInvalidateOnAnimation()
            }
        }

        canvas.restore()
    }

    private fun drawWeightControl(canvas: Canvas, @ColorInt aura: Int) {
        bgPaint.color = segTrackColor.get()
        canvas.drawRoundRect(segRect, segOuterRadiusPx, segOuterRadiusPx, bgPaint)

        val cellW = (segRect.width() - segPadPx * 2f) / 3f
        val clamped = weightThumbPos.coerceIn(0f, 2f)
        val thumbLeft = segRect.left + segPadPx + clamped * cellW
        thumbRect.set(
            thumbLeft,
            segRect.top + segPadPx,
            thumbLeft + cellW,
            segRect.bottom - segPadPx,
        )
        thumbPaint.color = segThumbColor.get()
        if (!palette.isDark) {
            thumbPaint.setShadowLayer(Metrics.dpF(context, 3f), 0f, Metrics.dpF(context, 1f), ColorTokens.SHADOW_SOFT)
        } else {
            thumbPaint.clearShadowLayer()
        }
        canvas.drawRoundRect(thumbRect, segInnerRadiusPx, segInnerRadiusPx, thumbPaint)
        thumbPaint.clearShadowLayer()

        val fm = metricsCache.also { segTextPaint.getFontMetrics(it) }
        val textY = segRect.centerY() - (fm.ascent + fm.descent) * 0.5f
        val activeIdx = (clamped + 0.5f).toInt().coerceIn(0, 2)
        for (i in 0..2) {
            val cx = segRect.left + segPadPx + cellW * (i + 0.5f)
            segTextPaint.color = if (i == activeIdx) {
                if (isActive) aura else palette.inkPrimary
            } else {
                palette.inkSecondary
            }
            canvas.drawText(segLabels[i], cx, textY, segTextPaint)
        }
    }

    private fun drawVoiceMeter(canvas: Canvas, x: Float, centerY: Float, @ColorInt color: Int, active: Boolean) {
        val elapsed = (SystemClock.elapsedRealtime() - meterPhaseStart) * 0.0085
        val barW = Metrics.dpF(context, 2f)
        val gap = Metrics.dpF(context, 2f)
        val maxH = Metrics.dpF(context, if (active) 9f else 6f)
        meterPaint.color = color
        meterPaint.alpha = if (active) 220 else 135
        for (i in 0..2) {
            val wave = 0.35f + 0.65f * abs(sin(elapsed + i * 1.35 + slotIndex * 0.7)).toFloat()
            val bh = maxH * wave
            val bx = x + i * (barW + gap)
            barRect.set(bx, centerY - bh * 0.5f, bx + barW, centerY + bh * 0.5f)
            canvas.drawRoundRect(barRect, barW * 0.5f, barW * 0.5f, meterPaint)
        }
    }

    override fun onDetachedFromWindow() {
        removeCallbacks(longPressCheck)
        swipeSpring.cancel()
        weightSpring.cancel()
        MotionFrameLocker.release(this)
        super.onDetachedFromWindow()
    }

    override fun onInitializeAccessibilityNodeInfo(info: android.view.accessibility.AccessibilityNodeInfo) {
        super.onInitializeAccessibilityNodeInfo(info)
        info.addAction(android.view.accessibility.AccessibilityNodeInfo.AccessibilityAction(removeActionId, "移出本场"))
    }

    override fun performAccessibilityAction(action: Int, arguments: android.os.Bundle?): Boolean {
        if (action == removeActionId) {
            source?.let { onSwipeRemove?.invoke(it) }
            return true
        }
        return super.performAccessibilityAction(action, arguments)
    }

    @SuppressLint("ClickableViewAccessibility")
    override fun performClick(): Boolean {
        val caster = source ?: return false
        super.performClick()
        if (caster.isPinned) onTogglePin?.invoke(caster) else onTapCutTo?.invoke(caster)
        return true
    }

    override fun performLongClick(): Boolean {
        val caster = source ?: return false
        onTogglePin?.invoke(caster)
        return true
    }

    override fun onTouchEvent(event: MotionEvent): Boolean {
        val caster = source ?: return false
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                downX = event.x
                downY = event.y
                longPressTriggered = false
                swipeSpring.cancel()
                velocityTracker?.recycle()
                velocityTracker = VelocityTracker.obtain().apply { addMovement(event) }

                if (showWeightControl && isInWeightZone(event.x, event.y)) {
                    activeTouchMode = TouchMode.WEIGHT_DRAG
                    parent?.requestDisallowInterceptTouchEvent(true)
                    updateWeightFromX(event.x, caster)
                    return true
                }
                activeTouchMode = TouchMode.CARD_HOLD
                longPressStartMs = SystemClock.elapsedRealtime()
                postDelayed(longPressCheck, Motion.DURATION_LONG_PRESS_LOCK_MS)
                invalidate()
                return true
            }

            MotionEvent.ACTION_MOVE -> {
                velocityTracker?.addMovement(event)
                val dx = event.x - downX
                val dy = event.y - downY
                when (activeTouchMode) {
                    TouchMode.WEIGHT_DRAG -> {
                        updateWeightFromX(event.x, caster)
                        return true
                    }
                    TouchMode.CARD_HOLD -> {
                        if (abs(dx) > touchSlop || abs(dy) > touchSlop) {
                            removeCallbacks(longPressCheck)
                            longPressStartMs = 0L
                            // 3:1 axis lock: enter horizontal swipe-to-remove only on clear leftward drag
                            if (dx < -touchSlop && abs(dx) > abs(dy) * 3f) {
                                activeTouchMode = TouchMode.SWIPE_REMOVE
                                parent?.requestDisallowInterceptTouchEvent(true)
                                MotionFrameLocker.acquire(this)
                            } else if (abs(dy) > touchSlop) {
                                activeTouchMode = TouchMode.NONE
                                invalidate()
                                return false
                            }
                        }
                        return true
                    }
                    TouchMode.SWIPE_REMOVE -> {
                        swipeOffsetX = dx.coerceIn(-width * 0.55f, 0f)
                        invalidate()
                        return true
                    }
                    TouchMode.NONE -> return false
                }
            }

            MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> {
                removeCallbacks(longPressCheck)
                val cancelled = event.actionMasked == MotionEvent.ACTION_CANCEL
                val mode = activeTouchMode
                activeTouchMode = TouchMode.NONE
                longPressStartMs = 0L

                val vx = velocityTracker?.let {
                    it.computeCurrentVelocity(1000)
                    it.xVelocity
                } ?: 0f
                velocityTracker?.recycle()
                velocityTracker = null

                when (mode) {
                    TouchMode.WEIGHT_DRAG -> {
                        val snapIdx = if (cancelled) {
                            (weightThumbPos + 0.5f).toInt().coerceIn(0, 2)
                        } else {
                            weightIndex(source?.preference ?: caster.preference)
                        }
                        weightSpring.setStartValue(weightThumbPos)
                        weightSpring.animateToFinalPosition(snapIdx.toFloat())
                    }
                    TouchMode.CARD_HOLD -> {
                        if (!cancelled && !longPressTriggered) {
                            if (caster.isPinned) {
                                Haptics.tick(this)
                                onTogglePin?.invoke(caster)
                            } else {
                                Haptics.tick(this)
                                onTapCutTo?.invoke(caster)
                            }
                        }
                    }
                    TouchMode.SWIPE_REMOVE -> {
                        MotionFrameLocker.release(this)
                        val shouldRemove = !cancelled && (abs(swipeOffsetX) > width * 0.30f || vx < -flingThresholdPx)
                        if (shouldRemove) {
                            Haptics.tick(this)
                            swipeOffsetX = 0f
                            onSwipeRemove?.invoke(caster)
                        } else {
                            swipeSpring.setStartValue(swipeOffsetX)
                            swipeSpring.setStartVelocity(vx)
                            swipeSpring.animateToFinalPosition(0f)
                        }
                    }
                    TouchMode.NONE -> Unit
                }
                invalidate()
                return true
            }
        }
        return super.onTouchEvent(event)
    }

    private fun isInWeightZone(x: Float, y: Float): Boolean {
        val pad = Metrics.dpF(context, 8f)
        return x >= segRect.left - pad && x <= segRect.right + pad && y >= 0f && y <= height
    }

    private fun updateWeightFromX(x: Float, caster: CasterSource) {
        val rel = ((x - segRect.left) / segRect.width()).coerceIn(0f, 0.999f)
        val idx = (rel * 3f).toInt().coerceIn(0, 2)
        val next = indexToWeight(idx)
        weightSpring.setStartValue(weightThumbPos)
        weightSpring.animateToFinalPosition(idx.toFloat())
        if (next != caster.preference) {
            Haptics.tick(this)
            Sfx.tick()
            source = caster.copy(preference = next)
            onWeightChanged?.invoke(caster, next)
        }
    }

    private fun statusText(caster: CasterSource, active: Boolean): String = when {
        active && !caster.isOfficial && caster.verification == RoomVerification.NON_MATCH -> "非比赛"
        active && caster.verification == RoomVerification.MATCH_COSTREAM && !caster.isOfficial -> "比赛二路"
        caster.isPinned -> "锁定"
        active -> "在播"
        caster.isSpeaking -> "发言"
        else -> "待机"
    }

    private fun ellipsizeText(text: String, paint: Paint, maxWidth: Float): String {
        if (paint.measureText(text) <= maxWidth) return text
        val ellipsis = "…"
        val ellW = paint.measureText(ellipsis)
        var end = text.length
        while (end > 1 && paint.measureText(text, 0, end) + ellW > maxWidth) {
            end--
        }
        return text.substring(0, end) + ellipsis
    }

    private fun weightIndex(w: PreferenceWeight): Int = when (w) {
        PreferenceWeight.LESS -> 0
        PreferenceWeight.DEFAULT -> 1
        PreferenceWeight.MORE -> 2
    }

    private fun indexToWeight(i: Int): PreferenceWeight = when (i) {
        0 -> PreferenceWeight.LESS
        2 -> PreferenceWeight.MORE
        else -> PreferenceWeight.DEFAULT
    }
}
