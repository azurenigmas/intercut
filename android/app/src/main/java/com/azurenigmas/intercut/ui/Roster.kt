package com.azurenigmas.intercut.ui

import com.azurenigmas.intercut.engine.CasterSource
import com.azurenigmas.intercut.engine.Platform
import com.azurenigmas.intercut.engine.PreferenceWeight
import com.azurenigmas.intercut.engine.RoomVerification

data class RosterEntry(
    val id: String,
    val name: String,
    val platform: Platform,
    val roomUrl: String,
    val isOfficial: Boolean = false,
    var isOnline: Boolean = false,
    var checked: Boolean = false,
    var isFavorite: Boolean = false,
) {
    fun toCasterSource(): CasterSource = CasterSource(
        id = id,
        name = name,
        platform = platform,
        roomUrl = roomUrl,
        isOfficial = isOfficial,
        preference = PreferenceWeight.DEFAULT,
        verification = if (isOfficial) RoomVerification.OFFICIAL else RoomVerification.UNKNOWN,
    )
}

data class CasterGroup(
    val id: String,
    val name: String,
    val memberIds: List<String>,
    val preferences: Map<String, PreferenceWeight> = emptyMap(),
)

object PlatformLabels {
    fun shortName(platform: Platform): String = when (platform) {
        Platform.HUYA -> "虎牙"
        Platform.DOUYU -> "斗鱼"
        Platform.DOUYIN -> "抖音"
        Platform.BILIBILI -> "B站"
    }

    fun mobileLoginUrl(platform: Platform): String = when (platform) {
        Platform.HUYA -> "https://m.huya.com/"
        Platform.DOUYU -> "https://m.douyu.com/"
        Platform.DOUYIN -> "https://live.douyin.com/"
        Platform.BILIBILI -> "https://passport.bilibili.com/h5-app/passport/login"
    }

    fun detectFromUrl(text: String): Platform? {
        val lower = text.lowercase()
        return when {
            "huya.com" in lower -> Platform.HUYA
            "douyu.com" in lower -> Platform.DOUYU
            "douyin.com" in lower -> Platform.DOUYIN
            "bilibili.com" in lower || "b23.tv" in lower -> Platform.BILIBILI
            else -> null
        }
    }
}

object SystemRoster {
    fun load(context: android.content.Context): List<RosterEntry> {
        val prefs = context.getSharedPreferences("stage", android.content.Context.MODE_PRIVATE)
        val rows = org.json.JSONArray(context.assets.open("roster.example.json").bufferedReader().use { it.readText() })
        val catalog = mutableListOf<RosterEntry>()
        for (i in 0 until rows.length()) {
            val row = rows.getJSONObject(i)
            val url = row.getString("url")
            val platform = PlatformLabels.detectFromUrl(url) ?: continue
            val prefix = if (platform == Platform.BILIBILI) "bili" else platform.name.lowercase()
            val id = "$prefix:${url.trimEnd('/').substringAfterLast('/')}"
            catalog.add(RosterEntry(id, row.getString("name"), platform, url,
                row.optBoolean("official"), isFavorite = prefs.getBoolean(id, false)))
        }
        return catalog.distinctBy { it.id }
    }

    fun initialGroups(): List<CasterGroup> = listOf(
        CasterGroup("g1", "KPL 常用二路", listOf("douyu:36252", "huya:30256303", "douyin:63592101250")),
        CasterGroup("g2", "专业复盘组", listOf("huya:660002", "huya:29004628", "huya:375343")),
        CasterGroup("g3", "整活观赛组", listOf("douyu:36252", "douyin:dehua66888", "bili:23908644")),
    )

    private const val GROUPS_KEY = "groups.v1"

    /** Generates "主播组 1", "主播组 2", ... matching internal/ui/shell/library.go:256-265. */
    fun nextGroupName(groups: List<CasterGroup>): String {
        val taken = groups.map { it.name.trim().lowercase() }.toSet()
        var n = 1
        while (true) {
            val candidate = "主播组 $n"
            if (candidate.lowercase() !in taken) return candidate
            n++
        }
    }

    /** Validates group name per internal/ui/shell/library.go:250-278. Returns error or null. */
    fun validateGroupName(rawName: String, groups: List<CasterGroup>, editingId: String?): String? {
        val name = rawName.trim()
        if (name.isEmpty()) return "请输入组名"
        if (groups.any { it.id != editingId && it.name.trim().equals(name, ignoreCase = true) }) {
            return "组名已存在"
        }
        return null
    }

