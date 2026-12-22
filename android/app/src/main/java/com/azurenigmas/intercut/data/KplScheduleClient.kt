package com.azurenigmas.intercut.data

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.util.LruCache
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLEncoder
import java.text.SimpleDateFormat
import java.util.Calendar
import java.util.Locale
import java.util.TimeZone

enum class KplMatchStatus {
    UPCOMING,
    LIVE,
    FINISHED,
}

enum class KplMatchWindow {
    UNKNOWN,
    CHECKING,
    OUTSIDE,
    LIVE,
    NEAR,
}

data class KplTeam(
    val name: String,
    val abbr: String,
    val iconUrl: String,
    val score: Int,
    val win: Boolean,
) {
    val shortName: String
        get() = abbr.ifBlank { name.ifBlank { "待定" } }
}

data class KplMatch(
    val id: String,
    val league: String,
    val stage: String,
    val startTimeMs: Long,
    val status: KplMatchStatus,
    val bo: Int,
    val teamA: KplTeam,
    val teamB: KplTeam,
    val endTimeMs: Long = 0L,
)

data class KplBoardSnapshot(
    val leagueName: String,
    val featured: KplMatch?,
    val todayMatches: List<KplMatch>,
    val upcomingMatches: List<KplMatch>,
    val fromNetwork: Boolean,
    val window: KplMatchWindow = KplMatchWindow.UNKNOWN,
    val fetchedAtMs: Long = System.currentTimeMillis(),
)

/**
 * Fetches public KPL schedule from Tencent's official leaguesite endpoint
 * (exact same public API as internal/kpl/board.go) and caches team crest bitmaps in RAM.
 */
object KplScheduleClient {
    private const val ENDPOINT = "https://prod.comp.smoba.qq.com/leaguesite/"
    private val beijingTz: TimeZone = TimeZone.getTimeZone("GMT+08:00")

    private val crestCache by lazy { object : LruCache<String, Bitmap>(32) {} }

    fun cachedCrest(url: String): Bitmap? = if (url.isBlank()) null else crestCache.get(url)

    @Volatile var lastWindow: KplMatchWindow = KplMatchWindow.CHECKING
        private set
    @Volatile private var lastWindowAtMs: Long = 0L
    @Volatile private var allWindowMatches: List<KplMatch> = emptyList()

    /** Exact boundary rules from internal/kpl/schedule.go window(). */
    internal fun evaluateWindow(games: List<KplMatch>, nowMs: Long): KplMatchWindow {
        var result = KplMatchWindow.OUTSIDE
        for (g in games) {
            val ageMs = nowMs - g.startTimeMs
            when (g.status) {
                KplMatchStatus.LIVE -> {
                    if (ageMs in -30L * 60_000L..8L * 3_600_000L) return KplMatchWindow.LIVE
                }
                KplMatchStatus.UPCOMING -> {
                    if (ageMs in -10L * 60_000L..30L * 60_000L) result = KplMatchWindow.NEAR
                }
                KplMatchStatus.FINISHED -> {
                    if (g.endTimeMs >= g.startTimeMs && nowMs >= g.endTimeMs && nowMs - g.endTimeMs <= 10L * 60_000L) {
                        result = KplMatchWindow.NEAR
                    }
                }
            }
        }
        return result
    }

    /** Re-evaluates cached matches at nowMs; expires after 4 minutes without refresh. */
    fun currentWindow(nowMs: Long = System.currentTimeMillis()): KplMatchWindow {
        if (lastWindowAtMs == 0L) return KplMatchWindow.CHECKING
        if (nowMs - lastWindowAtMs > 4L * 60_000L) return KplMatchWindow.UNKNOWN
        return evaluateWindow(allWindowMatches, nowMs)
    }

    suspend fun loadCrest(url: String): Bitmap? = withContext(Dispatchers.IO) {
        if (!url.startsWith("https://")) return@withContext null
        crestCache.get(url)?.let { return@withContext it }
        runCatching {
            val conn = (URL(url).openConnection() as HttpURLConnection).apply {
                connectTimeout = 4000
                readTimeout = 4000
                instanceFollowRedirects = true
            }
            try {
                if (conn.responseCode != 200) return@runCatching null
                val bytes = conn.inputStream.use { it.readBytes() }
                val bmp = BitmapFactory.decodeByteArray(bytes, 0, bytes.size) ?: return@runCatching null
                crestCache.put(url, bmp)
                bmp
            } finally {
                conn.disconnect()
            }
        }.getOrNull()
    }

