package com.azurenigmas.intercut.ui

import android.content.Context
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.RectF
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.text.Editable
import android.text.TextUtils
import android.text.TextWatcher
import android.view.Gravity
import android.view.View
import android.view.inputmethod.InputMethodManager
import android.widget.EditText
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import com.azurenigmas.intercut.design.ColorPalette
import com.azurenigmas.intercut.design.ColorTokens
import com.azurenigmas.intercut.design.Haptics
import com.azurenigmas.intercut.design.IconName
import com.azurenigmas.intercut.design.Metrics
import com.azurenigmas.intercut.design.OKLCH
import com.azurenigmas.intercut.design.PlatformBadgePainter
import com.azurenigmas.intercut.design.StrokeIconDrawable
import com.azurenigmas.intercut.design.Typography
import com.azurenigmas.intercut.engine.Platform
import com.azurenigmas.intercut.engine.PreferenceWeight

/**
 * Mobile-adapted group creator & editor matching desktop library.go/preferences.go invariants:
 * - Works without an active stage session (1+ members allowed)
 * - Auto-names "主播组 N", supports renaming with duplicate/empty validation
 * - Per-group independent preference weights (低 / 中 / 高) when >= 2 non-official members
 * - Mobile thumb-friendly Up/Down reorder & tap-to-toggle instead of desktop drag-and-drop
 * - Explicit Delete button (TRASH icon) wired to 6s Undo bar
 */
