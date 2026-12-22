package com.azurenigmas.intercut.data

import com.azurenigmas.intercut.engine.CasterSource
import com.azurenigmas.intercut.engine.Platform
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import org.json.JSONObject
import org.json.JSONTokener
import java.io.ByteArrayOutputStream
import java.io.InputStream
import java.net.HttpURLConnection
import java.net.URI
import java.net.URLDecoder
import java.net.URLEncoder
import java.security.MessageDigest
import java.util.Base64
import java.util.zip.GZIPInputStream
import kotlin.coroutines.coroutineContext
import kotlin.random.Random

/** Android counterpart of internal/platform and the bundled Streamlink platform clients. */
object RoomResolver {
    // Deliberately no data-class toString: CDN query parameters expire and are private.
    class Stream(val url: String, val headers: Map<String, String>)

    private const val UA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
    private val link = Regex("""(?i)https?://[a-z0-9._~:/?#\[\]@!$&()*+,;=%-]+""")
    private val digits = Regex("[0-9]+")
    private val alias = Regex("[A-Za-z]{1,16}[0-9]{5,19}")
    private val channel = Regex("[A-Za-z0-9_-]+")
    private val reserved = setOf("g", "l", "video", "download", "search", "directory", "about", "index", "login", "game")
    private val presenceIO = Dispatchers.IO.limitedParallelism(4)

    private inline fun <T> attempt(block: () -> T?): T? = try {
        block()
    } catch (e: CancellationException) {
        throw e
    } catch (_: Exception) {
        null
    }

    private fun URI.safe() = scheme?.lowercase() in setOf("http", "https") &&
        host != null && userInfo == null && port == -1 && rawAuthority.equals(host, true)

    private fun canonical(uri: URI): CasterSource? {
        if (!uri.safe()) return null
        val host = uri.host.lowercase()
        val parts = uri.path.split('/').filter { it.isNotEmpty() }
        val one = parts.singleOrNull().orEmpty()
        fun room(platform: Platform, prefix: String, domain: String, id: String) =
            CasterSource("$prefix:$id", id, platform, "https://$domain/$id")
        return when {
            host == "huya.com" || host.endsWith(".huya.com") ->
                if (channel.matches(one) && one.lowercase() !in reserved)
                    room(Platform.HUYA, "huya", "www.huya.com", one) else null
            host == "douyu.com" || host.endsWith(".douyu.com") -> {
                val id = uri.rawQuery.orEmpty().split('&').firstOrNull { it.startsWith("rid=") }
                    ?.substringAfter('=')?.takeIf { it.isNotEmpty() }
                    ?: if (parts.size == 2 && parts.first() == "r") parts.last() else one
                if (digits.matches(id)) room(Platform.DOUYU, "douyu", "www.douyu.com", id) else null
            }
            host == "live.douyin.com" && (digits.matches(one) || alias.matches(one)) ->
                room(Platform.DOUYIN, "douyin", host, one)
            host == "live.bilibili.com" -> parts.firstOrNull(digits::matches)?.let {
                room(Platform.BILIBILI, "bili", host, it)
            }
            else -> null
        }
    }

    suspend fun parse(text: String): CasterSource? = withContext(Dispatchers.IO) {
        for (match in link.findAll(text.take(16384)).take(8)) {
            val uri = attempt { URI(match.value.trimEnd('.', ',', ')', ';', ']')) } ?: continue
            canonical(uri)?.let { return@withContext it }
            if (uri.host == "b23.tv" || uri.host == "v.douyin.com") {
                return@withContext attempt { expand(uri) }
            }
        }
        null
    }

    private fun expand(start: URI): CasterSource? {
        val expected = if (start.host == "b23.tv") Platform.BILIBILI else Platform.DOUYIN
        var current = start
        repeat(4) {
            if (!current.safe() || current.scheme != "https" || current.host != start.host) return null
            val conn = connection(current)
            try {
                if (conn.responseCode !in 300..399) return null
                current = current.resolve(conn.getHeaderField("Location") ?: return null)
                canonical(current)?.let { return it.takeIf { room -> room.platform == expected } }
            } finally {
                conn.disconnect()
            }
        }
        return null
    }

