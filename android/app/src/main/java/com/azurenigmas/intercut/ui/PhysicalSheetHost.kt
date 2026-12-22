package com.azurenigmas.intercut.ui

import android.annotation.SuppressLint
import android.content.Context
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.RectF
import android.view.MotionEvent
import android.view.VelocityTracker
import android.view.View
import android.view.ViewConfiguration
import android.widget.FrameLayout
import androidx.dynamicanimation.animation.DynamicAnimation
import androidx.dynamicanimation.animation.FloatValueHolder
import androidx.dynamicanimation.animation.SpringAnimation
import com.azurenigmas.intercut.design.ColorPalette
import com.azurenigmas.intercut.design.ColorTokens
import com.azurenigmas.intercut.design.Haptics
import com.azurenigmas.intercut.design.Metrics
import com.azurenigmas.intercut.design.Motion
import com.azurenigmas.intercut.design.MotionFrameLocker
import kotlin.math.abs

/**
 * Physical bottom sheet host modeled on Telegram's BottomSheet.java:
 * - 24dp top corners + 36x4dp top grabber
 * - Light 20%/30% scrim (never heavy)
 * - 400ms EASE_OUT_QUINT open, velocity-inherited SheetSettle spring detents
 * - 3:1 vertical axis lock + seamless nested scroll handoff with inner RecyclerView
 * - Locks MotionFrameLocker during motion for 120Hz smoothness
 */
