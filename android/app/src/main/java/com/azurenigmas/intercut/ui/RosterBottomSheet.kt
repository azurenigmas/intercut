package com.azurenigmas.intercut.ui

import android.content.Context
import android.view.accessibility.AccessibilityNodeInfo
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.RectF
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.view.Gravity
import android.view.MotionEvent
import android.view.View
import android.view.ViewGroup
import android.widget.EditText
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.TextView
import androidx.dynamicanimation.animation.FloatValueHolder
import androidx.dynamicanimation.animation.SpringAnimation
import androidx.recyclerview.widget.LinearLayoutManager
import androidx.recyclerview.widget.RecyclerView
import com.azurenigmas.intercut.design.ColorPalette
import com.azurenigmas.intercut.design.ColorTokens
import com.azurenigmas.intercut.design.Haptics
import com.azurenigmas.intercut.design.IconName
import com.azurenigmas.intercut.design.Metrics
import com.azurenigmas.intercut.design.Motion
import com.azurenigmas.intercut.design.OKLCH
import com.azurenigmas.intercut.design.Sfx
import com.azurenigmas.intercut.design.StrokeIconDrawable
import com.azurenigmas.intercut.design.Typography

/**
 * Two-detent roster drawer (58% / 92%) for adding/removing casters, starring favorites,
 * and switching groups in one tap. Zero AI-fluff subtitles.
 */