    suspend fun fetchBoard(): KplBoardSnapshot? = withContext(Dispatchers.IO) {
        runCatching {
            val leagues = fetchJsonArray("${ENDPOINT}leagues/open") ?: return@runCatching null
            val nowMs = System.currentTimeMillis()
            val todayStart = startOfBeijingDay(nowMs)
            val windowEnd = todayStart + 7L * 86_400_000L

            data class LeagueSpan(val id: String, val name: String, val startMs: Long, val endMs: Long)

            val active = mutableListOf<LeagueSpan>()
            var latestEnded: LeagueSpan? = null
            var latestEndMs = 0L

            for (i in 0 until leagues.length()) {
                val obj = leagues.optJSONObject(i) ?: continue
                val id = obj.optString("league_id").trim()
                val name = obj.optString("league_name").trim()
                if (id.isEmpty() || name.isEmpty() || "测试" in name) continue
                val startMs = parseBeijingTime(obj.optString("start_time")) ?: continue
                val endMs = parseBeijingTime(obj.optString("end_time")) ?: continue
                if (endMs < startMs) continue
                if (endMs > latestEndMs) latestEndMs = endMs
                val span = LeagueSpan(id, name, startMs, endMs)
                if (endMs >= todayStart - 12L * 3_600_000L && startMs < windowEnd) {
                    active.add(span)
                } else if (endMs < todayStart) {
                    if (latestEnded == null || endMs > latestEnded.endMs) latestEnded = span
                }
            }
            val calendarFresh = nowMs - latestEndMs <= 45L * 86_400_000L

            val targets = if (active.isNotEmpty()) {
                active.sortedBy { it.startMs }.take(3)
            } else {
                listOfNotNull(latestEnded)
            }
            if (targets.isEmpty()) return@runCatching null

            val todayList = mutableListOf<KplMatch>()
            val upcomingList = mutableListOf<KplMatch>()
            val completedList = mutableListOf<KplMatch>()
            val seen = HashSet<String>()

            for (span in targets) {
                val enc = URLEncoder.encode(span.id, "UTF-8")
                val rows = fetchJsonArray("${ENDPOINT}matches/open?league_id=$enc") ?: continue
                for (i in 0 until rows.length()) {
                    val m = parseMatch(rows.optJSONObject(i), span.name) ?: continue
                    if (!seen.add(m.id)) continue
                val dayStart = startOfBeijingDay(m.startTimeMs)
                when {
                    dayStart == todayStart || (dayStart < todayStart && m.status == KplMatchStatus.LIVE) -> todayList.add(m)
                    dayStart > todayStart && m.status != KplMatchStatus.FINISHED -> upcomingList.add(m)
                    m.status == KplMatchStatus.FINISHED -> completedList.add(m)
                }
                }
            }

            todayList.sortBy { it.startTimeMs }
            upcomingList.sortBy { it.startTimeMs }
            completedList.sortByDescending { it.startTimeMs }

            val featured = todayList.firstOrNull { it.status == KplMatchStatus.LIVE }
                ?: todayList.firstOrNull { it.status == KplMatchStatus.UPCOMING }
                ?: upcomingList.firstOrNull()
                ?: todayList.lastOrNull()
                ?: completedList.firstOrNull()

            val windowMatches = (todayList + upcomingList + completedList)
            val matchWindow = if (calendarFresh) {
                evaluateWindow(windowMatches, nowMs)
            } else {
                KplMatchWindow.UNKNOWN
            }
            if (calendarFresh) {
                allWindowMatches = windowMatches
                lastWindowAtMs = nowMs
                lastWindow = matchWindow
            } else {
                lastWindow = KplMatchWindow.UNKNOWN
            }

            KplBoardSnapshot(
                leagueName = featured?.league ?: targets.first().name,
                featured = featured,
                todayMatches = todayList,
                upcomingMatches = upcomingList.take(4),
                fromNetwork = true,
                window = matchWindow,
                fetchedAtMs = nowMs,
            )
        }.getOrNull()
    }

