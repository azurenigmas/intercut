package com.azurenigmas.intercut.ui

import android.content.Context
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.RectF
import android.graphics.Typeface
import android.text.TextPaint
import android.text.TextUtils
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.InsetDrawable
import android.view.Gravity
import android.view.MotionEvent
import android.view.View
import android.widget.HorizontalScrollView
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import com.azurenigmas.intercut.data.KplBoardSnapshot
import com.azurenigmas.intercut.design.ColorPalette
import com.azurenigmas.intercut.design.ColorTokens
import android.view.accessibility.AccessibilityNodeInfo
import com.azurenigmas.intercut.design.IconName
import com.azurenigmas.intercut.design.IntercutSignatureView
import com.azurenigmas.intercut.design.Metrics
import com.azurenigmas.intercut.design.OKLCH
import com.azurenigmas.intercut.design.PlatformBadgePainter
import com.azurenigmas.intercut.design.StrokeIconDrawable
import com.azurenigmas.intercut.design.Typography

/**
 * Production-grade Lobby screen (Direction A):
 * - Top editorial bar: real handwritten Intercut signature + 1-tap Sun/Moon toggle + Settings
 * - Hero: live Tencent KPL Match Center card
 * - Horizontal precision group cards with stacked OKLCH avatar clusters
 * - Unified Telegram-style grouped list card of live KPL co-streamers with real platform emblems
 */