class RosterBottomSheet(
    context: Context,
    private val onToggleStageCaster: (RosterEntry) -> Unit,
    private val onToggleFavorite: (RosterEntry) -> Unit,
    private val onApplyGroup: (CasterGroup) -> Unit,
    private val onRefreshOnline: () -> Unit = {},
    private val onPasteLink: () -> Unit = {},
    private val onCreateGroup: () -> Unit = {},
    private val onEditGroup: (CasterGroup) -> Unit = {},
    private val onCreateGroupFromStage: () -> Unit = {},
    private val onDeleteGroup: (CasterGroup) -> Unit = {},
) : PhysicalSheetHost(context, halfRatio = 0.58f, fullRatio = 0.92f, twoDetents = true) {

    private var palette: ColorPalette = ColorTokens.Dark
    private var activeTab = 0 // 0=在线, 1=收藏, 2=主播组
    private var searchQuery = ""
    private var searchOpen = false
    private var catalog: List<RosterEntry> = emptyList()
    private var groups: List<CasterGroup> = emptyList()
    private var stageIds: Set<String> = emptySet()

    private val body = LinearLayout(context)
    private val segmentBar = SegmentedPillBar(context, arrayOf("在线", "收藏", "主播组")) { idx ->
        activeTab = idx
        syncGroupActionsVisibility()
        if (idx == 2 && searchOpen) {
            setSearchOpen(false)
        }
        searchBtn.visibility = if (idx == 2) INVISIBLE else VISIBLE
        refreshList()
    }
    private val searchIcon = StrokeIconDrawable(IconName.SEARCH, 0)
    private val refreshIcon = StrokeIconDrawable(IconName.REFRESH, 0)
    private val linkIcon = StrokeIconDrawable(IconName.LINK, 0)
    private val searchBtn = ImageView(context)
    private val refreshBtn = ImageView(context)
    private val pasteBtn = ImageView(context)
    private val searchInput = EditText(context)
    private val searchBg = GradientDrawable().apply {
        shape = GradientDrawable.RECTANGLE
        cornerRadius = Metrics.dpF(context, Metrics.RADIUS_TRACK)
    }
    private val groupActionsRow = LinearLayout(context)
    private val createGroupBtn = TextView(context)
    private val createGroupBg = GradientDrawable().apply {
        shape = GradientDrawable.RECTANGLE
        cornerRadius = Metrics.dpF(context, Metrics.RADIUS_PILL)
    }
    private val saveGroupBtn = TextView(context)
    private val saveGroupBg = GradientDrawable().apply {
        shape = GradientDrawable.RECTANGLE
        cornerRadius = Metrics.dpF(context, Metrics.RADIUS_PILL)
    }
    private val recycler = RecyclerView(context)
    private val adapter = RosterAdapter()

    init {
        body.orientation = LinearLayout.VERTICAL
        val padH = Metrics.dp(context, Metrics.SPACE_16)
        val header = LinearLayout(context).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(padH, Metrics.dp(context, 4f), Metrics.dp(context, 6f), Metrics.dp(context, 10f))
        }
        header.addView(segmentBar, LinearLayout.LayoutParams(0, Metrics.dp(context, Metrics.MIN_TOUCH_TARGET_DP), 1f))
        val iconPad = Metrics.dp(context, 13f)
        val btnSize = Metrics.dp(context, 44f)
        searchBtn.apply {
            contentDescription = "搜索"
            setImageDrawable(searchIcon)
            setPadding(iconPad, iconPad, iconPad, iconPad)
            setOnClickListener {
                Haptics.tick(it)
                setSearchOpen(!searchOpen)
            }
        }
        pasteBtn.apply {
            contentDescription = "粘贴直播间链接"
            setImageDrawable(linkIcon)
            setPadding(iconPad, iconPad, iconPad, iconPad)
            setOnClickListener {
                Haptics.tick(it)
                onPasteLink()
            }
        }
        refreshBtn.apply {
            contentDescription = "刷新开播状态"
            setImageDrawable(refreshIcon)
            setPadding(iconPad, iconPad, iconPad, iconPad)
            setOnClickListener {
                Haptics.tick(it)
                onRefreshOnline()
            }
        }
        header.addView(searchBtn, LinearLayout.LayoutParams(btnSize, btnSize))
        header.addView(pasteBtn, LinearLayout.LayoutParams(btnSize, btnSize))
        header.addView(refreshBtn, LinearLayout.LayoutParams(btnSize, btnSize))
        body.addView(header, LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT))

        // Compact inline search bar (hidden until toggled, zero idle clutter)
        Typography.rowTitle(searchInput)
        searchInput.hint = "主播名 / 平台"
        searchInput.background = searchBg
        searchInput.visibility = GONE
        searchInput.setSingleLine(true)
        searchInput.setPadding(Metrics.dp(context, 14f), 0, Metrics.dp(context, 14f), 0)
        searchInput.addTextChangedListener(object : android.text.TextWatcher {
            override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
            override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {
                searchQuery = s?.toString()?.trim().orEmpty()
                refreshList()
            }
            override fun afterTextChanged(s: android.text.Editable?) {}
        })
        body.addView(searchInput, LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, Metrics.dp(context, 42f)).apply {
            marginStart = padH
            marginEnd = padH
            bottomMargin = Metrics.dp(context, 10f)
        })

        // Group actions row (shown in 主播组 tab; "+ 新建组" always available even without playing)
        groupActionsRow.orientation = LinearLayout.HORIZONTAL
        groupActionsRow.gravity = Gravity.CENTER_VERTICAL
        groupActionsRow.visibility = GONE

        Typography.control(createGroupBtn)
        createGroupBtn.text = "+ 新建组"
        createGroupBtn.gravity = Gravity.CENTER
        createGroupBtn.background = createGroupBg
        createGroupBtn.setOnClickListener {
            Haptics.tick(it)
            onCreateGroup()
        }
        groupActionsRow.addView(createGroupBtn, LinearLayout.LayoutParams(0, Metrics.dp(context, 42f), 1f))

        Typography.control(saveGroupBtn)
        saveGroupBtn.text = "保存本场"
        saveGroupBtn.gravity = Gravity.CENTER
        saveGroupBtn.background = saveGroupBg
        saveGroupBtn.visibility = GONE
        saveGroupBtn.setOnClickListener {
            Haptics.tick(it)
            onCreateGroupFromStage()
        }
        groupActionsRow.addView(saveGroupBtn, LinearLayout.LayoutParams(0, Metrics.dp(context, 42f), 1f).apply {
            marginStart = Metrics.dp(context, 8f)
        })

        body.addView(groupActionsRow, LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT).apply {
            marginStart = padH
            marginEnd = padH
            bottomMargin = Metrics.dp(context, 10f)
        })

        recycler.layoutManager = LinearLayoutManager(context)
        recycler.adapter = adapter
        recycler.itemAnimator = null
        recycler.overScrollMode = View.OVER_SCROLL_NEVER
        recycler.clipToPadding = false
        recycler.setPadding(padH, 0, padH, Metrics.dp(context, 24f))
        body.addView(recycler, LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, 0, 1f))

        sheetContainer.addView(body, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
    }

    override fun onSizeChanged(w: Int, h: Int, oldw: Int, oldh: Int) {
        super.onSizeChanged(w, h, oldw, oldh)
        // On wide screens cap the two action buttons so they stay balanced
        // capsules instead of stretching across the whole drawer.
        val maxSpan = Metrics.dp(context, 560f)
        val side = if (w > maxSpan + Metrics.dp(context, 32f)) {
            (w - maxSpan) / 2
        } else {
            0
        }
        groupActionsRow.setPadding(side, 0, side, 0)
    }

    fun clearSearch() {
        if (searchOpen || searchQuery.isNotEmpty()) setSearchOpen(false)
    }

    private fun setSearchOpen(open: Boolean) {
        searchOpen = open
        searchInput.visibility = if (open) VISIBLE else GONE
        searchIcon.setColor(if (open) palette.accent else palette.inkPrimary)
        if (open) {
            searchInput.requestFocus()
        } else {
            searchInput.setText("")
            searchQuery = ""
            val imm = context.getSystemService(Context.INPUT_METHOD_SERVICE) as? android.view.inputmethod.InputMethodManager
            imm?.hideSoftInputFromWindow(searchInput.windowToken, 0)
        }
        refreshList()
    }

    override fun canContentScrollUp(): Boolean = recycler.canScrollVertically(-1)

    private fun syncGroupActionsVisibility() {
        groupActionsRow.visibility = if (activeTab == 2) VISIBLE else GONE
        saveGroupBtn.visibility = if (activeTab == 2 && stageIds.size >= 2) VISIBLE else GONE
    }

    fun setData(
        entries: List<RosterEntry>,
        casterGroups: List<CasterGroup>,
        activeStageIds: Set<String>,
    ) {
        catalog = entries
        groups = casterGroups
        stageIds = activeStageIds
        syncGroupActionsVisibility()
        refreshList()
    }

    override fun applyPalette(newPalette: ColorPalette) {
        super.applyPalette(newPalette)
        palette = newPalette
        segmentBar.applyPalette(newPalette)
        searchIcon.setColor(if (searchOpen) newPalette.accent else newPalette.inkPrimary)
        refreshIcon.setColor(newPalette.inkPrimary)
        linkIcon.setColor(newPalette.inkPrimary)
        searchBg.setColor(newPalette.surfaceTrack)
        searchInput.setTextColor(newPalette.inkPrimary)
        searchInput.setHintTextColor(newPalette.inkMuted)
        createGroupBg.setColor(newPalette.primaryActionBg)
        createGroupBtn.setTextColor(newPalette.primaryActionInk)
        saveGroupBg.setColor(newPalette.surfaceElevated)
        saveGroupBtn.setTextColor(newPalette.inkPrimary)
        for (i in 0 until recycler.childCount) {
            val holder = recycler.getChildViewHolder(recycler.getChildAt(i))
            val position = holder.bindingAdapterPosition
            if (position != RecyclerView.NO_POSITION) adapter.onBindViewHolder(holder, position)
        }
    }

    private fun refreshList() {
        val q = searchQuery.lowercase()
        val items: List<Any> = when (activeTab) {
            0 -> catalog.filter {
                q.isEmpty() || it.name.lowercase().contains(q) || PlatformLabels.shortName(it.platform).lowercase().contains(q)
            }.sortedByDescending { it.isOnline }
            1 -> catalog.filter {
                it.isFavorite && (q.isEmpty() || it.name.lowercase().contains(q) || PlatformLabels.shortName(it.platform).lowercase().contains(q))
            }.sortedByDescending { it.isOnline }
            else -> if (q.isEmpty()) groups else groups.filter { it.name.lowercase().contains(q) }
        }
        adapter.submit(items)
    }

    private inner class RosterAdapter : RecyclerView.Adapter<RecyclerView.ViewHolder>() {
        private var items: List<Any> = emptyList()
        private var liveItems: List<Any> = emptyList()
        private var previousStage = emptySet<String>()

        fun submit(next: List<Any>) {
            // Catalog entries are mutable. Compare snapshots, bind the live instances.
            liveItems = next
            val previous = items
            items = next.map { if (it is RosterEntry) it.copy() else it }
            if (previous.size != items.size || activeTab == 2) {
                notifyDataSetChanged()
            } else {
                for (i in items.indices) {
                    val item = items[i]
                    if (previous[i] != item || (item is RosterEntry &&
                        (item.id in previousStage) != (item.id in stageIds))) notifyItemChanged(i)
                }
            }
            previousStage = stageIds
        }

        override fun getItemViewType(position: Int): Int = if (items[position] is RosterEntry) 0 else 1

        override fun getItemCount(): Int = items.size

        override fun onCreateViewHolder(parent: ViewGroup, viewType: Int): RecyclerView.ViewHolder {
            return if (viewType == 0) {
                CasterHolder(RosterRowView(parent.context))
            } else {
                GroupHolder(GroupRowView(parent.context))
            }
        }

        override fun onViewAttachedToWindow(holder: RecyclerView.ViewHolder) {
            val position = holder.bindingAdapterPosition
            if (position != RecyclerView.NO_POSITION && holder.itemView.tag !== palette) {
                onBindViewHolder(holder, position)
            }
        }

        override fun onBindViewHolder(holder: RecyclerView.ViewHolder, position: Int) {
            holder.itemView.tag = palette
            when (holder) {
                is CasterHolder -> {
                    val entry = liveItems[position] as RosterEntry
                    holder.row.bind(entry, entry.id in stageIds, palette)
                }
                is GroupHolder -> {
                    val group = liveItems[position] as CasterGroup
                    val members = group.memberIds.mapNotNull { id -> catalog.find { it.id == id } }
                    holder.row.bind(group, members.map { it.name }, members.count { it.isOnline }, palette)
                }
            }
        }
    }

    private class CasterHolder(val row: RosterRowView) : RecyclerView.ViewHolder(row)
    private class GroupHolder(val row: GroupRowView) : RecyclerView.ViewHolder(row)

    private inner class RosterAvatarView(context: Context) : View(context) {
        private val avPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
        private val textPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            textSize = Metrics.dpF(context, 14f)
            typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
            textAlign = Paint.Align.CENTER
        }
        private val avRect = RectF()
        private val avRadius = Metrics.dpF(context, Metrics.RADIUS_AVATAR)
        private val fm = textPaint.fontMetrics
        private var initial = ""
        private var platform = com.azurenigmas.intercut.engine.Platform.HUYA
        private var online = false
        private var aura = ColorTokens.Dark.accent
        private var palette: ColorPalette = ColorTokens.Dark

        fun bind(entry: RosterEntry, p: ColorPalette) {
            initial = entry.name.take(1)
            platform = entry.platform
            online = entry.isOnline
            palette = p
            aura = p.auraFor(p.stableSlotFor(entry.id))
            invalidate()
        }

        override fun onDraw(canvas: Canvas) {
            val s = minOf(width, height).toFloat()
            if (s <= 0f) return
            val inset = Metrics.dpF(context, 1f)
            val badgeR = Metrics.dpF(context, 6.5f)
            val badgePad = Metrics.dpF(context, 4.5f)
            avRect.set(inset, inset, (s - badgePad).coerceAtLeast(inset + 1f), (s - badgePad).coerceAtLeast(inset + 1f))
            avPaint.color = if (online) OKLCH.withAlpha(aura, if (palette.isDark) 0.22f else 0.13f) else palette.surfaceTrack
            canvas.drawRoundRect(avRect, avRadius, avRadius, avPaint)
            textPaint.color = if (online) aura else palette.inkMuted
            canvas.drawText(initial, avRect.centerX(), avRect.centerY() - (fm.ascent + fm.descent) * 0.5f, textPaint)
            com.azurenigmas.intercut.design.PlatformBadgePainter.drawBadge(
                canvas = canvas,
                cx = s - badgeR * 1.25f,
                cy = s - badgeR * 1.25f,
                radius = badgeR,
                platform = platform,
                cutoutColor = palette.surface,
            )
        }
    }

    private inner class RosterRowView(context: Context) : LinearLayout(context) {
        private val bg = GradientDrawable().apply {
            shape = GradientDrawable.RECTANGLE
            cornerRadius = Metrics.dpF(context, Metrics.RADIUS_CARD)
        }
        private val avatar = RosterAvatarView(context)
        private val dot = View(context)
        private val dotBg = GradientDrawable().apply { shape = GradientDrawable.OVAL }
        private val nameView = TextView(context)
        private val metaView = TextView(context)
        private val starBtn = ImageView(context)
        private val actionBadge = ImageView(context)
        private val plus = StrokeIconDrawable(IconName.PLUS, 0)
        private val check = StrokeIconDrawable(IconName.CHECK, 0)
        private val filled = StrokeIconDrawable(IconName.STAR_FILLED, 0)
        private val outline = StrokeIconDrawable(IconName.STAR_OUTLINE, 0)
        private val badgeBg = GradientDrawable().apply {
            shape = GradientDrawable.RECTANGLE
            cornerRadius = Metrics.dpF(context, Metrics.RADIUS_PILL)
        }

        private var bound: RosterEntry? = null

        init {
            orientation = HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            background = bg
            val padH = Metrics.dp(context, 12f)
            setPadding(padH, 0, Metrics.dp(context, 10f), 0)
            layoutParams = RecyclerView.LayoutParams(LayoutParams.MATCH_PARENT, Metrics.dp(context, 64f)).apply {
                bottomMargin = Metrics.dp(context, 8f)
            }

            val avSz = Metrics.dp(context, 46f)
            avatar.importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO
            addView(avatar, LayoutParams(avSz, avSz).apply { marginEnd = Metrics.dp(context, 8f) })

            val col = LinearLayout(context).apply { orientation = VERTICAL }
            val nameRow = LinearLayout(context).apply {
                orientation = HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
            }
            dot.background = dotBg
            val dotSz = Metrics.dp(context, 6f)
            nameRow.addView(dot, LayoutParams(dotSz, dotSz).apply { marginEnd = Metrics.dp(context, 6f) })
            Typography.rowTitle(nameView)
            nameRow.addView(nameView, LayoutParams(LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT))
            Typography.meta(metaView)
            col.addView(nameRow)
            col.addView(metaView)
            addView(col, LayoutParams(0, LayoutParams.WRAP_CONTENT, 1f))

            starBtn.scaleType = ImageView.ScaleType.CENTER_INSIDE
            val sp = Metrics.dp(context, 14f)
            starBtn.setPadding(sp, sp, sp, sp)
            starBtn.setOnClickListener {
                val e = bound ?: return@setOnClickListener
                onToggleFavorite(e)
            }
            addView(starBtn, LayoutParams(Metrics.dp(context, 48f), Metrics.dp(context, 48f)))

            actionBadge.background = badgeBg
            val pad = Metrics.dp(context, 6f)
            actionBadge.setPadding(pad, pad, pad, pad)
            addView(actionBadge, LayoutParams(Metrics.dp(context, 30f), Metrics.dp(context, 30f)))

            setOnClickListener {
                val e = bound ?: return@setOnClickListener
                if (!e.isOnline && e.id !in stageIds) return@setOnClickListener
                onToggleStageCaster(e)
            }
        }

        fun bind(entry: RosterEntry, inStage: Boolean, p: ColorPalette) {
            bound = entry
            bg.setColor(p.surface)
            bg.setStroke(Metrics.dp(context, 0.75f).coerceAtLeast(1), p.cardStroke)
            avatar.bind(entry, p)
            dotBg.setColor(if (entry.isOnline) p.liveDot else p.inkMuted)

            nameView.text = entry.name
            nameView.setTextColor(if (entry.isOnline) p.inkPrimary else p.inkMuted)

            val stateLabel = when {
                entry.isOfficial && entry.isOnline -> "官方"
                entry.isOnline -> ""
                !entry.checked -> ""
                else -> "未开播"
            }
            val platform = PlatformLabels.shortName(entry.platform)
            metaView.text = if (stateLabel.isEmpty()) platform else "$platform · $stateLabel"
            isClickable = entry.isOnline || inStage
            dot.contentDescription = if (!entry.checked && !entry.isOnline) "核验中" else null
            metaView.setTextColor(if (entry.isOnline) p.inkSecondary else p.inkMuted)

            val starIcon = if (entry.isFavorite) filled else outline
            starIcon.setColor(if (entry.isFavorite) p.warning else p.inkMuted)
            starBtn.setImageDrawable(starIcon)
            starBtn.contentDescription = if (entry.isFavorite) "取消收藏 ${entry.name}" else "收藏 ${entry.name}"
            actionBadge.visibility = if (entry.isOnline || inStage) VISIBLE else GONE
            if (entry.isOnline || inStage) {
                val icon = if (inStage) check else plus
                icon.setColor(if (inStage) p.accent else p.inkPrimary)
                actionBadge.setImageDrawable(icon)
                actionBadge.contentDescription = if (inStage) "移出本场" else "加入"
                badgeBg.setColor(if (inStage) OKLCH.withAlpha(p.accent, 0.16f) else p.surfaceElevated)
            }
        }
    }

    private inner class GroupRowView(context: Context) : LinearLayout(context) {
        private val bg = GradientDrawable().apply {
            shape = GradientDrawable.RECTANGLE
            cornerRadius = Metrics.dpF(context, Metrics.RADIUS_CARD)
        }
        private val titleView = TextView(context)
        private val membersView = TextView(context)
        private val liveDotView = View(context)
        private val liveDotBg = GradientDrawable().apply { shape = GradientDrawable.OVAL }
        private val liveCountView = TextView(context)
        private val liveCountWrap = LinearLayout(context).apply {
            orientation = HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        private val editIcon = StrokeIconDrawable(IconName.SLIDERS, 0)
        private val editView = ImageView(context)
        private val playIcon = StrokeIconDrawable(IconName.PLAY, 0)
        private val actionView = ImageView(context)
        private var bound: CasterGroup? = null

        init {
            orientation = HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            background = bg
            setPadding(Metrics.dp(context, 14f), 0, Metrics.dp(context, 8f), 0)
            layoutParams = RecyclerView.LayoutParams(LayoutParams.MATCH_PARENT, Metrics.dp(context, 64f)).apply {
                bottomMargin = Metrics.dp(context, 8f)
            }

            val col = LinearLayout(context).apply { orientation = VERTICAL }
            Typography.rowTitle(titleView)
            titleView.maxLines = 1
            titleView.ellipsize = android.text.TextUtils.TruncateAt.END
            Typography.meta(membersView)
            membersView.maxLines = 1
            membersView.ellipsize = android.text.TextUtils.TruncateAt.END
            col.addView(titleView)
            col.addView(membersView)
            addView(col, LayoutParams(0, LayoutParams.WRAP_CONTENT, 1f))

            val dotSz = Metrics.dp(context, 6f)
            liveDotView.background = liveDotBg
            liveDotView.importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO
            liveCountWrap.addView(liveDotView, LayoutParams(dotSz, dotSz).apply { marginEnd = Metrics.dp(context, 5f) })
            Typography.meta(liveCountView)
            liveCountWrap.addView(liveCountView, LayoutParams(LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT))
            liveCountWrap.setPadding(Metrics.dp(context, 6f), 0, Metrics.dp(context, 6f), 0)
            addView(liveCountWrap, LayoutParams(LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT))

            editView.setImageDrawable(editIcon)
            editView.contentDescription = "编辑组"
            val iconPad = Metrics.dp(context, 9f)
            editView.setPadding(iconPad, iconPad, iconPad, iconPad)
            editView.setOnClickListener {
                val g = bound ?: return@setOnClickListener
                Haptics.tick(it)
                onEditGroup(g)
            }
            addView(editView, LayoutParams(Metrics.dp(context, 38f), Metrics.dp(context, 38f)))

            actionView.setImageDrawable(playIcon)
            actionView.importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO
            actionView.setPadding(iconPad, iconPad, iconPad, iconPad)
            addView(actionView, LayoutParams(Metrics.dp(context, 34f), Metrics.dp(context, 34f)))

            setOnClickListener {
                val g = bound ?: return@setOnClickListener
                onApplyGroup(g)
                dismiss()
            }
            setOnLongClickListener {
                val g = bound ?: return@setOnLongClickListener false
                Haptics.confirm(it)
                onDeleteGroup(g)
                true
            }
        }

        fun bind(group: CasterGroup, memberNames: List<String>, onlineCount: Int, p: ColorPalette) {
            bound = group
            bg.setColor(p.surface)
            bg.setStroke(Metrics.dp(context, 0.75f).coerceAtLeast(1), p.cardStroke)
            titleView.text = group.name
            titleView.setTextColor(p.inkPrimary)
            membersView.text = memberNames.joinToString(" · ").ifEmpty { "暂无成员" }
            membersView.setTextColor(p.inkSecondary)
            val totalCount = group.memberIds.size
            liveCountWrap.visibility = VISIBLE
            liveDotView.visibility = if (onlineCount > 0) VISIBLE else GONE
            liveDotBg.setColor(p.liveDot)
            liveCountView.text = "$onlineCount/$totalCount"
            liveCountView.setTextColor(if (onlineCount > 0) p.liveDot else p.inkMuted)
            editIcon.setColor(p.inkSecondary)
            playIcon.setColor(p.inkSecondary)
        }
    }
}