    private fun connection(uri: URI) = (uri.toURL().openConnection() as HttpURLConnection).apply {
        instanceFollowRedirects = false
        useCaches = false
        connectTimeout = 4000
        readTimeout = 6000
        setRequestProperty("User-Agent", UA)
    }

    private class Response(val body: String, val time: Long)

    private const val BILI_API = "https://api.live.bilibili.com/xlive/web-room/v2/index/getRoomPlayInfo"

    // Only fixed official play-info APIs may receive platform session cookies.
    // Never merge WebView request headers into Stream.headers for media CDNs.
    internal fun sessionFor(url: String, cookies: String?): String? =
        sessionCookieFor(Platform.BILIBILI, url, cookies)

    internal fun sessionCookieFor(platform: Platform, url: String, cookies: String?): String? {
        if (cookies.isNullOrBlank() || cookies.any { it == '\r' || it == '\n' }) return null
        val base = url.substringBefore('?')
        val allowedNames = when (platform) {
            Platform.BILIBILI -> if (base == BILI_API) setOf("SESSDATA") else return null
            Platform.DOUYU -> if (base.startsWith("https://www.douyu.com/lapi/live/getH5PlayV1/")) setOf("acf_auth", "dy_did") else return null
            Platform.HUYA -> if (base.startsWith("https://www.huya.com/")) setOf("udb_uid", "yyuid") else return null
            Platform.DOUYIN -> if (base.startsWith("https://live.douyin.com/")) setOf("sessionid") else return null
        }
        val filtered = cookies.splitToSequence(';').map { it.trim() }.filter { part ->
            val key = part.substringBefore('=')
            val value = part.substringAfter('=', "")
            key in allowedNames && value.isNotEmpty() && value.all { c -> c in '!'..'~' && c !in "\"\\," }
        }.toList()
        return filtered.takeIf { it.isNotEmpty() }?.joinToString("; ")
    }

    private fun fetch(
        url: String,
        ref: String,
        form: Map<String, String>? = null,
        biliCookie: String? = null,
        platform: Platform = Platform.BILIBILI,
        sessionCookie: String? = biliCookie,
    ): Response {
        val conn = connection(URI(url))
        try {
            conn.setRequestProperty("Referer", ref)
            sessionCookieFor(platform, url, sessionCookie)?.let { conn.setRequestProperty("Cookie", it) }
            if (form != null) {
                conn.doOutput = true
                conn.setRequestProperty("Content-Type", "application/x-www-form-urlencoded")
                val data = form.entries.joinToString("&") { (key, value) -> "$key=" + URLEncoder.encode(value, "UTF-8") }
                conn.outputStream.use { it.write(data.toByteArray()) }
            }
            check(conn.responseCode == 200)
            val out = ByteArrayOutputStream()
            conn.inputStream.use { input ->
                val buffer = ByteArray(16384)
                while (true) {
                    val n = input.read(buffer)
                    if (n < 0) break
                    check(out.size() + n <= 4 * 1024 * 1024)
                    out.write(buffer, 0, n)
                }
            }
            return Response(out.toString("UTF-8"), (conn.date.takeIf { it > 0 } ?: System.currentTimeMillis()) / 1000)
        } finally {
            conn.disconnect()
        }
    }

    private fun checked(source: CasterSource): String {
        val room = canonical(URI(source.roomUrl))
        require(room != null && room.platform == source.platform)
        return room.roomUrl
    }

    suspend fun online(source: CasterSource): Boolean? = withContext(presenceIO) {
        attempt {
            val ref = checked(source)
            val id = ref.substringAfterLast('/')
            when (source.platform) {
                Platform.BILIBILI -> {
                    val response = JSONObject(fetch("https://api.live.bilibili.com/room/v1/Room/room_init?id=$id", ref).body)
                    check(response.getInt("code") == 0)
                    when (response.getJSONObject("data").getInt("live_status")) {
                        1 -> true
                        0, 2 -> false
                        else -> null
                    }
                }
                Platform.DOUYU -> {
                    val result = JSONObject(fetch("https://www.douyu.com/betard/$id", ref).body)
                    when (result.getJSONObject("room").getInt("show_status")) {
                        1 -> true
                        2 -> false
                        else -> null
                    }
                }
                else -> {
                    val conn = connection(URI(ref))
                    try {
                        conn.setRequestProperty("Referer", ref)
                        conn.setRequestProperty("Accept-Encoding", "gzip")
                        check(conn.responseCode == 200)
                        conn.inputStream.use { raw ->
                            val input = if (conn.contentEncoding.equals("gzip", true)) GZIPInputStream(raw) else raw
                            input.use { readPresence(source.platform, it) }
                        }
                    } finally {
                        conn.disconnect()
                    }
                }
            }
        }
    }