open class PhysicalSheetHost(
    context: Context,
    private val halfRatio: Float = 0.58f,
    private val fullRatio: Float = 0.92f,
    private val twoDetents: Boolean = true,
) : FrameLayout(context) {

    var onDismissed: (() -> Unit)? = null

    protected val sheetContainer = SheetSurfaceLayout(context)
    private val touchSlop = ViewConfiguration.get(context).scaledTouchSlop
    private val grabberWidthPx = Metrics.dpF(context, 36f)
    private val grabberHeightPx = Metrics.dpF(context, 4f)
    private val grabberTopPx = Metrics.dpF(context, 10f)
    private val cornerRadiusPx = Metrics.dpF(context, Metrics.RADIUS_SHEET)

    private val scrimPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private var palette: ColorPalette = ColorTokens.Dark
    private var bottomInsetPx = 0

    // sheetTopY: 0 = full height top, parentHeight = fully hidden
    private var sheetTopY = 0f
    private var opened = false
    private var dragging = false
    private var tracking = false
    private var downX = 0f
    private var downY = 0f
    private var startSheetTopY = 0f
    private var velocityTracker: VelocityTracker? = null
    private var lastDetentIndex = 0
    private var openAnimator: android.animation.ValueAnimator? = null
    private val flingThresholdPx = Motion.flingThresholdPx(context, 1000f)

    private val spring = SpringAnimation(FloatValueHolder(0f)).apply {
        spring = Motion.SheetSettle.createForce(0f)
        minimumVisibleChange = 0.5f
        addUpdateListener { _, value, _ ->
            sheetTopY = value
            applySheetPosition()
        }
        addEndListener { _, canceled, value, _ ->
            if (!dragging) sheetContainer.setLayerType(LAYER_TYPE_NONE, null)
            MotionFrameLocker.release(this@PhysicalSheetHost)
            if (!canceled && !opened && value >= height - 2f) {
                visibility = GONE
                onDismissed?.invoke()
            }
        }
    }

    init {
        setWillNotDraw(false)
        visibility = GONE
        elevation = Metrics.dpF(context, 24f)
        addView(sheetContainer, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
    }

    val isOpened: Boolean
        get() = opened

    open fun applyPalette(newPalette: ColorPalette) {
        palette = newPalette
        sheetContainer.applyPalette(newPalette)
        invalidate()
    }

    fun setBottomInset(insetPx: Int) {
        bottomInsetPx = insetPx
        sheetContainer.setPadding(0, Metrics.dp(context, 22f), 0, bottomInsetPx)
    }

    open fun canContentScrollUp(): Boolean = false

    fun open() {
        if (opened) return
        opened = true
        visibility = VISIBLE
        bringToFront()
        post {
            val h = height.toFloat()
            if (!opened || h <= 0f) return@post
            if (!spring.isRunning && openAnimator?.isRunning != true) sheetTopY = h
            applySheetPosition()
            val target = halfTopY(h)
            lastDetentIndex = 0
            animateSheetOpen(target)
        }
    }

    private fun cancelAnimations() {
        openAnimator?.cancel()
        openAnimator = null
        spring.cancel()
    }

    private fun endDrag() {
        if (dragging) MotionFrameLocker.release(this)
        dragging = false
        tracking = false
        velocityTracker?.recycle()
        velocityTracker = null
    }

    open fun dismiss() {
        if (!opened) return
        opened = false
        endDrag()
        val h = height.toFloat()
        if (h <= 0f) {
            visibility = GONE
            onDismissed?.invoke()
            return
        }
        animateSheetTo(h, 0f)
    }

    private fun halfTopY(h: Float): Float = h * (1f - halfRatio)
    private fun fullTopY(h: Float): Float = h * (1f - fullRatio)

    // Exact Telegram BottomSheet.java SheetOpen: 400ms EASE_OUT_QUINT.
    private fun animateSheetOpen(targetY: Float) {
        cancelAnimations()
        val dur = Motion.scaledDurationMs(context, Motion.DURATION_SHEET_OPEN_MS)
        if (dur <= 0L) {
            sheetTopY = targetY
            applySheetPosition()
            return
        }
        if (twoDetents) sheetContainer.setLayerType(LAYER_TYPE_HARDWARE, null)
        MotionFrameLocker.acquire(this)
        val startY = sheetTopY
        openAnimator = android.animation.ValueAnimator.ofFloat(startY, targetY).apply {
            duration = dur
            interpolator = Motion.EaseOutQuint
            addUpdateListener { anim ->
                sheetTopY = anim.animatedValue as Float
                applySheetPosition()
            }
            addListener(object : android.animation.AnimatorListenerAdapter() {
                override fun onAnimationEnd(animation: android.animation.Animator) {
                    openAnimator = null
                    if (!dragging) sheetContainer.setLayerType(LAYER_TYPE_NONE, null)
                    MotionFrameLocker.release(this@PhysicalSheetHost)
                }
            })
            start()
        }
    }

    private fun animateSheetTo(targetY: Float, velocityY: Float) {
        cancelAnimations()
        if (Motion.durationScale(context) <= 0f) {
            sheetTopY = targetY
            applySheetPosition()
            if (!opened && targetY >= height - 2f) {
                visibility = GONE
                onDismissed?.invoke()
            }
            return
        }
        if (twoDetents) sheetContainer.setLayerType(LAYER_TYPE_HARDWARE, null)
        MotionFrameLocker.acquire(this)
        spring.setStartValue(sheetTopY)
        spring.setStartVelocity(velocityY)
        spring.animateToFinalPosition(targetY)
    }

    private fun applySheetPosition() {
        val h = height.toFloat()
        val clamped = sheetTopY.coerceIn(fullTopY(h).coerceAtLeast(0f), h)
        sheetContainer.translationY = clamped
        invalidate()
    }

    override fun onSizeChanged(w: Int, h: Int, oldw: Int, oldh: Int) {
        super.onSizeChanged(w, h, oldw, oldh)
        if (oldh <= 0 || oldh == h) return
        cancelAnimations()
        endDrag()
        MotionFrameLocker.release(this)
        if (opened) {
            sheetTopY = if (lastDetentIndex == 1) fullTopY(h.toFloat()) else halfTopY(h.toFloat())
            applySheetPosition()
        } else if (visibility == VISIBLE) {
            visibility = GONE
            onDismissed?.invoke()
        }
    }

    override fun onDetachedFromWindow() {
        cancelAnimations()
        endDrag()
        MotionFrameLocker.release(this)
        sheetContainer.setLayerType(LAYER_TYPE_NONE, null)
        super.onDetachedFromWindow()
    }

    override fun onLayout(changed: Boolean, left: Int, top: Int, right: Int, bottom: Int) {
        val w = right - left
        val h = bottom - top
        val sheetH = (h * fullRatio).toInt()
        sheetContainer.measure(
            MeasureSpec.makeMeasureSpec(w, MeasureSpec.EXACTLY),
            MeasureSpec.makeMeasureSpec(sheetH, MeasureSpec.EXACTLY),
        )
        sheetContainer.layout(0, 0, w, sheetH)
        if (!opened && !spring.isRunning) {
            sheetTopY = h.toFloat()
            sheetContainer.translationY = sheetTopY
        }
    }

    override fun onDraw(canvas: Canvas) {
        val h = height.toFloat()
        if (h <= 0f) return
        val progress = (1f - ((sheetTopY - halfTopY(h)) / (h - halfTopY(h)).coerceAtLeast(1f))).coerceIn(0f, 1f)
        val baseAlpha = palette.scrimSheet ushr 24
        scrimPaint.color = palette.scrimSheet
        scrimPaint.alpha = (baseAlpha * progress).toInt()
        // The sheet is opaque except at its rounded top corners.
        val edge = (sheetContainer.translationY + cornerRadiusPx).coerceIn(0f, h)
        canvas.drawRect(0f, 0f, width.toFloat(), edge, scrimPaint)
    }

    override fun onInterceptTouchEvent(ev: MotionEvent): Boolean {
        if (!opened) return visibility == VISIBLE
        when (ev.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                downX = ev.x
                downY = ev.y
                startSheetTopY = sheetTopY
                dragging = false
                tracking = ev.y >= sheetTopY
                if (!tracking) {
                    // Tapped scrim outside sheet
                    return true
                }
                velocityTracker?.recycle()
                velocityTracker = VelocityTracker.obtain().apply { addMovement(ev) }
            }
            MotionEvent.ACTION_MOVE -> {
                if (!tracking) return false
                velocityTracker?.addMovement(ev)
                val dx = ev.x - downX
                val dy = ev.y - downY
                // 3:1 vertical axis lock (Telegram BottomSheet rule)
                if (abs(dy) > touchSlop && abs(dy) > abs(dx) * 3f) {
                    val pullingDown = dy > 0f && !canContentScrollUp()
                    val pullingUpToExpand = dy < 0f && twoDetents && sheetTopY > fullTopY(height.toFloat()) + 2f
                    val inHeaderZone = downY - sheetTopY < Metrics.dpF(context, 68f)
                    if (inHeaderZone || pullingDown || pullingUpToExpand) {
                        dragging = true
                        downY = ev.y
                        startSheetTopY = sheetTopY
                        cancelAnimations()
                        if (twoDetents) sheetContainer.setLayerType(LAYER_TYPE_HARDWARE, null)
                        MotionFrameLocker.acquire(this)
                        return true
                    }
                }
            }
            MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> {
                tracking = false
                velocityTracker?.recycle()
                velocityTracker = null
            }
        }
        return false
    }

    @SuppressLint("ClickableViewAccessibility")
    override fun onTouchEvent(event: MotionEvent): Boolean {
        if (!opened) return visibility == VISIBLE
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                if (event.y < sheetTopY) {
                    dismiss()
                    return true
                }
                downX = event.x
                downY = event.y
                startSheetTopY = sheetTopY
                dragging = true
                cancelAnimations()
                if (twoDetents) sheetContainer.setLayerType(LAYER_TYPE_HARDWARE, null)
                MotionFrameLocker.acquire(this)
                velocityTracker?.recycle()
                velocityTracker = VelocityTracker.obtain().apply { addMovement(event) }
                return true
            }
            MotionEvent.ACTION_MOVE -> {
                if (!dragging) return true
                velocityTracker?.addMovement(event)
                val dy = event.y - downY
                val h = height.toFloat()
                val minTop = fullTopY(h)
                val raw = startSheetTopY + dy
                // Rubber-band resistance above full detent
                sheetTopY = if (raw < minTop) minTop + (raw - minTop) * 0.22f else raw.coerceAtMost(h)
                applySheetPosition()
                return true
            }
            MotionEvent.ACTION_CANCEL -> {
                val restore = dragging
                endDrag()
                if (restore) {
                    val h = height.toFloat()
                    animateSheetTo(if (lastDetentIndex == 1) fullTopY(h) else halfTopY(h), 0f)
                }
                return true
            }
            MotionEvent.ACTION_UP -> {
                if (!dragging) {
                    if (event.y < sheetTopY) dismiss()
                    return true
                }
                dragging = false
                MotionFrameLocker.release(this)
                val vy = velocityTracker?.let {
                    it.computeCurrentVelocity(1000)
                    it.yVelocity
                } ?: 0f
                velocityTracker?.recycle()
                velocityTracker = null

                val h = height.toFloat()
                val halfY = halfTopY(h)
                val fullY = fullTopY(h)
                val dismissThreshold = halfY + (h - halfY) * 0.34f

                when {
                    vy > flingThresholdPx || (sheetTopY > dismissThreshold && vy > -flingThresholdPx * 0.2f) -> {
                        opened = false
                        animateSheetTo(h, vy)
                    }
                    twoDetents && (vy < -flingThresholdPx * 0.65f || sheetTopY < (fullY + halfY) * 0.5f) -> {
                        if (lastDetentIndex != 1) Haptics.tick(this)
                        lastDetentIndex = 1
                        animateSheetTo(fullY, vy)
                    }
                    else -> {
                        if (lastDetentIndex != 0) Haptics.tick(this)
                        lastDetentIndex = 0
                        animateSheetTo(halfY, vy)
                    }
                }
                return true
            }
        }
        return true
    }

    protected inner class SheetSurfaceLayout(context: Context) : FrameLayout(context) {
        private val bgPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
        private val rimPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            style = Paint.Style.STROKE
            strokeWidth = Metrics.dpF(context, 1f)
        }
        private val grabberPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
        private val surfaceRect = RectF()
        private val grabberRect = RectF()

        init {
            setWillNotDraw(false)
            setPadding(0, Metrics.dp(context, 22f), 0, 0)
        }

        fun applyPalette(p: ColorPalette) {
            // 100% opaque sheet surface: zero text bleed-through from behind.
            bgPaint.color = p.sheetBackground
            rimPaint.color = p.cardStroke
            grabberPaint.color = p.inkMuted
            grabberPaint.alpha = if (p.isDark) 0x88 else 0x66
            invalidate()
        }

        override fun onDraw(canvas: Canvas) {
            val w = width.toFloat()
            val h = height.toFloat()
            surfaceRect.set(0f, 0f, w, h + cornerRadiusPx)
            canvas.drawRoundRect(surfaceRect, cornerRadiusPx, cornerRadiusPx, bgPaint)
            canvas.drawRoundRect(surfaceRect, cornerRadiusPx, cornerRadiusPx, rimPaint)

            val gx = (w - grabberWidthPx) * 0.5f
            grabberRect.set(gx, grabberTopPx, gx + grabberWidthPx, grabberTopPx + grabberHeightPx)
            canvas.drawRoundRect(grabberRect, grabberHeightPx * 0.5f, grabberHeightPx * 0.5f, grabberPaint)
        }
    }
}