/**
 * Reusable spring-sliding segmented pill control (concentric radius, ControlSnap spring).
 */
class SegmentedPillBar(
    context: Context,
    private val labels: Array<String>,
    private val label: String = "",
    private val onSelected: (Int) -> Unit,
) : View(context) {
    private val padPx = Metrics.dpF(context, 3f)
    private val outerRadiusPx = Metrics.dpF(context, Metrics.RADIUS_TRACK)
    private val innerRadiusPx = Metrics.dpF(context, Metrics.innerRadiusDp(Metrics.RADIUS_TRACK, 3f))

    private var palette: ColorPalette = ColorTokens.Dark
    private var selectedIndex = 0
    private var thumbPos = 0f

    private val trackPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val thumbPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val textPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = Metrics.dpF(context, 14f)
        typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
        textAlign = Paint.Align.CENTER
        fontFeatureSettings = "tnum"
    }
    private val rect = RectF()
    private val thumbRect = RectF()

    private val spring = SpringAnimation(FloatValueHolder(0f)).apply {
        spring = Motion.ControlSnap.createForce(0f)
        minimumVisibleChange = 0.004f
        addUpdateListener { _, v, _ ->
            thumbPos = v
            invalidate()
        }
    }

    fun applyPalette(p: ColorPalette) {
        palette = p
        invalidate()
    }

    private val font = textPaint.fontMetrics
    private val actions = IntArray(labels.size) { generateViewId() }

    init {
        isFocusable = true
        contentDescription = describe(labels[selectedIndex])
    }

    private fun describe(value: String): String = if (label.isEmpty()) value else "$label $value"

    override fun onInitializeAccessibilityNodeInfo(info: AccessibilityNodeInfo) {
        super.onInitializeAccessibilityNodeInfo(info)
        info.className = "android.widget.RadioGroup"
        info.stateDescription = describe(labels[selectedIndex])
        for (i in labels.indices) if (i != selectedIndex) {
            info.addAction(AccessibilityNodeInfo.AccessibilityAction(actions[i], labels[i]))
        }
    }

    override fun performAccessibilityAction(action: Int, arguments: android.os.Bundle?): Boolean {
        val i = actions.indexOf(action)
        if (i < 0) return super.performAccessibilityAction(action, arguments)
        Sfx.tick()
        setSelected(i)
        onSelected(i)
        return true
    }

    override fun performClick(): Boolean {
        super.performClick()
        return true
    }

    fun setSelected(index: Int, animate: Boolean = true) {
        val clamped = index.coerceIn(0, labels.lastIndex)
        selectedIndex = clamped
        contentDescription = describe(labels[clamped])
        if (animate) {
            spring.setStartValue(thumbPos)
            spring.animateToFinalPosition(clamped.toFloat())
        } else {
            spring.cancel()
            thumbPos = clamped.toFloat()
            invalidate()
        }
    }

    override fun onDraw(canvas: Canvas) {
        val w = width.toFloat()
        val h = height.toFloat()
        if (w <= 0f || h <= 0f) return

        rect.set(0f, 0f, w, h)
        trackPaint.color = palette.surfaceTrack
        canvas.drawRoundRect(rect, outerRadiusPx, outerRadiusPx, trackPaint)

        val cellW = (w - padPx * 2f) / labels.size
        val left = padPx + thumbPos.coerceIn(0f, (labels.size - 1).toFloat()) * cellW
        thumbRect.set(left, padPx, left + cellW, h - padPx)
        thumbPaint.color = if (palette.isDark) palette.surfaceElevated else palette.surface
        if (!palette.isDark) {
            thumbPaint.setShadowLayer(Metrics.dpF(context, 3f), 0f, Metrics.dpF(context, 1f), ColorTokens.SHADOW_SOFT)
        } else {
            thumbPaint.clearShadowLayer()
        }
        canvas.drawRoundRect(thumbRect, innerRadiusPx, innerRadiusPx, thumbPaint)
        thumbPaint.clearShadowLayer()

        val fm = font
        val textY = h * 0.5f - (fm.ascent + fm.descent) * 0.5f
        for (i in labels.indices) {
            val cx = padPx + cellW * (i + 0.5f)
            textPaint.color = if (i == selectedIndex) palette.inkPrimary else palette.inkSecondary
            canvas.drawText(labels[i], cx, textY, textPaint)
        }
    }

    override fun onTouchEvent(event: MotionEvent): Boolean {
        if (event.actionMasked == MotionEvent.ACTION_DOWN) return true
        if (event.actionMasked == MotionEvent.ACTION_UP) {
            performClick()
            val idx = ((event.x / width.coerceAtLeast(1)) * labels.size).toInt().coerceIn(0, labels.lastIndex)
            if (idx != selectedIndex) {
                Haptics.tick(this)
                Sfx.tick()
                setSelected(idx, animate = true)
                onSelected(idx)
            }
            return true
        }
        return super.onTouchEvent(event)
    }
}