class GroupEditorSheet(
    context: Context,
    private val onSaveGroup: (editingId: String?, name: String, members: List<String>, preferences: Map<String, PreferenceWeight>) -> String?,
    private val onDeleteGroup: (CasterGroup) -> Unit,
) : PhysicalSheetHost(context, halfRatio = 0.86f, fullRatio = 0.94f, twoDetents = true) {

    private var palette: ColorPalette = ColorTokens.Dark
    private var editingGroup: CasterGroup? = null
    private var catalog: List<RosterEntry> = emptyList()
    private val selectedIds = mutableListOf<String>()
    private val selectedPrefs = mutableMapOf<String, PreferenceWeight>()
    private var searchQuery = ""

    private val body = LinearLayout(context)
    private val titleView = TextView(context)
    private val deleteIcon = StrokeIconDrawable(IconName.TRASH, 0)
    private val deleteBtn = ImageView(context)
    private val saveBtn = TextView(context)
    private val saveBtnBg = GradientDrawable().apply {
        shape = GradientDrawable.RECTANGLE
        cornerRadius = Metrics.dpF(context, Metrics.RADIUS_PILL)
    }

    private val scrollView = ScrollView(context)
    private val contentCol = LinearLayout(context)

    private val nameInput = EditText(context)
    private val nameBg = GradientDrawable().apply {
        shape = GradientDrawable.RECTANGLE
        cornerRadius = Metrics.dpF(context, Metrics.RADIUS_TRACK)
    }
    private val errorView = TextView(context)

    private val selectedHeader = TextView(context)
    private val selectedCol = LinearLayout(context)
    private val catalogHeader = TextView(context)
    private val searchInput = EditText(context)
    private val searchBg = GradientDrawable().apply {
        shape = GradientDrawable.RECTANGLE
        cornerRadius = Metrics.dpF(context, Metrics.RADIUS_TRACK)
    }
    private val catalogCol = LinearLayout(context)

    init {
        val padH = Metrics.dp(context, Metrics.SPACE_16)
        body.orientation = LinearLayout.VERTICAL

        val header = LinearLayout(context).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(padH, Metrics.dp(context, 4f), padH, Metrics.dp(context, 10f))
        }
        Typography.title(titleView)
        header.addView(titleView, LinearLayout.LayoutParams(0, LayoutParams.WRAP_CONTENT, 1f))

        deleteBtn.apply {
            contentDescription = "删除组"
            setImageDrawable(deleteIcon)
            val pad = Metrics.dp(context, 12f)
            setPadding(pad, pad, pad, pad)
            setOnClickListener {
                val target = editingGroup ?: return@setOnClickListener
                Haptics.confirm(it)
                hideKeyboard()
                dismiss()
                onDeleteGroup(target)
            }
        }
        header.addView(deleteBtn, LinearLayout.LayoutParams(Metrics.dp(context, 44f), Metrics.dp(context, 44f)).apply {
            marginEnd = Metrics.dp(context, 6f)
        })

        Typography.control(saveBtn)
        saveBtn.text = "保存"
        saveBtn.gravity = Gravity.CENTER
        saveBtn.background = saveBtnBg
        saveBtn.minWidth = Metrics.dp(context, 64f)
        saveBtn.setPadding(Metrics.dp(context, 16f), 0, Metrics.dp(context, 16f), 0)
        saveBtn.setOnClickListener {
            val err = onSaveGroup(editingGroup?.id, nameInput.text.toString(), selectedIds.toList(), selectedPrefs.toMap())
            if (err != null) {
                Haptics.confirm(it)
                errorView.text = err
                errorView.visibility = VISIBLE
            } else {
                Haptics.tick(it)
                errorView.visibility = GONE
                hideKeyboard()
                dismiss()
            }
        }
        header.addView(saveBtn, LinearLayout.LayoutParams(LayoutParams.WRAP_CONTENT, Metrics.dp(context, 38f)))
        body.addView(header)

        contentCol.orientation = LinearLayout.VERTICAL
        contentCol.setPadding(padH, Metrics.dp(context, 4f), padH, Metrics.dp(context, 28f))

        Typography.rowTitle(nameInput)
        nameInput.hint = "组名"
        nameInput.setSingleLine(true)
        nameInput.background = nameBg
        nameInput.setPadding(Metrics.dp(context, 14f), 0, Metrics.dp(context, 14f), 0)
        nameInput.addTextChangedListener(object : TextWatcher {
            override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
            override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {
                if (errorView.visibility == VISIBLE) errorView.visibility = GONE
            }
            override fun afterTextChanged(s: Editable?) {}
        })
        contentCol.addView(nameInput, LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, Metrics.dp(context, 46f)))

        Typography.meta(errorView)
        errorView.visibility = GONE
        errorView.setPadding(Metrics.dp(context, 4f), Metrics.dp(context, 6f), 0, 0)
        contentCol.addView(errorView)

        Typography.meta(selectedHeader)
        selectedHeader.setPadding(Metrics.dp(context, 2f), Metrics.dp(context, 16f), 0, Metrics.dp(context, 8f))
        contentCol.addView(selectedHeader)

        selectedCol.orientation = LinearLayout.VERTICAL
        contentCol.addView(selectedCol)

        Typography.meta(catalogHeader)
        catalogHeader.text = "添加主播"
        catalogHeader.setPadding(Metrics.dp(context, 2f), Metrics.dp(context, 18f), 0, Metrics.dp(context, 8f))
        contentCol.addView(catalogHeader)

        Typography.rowTitle(searchInput)
        searchInput.hint = "主播名 / 平台"
        searchInput.setSingleLine(true)
        searchInput.background = searchBg
        searchInput.setPadding(Metrics.dp(context, 14f), 0, Metrics.dp(context, 14f), 0)
        searchInput.addTextChangedListener(object : TextWatcher {
            override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
            override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {
                searchQuery = s?.toString()?.trim().orEmpty()
                rebuildCatalogList()
            }
            override fun afterTextChanged(s: Editable?) {}
        })
        contentCol.addView(searchInput, LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, Metrics.dp(context, 42f)).apply {
            bottomMargin = Metrics.dp(context, 10f)
        })

        catalogCol.orientation = LinearLayout.VERTICAL
        contentCol.addView(catalogCol)

        scrollView.overScrollMode = View.OVER_SCROLL_NEVER
        scrollView.addView(contentCol, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT))
        body.addView(scrollView, LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, 0, 1f))
        sheetContainer.addView(body, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
    }

    override fun canContentScrollUp(): Boolean = scrollView.canScrollVertically(-1)

    override fun dismiss() {
        hideKeyboard()
        super.dismiss()
    }

    fun openCreate(
        allEntries: List<RosterEntry>,
        suggestedName: String,
        initialMemberIds: List<String> = emptyList(),
        initialPrefs: Map<String, PreferenceWeight> = emptyMap(),
    ) {
        editingGroup = null
        catalog = allEntries
        selectedIds.clear()
        selectedIds.addAll(initialMemberIds.distinct())
        selectedPrefs.clear()
        selectedPrefs.putAll(initialPrefs.filterKeys { it in selectedIds })
        searchQuery = ""
        searchInput.setText("")
        titleView.text = "新建主播组"
        deleteBtn.visibility = GONE
        nameInput.setText(suggestedName)
        nameInput.setSelection(nameInput.text.length)
        errorView.visibility = GONE
        rebuildAll()
        scrollView.scrollTo(0, 0)
        open()
    }

    fun openEdit(allEntries: List<RosterEntry>, group: CasterGroup) {
        editingGroup = group
        catalog = allEntries
        selectedIds.clear()
        selectedIds.addAll(group.memberIds.distinct())
        selectedPrefs.clear()
        selectedPrefs.putAll(group.preferences)
        searchQuery = ""
        searchInput.setText("")
        titleView.text = "编辑主播组"
        deleteBtn.visibility = VISIBLE
        nameInput.setText(group.name)
        nameInput.setSelection(nameInput.text.length)
        errorView.visibility = GONE
        rebuildAll()
        scrollView.scrollTo(0, 0)
        open()
    }

    override fun applyPalette(newPalette: ColorPalette) {
        super.applyPalette(newPalette)
        palette = newPalette
        titleView.setTextColor(newPalette.inkPrimary)
        deleteIcon.setColor(newPalette.danger)
        saveBtnBg.setColor(newPalette.primaryActionBg)
        saveBtn.setTextColor(newPalette.primaryActionInk)
        nameBg.setColor(newPalette.surfaceTrack)
        nameInput.setTextColor(newPalette.inkPrimary)
        nameInput.setHintTextColor(newPalette.inkMuted)
        errorView.setTextColor(newPalette.danger)
        selectedHeader.setTextColor(newPalette.inkSecondary)
        catalogHeader.setTextColor(newPalette.inkSecondary)
        searchBg.setColor(newPalette.surfaceTrack)
        searchInput.setTextColor(newPalette.inkPrimary)
        searchInput.setHintTextColor(newPalette.inkMuted)
        rebuildAll()
    }

    fun hideKeyboard() {
        val imm = context.getSystemService(Context.INPUT_METHOD_SERVICE) as? InputMethodManager
        val token = nameInput.windowToken ?: searchInput.windowToken ?: windowToken
        imm?.hideSoftInputFromWindow(token, 0)
        nameInput.clearFocus()
        searchInput.clearFocus()
    }

    private fun rebuildAll() {
        rebuildSelectedList()
        rebuildCatalogList()
    }

    private fun rebuildSelectedList() {
        selectedCol.removeAllViews()
        selectedHeader.text = "已选成员 (${selectedIds.size})"
        if (selectedIds.isNotEmpty() && errorView.visibility == VISIBLE && errorView.text == "请至少选择一位主播") {
            errorView.visibility = GONE
        }
        if (selectedIds.isEmpty()) {
            val empty = TextView(context).apply {
                Typography.meta(this)
                text = "请在下方勾选主播"
                setTextColor(palette.inkMuted)
                setPadding(Metrics.dp(context, 4f), Metrics.dp(context, 8f), 0, Metrics.dp(context, 8f))
            }
            selectedCol.addView(empty)
            return
        }
        val nonOfficialCount = selectedIds.count { id -> catalog.find { it.id == id }?.isOfficial == false }
        val showPrefs = nonOfficialCount >= 2

        val gap = Metrics.dp(context, 8f)
        for ((idx, id) in selectedIds.withIndex()) {
            val entry = catalog.find { it.id == id }
            val name = entry?.name ?: id
            val platform = entry?.platform ?: Platform.HUYA
            val isOfficial = entry?.isOfficial == true
            val cardBg = GradientDrawable().apply {
                shape = GradientDrawable.RECTANGLE
                cornerRadius = Metrics.dpF(context, Metrics.RADIUS_CARD)
                setColor(palette.surface)
                setStroke(Metrics.dp(context, 0.75f).coerceAtLeast(1), palette.cardStroke)
            }
            val card = LinearLayout(context).apply {
                orientation = LinearLayout.VERTICAL
                background = cardBg
                setPadding(Metrics.dp(context, 12f), Metrics.dp(context, 10f), Metrics.dp(context, 8f), Metrics.dp(context, 10f))
            }
            val top = LinearLayout(context).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
            }
            val av = MiniAvatarView(context, name.take(1), platform, palette.stableSlotFor(id), palette, true)
            top.addView(av, LinearLayout.LayoutParams(Metrics.dp(context, 40f), Metrics.dp(context, 40f)).apply {
                marginEnd = Metrics.dp(context, 6f)
            })
            val label = TextView(context).apply {
                Typography.rowTitle(this)
                text = name
                setTextColor(palette.inkPrimary)
                maxLines = 1
                ellipsize = TextUtils.TruncateAt.END
            }
            top.addView(label, LinearLayout.LayoutParams(0, LayoutParams.WRAP_CONTENT, 1f))

            if (idx > 0) {
                top.addView(iconBtn(IconName.CHEVRON_UP, "上移") {
                    selectedIds.removeAt(idx)
                    selectedIds.add(idx - 1, id)
                    rebuildSelectedList()
                })
            }
            if (idx < selectedIds.lastIndex) {
                top.addView(iconBtn(IconName.CHEVRON_DOWN, "下移") {
                    selectedIds.removeAt(idx)
                    selectedIds.add(idx + 1, id)
                    rebuildSelectedList()
                })
            }
            top.addView(iconBtn(IconName.CLOSE, "移出") {
                selectedIds.remove(id)
                selectedPrefs.remove(id)
                rebuildAll()
            })
            card.addView(top)

            if (showPrefs && !isOfficial) {
                val cur = selectedPrefs[id] ?: PreferenceWeight.DEFAULT
                val bar = SegmentedPillBar(context, arrayOf("低", "中", "高")) { seg ->
                    val next = when (seg) {
                        0 -> PreferenceWeight.LESS
                        2 -> PreferenceWeight.MORE
                        else -> PreferenceWeight.DEFAULT
                    }
                    if (next == PreferenceWeight.DEFAULT) selectedPrefs.remove(id) else selectedPrefs[id] = next
                }
                bar.applyPalette(palette)
                bar.setSelected(when (cur) {
                    PreferenceWeight.LESS -> 0
                    PreferenceWeight.MORE -> 2
                    else -> 1
                }, animate = false)
                val prefRow = LinearLayout(context).apply {
                    orientation = LinearLayout.HORIZONTAL
                    gravity = Gravity.CENTER_VERTICAL
                    setPadding(Metrics.dp(context, 46f), Metrics.dp(context, 8f), Metrics.dp(context, 4f), 0)
                }
                val prefLbl = TextView(context).apply {
                    Typography.meta(this)
                    text = "出场偏好"
                    setTextColor(palette.inkSecondary)
                }
                prefRow.addView(prefLbl, LinearLayout.LayoutParams(0, LayoutParams.WRAP_CONTENT, 1f))
                prefRow.addView(bar, LinearLayout.LayoutParams(Metrics.dp(context, 136f), Metrics.dp(context, 30f)))
                card.addView(prefRow)
            }

            selectedCol.addView(card, LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT).apply {
                if (idx > 0) topMargin = gap
            })
        }
    }

    private fun rebuildCatalogList() {
        catalogCol.removeAllViews()
        val q = searchQuery.lowercase()
        val filtered = catalog.filter {
            q.isEmpty() || it.name.lowercase().contains(q) || PlatformLabels.shortName(it.platform).lowercase().contains(q)
        }.sortedWith(compareByDescending<RosterEntry> { it.id in selectedIds }.thenByDescending { it.isOnline }.thenByDescending { it.isFavorite })

        val gap = Metrics.dp(context, 6f)
        for ((i, entry) in filtered.withIndex()) {
            val isSelected = entry.id in selectedIds
            val rowBg = GradientDrawable().apply {
                shape = GradientDrawable.RECTANGLE
                cornerRadius = Metrics.dpF(context, Metrics.RADIUS_CARD)
                setColor(palette.surface)
                setStroke(Metrics.dp(context, 0.75f).coerceAtLeast(1), palette.cardStroke)
            }
            val row = LinearLayout(context).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
                background = rowBg
                setPadding(Metrics.dp(context, 12f), 0, Metrics.dp(context, 10f), 0)
                setOnClickListener {
                    Haptics.tick(it)
                    if (isSelected) {
                        selectedIds.remove(entry.id)
                        selectedPrefs.remove(entry.id)
                    } else {
                        selectedIds.add(entry.id)
                    }
                    rebuildAll()
                }
            }
            val av = MiniAvatarView(context, entry.name.take(1), entry.platform, palette.stableSlotFor(entry.id), palette, entry.isOnline)
            row.addView(av, LinearLayout.LayoutParams(Metrics.dp(context, 40f), Metrics.dp(context, 40f)).apply {
                marginEnd = Metrics.dp(context, 6f)
            })
            val textCol = LinearLayout(context).apply { orientation = LinearLayout.VERTICAL }
            val nameV = TextView(context).apply {
                Typography.rowTitle(this)
                text = entry.name
                setTextColor(if (entry.isOnline) palette.inkPrimary else palette.inkSecondary)
                maxLines = 1
                ellipsize = TextUtils.TruncateAt.END
            }
            val metaV = TextView(context).apply {
                Typography.meta(this)
                text = buildString {
                    append(PlatformLabels.shortName(entry.platform))
                    if (entry.isOfficial) append(" · 官方")
                    if (entry.isOnline) append(" · 在线")
                }
                setTextColor(if (entry.isOnline) palette.liveDot else palette.inkMuted)
            }
            textCol.addView(nameV)
            textCol.addView(metaV)
            row.addView(textCol, LinearLayout.LayoutParams(0, LayoutParams.WRAP_CONTENT, 1f))

            val checkBg = GradientDrawable().apply {
                shape = GradientDrawable.OVAL
                setColor(if (isSelected) OKLCH.withAlpha(palette.accent, 0.16f) else palette.surfaceElevated)
            }
            val checkIcon = StrokeIconDrawable(if (isSelected) IconName.CHECK else IconName.PLUS, if (isSelected) palette.accent else palette.inkPrimary)
            val checkBtn = ImageView(context).apply {
                background = checkBg
                setImageDrawable(checkIcon)
                val p = Metrics.dp(context, 7f)
                setPadding(p, p, p, p)
                importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO
            }
            row.addView(checkBtn, LinearLayout.LayoutParams(Metrics.dp(context, 30f), Metrics.dp(context, 30f)))

            catalogCol.addView(row, LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, Metrics.dp(context, 56f)).apply {
                if (i > 0) topMargin = gap
            })
        }
    }

    private fun iconBtn(icon: IconName, desc: String, onClick: () -> Unit): ImageView {
        val drawable = StrokeIconDrawable(icon, palette.inkSecondary)
        return ImageView(context).apply {
            contentDescription = desc
            setImageDrawable(drawable)
            val p = Metrics.dp(context, 9f)
            setPadding(p, p, p, p)
            layoutParams = LinearLayout.LayoutParams(Metrics.dp(context, 38f), Metrics.dp(context, 38f))
            setOnClickListener {
                Haptics.tick(it)
                onClick()
            }
        }
    }

    private class MiniAvatarView(
        context: Context,
        private val initial: String,
        private val platform: Platform,
        private val slot: Int,
        private val p: ColorPalette,
        private val online: Boolean,
    ) : View(context) {
        private val paint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
        private val textPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            textSize = Metrics.dpF(context, 13f)
            typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
            textAlign = Paint.Align.CENTER
        }
        private val rect = RectF()

        override fun onDraw(canvas: Canvas) {
            val w = width.toFloat()
            val h = height.toFloat()
            val aura = p.auraFor(slot)
            val badgeR = Metrics.dpF(context, 6.2f)
            val badgeInset = Metrics.dpF(context, 4.5f)
            val topOff = Metrics.dpF(context, 2f)
            val avH = (h - badgeInset).coerceAtLeast(1f)
            rect.set(0f, topOff, (w - badgeInset).coerceAtLeast(1f), (topOff + avH).coerceAtMost(h - Metrics.dpF(context, 2.5f)))
            paint.color = if (online) OKLCH.withAlpha(aura, if (p.isDark) 0.22f else 0.14f) else p.surfaceTrack
            canvas.drawRoundRect(rect, Metrics.dpF(context, 10f), Metrics.dpF(context, 10f), paint)
            textPaint.color = if (online) aura else p.inkMuted
            val fm = textPaint.fontMetrics
            canvas.drawText(initial, rect.centerX(), rect.centerY() - (fm.ascent + fm.descent) * 0.5f, textPaint)
            val badgeCx = (w - badgeR * 1.25f).coerceAtLeast(rect.centerX())
            val badgeCy = (h - badgeR * 1.25f).coerceAtLeast(rect.centerY())
            PlatformBadgePainter.drawBadge(
                canvas = canvas,
                cx = badgeCx,
                cy = badgeCy,
                radius = badgeR,
                platform = platform,
                cutoutColor = p.surface,
            )
        }
    }
}
