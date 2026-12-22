package com.azurenigmas.intercut.ui

import android.view.accessibility.AccessibilityNodeInfo
import android.content.Context
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.LinearGradient
import android.graphics.Paint
import android.graphics.RadialGradient
import android.graphics.Rect
import android.graphics.RectF
import android.graphics.Shader
import android.graphics.Typeface
import android.view.MotionEvent
import android.view.View
import com.azurenigmas.intercut.data.KplBoardSnapshot
import com.azurenigmas.intercut.data.KplMatch
import com.azurenigmas.intercut.data.KplMatchStatus
import com.azurenigmas.intercut.data.KplScheduleClient
import com.azurenigmas.intercut.design.ColorPalette
import com.azurenigmas.intercut.design.ColorTokens
import com.azurenigmas.intercut.design.OKLCH
import com.azurenigmas.intercut.design.StrokeIconDrawable
import com.azurenigmas.intercut.design.IconName
import com.azurenigmas.intercut.design.Metrics

/**
 * Editorial Dark Broadcast KPL Match Center card (Apple Sports / Linear caliber).
 * Displays real public Tencent KPL schedule, live status, official team crests, and scores.
 * Tap to cycle today's/upcoming fixtures; zero AI filler sentences.
 */
class KplHeroCard(context: Context) : View(context) {
    var onLaunchOfficial: (() -> Unit)? = null

    private val cardHeightPx = Metrics.dpF(context, 168f)
    private val cornerRadiusPx = Metrics.dpF(context, 22f)
    private val padHPx = Metrics.dpF(context, 18f)
    private val crestSizePx = Metrics.dpF(context, 42f)

