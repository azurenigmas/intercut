package com.azurenigmas.intercut.media

/** Standalone JVM fixtures. No Android, network, codec or audio output. */
private fun bytes(vararg b: Int) = ByteArray(b.size) { b[it].toByte() }
private fun be(n: Int, width: Int) = ByteArray(width) { (n ushr (8 * (width - 1 - it))).toByte() }
private val header = "FLV".toByteArray() + bytes(1, 5) + be(11, 4) + bytes(0, 0) + be(0, 4)
private fun tag(type: Int, ms: Int, payload: ByteArray) =
    bytes(type) + be(payload.size, 3) + be(ms, 3) + bytes(ms ushr 24, 0, 0, 0) + payload + be(11 + payload.size, 4)

private val asc = bytes(0x12, 0x10)
private val config = tag(8, 20, bytes(0xaf, 0) + asc)
private fun audio(ms: Int) = tag(8, ms, bytes(0xaf, 1, 0x21, 0x10))
private fun avcc(width: Int) = bytes(1, 66, 0, 30, 0xfc + width - 1, 0xe1, 0, 2, 0x67, 1, 1, 0, 2, 0x68, 2)
private fun videoConfig(width: Int) = tag(9, 40, bytes(0x17, 0, 0, 0, 0) + avcc(width))
private fun nal(width: Int) = be(1, width) + bytes(6) + be(2, width) + bytes(0x65, 8)
private fun key(ms: Int, cts: Int, width: Int) = tag(9, ms, bytes(0x17, 1) + be(cts, 3) + nal(width))
private val inter = tag(9, 90, bytes(0x27, 1, 0, 0, 0, 0, 0, 0, 1, 0x41))

private fun capture(stream: ByteArray, split: Int, width: Int = 4, video: Boolean = true): List<String> {
    val events = mutableListOf<String>()
    val tap = FlvTap(
        { check(it.contentEquals(asc)); events.add("asc") },
        { t, a -> check(a.contentEquals(bytes(0x21, 0x10))); events.add("a$t") },
        { check(it.contentEquals(avcc(width))); events.add("avcc") },
        { t, a -> check(a.contentEquals(nal(width))); events.add("k$t") },
        captureVideo = video,
    )
    val framed = bytes(9, 8) + stream + bytes(7)
    if (split < 0) {
        for (i in stream.indices) tap.feed(framed, 2 + i, 1)
    } else {
        tap.feed(framed, 2, split)
        tap.feed(framed, 2 + split, stream.size - split)
    }
    return events
}

fun main() {
    for (width in listOf(1, 2, 4)) {
        val stream = header + config + videoConfig(width) + inter + key(100, -3, width) +
            config + audio(121) + videoConfig(width) + key(140, 7, width)
        val expected = listOf("asc", "avcc", "k-3000", "a21000", "k47000")
        for (split in -1..stream.size) {
            check(capture(stream, split, width) == expected)
            check(capture(stream, split, width, false) == listOf("asc", "a21000"))
        }
    }
    val live = header + config + audio(0x1000000) + videoConfig(4) + key(0x1000003, 1, 4)
    check(capture(live, -1) == listOf("asc", "a0", "avcc", "k4000"))
    val meta = tag(18, 0, bytes(2, 0, 10) + "onMetaData".toByteArray() +
        bytes(8, 0, 0, 0, 2, 0, 1, 97, 1, 1, 0, 8) + "duration".toByteArray() +
        bytes(0, 0x3f, 0xf0, 0, 0, 0, 0, 0, 0))
    check(capture(header + meta + config + audio(230), -1) == listOf("asc", "a230000"))
    check(capture(header + config + meta + audio(230), -1) == listOf("asc", "a0"))
    check(capture(header + config + audio(230).dropLast(1).toByteArray(), -1) == listOf("asc"))
    val invalid = listOf(
        header.clone().apply { this[0] = 0 },
        header.clone().apply { this[lastIndex] = 1 },
        header + config.clone().apply { this[8] = 1 },
        header + config.clone().apply { this[lastIndex] = 8 },
        header + bytes(9, 255, 255, 255) + ByteArray(7),
        header + bytes(8, 1, 0, 1) + ByteArray(7),
        header + videoConfig(3),
        header + tag(8, 0, bytes(0xaf, 0, 1)),
    )
    invalid.forEach { check(capture(it + config + audio(500) + live, -1).isEmpty()) }
    val badNal = tag(9, 100, bytes(0x17, 1, 0, 0, 0, 0, 0, 0, 2, 0x65))
    check(capture(header + videoConfig(4) + badNal + config, -1) == listOf("avcc"))
    check(capture(header + videoConfig(4) + badNal + config, -1, video = false).isEmpty())
    val large = tag(9, 100, bytes(0x17, 1, 0, 0, 0) + be(512 * 1024, 4) + ByteArray(512 * 1024))
    check(capture(header + videoConfig(4) + large + config + audio(123), 12345, video = false) ==
        listOf("asc", "a23000"))
    println("FlvTap: all split points, live/VOD timestamps, AVCC sizes and fail-stop cases passed")
}