    // Keep only an unfinished room object or enough overlap for the next marker.
    // A Douyin page can contain an empty store before the actual room state.
    internal suspend fun readPresence(platform: Platform, input: InputStream): Boolean? {
        val marker = if (platform == Platform.HUYA) "TT_ROOM_DATA" else "roomStore"
        val buffer = ByteArray(8192)
        var left = 4 * 1024 * 1024
        var tail = ""
        while (left > 0) {
            coroutineContext.ensureActive()
            val count = input.read(buffer, 0, minOf(left, buffer.size))
            if (count <= 0) break
            left -= count
            // State keys are ASCII. A byte-preserving view also handles split UTF-8 sequences.
            val chunk = tail + String(buffer, 0, count, Charsets.ISO_8859_1)
            val at = chunk.indexOf(marker)
            if (at < 0) {
                tail = chunk.takeLast(marker.length)
                continue
            }
            presence(platform, chunk)?.let { return it }
            tail = if (platform == Platform.HUYA) {
                // JSONObject must see the complete object, never a nested isOn field.
                if (chunk.length - at > 65536) return null
                chunk.substring(at)
            } else {
                // Desktop status pattern allows at most 512 characters before status.
                chunk.takeLast(2048)
            }
        }
        return null
    }

    private val douyinStatus = Regex(""""roomStore"\s*:\s*\{\s*"roomInfo"\s*:\s*\{\s*"room"\s*:\s*\{[^{}]{0,512}?"status"\s*:\s*"?([24])"?\s*[,}]""")
    internal fun presence(platform: Platform, page: String): Boolean? = attempt {
        when (platform) {
            Platform.HUYA -> JSONObject(page.substringAfter("TT_ROOM_DATA", "").substringAfter('=', "")).getBoolean("isOn")
            Platform.DOUYIN -> douyinStatus.find(page.replace("\\\"", "\""))?.let { it.groupValues[1] == "2" }
            else -> null
        }
    }

    suspend fun resolve(
        source: CasterSource,
        quality: String = "auto",
        biliCookie: String? = null,
    ): Stream? = withContext(Dispatchers.IO) {
        attempt {
            val ref = checked(source)
            val id = ref.substringAfterLast('/')
            val headers = mutableMapOf("User-Agent" to UA, "Referer" to ref)

            val url = when (source.platform) {
                Platform.BILIBILI -> {
                    headers["Referer"] = "https://live.bilibili.com/"
                    val qn = bilibiliQuality(quality)
                    val api = "$BILI_API?room_id=$id&protocol=0,1&format=0,1,2&codec=0,1&qn=$qn&platform=web"
                    val session = sessionFor(api, biliCookie)
                    session?.let { attempt { bilibili(fetch(api, ref, biliCookie = it).body) } }
                        ?: bilibili(fetch(api, ref).body)
                }
                Platform.DOUYU -> {
                    headers["Referer"] = "https://www.douyu.com/"
                    douyu(id, ref, quality, biliCookie)
                }
                Platform.HUYA -> {
                    headers["Origin"] = "https://www.huya.com"
                    headers["Referer"] = "https://www.huya.com/"
                    val scoped = sessionCookieFor(Platform.HUYA, ref, biliCookie)
                    val body = scoped?.let { attempt { fetch(ref, ref, platform = Platform.HUYA, sessionCookie = it).body } }
                        ?: fetch(ref, ref).body
                    huya(body, quality)
                }
                Platform.DOUYIN -> {
                    val scoped = sessionCookieFor(Platform.DOUYIN, ref, biliCookie)
                    val body = scoped?.let { attempt { fetch(ref, ref, platform = Platform.DOUYIN, sessionCookie = it).body } }
                        ?: fetch(ref, ref).body
                    douyin(body, quality)
                }
            }
            url?.takeIf(::media)?.let { Stream(it, headers) }
        }
    }

