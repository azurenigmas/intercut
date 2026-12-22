package com.azurenigmas.intercut.ui

import android.content.Context
import android.graphics.RectF
import android.graphics.drawable.GradientDrawable
import android.view.Gravity
import android.view.View
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.TextView
import com.azurenigmas.intercut.design.ColorPalette
import com.azurenigmas.intercut.design.GlassSurfaceDrawable
import com.azurenigmas.intercut.design.IconName
import com.azurenigmas.intercut.design.Metrics
import com.azurenigmas.intercut.design.StrokeIconDrawable
import com.azurenigmas.intercut.design.Typography
import com.azurenigmas.intercut.engine.DelayTier

/**
 * Bottom floating glass dock (56dp height, full pill radius).
 * Left: Delay pill anchor (12s / 30s / 60s) -> grows LiquidDelayOverlay.
 * Center: + 主播 -> opens RosterBottomSheet.
 * Right: Settings icon -> opens SettingsSheet.
 */
class FloatingStageDock(
    context: Context,
    private val onTapDelay: (RectF) -> Unit,
    private val onTapRoster: () -> Unit,
    private val onTapSettings: () -> Unit,
) : LinearLayout(context) {

    private val glassBg = GlassSurfaceDrawable(context, Metrics.dpF(context, Metrics.RADIUS_PILL))
    private val delayButton = TextView(context)
    private val rosterButton = LinearLayout(context)
    private val rosterIcon = StrokeIconDrawable(IconName.PLUS, 0)
    private val rosterLabel = TextView(context)
    private val settingsButton = ImageView(context)
    private val settingsIcon = StrokeIconDrawable(IconName.SETTINGS, 0)

    private val delayBg = GradientDrawable().apply {
        shape = GradientDrawable.RECTANGLE
        cornerRadius = Metrics.dpF(context, Metrics.RADIUS_PILL)
    }
    private val rosterBg = GradientDrawable().apply {
        shape = GradientDrawable.RECTANGLE
        cornerRadius = Metrics.dpF(context, Metrics.RADIUS_PILL)
    }
    private val settingsBg = GradientDrawable().apply { shape = GradientDrawable.OVAL }
    private val anchorRect = RectF()
    private val loc = IntArray(2)
    private val rootLoc = IntArray(2)

    private var delayEnabled = true

    init {
        orientation = HORIZONTAL
        gravity = Gravity.CENTER_VERTICAL
        background = glassBg
        elevation = Metrics.dpF(context, 6f)

        val padH = Metrics.dp(context, 6f)
        setPadding(padH, 0, padH, 0)

        // Left: Delay pill
        Typography.control(delayButton)
        delayButton.gravity = Gravity.CENTER
        delayButton.text = "30s"
        delayButton.background = delayBg
        delayButton.minWidth = Metrics.dp(context, 62f)
        delayButton.setPadding(Metrics.dp(context, 14f), 0, Metrics.dp(context, 14f), 0)
        delayButton.setOnClickListener {
            if (!delayEnabled) return@setOnClickListener
            computeDelayAnchorRect(anchorRect)
            onTapDelay(anchorRect)
        }
        addView(delayButton, LayoutParams(LayoutParams.WRAP_CONTENT, Metrics.dp(context, 48f)))

        // Center: + 主播 pill
        rosterButton.contentDescription = "添加主播"
        rosterButton.orientation = HORIZONTAL
        rosterButton.gravity = Gravity.CENTER
        rosterButton.background = rosterBg
        val plusView = ImageView(context).apply {
            setImageDrawable(rosterIcon)
        }
        val iconSz = Metrics.dp(context, 17f)
        rosterButton.addView(plusView, LayoutParams(iconSz, iconSz).apply {
            marginEnd = Metrics.dp(context, 6f)
        })
        Typography.control(rosterLabel)
        rosterLabel.text = "主播"
        rosterButton.addView(rosterLabel)
        rosterButton.setOnClickListener {
            onTapRoster()
        }
        addView(
            rosterButton,
            LayoutParams(0, Metrics.dp(context, 48f), 1f).apply {
                marginStart = Metrics.dp(context, 8f)
                marginEnd = Metrics.dp(context, 8f)
            },
        )

        // Right: Settings icon (matched circular weight to left delay pill, 48dp hit target)
        settingsButton.contentDescription = "设置"
        settingsButton.background = android.graphics.drawable.InsetDrawable(settingsBg, Metrics.dp(context, 2f))
        settingsButton.scaleType = ImageView.ScaleType.CENTER_INSIDE
        settingsButton.setImageDrawable(settingsIcon)
        val iconPad = Metrics.dp(context, 13f)
        settingsButton.setPadding(iconPad, iconPad, iconPad, iconPad)
        settingsButton.setOnClickListener {
            onTapSettings()
        }
        addView(settingsButton, LayoutParams(Metrics.dp(context, 48f), Metrics.dp(context, 48f)))
    }

    fun applyPalette(palette: ColorPalette) {
        glassBg.applyPalette(palette)
        delayBg.setColor(palette.surfaceTrack)
        settingsBg.setColor(palette.surfaceTrack)
        delayButton.setTextColor(if (delayEnabled) palette.inkPrimary else palette.inkMuted)
        // High-contrast editorial monochrome CTA so speaker OKLCH auras remain the sole accent color.
        rosterBg.setColor(palette.primaryActionBg)
        rosterIcon.setColor(palette.primaryActionInk)
        rosterLabel.setTextColor(palette.primaryActionInk)
        settingsIcon.setColor(palette.inkPrimary)
    }

    fun setDelayState(tier: DelayTier, singleDirect: Boolean, palette: ColorPalette, warming: Boolean = false) {
        delayEnabled = !singleDirect
        delayButton.isEnabled = delayEnabled
        val label = if (singleDirect) "实时" else if (warming) "${tier.label}…" else tier.label
        delayButton.text = label
        delayButton.contentDescription = "延迟 $label"
        delayButton.setTextColor(if (delayEnabled) palette.inkPrimary else palette.inkMuted)
    }

    fun setDelayAnchorVisible(visible: Boolean) {
        // Keep the anchor pill grounded (dimmed) instead of leaving a blank void in the dock.
        delayButton.alpha = if (visible) 1f else 0.42f
    }

    private fun computeDelayAnchorRect(out: RectF) {
        val root = parent as? View ?: return
        delayButton.getLocationInWindow(loc)
        root.getLocationInWindow(rootLoc)
        val l = (loc[0] - rootLoc[0]).toFloat()
        val t = (loc[1] - rootLoc[1]).toFloat()
        out.set(l, t, l + delayButton.width, t + delayButton.height)
    }
}
