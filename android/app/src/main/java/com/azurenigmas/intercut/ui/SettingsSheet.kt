package com.azurenigmas.intercut.ui

import android.content.Context
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.RectF
import android.graphics.drawable.GradientDrawable
import android.view.Gravity
import android.view.MotionEvent
import android.view.View
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import androidx.dynamicanimation.animation.FloatValueHolder
import androidx.dynamicanimation.animation.SpringAnimation
import com.azurenigmas.intercut.design.AppVersion
import com.azurenigmas.intercut.design.ColorPalette
import com.azurenigmas.intercut.design.ColorTokens
import com.azurenigmas.intercut.design.Haptics
import com.azurenigmas.intercut.design.Metrics
import com.azurenigmas.intercut.design.Motion
import com.azurenigmas.intercut.design.PlatformBadgePainter
import com.azurenigmas.intercut.design.ThemeMode
import com.azurenigmas.intercut.design.Typography
import com.azurenigmas.intercut.engine.Platform

/**
 * Minimal 5-item Settings sheet matching docs/android-design-system.md §8.
 * Strictly zero explanatory subtitles or AI-fluff copy.
 */
class SettingsSheet(
    context: Context,
    private val onThemeModeChanged: (ThemeMode) -> Unit,
    private val onQualityChanged: (Int) -> Unit,
    private val onCutHapticChanged: (Boolean) -> Unit,
    private val onOpenPlatformLogin: (Platform) -> Unit,
    private val onCheckUpdate: () -> Unit = {},
    private val onExportTimeline: () -> Unit = {},
    private val onSoundFxChanged: (Boolean) -> Unit = {},
) : PhysicalSheetHost(context, halfRatio = 0.72f, fullRatio = 0.88f, twoDetents = false) {

    private val scrollView = ScrollView(context)
    private val content = LinearLayout(context)
    // 3-segment and 4-segment tracks share the same per-segment width ratio,
    // and scale with the available width on wide screens.
    private val segmentTrackW = segmentTrackWidth(context, 4)
    private val themeBar = SegmentedPillBar(context, arrayOf("自动", "浅色", "深色"), "外观") { idx ->
        val mode = when (idx) {
            1 -> ThemeMode.LIGHT
            2 -> ThemeMode.DARK
            else -> ThemeMode.SYSTEM
        }
        onThemeModeChanged(mode)
    }
    private val qualityBar = SegmentedPillBar(context, arrayOf("自动", "低", "中", "高"), "清晰度") { idx ->
        onQualityChanged(idx)
    }
    private val hapticSwitch = SpringToggleSwitch(context, "切镜震动") { enabled ->
        onCutHapticChanged(enabled)
    }
    private val soundSwitch = SpringToggleSwitch(context, "交互音效") { enabled ->
        onSoundFxChanged(enabled)
    }

    private val rowTitles = mutableListOf<TextView>()
    private val rowMetas = mutableListOf<TextView>()
    private val chevronIcons = mutableListOf<com.azurenigmas.intercut.design.StrokeIconDrawable>()
    private val cards = mutableListOf<GradientDrawable>()
    private val dividers = mutableListOf<View>()
    private val accountButtons = mutableMapOf<Platform, Pair<TextView, GradientDrawable>>()
    private val platformBadges = mutableListOf<PlatformEmblemView>()
    private val signedInPlatforms = mutableSetOf<Platform>()
    private val versionLabel: String = AppVersion.label(context).ifEmpty { "v0.1.0-beta.1" }

    init {
        val padH = Metrics.dp(context, Metrics.SPACE_16)
        content.orientation = LinearLayout.VERTICAL
        content.setPadding(padH, Metrics.dp(context, 4f), padH, Metrics.dp(context, 24f))

        // Group 1: 外观 / 清晰度 / 切镜震动 / 交互音效
        content.addView(buildCard { card ->
            card.addView(buildRow("外观", themeBar, segmentTrackWidth(context, 3), Metrics.dp(context, 34f)))
            card.addView(makeDivider())
            card.addView(buildRow("清晰度", qualityBar, segmentTrackW, Metrics.dp(context, 34f)))
            card.addView(makeDivider())
            card.addView(buildRow("切镜震动", hapticSwitch, Metrics.dp(context, 48f), Metrics.dp(context, 28f)))
            card.addView(makeDivider())
            card.addView(buildRow("交互音效", soundSwitch, Metrics.dp(context, 48f), Metrics.dp(context, 28f)))
        })

        // Group 2: 平台账号
        val platforms = arrayOf(Platform.HUYA, Platform.DOUYU, Platform.DOUYIN, Platform.BILIBILI)
        content.addView(buildCard { card ->
            platforms.forEachIndexed { idx, platform ->
                if (idx > 0) card.addView(makeDivider())
                val btnBg = GradientDrawable().apply {
                    shape = GradientDrawable.RECTANGLE
                    cornerRadius = Metrics.dpF(context, Metrics.RADIUS_PILL)
                }
                val btn = TextView(context).apply {
                    Typography.meta(this)
                    text = "登录"
                    gravity = Gravity.CENTER
                    background = btnBg
                    minimumWidth = Metrics.dp(context, Metrics.MIN_TOUCH_TARGET_DP)
                    setPadding(Metrics.dp(context, 14f), 0, Metrics.dp(context, 14f), 0)
                    isFocusable = true
                    setOnClickListener {
                        Haptics.tick(it)
                        onOpenPlatformLogin(platform)
                    }
                }
                accountButtons[platform] = btn to btnBg
                card.addView(buildRow(PlatformLabels.shortName(platform), btn, LayoutParams.WRAP_CONTENT, Metrics.dp(context, 32f), leadingPlatform = platform))
            }
        })

        // Group 3: 版本 (tappable for update check cue per spec §8.7)
        content.addView(buildCard { card ->
            val verWrap = LinearLayout(context).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
            }
            val ver = TextView(context).apply {
                Typography.meta(this)
                text = versionLabel
                importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO
            }
            rowMetas.add(ver)
            val versionChevron = newChevron()
            val chevron = android.widget.ImageView(context).apply {
                setImageDrawable(versionChevron)
                rotation = -90f
                importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO
            }
            verWrap.addView(ver)
            val cSz = Metrics.dp(context, 16f)
            verWrap.addView(chevron, LinearLayout.LayoutParams(cSz, cSz).apply { marginStart = Metrics.dp(context, 4f) })
            val versionRow = buildRow("版本", verWrap, LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT)
            versionRow.isClickable = true
            versionRow.isFocusable = true
            versionRow.contentDescription = "版本 $versionLabel，检查更新"
            versionRow.setOnClickListener {
                Haptics.tick(it)
                onCheckUpdate()
            }
            card.addView(versionRow)
            card.addView(makeDivider())
            val exportWrap = LinearLayout(context).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
            }
            val exportMeta = TextView(context).apply {
                Typography.meta(this)
                text = "XML"
                importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO
            }
            rowMetas.add(exportMeta)
            val exportChevronDrawable = newChevron()
            val exportChevron = android.widget.ImageView(context).apply {
                setImageDrawable(exportChevronDrawable)
                rotation = -90f
                importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO
            }
            exportWrap.addView(exportMeta)
            exportWrap.addView(exportChevron, LinearLayout.LayoutParams(cSz, cSz).apply { marginStart = Metrics.dp(context, 4f) })
            val exportRow = buildRow("导出时间线", exportWrap, LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT)
            exportRow.isClickable = true
            exportRow.isFocusable = true
            exportRow.contentDescription = "导出 Premiere 时间线 XML"
            exportRow.setOnClickListener {
                Haptics.tick(it)
                onExportTimeline()
            }
            card.addView(exportRow)
        })

        scrollView.overScrollMode = View.OVER_SCROLL_NEVER
        scrollView.addView(content, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT))
        sheetContainer.addView(scrollView, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
    }

    override fun canContentScrollUp(): Boolean = scrollView.canScrollVertically(-1)

    fun syncState(mode: ThemeMode, qualityIndex: Int, cutHaptic: Boolean, soundFx: Boolean = true) {
        val themeIdx = when (mode) {
            ThemeMode.SYSTEM -> 0
            ThemeMode.LIGHT -> 1
            ThemeMode.DARK -> 2
        }
        themeBar.setSelected(themeIdx, animate = false)
        qualityBar.setSelected(qualityIndex, animate = false)
        hapticSwitch.setChecked(cutHaptic, animate = false)
        soundSwitch.setChecked(soundFx, animate = false)
    }

    private fun newChevron(): com.azurenigmas.intercut.design.StrokeIconDrawable =
        com.azurenigmas.intercut.design.StrokeIconDrawable(
            com.azurenigmas.intercut.design.IconName.CHEVRON_DOWN, 0
        ).also { chevronIcons.add(it) }

    fun setPlatformSignedIn(platform: Platform, signedIn: Boolean, palette: ColorPalette) {
        if (signedIn) signedInPlatforms.add(platform) else signedInPlatforms.remove(platform)
        updateAccountButtons(palette)
    }

    override fun applyPalette(newPalette: ColorPalette) {
        super.applyPalette(newPalette)
        val strokePx = Metrics.dp(context, 0.75f).coerceAtLeast(1)
        cards.forEach {
            it.setColor(newPalette.surface)
            it.setStroke(strokePx, newPalette.cardStroke)
        }
        dividers.forEach { it.setBackgroundColor(newPalette.divider) }
        rowTitles.forEach { it.setTextColor(newPalette.inkPrimary) }
        rowMetas.forEach { it.setTextColor(newPalette.inkSecondary) }
        chevronIcons.forEach { it.setColor(newPalette.inkMuted) }
        platformBadges.forEach { it.setCutout(newPalette.surface) }
        themeBar.applyPalette(newPalette)
        qualityBar.applyPalette(newPalette)
        hapticSwitch.applyPalette(newPalette)
        soundSwitch.applyPalette(newPalette)
        updateAccountButtons(newPalette)
    }

    private fun updateAccountButtons(palette: ColorPalette) {
        for ((platform, pair) in accountButtons) {
            val (btn, bg) = pair
            val signed = platform in signedInPlatforms
            val shortName = PlatformLabels.shortName(platform)
            btn.text = if (signed) "已登录" else "登录"
            btn.contentDescription = if (signed) "${shortName}已登录，点击退出" else "登录${shortName}"
            btn.setTextColor(if (signed) palette.liveDot else palette.inkPrimary)
            bg.setColor(palette.surfaceElevated)
        }
    }

    private fun buildCard(fill: (LinearLayout) -> Unit): LinearLayout {
        val bg = GradientDrawable().apply {
            shape = GradientDrawable.RECTANGLE
            cornerRadius = Metrics.dpF(context, Metrics.RADIUS_CARD)
        }
        cards.add(bg)
        return LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            background = bg
            layoutParams = LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT).apply {
                bottomMargin = Metrics.dp(context, 12f)
            }
            fill(this)
        }
    }

    private fun buildRow(label: String, trailing: View, trailingW: Int, trailingH: Int, leadingPlatform: Platform? = null): LinearLayout {
        val title = TextView(context).apply {
            Typography.rowTitle(this)
            text = label
        }
        rowTitles.add(title)
        return LinearLayout(context).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(Metrics.dp(context, 16f), 0, Metrics.dp(context, 14f), 0)
            layoutParams = LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, Metrics.dp(context, 56f))
            if (leadingPlatform != null) {
                val badge = PlatformEmblemView(context, leadingPlatform)
                badge.importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO
                platformBadges.add(badge)
                val sz = Metrics.dp(context, 24f)
                addView(badge, LinearLayout.LayoutParams(sz, sz).apply { marginEnd = Metrics.dp(context, 10f) })
            }
            addView(title, LinearLayout.LayoutParams(0, LayoutParams.WRAP_CONTENT, 1f))
            addView(trailing, LinearLayout.LayoutParams(trailingW, trailingH))
            if (trailingH > 0) {
                trailing.addOnLayoutChangeListener { view, _, _, _, _, _, _, _, _ ->
                    val hit = android.graphics.Rect()
                    view.getHitRect(hit)
                    val target = Metrics.dp(context, 48f)
                    val extraY = ((target - hit.height()) / 2).coerceAtLeast(0)
                    val extraX = ((target - hit.width()) / 2).coerceAtLeast(0)
                    hit.left = (hit.left - extraX).coerceAtLeast(0)
                    hit.right = (hit.right + extraX).coerceAtMost(width)
                    hit.inset(0, -extraY)
                    touchDelegate = android.view.TouchDelegate(hit, view)
                }
            }
        }
    }

    private fun makeDivider(): View {
        val v = View(context).apply {
            layoutParams = LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, 1).apply {
                marginStart = Metrics.dp(context, 16f)
            }
        }
        dividers.add(v)
        return v
    }
}

