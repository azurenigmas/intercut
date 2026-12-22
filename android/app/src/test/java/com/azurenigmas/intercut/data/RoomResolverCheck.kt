package com.azurenigmas.intercut.data

import com.azurenigmas.intercut.engine.Platform
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import java.net.HttpURLConnection
import java.net.URI
import java.io.ByteArrayInputStream

/**
 * Standalone JVM check with Android's org.json implementation on the classpath.
 * Offline by default. Pass live room URLs to verify just the stream signature,
 * never sending playback data to an audio device or printing signed addresses.
 * Pass --tiers before URLs to exercise low, medium, and high too.
 */
fun main(args: Array<String>) = runBlocking {
    val valid = mapOf(
        "观赛 https://m.huya.com/660002?from=test。" to "huya:660002",
        "https://www.douyu.com/r/36252" to "douyu:36252",
        "https://www.douyu.com/?rid=36252" to "douyu:36252",
        "https://live.douyin.com/dehua66888" to "douyin:dehua66888",
        "https://live.bilibili.com/blanc/23908644" to "bili:23908644",
    )
    for ((text, id) in valid) check(RoomResolver.parse(text)?.id == id)
    for (text in listOf(
        "https://huya.com.attacker.invalid/660002",
        "https://www.huya.com/search",
        "https://example.org@live.bilibili.com/123",
        "https://www.douyu.com:8443/123",
        "https://www.douyin.com/video/123",
        "https://www.bilibili.com/video/123",
    )) check(RoomResolver.parse(text) == null)
    check(RoomResolver.presence(Platform.HUYA, """TT_ROOM_DATA={"isOn":true};""") == true)
    check(RoomResolver.presence(Platform.HUYA, "TT_ROOM_DATA={}") == null)
    check(RoomResolver.presence(Platform.DOUYIN, """{"recommend":{"status":2}}""") == null)
    check(RoomResolver.presence(Platform.DOUYIN, """{"roomStore":{"roomInfo":{"room":{"status":4}}}}""") == false)
    check(RoomResolver.bilibili("""{"code":0,"data":{"live_status":0}}""") == null)
    checkPrefixes()
    checkQualities()
    val api = "https://api.live.bilibili.com/xlive/web-room/v2/index/getRoomPlayInfo?room_id=123"
    val cookies = "other=ignore; SESSDATA=fixture%3D; unrelated=omit"
    check(RoomResolver.sessionFor(api, cookies) == "SESSDATA=fixture%3D")
    check(RoomResolver.sessionFor(api, "SESSDATA=") == null)
    check(RoomResolver.sessionFor(api, "SESSDATA=fixture\r\nExtra: value") == null)
    check(RoomResolver.sessionFor(api.replace("https:", "http:"), cookies) == null)
    check(RoomResolver.sessionFor(api.replace(".com/", ".com.example.org/"), cookies) == null)
    check(RoomResolver.sessionFor("https://cdn.example/a.flv", cookies) == null)
    println("RoomResolver offline checks passed")
    val tiers = if ("--tiers" in args) listOf("auto", "low", "medium", "high") else listOf("auto")
    for (arg in args.filterNot { it == "--tiers" }) launch(Dispatchers.IO) {
        val source = checkNotNull(RoomResolver.parse(arg))
        check(RoomResolver.online(source) == true) { source.id + " not confirmed live" }
        for (tier in tiers) {
            val stream = checkNotNull(RoomResolver.resolve(source, tier)) { source.id + " resolution failed " + tier }
            verify(source.id + " " + tier, stream)
        }
    }
}

private suspend fun checkPrefixes() {
    val huya = """TT_ROOM_DATA={"nested":{"isOn":false},"isOn":true};"""
    val douyin = """{"roomStore":{"roomInfo":{}}}{"roomStore":{"roomInfo":{"room":{"status":4}}}}"""
        .replace("\"", "\\\"")
    for ((platform, state) in listOf(Platform.HUYA to huya, Platform.DOUYIN to douyin)) {
        for (split in state.indices) {
            val prefix = "x".repeat(8192 - split) + state
            val input = ByteArrayInputStream((prefix + "x".repeat(32768)).toByteArray())
            check(RoomResolver.readPresence(platform, input) == (platform == Platform.HUYA))
            check(input.available() >= 24576) // stops in the block containing the complete answer
        }
        check(RoomResolver.readPresence(platform, ByteArrayInputStream("unavailable".toByteArray())) == null)
    }
}