    private var palette: ColorPalette = ColorTokens.Dark
    private var snapshot: KplBoardSnapshot? = null
    private var fixtures: List<KplMatch> = emptyList()
    private var fixtureIndex: Int = 0
    private var stageName: String? = null
    private val compactHeight = Metrics.dp(context, 72f)
    private val compactNamePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 14f)
        color = ColorTokens.Dark.inkOnStage
        typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
    }

    fun setStageName(name: String?) {
        if (stageName == name) return
        stageName = name
        updateDescription()
        invalidate()
    }

    private fun updateDescription() {
        contentDescription = if (currentMatch() == null) {
            "KPL ${stageName.orEmpty()}，进入舞台"
        } else "KPL $teamA $centerText $teamB $rightMeta $leftFooter，进入舞台"
    }
    private var crestA: Bitmap? = null
    private var crestB: Bitmap? = null

    private val bgPaint = Paint(Paint.ANTI_ALIAS_FLAG)
    private val auraPaint = Paint(Paint.ANTI_ALIAS_FLAG)
    private val rimPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = Metrics.dpF(context, 0.85f)
        color = ColorTokens.Dark.glassStrokeTop
    }
    private val dividerPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = ColorTokens.Dark.divider
        strokeWidth = Metrics.dpF(context, 0.75f)
    }
    private val badgeBgPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val dotPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val crestWellPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.FILL
        color = OKLCH.withAlpha(ColorTokens.WHITE, 0.09f)
    }
    private val crestRimPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = Metrics.dpF(context, 0.75f)
        color = OKLCH.withAlpha(ColorTokens.WHITE, 0.12f)
    }
    private val bitmapPaint = Paint(Paint.ANTI_ALIAS_FLAG or Paint.FILTER_BITMAP_FLAG)

    private val mediumTypeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
    private val regularTypeface = Typeface.create("sans-serif", Typeface.NORMAL)

    private val badgeTextPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 11f)
        typeface = mediumTypeface
        fontFeatureSettings = "tnum"
    }
    private val metaPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 12f)
        typeface = regularTypeface
        color = OKLCH.withAlpha(ColorTokens.Dark.inkOnStage, 0.62f)
        fontFeatureSettings = "tnum"
    }
    private val teamPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 14f)
        typeface = mediumTypeface
        color = ColorTokens.Dark.inkOnStage
        textAlign = Paint.Align.CENTER
    }
    private val scorePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 27f)
        typeface = mediumTypeface
        color = ColorTokens.WHITE
        textAlign = Paint.Align.CENTER
        fontFeatureSettings = "tnum"
    }
    private val compactScoreSizePx = Metrics.dpF(context, 18f)
    private val upcomingScoreSizePx = Metrics.dpF(context, 21f)
    private val liveScoreSizePx = Metrics.dpF(context, 27f)
    private val play = StrokeIconDrawable(IconName.PLAY, ColorTokens.Dark.inkOnStage)
    private val nextAction = View.generateViewId()
    private var rightMeta = ""
    private var centerText = ""
    private var leftFooter = ""
    private var teamA = ""
    private var teamB = ""
    private val font = Paint.FontMetrics()

    init {
        isClickable = true
        isFocusable = true
        contentDescription = "KPL，进入舞台"
    }

    private val cardRect = RectF()
    private val pillRect = RectF()
    private val crestRect = RectF()
    private val srcRect = Rect()
    private var lastW = -1
    private var lastH = -1
    private var lastLive = false

    fun applyPalette(newPalette: ColorPalette) {
        palette = newPalette
        invalidate()
    }

    fun setBoard(board: KplBoardSnapshot?) {
        val wasCompact = fixtures.isEmpty()
        snapshot = board
        val combined = buildList {
            if (board != null) {
                board.featured?.let { add(it) }
                board.todayMatches.forEach { m -> if (none { it.id == m.id }) add(m) }
                board.upcomingMatches.forEach { m -> if (none { it.id == m.id }) add(m) }
            }
        }
        fixtures = combined
        if (wasCompact != fixtures.isEmpty()) requestLayout()
        fixtureIndex = 0
        refreshCrestsFromCache()
        invalidate()
    }

    fun setCrests(teamAUrl: String, bmpA: Bitmap?, teamBUrl: String, bmpB: Bitmap?) {
        val m = currentMatch() ?: return
        if (m.teamA.iconUrl == teamAUrl) crestA = bmpA
        if (m.teamB.iconUrl == teamBUrl) crestB = bmpB
        invalidate()
    }

    fun currentMatch(): KplMatch? = fixtures.getOrNull(fixtureIndex)

    private fun refreshCrestsFromCache() {
        val m = currentMatch()
        teamA = m?.teamA?.shortName.orEmpty()
        teamB = m?.teamB?.shortName.orEmpty()
        rightMeta = if (m == null) "" else {
            val time = KplScheduleClient.formatMatchTime(m.startTimeMs)
            if (m.bo > 0) "$time · BO${m.bo}" else time
        }
        centerText = when {
            m == null -> if (snapshot == null) "KPL" else "暂无赛事"
            m.status == KplMatchStatus.UPCOMING -> "VS"
            else -> "${m.teamA.score} : ${m.teamB.score}"
        }
        leftFooter = if (fixtures.size > 1) "${fixtureIndex + 1} / ${fixtures.size}" else m?.league.orEmpty().take(18)
        updateDescription()
        crestA = m?.let { KplScheduleClient.cachedCrest(it.teamA.iconUrl) }
        crestB = m?.let { KplScheduleClient.cachedCrest(it.teamB.iconUrl) }
    }

    override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
        val w = MeasureSpec.getSize(widthMeasureSpec)
        setMeasuredDimension(w, if (fixtures.isEmpty()) compactHeight else cardHeightPx.toInt())
    }

    override fun onDraw(canvas: Canvas) {
        val w = width.toFloat()
        val h = height.toFloat()
        if (w <= 0f || h <= 0f) return

        val m = currentMatch()
        val isLive = m?.status == KplMatchStatus.LIVE

        if (w.toInt() != lastW || h.toInt() != lastH || isLive != lastLive) {
            lastW = w.toInt()
            lastH = h.toInt()
            lastLive = isLive
            bgPaint.shader = LinearGradient(
                0f, 0f, w, h,
                ColorTokens.Dark.surfaceElevated,
                ColorTokens.Dark.background,
                Shader.TileMode.CLAMP,
            )
            val glowColor = OKLCH.withAlpha(
                if (isLive) ColorTokens.Dark.liveDot else ColorTokens.Dark.accent,
                if (isLive) 0.20f else 0.15f,
            )
            auraPaint.shader = RadialGradient(
                w * 0.5f, 0f, w * 0.75f,
                glowColor, 0, Shader.TileMode.CLAMP,
            )
        }

        // Card container with crisp rim
        cardRect.set(0f, 0f, w, h)
        canvas.drawRoundRect(cardRect, cornerRadiusPx, cornerRadiusPx, bgPaint)
        canvas.drawRoundRect(cardRect, cornerRadiusPx, cornerRadiusPx, auraPaint)
        val inset = rimPaint.strokeWidth * 0.5f
        cardRect.set(inset, inset, w - inset, h - inset)
        canvas.drawRoundRect(cardRect, cornerRadiusPx - inset, cornerRadiusPx - inset, rimPaint)

        // Top bar: Status pill (left) + Time / League (right)
        if (m == null) {
            val mid = h / 2f
            val label = stageName
            scorePaint.textSize = compactScoreSizePx
            scorePaint.alpha = 255
            val titleX = padHPx + Metrics.dpF(context, 19f)
            val title = "KPL"
            canvas.drawText(title, titleX, mid - (scorePaint.ascent() + scorePaint.descent()) / 2, scorePaint)
            val left = padHPx + Metrics.dpF(context, 68f)
            val right = w - padHPx - Metrics.dpF(context, 38f)
            canvas.save()
            canvas.clipRect(left, 0f, right, h)
            if (label != null || snapshot != null) {
                canvas.drawText(label ?: centerText, left, mid - (compactNamePaint.ascent() + compactNamePaint.descent()) / 2, compactNamePaint)
            }
            canvas.restore()
            drawPlay(canvas, w, mid)
            return
        } else {
            val topY = Metrics.dpF(context, 15f)
            val statusText = when {
                m.status == KplMatchStatus.LIVE -> "进行中"
                m.status == KplMatchStatus.UPCOMING -> "即将开赛"
                else -> "赛果"
            }
            val statusColor = when {
                isLive -> ColorTokens.Dark.liveDot
                m.status == KplMatchStatus.UPCOMING -> ColorTokens.Dark.accent
                else -> ColorTokens.Dark.inkSecondary
            }

            val pillH = Metrics.dpF(context, 22f)
            val dotR = Metrics.dpF(context, 3f)
            val badgeTextW = badgeTextPaint.measureText(statusText)
            val pillW = Metrics.dpF(context, 22f) + badgeTextW
            pillRect.set(padHPx, topY, padHPx + pillW, topY + pillH)
            badgeBgPaint.color = if (isLive) OKLCH.withAlpha(ColorTokens.Dark.liveDot, 0.16f) else OKLCH.withAlpha(ColorTokens.WHITE, 0.09f)
            canvas.drawRoundRect(pillRect, pillH * 0.5f, pillH * 0.5f, badgeBgPaint)

            dotPaint.color = statusColor
            canvas.drawCircle(pillRect.left + Metrics.dpF(context, 9f), pillRect.centerY(), dotR, dotPaint)

            badgeTextPaint.color = if (isLive) ColorTokens.Dark.liveDot else ColorTokens.Dark.inkOnStage
            val bFm = font.also { badgeTextPaint.getFontMetrics(it) }
            canvas.drawText(
                statusText,
                pillRect.left + Metrics.dpF(context, 15.5f),
                pillRect.centerY() - (bFm.ascent + bFm.descent) * 0.5f,
                badgeTextPaint,
            )

            metaPaint.textAlign = Paint.Align.RIGHT
            val mFm = font.also { metaPaint.getFontMetrics(it) }
            canvas.drawText(
                rightMeta,
                w - padHPx,
                pillRect.centerY() - (mFm.ascent + mFm.descent) * 0.5f,
                metaPaint,
            )

            // Center matchup area
            val centerY = h * 0.49f
            val teamOffsetX = w * 0.27f
            drawTeamSide(canvas, w * 0.5f - teamOffsetX, centerY, teamA, crestA)
            drawTeamSide(canvas, w * 0.5f + teamOffsetX, centerY, teamB, crestB)

            scorePaint.textSize = if (m.status == KplMatchStatus.UPCOMING) upcomingScoreSizePx else liveScoreSizePx
            scorePaint.alpha = if (m.status == KplMatchStatus.UPCOMING) 0xB8 else 0xFF
            val sFm = font.also { scorePaint.getFontMetrics(it) }
            canvas.drawText(centerText, w * 0.5f, centerY - Metrics.dpF(context, 4f) - (sFm.ascent + sFm.descent) * 0.5f, scorePaint)

        }

        // Bottom strip divider + concise fixture pager / official watch action
        val footerTop = h - Metrics.dpF(context, 38f)
        canvas.drawLine(padHPx, footerTop, w - padHPx, footerTop, dividerPaint)

        val footerCy = (footerTop + h) * 0.5f
        metaPaint.textAlign = Paint.Align.LEFT
        canvas.drawText(leftFooter, padHPx, footerCy - (metaPaint.ascent() + metaPaint.descent()) * 0.5f, metaPaint)
        drawPlay(canvas, w, footerCy)
    }

    private fun drawPlay(canvas: Canvas, w: Float, footerCy: Float) {
        val r = Metrics.dp(context, 12f)
        val cx = (w - padHPx).toInt() - r
        val cy = footerCy.toInt()
        play.setBounds(cx - r, cy - r, cx + r, cy + r)
        play.draw(canvas)
        val label = when (currentMatch()?.status) {
            KplMatchStatus.LIVE -> "进入"
            KplMatchStatus.FINISHED -> "回看"
            KplMatchStatus.UPCOMING -> "预约"
            null -> ""
        }
        if (label.isNotEmpty()) {
            metaPaint.textAlign = Paint.Align.RIGHT
            metaPaint.color = OKLCH.withAlpha(ColorTokens.Dark.inkOnStage, 0.72f)
            canvas.drawText(label, cx - r - Metrics.dpF(context, 4f), footerCy - (metaPaint.ascent() + metaPaint.descent()) * 0.5f, metaPaint)
            metaPaint.textAlign = Paint.Align.LEFT
        }
    }

    private fun drawTeamSide(canvas: Canvas, cx: Float, cy: Float, abbr: String, bmp: Bitmap?) {
        val half = crestSizePx * 0.5f
        val crestCy = cy - Metrics.dpF(context, 10f)
        crestRect.set(cx - half, crestCy - half, cx + half, crestCy + half)
        val r = Metrics.dpF(context, 13f)
        canvas.drawRoundRect(crestRect, r, r, crestWellPaint)
        canvas.drawRoundRect(crestRect, r, r, crestRimPaint)

        if (bmp != null && !bmp.isRecycled) {
            val pad = Metrics.dpF(context, 5f)
            crestRect.inset(pad, pad)
            srcRect.set(0, 0, bmp.width, bmp.height)
            canvas.drawBitmap(bmp, srcRect, crestRect, bitmapPaint)
        } else {
            val fm = font.also { teamPaint.getFontMetrics(it) }
            canvas.drawText(abbr, 0, minOf(abbr.length, 2), cx, crestCy - (fm.ascent + fm.descent) * 0.5f, teamPaint)
        }

        val fm = font.also { teamPaint.getFontMetrics(it) }
        canvas.drawText(abbr, 0, minOf(abbr.length, 6), cx, crestCy + half + Metrics.dpF(context, 16f) - (fm.ascent + fm.descent) * 0.2f, teamPaint)
    }

    override fun onInitializeAccessibilityNodeInfo(info: AccessibilityNodeInfo) {
        super.onInitializeAccessibilityNodeInfo(info)
        if (fixtures.size > 1) info.addAction(AccessibilityNodeInfo.AccessibilityAction(nextAction, "切换场次"))
    }

    override fun performAccessibilityAction(action: Int, arguments: android.os.Bundle?): Boolean {
        if (action != nextAction) return super.performAccessibilityAction(action, arguments)
        if (fixtures.size <= 1) return false
        nextFixture()
        return true
    }

    private fun nextFixture() {
        fixtureIndex = (fixtureIndex + 1) % fixtures.size
        refreshCrestsFromCache()
        invalidate()
    }

    override fun performClick(): Boolean {
        super.performClick()
        onLaunchOfficial?.invoke()
        return true
    }

    override fun onTouchEvent(event: MotionEvent): Boolean {
        if (event.actionMasked == MotionEvent.ACTION_DOWN) return true
        if (event.actionMasked == MotionEvent.ACTION_UP) {
            val footerTop = height - Metrics.dpF(context, 48f)
            if (fixtures.size <= 1 || (event.y >= footerTop && event.x >= width * 0.55f)) {
                performClick()
            } else if (fixtures.size > 1) nextFixture()
            return true
        }
        return super.onTouchEvent(event)
    }
}