private class PlatformEmblemView(
    context: Context,
    private val platform: Platform,
) : View(context) {
    private var cutoutColor: Int = ColorTokens.Dark.surface

    fun setCutout(color: Int) {
        cutoutColor = color
        invalidate()
    }

    override fun onDraw(canvas: Canvas) {
        val s = minOf(width, height).toFloat()
        if (s <= 0f) return
        PlatformBadgePainter.drawBadge(canvas, width * 0.5f, height * 0.5f, s * 0.42f, platform, cutoutColor)
    }
}

private fun segmentTrackWidth(context: Context, segments: Int): Int {
    val screenDp = context.resources.configuration.screenWidthDp.toFloat()
    val fourSegmentDp = (screenDp * 0.50f).coerceIn(196f, 264f)
    return Metrics.dp(context, fourSegmentDp * segments / 4f)
}

private class SpringToggleSwitch(
    context: Context,
    label: String,
    private val onChanged: (Boolean) -> Unit,
) : View(context) {
    private var palette: ColorPalette = ColorTokens.Dark
    private var checked = true
    private var progress = 1f

    private val trackPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val thumbPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.FILL
        color = ColorTokens.WHITE
    }
    private val rect = RectF()
    private val padPx = Metrics.dpF(context, 3f)

    private val spring = SpringAnimation(FloatValueHolder(1f)).apply {
        spring = Motion.ControlSnap.createForce(1f)
        minimumVisibleChange = 0.005f
        addUpdateListener { _, v, _ ->
            progress = v.coerceIn(0f, 1f)
            invalidate()
        }
    }

    fun applyPalette(p: ColorPalette) {
        palette = p
        invalidate()
    }

    fun setChecked(value: Boolean, animate: Boolean) {
        checked = value
        isSelected = checked
        if (animate) {
            spring.setStartValue(progress)
            spring.animateToFinalPosition(if (value) 1f else 0f)
        } else {
            spring.cancel()
            progress = if (value) 1f else 0f
            invalidate()
        }
    }

    override fun onDraw(canvas: Canvas) {
        val w = width.toFloat()
        val h = height.toFloat()
        rect.set(0f, 0f, w, h)
        trackPaint.color = androidx.core.graphics.ColorUtils.blendARGB(palette.surfaceElevated, palette.accent, progress)
        canvas.drawRoundRect(rect, h * 0.5f, h * 0.5f, trackPaint)

        val thumbR = (h - padPx * 2f) * 0.5f
        val cx = Motion.lerp(padPx + thumbR, w - padPx - thumbR, progress)
        canvas.drawCircle(cx, h * 0.5f, thumbR, thumbPaint)
    }

    init {
        contentDescription = label
        isClickable = true
        isFocusable = true
    }

    @Suppress("DEPRECATION")
    override fun onInitializeAccessibilityNodeInfo(info: android.view.accessibility.AccessibilityNodeInfo) {
        super.onInitializeAccessibilityNodeInfo(info)
        info.className = "android.widget.Switch"
        info.isCheckable = true
        info.isChecked = checked
        info.stateDescription = if (checked) "已开启" else "已关闭"
    }

    override fun performAccessibilityAction(action: Int, arguments: android.os.Bundle?): Boolean {
        if (action == android.view.accessibility.AccessibilityNodeInfo.ACTION_CLICK) {
            performClick()
            return true
        }
        return super.performAccessibilityAction(action, arguments)
    }

    override fun performClick(): Boolean {
        super.performClick()
        Haptics.tick(this)
        setChecked(!checked, animate = true)
        onChanged(checked)
        return true
    }

    override fun onTouchEvent(event: MotionEvent): Boolean {
        if (event.actionMasked == MotionEvent.ACTION_DOWN) return true
        if (event.actionMasked == MotionEvent.ACTION_UP) {
            return performClick()
        }
        return super.onTouchEvent(event)
    }
}