    fun formatMatchTime(startMs: Long): String {
        val nowDay = startOfBeijingDay(System.currentTimeMillis())
        val matchDay = startOfBeijingDay(startMs)
        val hm = SimpleDateFormat("HH:mm", Locale.CHINA).apply { timeZone = beijingTz }.format(startMs)
        return when (((matchDay - nowDay) / 86_400_000L).toInt()) {
            0 -> "今日 $hm"
            1 -> "明日 $hm"
            else -> SimpleDateFormat("MM/dd HH:mm", Locale.CHINA).apply { timeZone = beijingTz }.format(startMs)
        }
    }

    private fun parseMatch(obj: JSONObject?, leagueName: String): KplMatch? {
        if (obj == null || !obj.has("status") || obj.isNull("status")) return null
        val statusCode = obj.optInt("status", -1)
        val status = when (statusCode) {
            0 -> KplMatchStatus.UPCOMING
            1 -> KplMatchStatus.LIVE
            2 -> KplMatchStatus.FINISHED
            else -> return null
        }
        val startMs = parseBeijingTime(obj.optString("start_time")) ?: return null
        val endMs = parseBeijingTime(obj.optString("end_time")) ?: 0L
        val id = obj.optString("match_id").ifBlank { "$leagueName:$startMs" }
        return KplMatch(
            id = id,
            league = leagueName,
            stage = obj.optString("match_stage_desc").trim(),
            startTimeMs = startMs,
            status = status,
            bo = obj.optInt("bo", 5),
            teamA = parseTeam(obj.optJSONObject("camp1")),
            teamB = parseTeam(obj.optJSONObject("camp2")),
            endTimeMs = endMs,
        )
    }

    private fun parseTeam(obj: JSONObject?): KplTeam {
        if (obj == null) return KplTeam("", "", "", 0, false)
        val rawIcon = obj.optString("team_icon").trim()
        return KplTeam(
            name = obj.optString("team_name").trim(),
            abbr = obj.optString("team_abbreviation").trim(),
            iconUrl = if (rawIcon.startsWith("https://")) rawIcon else "",
            score = obj.optInt("score", 0),
            win = obj.optBoolean("is_win", false),
        )
    }

    private fun fetchJsonArray(urlStr: String): JSONArray? {
        val conn = (URL(urlStr).openConnection() as HttpURLConnection).apply {
            connectTimeout = 4500
            readTimeout = 4500
            instanceFollowRedirects = false
            setRequestProperty("Accept", "application/json")
        }
        return try {
            if (conn.responseCode != 200) return null
            val limit = 2 * 1024 * 1024
            val out = java.io.ByteArrayOutputStream()
            conn.inputStream.use { input ->
                val buf = ByteArray(16384)
                while (true) {
                    val n = input.read(buf)
                    if (n < 0) break
                    if (out.size() + n > limit) return null
                    out.write(buf, 0, n)
                }
            }
            val trimmed = out.toString("UTF-8").trim()
            if (trimmed.startsWith("[")) {
                JSONArray(trimmed)
            } else {
                val root = JSONObject(trimmed)
                if (root.has("results")) {
                    if (root.optInt("code", -1) != 200) return null
                    root.optJSONArray("results")
                } else {
                    root.optJSONArray("data") ?: root.optJSONArray("list")
                }
            }
        } finally {
            conn.disconnect()
        }
    }

    private fun parseBeijingTime(raw: String): Long? {
        val s = raw.trim()
        if (s.isEmpty()) return null
        val patterns = arrayOf("yyyy-MM-dd HH:mm:ss", "yyyy-MM-dd HH:mm", "yyyy/MM/dd HH:mm:ss")
        for (p in patterns) {
            runCatching {
                val fmt = SimpleDateFormat(p, Locale.US).apply { timeZone = beijingTz }
                return fmt.parse(s)?.time
            }
        }
        return null
    }

    private fun startOfBeijingDay(ms: Long): Long {
        val cal = Calendar.getInstance(beijingTz).apply {
            timeInMillis = ms
            set(Calendar.HOUR_OF_DAY, 0)
            set(Calendar.MINUTE, 0)
            set(Calendar.SECOND, 0)
            set(Calendar.MILLISECOND, 0)
        }
        return cal.timeInMillis
    }
}