class LobbyView(
    context: Context,
    private val onToggleLightDark: () -> Unit,
    private val onOpenSettings: () -> Unit,
    private val onLaunchOfficial: () -> Unit,
    private val onLaunchGroup: (CasterGroup) -> Unit,
    private val onWatchCaster: (RosterEntry) -> Unit,
    private val onToggleFavorite: (RosterEntry) -> Unit,
    private val onPasteLink: () -> Unit = {},
    private val onCreateGroup: () -> Unit = {},
    private val onEditGroup: (CasterGroup) -> Unit = {},
) : ScrollView(context) {

    val heroCard = KplHeroCard(context)

    private val rootCol = LinearLayout(context)
    private val signatureView = IntercutSignatureView(context)
    private val pasteBtn = ImageView(context)
    private val pasteBtnBg = GradientDrawable().apply { shape = GradientDrawable.OVAL }
    private val themeBtn = ImageView(context)
    private val themeBtnBg = GradientDrawable().apply { shape = GradientDrawable.OVAL }
    private val settingsBtn = ImageView(context)
    private val settingsBtnBg = GradientDrawable().apply { shape = GradientDrawable.OVAL }
    private val linkIcon = StrokeIconDrawable(IconName.LINK, 0)
    private val sunIcon = StrokeIconDrawable(IconName.SUN, 0)
    private val moonIcon = StrokeIconDrawable(IconName.MOON, 0)
    private val settingsIcon = StrokeIconDrawable(IconName.SETTINGS, 0)

    private val groupsTitle = TextView(context)
    private val addGroupBtn = ImageView(context)
    private val addGroupBtnBg = GradientDrawable().apply { shape = GradientDrawable.OVAL }
    private val addGroupIcon = StrokeIconDrawable(IconName.FOLDER_PLUS, 0)
    private val groupsScroller = HorizontalScrollView(context)
    private val groupsRow = LinearLayout(context)

    private val castersTitle = TextView(context)
    private val filterBar = SegmentedPillBar(context, arrayOf("全部", "收藏")) { idx ->
        favoritesOnly = idx == 1
        rebuildCasterGroupCard()
    }
    private val castersCard = LinearLayout(context)
    private val castersCardBg = GradientDrawable().apply {
        shape = GradientDrawable.RECTANGLE
        cornerRadius = Metrics.dpF(context, Metrics.RADIUS_CARD)
    }

    private var palette: ColorPalette = ColorTokens.Dark
    private var catalog: List<RosterEntry> = emptyList()
    private var groups: List<CasterGroup> = emptyList()
    private var activeStageIds: Set<String> = emptySet()
    private var stageSessionActive: Boolean = false
    private var favoritesOnly: Boolean = false

    private val groupCards = mutableListOf<GroupCardView>()
    private val casterRows = mutableListOf<LobbyCasterRow>()
    private val listDividers = mutableListOf<View>()

    init {
        isVerticalScrollBarEnabled = false
        overScrollMode = View.OVER_SCROLL_NEVER
        clipToPadding = false

        rootCol.orientation = LinearLayout.VERTICAL
        val padH = Metrics.dp(context, Metrics.SPACE_16)

        // 1. Editorial top bar: Intercut handwritten signature + circular icon buttons
        val topBar = LinearLayout(context).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(padH, Metrics.dp(context, 10f), padH, Metrics.dp(context, 12f))
        }
        topBar.addView(
            signatureView,
            LinearLayout.LayoutParams(Metrics.dp(context, 106f), Metrics.dp(context, 34f)),
        )
        topBar.addView(View(context), LinearLayout.LayoutParams(0, 1, 1f))

        val iconBtnSz = Metrics.dp(context, 48f)
        val iconPad = Metrics.dp(context, 14f)
        val inset = Metrics.dp(context, 5f)
        pasteBtn.apply {
            contentDescription = "粘贴直播间链接"
            background = InsetDrawable(pasteBtnBg, inset)
            scaleType = ImageView.ScaleType.CENTER_INSIDE
            setImageDrawable(linkIcon)
            setPadding(iconPad, iconPad, iconPad, iconPad)
            setOnClickListener { onPasteLink() }
        }
        topBar.addView(pasteBtn, LinearLayout.LayoutParams(iconBtnSz, iconBtnSz))

        themeBtn.apply {
            background = InsetDrawable(themeBtnBg, inset)
            scaleType = ImageView.ScaleType.CENTER_INSIDE
            setPadding(iconPad, iconPad, iconPad, iconPad)
            setOnClickListener {
                onToggleLightDark()
            }
        }
        topBar.addView(
            themeBtn,
            LinearLayout.LayoutParams(iconBtnSz, iconBtnSz),
        )

        settingsBtn.apply {
            contentDescription = "设置"
            background = InsetDrawable(settingsBtnBg, inset)
            scaleType = ImageView.ScaleType.CENTER_INSIDE
            setImageDrawable(settingsIcon)
            setPadding(iconPad, iconPad, iconPad, iconPad)
            setOnClickListener {
                onOpenSettings()
            }
        }
        topBar.addView(settingsBtn, LinearLayout.LayoutParams(iconBtnSz, iconBtnSz))
        rootCol.addView(topBar, LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT))

        // 2. Hero KPL Match Center Card
        heroCard.onLaunchOfficial = onLaunchOfficial
        rootCol.addView(
            heroCard,
            LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT).apply {
                marginStart = padH
                marginEnd = padH
            },
        )

        // 3. Groups Section
        val groupsHeader = LinearLayout(context).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(padH + Metrics.dp(context, 2f), Metrics.dp(context, 16f), padH, Metrics.dp(context, 8f))
        }
        Typography.rowTitle(groupsTitle)
        groupsTitle.text = "主播组"
        groupsHeader.addView(groupsTitle, LinearLayout.LayoutParams(0, LayoutParams.WRAP_CONTENT, 1f))
        addGroupBtn.apply {
            contentDescription = "新建主播组"
            background = InsetDrawable(addGroupBtnBg, inset)
            scaleType = ImageView.ScaleType.CENTER_INSIDE
            setImageDrawable(addGroupIcon)
            setPadding(iconPad, iconPad, iconPad, iconPad)
            setOnClickListener { onCreateGroup() }
        }
        groupsHeader.addView(addGroupBtn, LinearLayout.LayoutParams(iconBtnSz, iconBtnSz))
        rootCol.addView(groupsHeader, LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT))

        groupsRow.orientation = LinearLayout.HORIZONTAL
        groupsRow.setPadding(padH, 0, padH, Metrics.dp(context, 2f))
        groupsScroller.isHorizontalScrollBarEnabled = false
        groupsScroller.overScrollMode = View.OVER_SCROLL_NEVER
        groupsScroller.clipToPadding = false
        groupsScroller.addView(groupsRow)
        rootCol.addView(groupsScroller, LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT))

        // 4. Co-streamers Section (Unified Telegram-style grouped card)
        val castersHeader = LinearLayout(context).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(padH + Metrics.dp(context, 2f), Metrics.dp(context, 20f), padH, Metrics.dp(context, 10f))
        }
        Typography.rowTitle(castersTitle)
        castersTitle.text = "主播"
        castersHeader.addView(castersTitle, LinearLayout.LayoutParams(0, LayoutParams.WRAP_CONTENT, 1f))
        castersHeader.addView(filterBar, LinearLayout.LayoutParams(Metrics.dp(context, 106f), Metrics.dp(context, 48f)))
        rootCol.addView(castersHeader, LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT))

        castersCard.orientation = LinearLayout.VERTICAL
        castersCard.background = castersCardBg
        castersCard.clipToOutline = true
        rootCol.addView(
            castersCard,
            LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT).apply {
                marginStart = padH
                marginEnd = padH
            },
        )

        addView(rootCol, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT))
    }

    fun setSystemPadding(topPx: Int, bottomPx: Int) {
        setPadding(0, topPx, 0, bottomPx + Metrics.dp(context, 100f))
    }

    fun setKplBoard(board: KplBoardSnapshot?) {
        heroCard.setBoard(board)
    }

    fun updateData(
        entries: List<RosterEntry>,
        casterGroups: List<CasterGroup>,
        stageIds: Set<String>,
        hasActiveStage: Boolean,
        activeId: String?,
    ) {
        catalog = entries
        val stageEntry = if (hasActiveStage) entries.firstOrNull { it.id == activeId }
            else entries.firstOrNull { it.isOfficial && it.isOnline }
        heroCard.setStageName(stageEntry?.name)
        groups = casterGroups
        activeStageIds = stageIds
        stageSessionActive = hasActiveStage
        rebuildGroupCards()
        rebuildCasterGroupCard()
    }

    fun applyPalette(newPalette: ColorPalette) {
        palette = newPalette
        val strokePx = Metrics.dp(context, 0.75f).coerceAtLeast(1)

        signatureView.setInkColor(newPalette.inkPrimary)
        themeBtnBg.setColor(newPalette.surface)
        themeBtnBg.setStroke(strokePx, newPalette.cardStroke)
        settingsBtnBg.setColor(newPalette.surface)
        settingsBtnBg.setStroke(strokePx, newPalette.cardStroke)

        themeBtn.contentDescription = if (newPalette.isDark) "浅色" else "深色"
        if (newPalette.isDark) {
            sunIcon.setColor(newPalette.inkPrimary)
            themeBtn.setImageDrawable(sunIcon)
        } else {
            moonIcon.setColor(newPalette.inkPrimary)
            themeBtn.setImageDrawable(moonIcon)
        }
        pasteBtnBg.setColor(newPalette.surface)
        pasteBtnBg.setStroke(strokePx, newPalette.cardStroke)
        linkIcon.setColor(newPalette.inkPrimary)
        settingsIcon.setColor(newPalette.inkPrimary)

        heroCard.applyPalette(newPalette)
        groupsTitle.setTextColor(newPalette.inkPrimary)
        addGroupBtnBg.setColor(newPalette.surface)
        addGroupBtnBg.setStroke(strokePx, newPalette.cardStroke)
        addGroupIcon.setColor(newPalette.inkPrimary)
        castersTitle.setTextColor(newPalette.inkPrimary)
        filterBar.applyPalette(newPalette)

        castersCardBg.setColor(newPalette.surface)
        castersCardBg.setStroke(strokePx, newPalette.cardStroke)
        groupCards.forEach { it.applyPalette(newPalette) }
        casterRows.forEach { it.applyPalette(newPalette) }
        listDividers.forEach { it.setBackgroundColor(newPalette.divider) }
    }

    private fun rebuildGroupCards() {
        while (groupCards.size > groups.size) {
            groupsRow.removeView(groupCards.removeAt(groupCards.lastIndex))
        }
        for ((i, group) in groups.withIndex()) {
            val card = groupCards.getOrNull(i) ?: GroupCardView(context).also { view ->
                groupCards.add(view)
                groupsRow.addView(view, LinearLayout.LayoutParams(
                    Metrics.dp(context, 174f), Metrics.dp(context, 84f)
                ).apply { if (i > 0) marginStart = Metrics.dp(context, 10f) })
                view.setOnClickListener { groups.getOrNull(i)?.let(onLaunchGroup) }
                view.setOnLongClickListener {
                    val target = groups.getOrNull(i) ?: return@setOnLongClickListener false
                    com.azurenigmas.intercut.design.Haptics.confirm(it)
                    onEditGroup(target)
                    true
                }
            }
            val members = group.memberIds.mapNotNull { id -> catalog.find { it.id == id } }
            card.bind(group, members, palette)
        }
    }

    private fun rebuildCasterGroupCard() {
        val filtered = catalog.filter { !favoritesOnly || it.isFavorite }.sortedByDescending { it.isOnline }
        for ((i, entry) in filtered.withIndex()) {
            val row = casterRows.getOrNull(i) ?: LobbyCasterRow(context).also { view ->
                if (i > 0) {
                    val divider = View(context).apply { setBackgroundColor(palette.divider) }
                    listDividers.add(divider)
                    castersCard.addView(divider, LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, 1).apply {
                        marginStart = Metrics.dp(context, 68f)
                    })
                }
                casterRows.add(view)
                view.onTapRow = onWatchCaster
                view.onTapStar = onToggleFavorite
                castersCard.addView(view, LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, Metrics.dp(context, 64f)))
            }
            row.bind(entry, palette.stableSlotFor(entry.id), entry.id in activeStageIds, stageSessionActive, palette)
        }
        casterRows.forEachIndexed { index, view ->
            view.visibility = if (index < filtered.size) VISIBLE else GONE
            if (index > 0) listDividers[index - 1].visibility = view.visibility
        }
    }
}