private fun checkQualities() {
    val tiers = listOf("auto", "low", "medium", "high")
    check(tiers.map(RoomResolver::bilibiliQuality) == listOf(10000, 150, 250, 10000))
    val rates = listOf(0, 4000, 2000, 1000)
    check(tiers.map { RoomResolver.tier(rates, it) } == listOf(0, 1000, 2000, 0))
    val page = """
        {"roomStore":{"roomInfo":{"room":{"status":2,"stream_url":{"flv_pull_url":{
          "SD2":"https://cdn.example/sd.flv","HD1":"https://cdn.example/hd.flv",
          "FULL_HD1":"https://cdn.example/full.flv"
        }}}}}}
    """.trimIndent()
    check(tiers.map { RoomResolver.douyin(page, it)?.substringAfterLast('/') } ==
        listOf("full.flv", "sd.flv", "hd.flv", "full.flv"))
    val playInfo = """
        {"code":0,"data":{"live_status":1,"playurl_info":{"playurl":{"stream":[
          {"protocol_name":"http_stream","format":[{"format_name":"flv","codec":[
            {"codec_name":"hevc","base_url":"/h.flv","url_info":[{"host":"https://cdn.example"}]},
            {"codec_name":"avc","base_url":"/a.flv","url_info":[
              {"host":"file:///invalid"},{"host":"https://cdn.example","extra":"?q=250"}
            ]}
          ]}]}
        ]}}}}
    """.trimIndent()
    check(RoomResolver.bilibili(playInfo) == "https://cdn.example/a.flv?q=250")
    checkScopedCookies()
}

private fun checkScopedCookies() {
    val raw = "SESSDATA=abc123; acf_auth=dy1; dy_did=d2; udb_uid=h3; yyuid=y4; sessionid=s5; evil=drop"
    // Bilibili only forwards SESSDATA to exact play-info API, never to CDNs.
    check(RoomResolver.sessionCookieFor(Platform.BILIBILI, "https://api.live.bilibili.com/xlive/web-room/v2/index/getRoomPlayInfo?room_id=1", raw) == "SESSDATA=abc123")
    check(RoomResolver.sessionCookieFor(Platform.BILIBILI, "https://cdn.bilivideo.com/live.flv", raw) == null)
    // Douyu only forwards acf_auth/dy_did to getH5PlayV1, never to CDNs.
    check(RoomResolver.sessionCookieFor(Platform.DOUYU, "https://www.douyu.com/lapi/live/getH5PlayV1/123", raw) == "acf_auth=dy1; dy_did=d2")
    check(RoomResolver.sessionCookieFor(Platform.DOUYU, "https://hls3-akm.douyucdn.cn/live.flv", raw) == null)
    // Huya only forwards udb_uid/yyuid to www.huya.com, never to CDNs.
    check(RoomResolver.sessionCookieFor(Platform.HUYA, "https://www.huya.com/660002", raw) == "udb_uid=h3; yyuid=y4")
    check(RoomResolver.sessionCookieFor(Platform.HUYA, "https://tx.flv.huya.com/src/live.flv", raw) == null)
    // Douyin only forwards sessionid to live.douyin.com, never to CDNs.
    check(RoomResolver.sessionCookieFor(Platform.DOUYIN, "https://live.douyin.com/123456", raw) == "sessionid=s5")
    check(RoomResolver.sessionCookieFor(Platform.DOUYIN, "https://pull-flv.douyincdn.com/live.flv", raw) == null)
    // CRLF header injection must always be rejected.
    check(RoomResolver.sessionCookieFor(Platform.BILIBILI, "https://api.live.bilibili.com/xlive/web-room/v2/index/getRoomPlayInfo", "SESSDATA=a\r\nX-Evil:1") == null)
}

private fun verify(label: String, stream: RoomResolver.Stream) {
    check(stream.headers.keys.all { it in setOf("Referer", "Origin", "User-Agent") })
    val conn = URI(stream.url).toURL().openConnection() as HttpURLConnection
    try {
        conn.connectTimeout = 6000
        conn.readTimeout = 6000
        stream.headers.forEach { (key, value) -> conn.setRequestProperty(key, value) }
        check(conn.responseCode == 200)
        val magic = conn.inputStream.use { String(it.readNBytes(3), Charsets.US_ASCII) }
        check(magic == "FLV" || magic == "#EX")
        println(label + " HTTP 200 " + magic)
    } catch (e: Exception) {
        error(label + " " + e.javaClass.simpleName)
    } finally {
        conn.disconnect()
    }
}
