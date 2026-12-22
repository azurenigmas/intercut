package com.azurenigmas.intercut.ui

import android.annotation.SuppressLint
import android.content.Context
import android.view.Gravity
import android.view.MotionEvent
import android.view.ViewConfiguration
import android.widget.LinearLayout
import android.widget.TextView
import kotlin.math.abs
import androidx.dynamicanimation.animation.DynamicAnimation
import androidx.dynamicanimation.animation.SpringAnimation
import com.azurenigmas.intercut.design.ColorPalette
import com.azurenigmas.intercut.design.Haptics
import com.azurenigmas.intercut.design.Metrics
import com.azurenigmas.intercut.design.Motion
import com.azurenigmas.intercut.design.Typography

/**
 * Floating glass confirmation / undo bar (60dp height, 18dp radius),
 * animated with Telegram Bulletin's SpringForce(stiffness=900, damping=1.0).
 */
class GlassLinkBar(context: Context) : LinearLayout(context) {
    private val surfaceBg = android.graphics.drawable.GradientDrawable().apply {
        shape = android.graphics.drawable.GradientDrawable.RECTANGLE
        cornerRadius = Metrics.dpF(context, Metrics.RADIUS_CARD)
    }
    private val titleView = TextView(context)
    private val cancelView = TextView(context)
    private val actionView = TextView(context)

    private var onAction: (() -> Unit)? = null
    private var onCancel: (() -> Unit)? = null
    private val touchSlop = ViewConfiguration.get(context).scaledTouchSlop
    private var downY = 0f
    private var downX = 0f
    private var dragging = false
    private val springY = SpringAnimation(this, DynamicAnimation.TRANSLATION_Y, 0f).apply {
        spring = Motion.BulletinOffset.createForce(0f)
    }
    private val autoHide = Runnable { dismiss() }
    private var hiddenOffsetPx = Metrics.dpF(context, 120f)

    init {
        orientation = HORIZONTAL
        gravity = Gravity.CENTER_VERTICAL
        background = surfaceBg
        elevation = Metrics.dpF(context, 12f)
        setPadding(
            Metrics.dp(context, Metrics.SPACE_16),
            0,
            Metrics.dp(context, Metrics.SPACE_12),
            0,
        )

        Typography.rowTitle(titleView)
        addView(titleView, LayoutParams(0, LayoutParams.WRAP_CONTENT, 1f))

        Typography.control(cancelView)
        cancelView.gravity = Gravity.CENTER
        cancelView.minWidth = Metrics.dp(context, Metrics.MIN_TOUCH_TARGET_DP)
        cancelView.setPadding(Metrics.dp(context, 10f), 0, Metrics.dp(context, 10f), 0)
        cancelView.visibility = GONE
        cancelView.setOnClickListener {
            Haptics.tick(it)
            val act = onCancel
            dismiss()
            act?.invoke()
        }
        addView(cancelView, LayoutParams(LayoutParams.WRAP_CONTENT, Metrics.dp(context, 40f)))

        Typography.control(actionView)
        actionView.gravity = Gravity.CENTER
        actionView.minWidth = Metrics.dp(context, Metrics.MIN_TOUCH_TARGET_DP)
        actionView.setPadding(Metrics.dp(context, 12f), 0, Metrics.dp(context, 12f), 0)
        actionView.setOnClickListener {
            Haptics.tick(it)
            val act = onAction
            dismiss()
            act?.invoke()
        }
        addView(actionView, LayoutParams(LayoutParams.WRAP_CONTENT, Metrics.dp(context, 40f)))

        visibility = GONE
        translationY = hiddenOffsetPx
    }

    fun applyPalette(palette: ColorPalette) {
        // 100% opaque elevated card prevents faint text/badge ghosting beneath Undo/Confirm bar.
        surfaceBg.setColor(if (palette.isDark) palette.surfaceElevated else palette.surface)
        surfaceBg.setStroke(Metrics.dp(context, 0.75f).coerceAtLeast(1), palette.cardStroke)
        titleView.setTextColor(palette.inkPrimary)
        cancelView.setTextColor(palette.inkSecondary)
        actionView.setTextColor(palette.accent)
    }

    fun show(
        label: String,
        actionLabel: String,
        durationMs: Long = Motion.DURATION_LINK_BAR_MS,
        cancelLabel: String = "",
        onCancelAction: (() -> Unit)? = null,
        action: () -> Unit,
    ) {
        removeCallbacks(autoHide)
        titleView.text = label
        cancelView.text = cancelLabel
        cancelView.visibility = if (cancelLabel.isEmpty()) GONE else VISIBLE
        onCancel = if (cancelLabel.isEmpty()) null else onCancelAction
        actionView.text = actionLabel
        actionView.visibility = if (actionLabel.isEmpty()) GONE else VISIBLE
        onAction = if (actionLabel.isEmpty()) null else action
        if (visibility != VISIBLE) {
            visibility = VISIBLE
            translationY = hiddenOffsetPx
        }
        springY.animateToFinalPosition(0f)
        postDelayed(autoHide, durationMs)
    }

    override fun onDetachedFromWindow() {
        removeCallbacks(autoHide)
        springY.cancel()
        super.onDetachedFromWindow()
    }

    @SuppressLint("ClickableViewAccessibility")
    override fun onTouchEvent(event: MotionEvent): Boolean {
        if (visibility != VISIBLE) return false
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                downX = event.x
                downY = event.y
                dragging = false
                return true
            }
            MotionEvent.ACTION_MOVE -> {
                val dx = event.x - downX
                val dy = event.y - downY
                if (!dragging && dy > touchSlop && abs(dy) > abs(dx) * 3f) {
                    dragging = true
                    removeCallbacks(autoHide)
                    springY.cancel()
                }
                if (dragging) {
                    translationY = dy.coerceAtLeast(0f)
                }
                return true
            }
            MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> {
                if (dragging) {
                    dragging = false
                    if (event.actionMasked == MotionEvent.ACTION_UP && translationY > height * 0.33f) {
                        dismiss()
                    } else {
                        springY.animateToFinalPosition(0f)
                        postDelayed(autoHide, Motion.DURATION_LINK_BAR_MS)
                    }
                    return true
                }
            }
        }
        return super.onTouchEvent(event)
    }

    fun dismiss() {
        removeCallbacks(autoHide)
        if (visibility != VISIBLE) return
        springY.addEndListener(object : DynamicAnimation.OnAnimationEndListener {
            override fun onAnimationEnd(
                animation: DynamicAnimation<*>?,
                canceled: Boolean,
                value: Float,
                velocity: Float,
            ) {
                springY.removeEndListener(this)
                if (!canceled && value > hiddenOffsetPx * 0.5f) {
                    visibility = GONE
                }
            }
        })
        springY.animateToFinalPosition(hiddenOffsetPx)
    }
}