    private fun media(url: String): Boolean = attempt {
        val uri = URI(url)
        val validCdn = uri.safe() || (uri.scheme == "https" && uri.port == 8443 &&
            uri.userInfo == null && uri.host?.endsWith(".edgesrv.com") == true)
        validCdn && uri.path.substringAfterLast('.').lowercase() in setOf("flv", "m3u8")
    } == true

    private fun JSONObject.objects(key: String): List<JSONObject> {
        val array = optJSONArray(key) ?: return emptyList()
        return (0 until array.length()).mapNotNull { array.optJSONObject(it) }
    }

    internal fun bilibiliQuality(quality: String): Int = when (quality) {
        "low" -> 150
        "medium" -> 250
        else -> 10000
    }

    internal fun bilibili(body: String): String? {
        val response = JSONObject(body)
        if (response.getInt("code") != 0) return null
        val data = response.getJSONObject("data")
        if (data.getInt("live_status") != 1) return null
        val streams = data.getJSONObject("playurl_info").getJSONObject("playurl").objects("stream")
        var best: String? = null
        var score = 0
        for (stream in streams) for (format in stream.objects("format")) {
            val base = when (stream.optString("protocol_name") to format.optString("format_name")) {
                "http_stream" to "flv" -> 3
                "http_hls" to "ts" -> 2
                "http_hls" to "fmp4" -> 1
                else -> continue
            }
            for (codec in format.objects("codec")) {
                val rank = base + when (codec.optString("codec_name")) {
                    "avc" -> 4
                    "hevc" -> 0
                    else -> continue
                }
                if (rank <= score) continue
                for (cdn in codec.objects("url_info")) {
                    val url = cdn.optString("host") + codec.optString("base_url") + cdn.optString("extra")
                    if (!media(url)) continue
                    score = rank
                    best = url
                    break
                }
            }
        }
        return best
    }

    private val flvMap = Regex(""""flv_pull_url"\s*:\s*\{""")
    internal fun douyin(page: String, quality: String): String? {
        val normalized = page.replace("\\\"", "\"")
        val status = douyinStatus.find(normalized) ?: return null
        if (status.groupValues[1] != "2") return null
        val start = flvMap.find(normalized, status.range.last)?.range?.last ?: return null
        val urls = JSONObject(normalized.substring(start))
        val order = when (quality) {
            "low" -> listOf("SD2", "SD1", "HD1")
            "medium" -> listOf("HD1", "SD2", "SD1")
            else -> listOf("FULL_HD1", "HD1", "SD2", "SD1")
        }
        return (order + urls.keys().asSequence().filterIsInstance<String>().toList()).map { urls.optString(it) }
            .firstOrNull(::media)?.replaceFirst("http://", "https://")
    }

    // Request fields follow the desktop distribution's streamlink/plugins/{huya,douyu}.py.
    private fun digest(input: String): String {
        val bytes = MessageDigest.getInstance("MD5").digest(input.toByteArray())
        val hex = "0123456789abcdef"
        return buildString(32) {
            for (b in bytes) {
                append(hex[(b.toInt() ushr 4) and 15])
                append(hex[b.toInt() and 15])
            }
        }
    }

    internal fun tier(rates: List<Int>, quality: String): Int = when (quality) {
        "low" -> rates.filter { it > 0 }.minOrNull()
        "medium" -> listOf(2000, 2500, 3000, 4000).firstOrNull { it in rates }
            ?: rates.filter { it > 0 }.minByOrNull { kotlin.math.abs(it - 2500) }
        else -> null
    } ?: 0