/**
 * Horizontal precision group card (174dp x 84dp) with Telegram-style stacked avatars.
 */
private class GroupCardView(context: Context) : View(context) {
    private val radiusPx = Metrics.dpF(context, Metrics.RADIUS_CARD)
    private val strokePx = Metrics.dpF(context, 0.75f)
    private val padPx = Metrics.dpF(context, 14f)
    private val avSizePx = Metrics.dpF(context, 28f)
    private val avStepPx = Metrics.dpF(context, 20f)

    private var palette: ColorPalette = ColorTokens.Dark
    private var group: CasterGroup? = null
    private var initials = emptyList<String>()
    private var onlineCount = 0
    private var countLabel = ""

    private val bgPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val strokePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = strokePx
    }
    private val cutoutPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = Metrics.dpF(context, 3.0f)
    }
    private val dotPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val titlePaint = TextPaint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 14.5f)
        typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
    }
    private val subPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 12f)
        typeface = Typeface.create("sans-serif", Typeface.NORMAL)
        fontFeatureSettings = "tnum"
    }
    private val avTextPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 11.5f)
        typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
        textAlign = Paint.Align.CENTER
    }
    private val subPaintMetrics = subPaint.fontMetrics
    private val rect = RectF()
    private val avTextPaintMetrics = avTextPaint.fontMetrics
    private val avRect = RectF()
    private var cachedNameKey = ""
    private var cachedNameW = -1f
    private var cachedName = ""

    fun bind(g: CasterGroup, memberList: List<RosterEntry>, p: ColorPalette) {
        group = g
        initials = memberList.take(3).map { it.name.take(1) }
        onlineCount = memberList.count { it.isOnline }
        val totalCount = g.memberIds.size
        countLabel = "$onlineCount/$totalCount"
        contentDescription = g.name + " " + memberList.joinToString("、") { it.name }
        cachedNameKey = ""
        palette = p
        invalidate()
    }

    fun applyPalette(p: ColorPalette) {
        palette = p
        invalidate()
    }

    override fun onDraw(canvas: Canvas) {
        val g = group ?: return
        val w = width.toFloat()
        val h = height.toFloat()
        if (w <= 0f || h <= 0f) return

        rect.set(0f, 0f, w, h)
        bgPaint.color = palette.surface
        canvas.drawRoundRect(rect, radiusPx, radiusPx, bgPaint)
        val inset = strokePx * 0.5f
        rect.set(inset, inset, w - inset, h - inset)
        strokePaint.color = palette.cardStroke
        canvas.drawRoundRect(rect, radiusPx - inset, radiusPx - inset, strokePaint)

        // Top row: stacked overlapping opaque OKLCH avatars (up to 3)
        val avTop = padPx
        val avCorner = Metrics.dpF(context, 9f)
        val fm = avTextPaintMetrics
        cutoutPaint.color = palette.surface
        for (i in initials.indices) {
            val aura = palette.auraFor(i)
            val left = padPx + i * avStepPx
            avRect.set(left, avTop, left + avSizePx, avTop + avSizePx)
            // Blend against opaque surface so overlapping avatars never turn muddy.
            bgPaint.color = androidx.core.graphics.ColorUtils.blendARGB(
                palette.surface, aura, if (palette.isDark) 0.28f else 0.16f
            )
            canvas.drawRoundRect(avRect, avCorner, avCorner, bgPaint)
            canvas.drawRoundRect(avRect, avCorner, avCorner, cutoutPaint)
            avTextPaint.color = aura
            canvas.drawText(
                initials[i],
                avRect.centerX(),
                avRect.centerY() - (fm.ascent + fm.descent) * 0.5f,
                avTextPaint,
            )
        }

        // Top-right live count badge
        subPaint.color = if (onlineCount > 0) palette.liveDot else palette.inkMuted
        subPaint.textAlign = Paint.Align.RIGHT
        val sFm = subPaintMetrics
        val countCy = avTop + avSizePx * 0.5f
        canvas.drawText(countLabel, w - padPx, countCy - (sFm.ascent + sFm.descent) * 0.5f, subPaint)
        if (onlineCount > 0) {
            dotPaint.color = palette.liveDot
            val dotX = w - padPx - subPaint.measureText(countLabel) - Metrics.dpF(context, 6f)
            canvas.drawCircle(dotX, countCy, Metrics.dpF(context, 2.8f), dotPaint)
        }

        titlePaint.color = palette.inkPrimary
        val availNameW = (w - padPx * 2f).coerceAtLeast(Metrics.dpF(context, 32f))
        if (cachedNameKey != g.name || cachedNameW != availNameW) {
            cachedNameKey = g.name
            cachedNameW = availNameW
            cachedName = TextUtils.ellipsize(g.name, titlePaint, availNameW, TextUtils.TruncateAt.END).toString()
        }
        canvas.drawText(cachedName, padPx, h - padPx, titlePaint)
    }
}