    /** Pure copy-on-write upsert matching library.go:249-306. Returns (nextList, savedGroup) or error string. */
    fun upsertGroup(
        groups: List<CasterGroup>,
        editingId: String?,
        rawName: String,
        rawMembers: List<String>,
        rawPreferences: Map<String, PreferenceWeight>,
    ): Pair<List<CasterGroup>, CasterGroup>? {
        val trimmed = rawName.trim().ifEmpty {
            if (editingId != null) return null
            nextGroupName(groups)
        }
        if (validateGroupName(trimmed, groups, editingId) != null) return null
        val members = rawMembers.filter { it.isNotBlank() }.distinct()
        if (editingId == null && members.isEmpty()) return null
        val prefs = rawPreferences.filter { (k, v) -> k in members && v != PreferenceWeight.DEFAULT }
        val id = editingId ?: "u_${System.currentTimeMillis()}"
        val saved = CasterGroup(id, trimmed, members, prefs)
        val idx = groups.indexOfFirst { it.id == id }
        val next = groups.toMutableList()
        if (idx >= 0) next[idx] = saved else next.add(0, saved)
        return next to saved
    }

    /** Updates one member's per-group preference weight matching library.go:229-247. */
    fun withGroupPreference(
        groups: List<CasterGroup>,
        groupId: String,
        memberId: String,
        weight: PreferenceWeight,
    ): List<CasterGroup> {
        val idx = groups.indexOfFirst { it.id == groupId }
        if (idx < 0 || memberId !in groups[idx].memberIds) return groups
        val g = groups[idx]
        val prefs = g.preferences.toMutableMap()
        if (weight == PreferenceWeight.DEFAULT) prefs.remove(memberId) else prefs[memberId] = weight
        val next = groups.toMutableList()
        next[idx] = g.copy(preferences = prefs)
        return next
    }

    /** Restores a deleted group if ID/name doesn't collide, matching library.go:199-211. */
    fun restoreGroup(groups: List<CasterGroup>, group: CasterGroup, index: Int): List<CasterGroup>? {
        if (groups.any { it.id == group.id }) return groups
        if (groups.any { it.name.trim().equals(group.name.trim(), ignoreCase = true) }) return null
        val next = groups.toMutableList()
        next.add(index.coerceIn(0, next.size), group)
        return next
    }

    fun loadGroups(context: android.content.Context): List<CasterGroup> {
        val raw = context.getSharedPreferences("stage", android.content.Context.MODE_PRIVATE)
            .getString(GROUPS_KEY, null) ?: return initialGroups()
        return runCatching {
            val arr = org.json.JSONArray(raw)
            (0 until arr.length()).mapNotNull { i ->
                val obj = arr.optJSONObject(i) ?: return@mapNotNull null
                val id = obj.optString("id").takeIf { it.isNotBlank() } ?: return@mapNotNull null
                val name = obj.optString("name").takeIf { it.isNotBlank() } ?: return@mapNotNull null
                val membersArr = obj.optJSONArray("members") ?: return@mapNotNull null
                val members = (0 until membersArr.length()).mapNotNull { j ->
                    membersArr.optString(j).takeIf { it.isNotBlank() }
                }.distinct()
                val prefsObj = obj.optJSONObject("preferences")
                val prefs = mutableMapOf<String, PreferenceWeight>()
                if (prefsObj != null) {
                    val keys = prefsObj.keys()
                    while (keys.hasNext()) {
                        val k = keys.next()
                        if (k !in members) continue
                        when (prefsObj.optString(k)) {
                            "less" -> prefs[k] = PreferenceWeight.LESS
                            "more" -> prefs[k] = PreferenceWeight.MORE
                        }
                    }
                }
                if (members.isEmpty()) null else CasterGroup(id, name, members, prefs)
            }
        }.getOrDefault(initialGroups())
    }

    fun saveGroups(context: android.content.Context, groups: List<CasterGroup>) {
        val arr = org.json.JSONArray()
        for (g in groups) {
            arr.put(org.json.JSONObject().apply {
                put("id", g.id)
                put("name", g.name)
                put("members", org.json.JSONArray(g.memberIds.distinct()))
                if (g.preferences.isNotEmpty()) {
                    val prefsObj = org.json.JSONObject()
                    for ((k, v) in g.preferences) {
                        if (k !in g.memberIds || v == PreferenceWeight.DEFAULT) continue
                        prefsObj.put(k, if (v == PreferenceWeight.LESS) "less" else "more")
                    }
                    if (prefsObj.length() > 0) put("preferences", prefsObj)
                }
            })
        }
        context.getSharedPreferences("stage", android.content.Context.MODE_PRIVATE)
            .edit().putString(GROUPS_KEY, arr.toString()).apply()
    }
}