    private val playerStream = Regex("""\bstream"?\s*:\s*(?=["{])""")
    private fun huya(page: String, quality: String): String? {
        if (presence(Platform.HUYA, page) == false) return null
        val config = page.substringAfter("var hyPlayerConfig", "")
        val start = playerStream.find(config)?.range?.last ?: return null
        val data = when (val value = JSONTokener(config.substring(start + 1)).nextValue()) {
            is String -> JSONObject(String(Base64.getDecoder().decode(value), Charsets.UTF_8))
            is JSONObject -> value
            else -> return null
        }
        val rate = tier(data.objects("vMultiStreamInfo").map { it.optInt("iBitRate") }, quality)
        val streams = data.objects("data").firstOrNull()?.objects("gameStreamInfoList") ?: return null
        for (stream in streams.sortedBy { it.optString("sCdnType") }) {
            val result = attempt {
                val name = stream.getString("sStreamName")
                val base = stream.getString("sFlvUrl").replaceFirst("http://", "https://")
                val url = "$base/$name." + stream.getString("sFlvUrlSuffix")
                if (!media(url) || !URI(url).host.endsWith(".huya.com")) return@attempt null
                val params = stream.getString("sFlvAntiCode").replace("&amp;", "&").split('&')
                    .associate { it.substringBefore('=') to URLDecoder.decode(it.substringAfter('='), "UTF-8") }
                val timestamp = System.currentTimeMillis()
                val uid = Random.nextInt(12340000, 12350000)
                val user = Integer.rotateLeft(uid, 8).toLong() and 0xffffffffL
                val seq = uid + timestamp
                val prefix = String(Base64.getDecoder().decode(params.getValue("fm")), Charsets.UTF_8).substringBefore('_')
                val type = params["ctype"] ?: "huya_live"
                val time = params.getValue("wsTime")
                val hash = digest("$seq|$type|100")
                val secret = digest("${prefix}_${user}_${name}_${hash}_$time")
                "$url?wsSecret=$secret&wsTime=$time&ctype=$type&fs=${params["fs"].orEmpty()}" +
                    "&seqid=$seq&u=$user&sdk_sid=$timestamp&ratio=$rate&t=100&ver=1&sv=2401090219&codec=264"
            }
            if (result != null) return result
        }
        return null
    }

    private fun douyu(id: String, ref: String, quality: String, sessionCookie: String? = null): String? {
        val did = "10000000000000000000000000001501"
        fun request(rate: Int, cdn: String = ""): JSONObject {
            val reply = fetch("https://www.douyu.com/wgapi/livenc/liveweb/websec/getEncryption?did=$did", ref)
            val info = JSONObject(reply.body)
            check(info.getInt("error") == 0)
            val params = info.getJSONObject("data")
            val key = params.getString("key")
            var value = params.getString("rand_str")
            val count = params.getInt("enc_time")
            check(count in 0..1000)
            repeat(count) { value = digest(value + key) }
            val suffix = if (params.getInt("is_special") == 1) "" else id + reply.time
            val form = mapOf(
                "enc_data" to params.getString("enc_data"), "tt" to reply.time.toString(),
                "did" to did, "auth" to digest(value + key + suffix), "cdn" to cdn,
                "rate" to rate.toString(), "hevc" to "0", "fa" to "0", "ive" to "0",
            )
            val apiUrl = "https://www.douyu.com/lapi/live/getH5PlayV1/$id"
            val scoped = sessionCookieFor(Platform.DOUYU, apiUrl, sessionCookie)
            val body = scoped?.let { attempt { fetch(apiUrl, ref, form, platform = Platform.DOUYU, sessionCookie = it).body } }
                ?: fetch(apiUrl, ref, form).body
            val result = JSONObject(body)
            check(result.getInt("error") == 0)
            return result.getJSONObject("data")
        }
        val first = request(0)
        val rates = first.objects("multirates").associate { it.optInt("bit") to it.optInt("rate") }
        val rate = rates[tier(rates.keys.toList(), quality)] ?: 0
        // The default edge may require a legacy TLS configuration. Prefer a listed
        // H5 CDN and retain normal certificate verification on every connection.
        val cdn = first.objects("cdnsWithName").map { it.optString("cdn") }
            .firstOrNull { it.endsWith("-h5") }.orEmpty()
        val data = if (rate == 0 && cdn.isEmpty()) first else attempt { request(rate, cdn) } ?: first
        return data.getString("rtmp_url") + "/" + data.getString("rtmp_live")
    }
}