/**
 * Pure Canvas grouped list row (64dp) inside the unified Lobby casters card.
 * Zero View nesting, 120Hz smooth scrolling, authentic platform micro-emblem.
 */
internal class LobbyCasterRow(context: Context) : View(context) {
    var onTapRow: ((RosterEntry) -> Unit)? = null
    var onTapStar: ((RosterEntry) -> Unit)? = null

    private val padHPx = Metrics.dpF(context, 14f)
    private val avSizePx = Metrics.dpF(context, 42f)
    private val avRadiusPx = Metrics.dpF(context, 13f)

    private var palette: ColorPalette = ColorTokens.Dark
    private var entry: RosterEntry? = null
    private var slotIndex = 0
    private var inStage = false
    private var hasActiveStage = false

    private val avPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val avTextPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 14.5f)
        typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
        textAlign = Paint.Align.CENTER
    }
    private val namePaint = TextPaint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 15f)
        typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
    }
    private val metaPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 12f)
        typeface = Typeface.create("sans-serif", Typeface.NORMAL)
        fontFeatureSettings = "tnum"
    }
    private val dotPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val plus = StrokeIconDrawable(IconName.PLUS, 0)
    private val check = StrokeIconDrawable(IconName.CHECK, 0)
    private var initial = ""
    private var status = ""
    private val favoriteAction = View.generateViewId()
    private var starDown = false

    private val starOutline = StrokeIconDrawable(IconName.STAR_OUTLINE, 0)
    private val starFilled = StrokeIconDrawable(IconName.STAR_FILLED, 0)
    private val avTextPaintMetrics = avTextPaint.fontMetrics
    private val avRect = RectF()
    private var cachedNameKey = ""
    private var cachedNameW = -1f
    private var cachedName = ""

    fun bind(
        entry: RosterEntry,
        slotColorIndex: Int,
        inStage: Boolean,
        hasActiveStage: Boolean,
        currentPalette: ColorPalette,
    ) {
        initial = entry.name.take(1)
        status = when {
            entry.isOnline -> if (entry.isOfficial) "官方" else ""
            entry.checked -> "未开播"
            else -> ""
        }
        val action = when {
            !entry.isOnline -> status.ifEmpty { "核验中" }
            inStage -> "本场"
            hasActiveStage -> "加入"
            else -> "观看"
        }
        contentDescription = "${entry.name}，${PlatformLabels.shortName(entry.platform)}，$action"
        isFocusable = true
        isClickable = entry.isOnline
        this.entry = entry
        this.slotIndex = slotColorIndex
        this.inStage = inStage
        this.hasActiveStage = hasActiveStage
        this.palette = currentPalette
        invalidate()
    }

    fun applyPalette(p: ColorPalette) {
        palette = p
        invalidate()
    }

    override fun onDraw(canvas: Canvas) {
        val e = entry ?: return
        val w = width.toFloat()
        val h = height.toFloat()
        if (w <= 0f || h <= 0f) return

        val aura = palette.auraFor(slotIndex)
        val avTop = (h - avSizePx) * 0.5f
        avRect.set(padHPx, avTop, padHPx + avSizePx, avTop + avSizePx)
        avPaint.color = if (e.isOnline) {
            OKLCH.withAlpha(aura, if (palette.isDark) 0.22f else 0.13f)
        } else {
            palette.surfaceTrack
        }
        canvas.drawRoundRect(avRect, avRadiusPx, avRadiusPx, avPaint)

        avTextPaint.color = if (e.isOnline) aura else palette.inkMuted
        val avFm = avTextPaintMetrics
        canvas.drawText(
            initial,
            avRect.centerX(),
            avRect.centerY() - (avFm.ascent + avFm.descent) * 0.5f,
            avTextPaint,
        )

        // Authentic platform emblem pinned to avatar corner
        PlatformBadgePainter.drawBadge(
            canvas = canvas,
            cx = avRect.right - Metrics.dpF(context, 2f),
            cy = avRect.bottom - Metrics.dpF(context, 2f),
            radius = Metrics.dpF(context, 7.2f),
            platform = e.platform,
            cutoutColor = palette.surface,
        )

        // The full row opens playback. Only show a stage action for an existing session.
        val rightBound = if (hasActiveStage && e.isOnline) {
            val icon = if (inStage) check else plus
            icon.setColor(if (inStage) palette.accent else palette.inkPrimary)
            val cx = (w - padHPx - Metrics.dpF(context, 18f)).toInt()
            val cy = (h * 0.5f).toInt()
            val r = Metrics.dp(context, 11f)
            icon.setBounds(cx - r, cy - r, cx + r, cy + r)
            icon.draw(canvas)
            w - padHPx - Metrics.dpF(context, 48f)
        } else w - padHPx

        val starSz = Metrics.dp(context, 18f)
        val starCx = (rightBound - Metrics.dpF(context, 18f)).toInt()
        val starCy = (h * 0.5f).toInt()
        val starDrawable = if (e.isFavorite) {
            starFilled.apply { setColor(palette.warning) }
        } else {
            starOutline.apply { setColor(palette.inkMuted) }
        }
        starDrawable.setBounds(starCx - starSz / 2, starCy - starSz / 2, starCx + starSz / 2, starCy + starSz / 2)
        starDrawable.draw(canvas)

        // Name & platform live status
        val textX = avRect.right + Metrics.dpF(context, 12f)
        namePaint.color = if (e.isOnline) palette.inkPrimary else palette.inkMuted
        val mid = h * 0.5f
        val availW = (starCx - Metrics.dpF(context, 24f) - (textX + Metrics.dpF(context, 12f))).coerceAtLeast(Metrics.dpF(context, 32f))
        if (cachedNameKey != e.name || cachedNameW != availW) {
            cachedNameKey = e.name
            cachedNameW = availW
            cachedName = TextUtils.ellipsize(e.name, namePaint, availW, TextUtils.TruncateAt.END).toString()
        }
        canvas.save()
        canvas.clipRect(textX, 0f, starCx - Metrics.dpF(context, 24f), h)
        val avFmHalf = (namePaint.ascent() + namePaint.descent()) * 0.5f
        dotPaint.color = if (e.isOnline) palette.liveDot else palette.surfaceTrack
        if (status.isEmpty()) {
            val titleBaseline = mid - avFmHalf
            canvas.drawCircle(textX + Metrics.dpF(context, 3f), mid, Metrics.dpF(context, 3f), dotPaint)
            canvas.drawText(cachedName, textX + Metrics.dpF(context, 12f), titleBaseline, namePaint)
        } else {
            val titleBaseline = mid - Metrics.dpF(context, 3.5f)
            val dotCy = titleBaseline + avFmHalf
            canvas.drawCircle(textX + Metrics.dpF(context, 3f), dotCy, Metrics.dpF(context, 3f), dotPaint)
            canvas.drawText(cachedName, textX + Metrics.dpF(context, 12f), titleBaseline, namePaint)
            metaPaint.color = if (e.isOnline) palette.inkSecondary else palette.inkMuted
            canvas.drawText(status, textX + Metrics.dpF(context, 12f), mid + Metrics.dpF(context, 14f), metaPaint)
        }
        canvas.restore()
    }

    override fun onInitializeAccessibilityNodeInfo(info: AccessibilityNodeInfo) {
        super.onInitializeAccessibilityNodeInfo(info)
        val label = if (entry?.isFavorite == true) "取消收藏" else "收藏"
        info.addAction(AccessibilityNodeInfo.AccessibilityAction(favoriteAction, label))
    }

    override fun performAccessibilityAction(action: Int, arguments: android.os.Bundle?): Boolean {
        if (action != favoriteAction) return super.performAccessibilityAction(action, arguments)
        val e = entry ?: return false
        onTapStar?.invoke(e)
        return true
    }

    override fun performClick(): Boolean {
        val e = entry ?: return false
        if (!e.isOnline) return false
        super.performClick()
        onTapRow?.invoke(e)
        return true
    }

    override fun onTouchEvent(event: MotionEvent): Boolean {
        val e = entry ?: return false
        val center = width - padHPx - Metrics.dpF(context, if (hasActiveStage && e.isOnline) 66f else 18f)
        val star = kotlin.math.abs(event.x - center) <= Metrics.dpF(context, 24f)
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                starDown = star
                return true
            }
            MotionEvent.ACTION_UP -> {
                if (star && starDown) onTapStar?.invoke(e)
                else if (!star && !starDown) performClick()
                return true
            }
            else -> return true
        }
    }
}
