package com.azurenigmas.intercut.media

import java.io.ByteArrayOutputStream

fun main() {
    val stream = buildSyntheticTs()
    verifyTap(stream, chunkSize = stream.size)
    verifyTap(stream, chunkSize = 7)
    verifyTap(stream, chunkSize = 1)
    verifyCorruptSyncFailStop()
    println("TsTapCheck: PAT/PMT discovery, ADTS AAC extraction, chunk splits and fail-stop passed")
}

private fun verifyTap(stream: ByteArray, chunkSize: Int) {
    var config: ByteArray? = null
    val frames = mutableListOf<Pair<Long, ByteArray>>()
    val tap = TsTap({ config = it }, { pts, data -> frames.add(pts to data) })
    var off = 0
    while (off < stream.size) {
        val take = minOf(chunkSize, stream.size - off)
        tap.feed(stream, off, take)
        off += take
    }
    tap.flush()
    val asc = checkNotNull(config) { "missing ASC config for chunk=$chunkSize" }
    // AAC-LC (2), 48 kHz (idx=3), stereo (2) -> 0x11, 0x90
    check(asc.contentEquals(byteArrayOf(0x11, 0x90.toByte()))) {
        "unexpected ASC: ${asc.joinToString { "%02x".format(it) }}"
    }
    check(frames.size == 2) { "expected 2 AAC frames, got ${frames.size} (chunk=$chunkSize)" }
    check(frames[0].first == 0L) { "expected anchored pts=0, got ${frames[0].first}" }
    check(frames[1].first == 21_333L) { "expected pts=21333, got ${frames[1].first}" }
    check(frames[0].second.contentEquals(byteArrayOf(1, 2, 3, 4))) { "frame 0 mismatch" }
    check(frames[1].second.contentEquals(byteArrayOf(5, 6, 7, 8, 9))) { "frame 1 mismatch" }
}

private fun verifyCorruptSyncFailStop() {
    var emitted = 0
    val tap = TsTap({}, { _, _ -> emitted++ })
    val bad = ByteArray(188 * 2) { 0xFF.toByte() }
    bad[0] = 0x47
    // Second packet lacks 0x47 sync byte -> must stop cleanly without crashing or emitting
    tap.feed(bad, 0, bad.size)
    tap.flush()
    check(emitted == 0) { "corrupt stream must not emit audio" }
}

private fun wrapTs(pid: Int, pusi: Boolean, cc: Int, payload: ByteArray): ByteArray {
    val pkt = ByteArray(188) { 0xFF.toByte() }
    pkt[0] = 0x47
    pkt[1] = ((if (pusi) 0x40 else 0) or ((pid ushr 8) and 0x1F)).toByte()
    pkt[2] = (pid and 0xFF).toByte()
    pkt[3] = (0x10 or (cc and 0x0F)).toByte()
    payload.copyInto(pkt, 4, 0, minOf(payload.size, 184))
    return pkt
}

private fun makeAdts(raw: ByteArray): ByteArray {
    val total = 7 + raw.size
    val hdr = ByteArray(7)
    hdr[0] = 0xFF.toByte()
    hdr[1] = 0xF1.toByte() // MPEG-4, Layer 0, protection_absent=1
    // profile=1 (AAC-LC -> 2-1), freqIdx=3 (48 kHz), chCfg=2 (stereo)
    hdr[2] = ((1 shl 6) or (3 shl 2)).toByte()
    hdr[3] = ((2 shl 6) or ((total ushr 11) and 0x03)).toByte()
    hdr[4] = ((total ushr 3) and 0xFF).toByte()
    hdr[5] = (((total and 0x07) shl 5) or 0x1F).toByte()
    hdr[6] = 0xFC.toByte()
    return hdr + raw
}

private fun encodePts(pts90k: Long): ByteArray = byteArrayOf(
    (0x21L or ((pts90k ushr 29) and 0x0EL)).toByte(),
    ((pts90k ushr 22) and 0xFFL).toByte(),
    (0x01L or ((pts90k ushr 14) and 0xFEL)).toByte(),
    ((pts90k ushr 7) and 0xFFL).toByte(),
    (0x01L or ((pts90k shl 1) and 0xFEL)).toByte(),
)

private fun buildSyntheticTs(): ByteArray {
    val out = ByteArrayOutputStream()
    // PAT (PID 0) -> PMT PID 0x100
    val pat = byteArrayOf(
        0x00, // pointer
        0x00, 0xB0.toByte(), 0x0D, // table_id, section_len=13
        0x00, 0x01, 0xC1.toByte(), 0x00, 0x00,
        0x00, 0x01, 0xE1.toByte(), 0x00, // program 1 -> PID 0x100
        0, 0, 0, 0, // CRC placeholder
    )
    out.write(wrapTs(0, pusi = true, cc = 0, pat))

    // PMT (PID 0x100) -> AAC ADTS PID 0x101 (stream_type 0x0F)
    val pmt = byteArrayOf(
        0x00, // pointer
        0x02, 0xB0.toByte(), 0x12, // table_id, section_len=18
        0x00, 0x01, 0xC1.toByte(), 0x00, 0x00,
        0xE1.toByte(), 0x01, // PCR PID
        0xF0.toByte(), 0x00, // program_info_len = 0
        0x0F, 0xE1.toByte(), 0x01, 0xF0.toByte(), 0x00, // AAC ADTS PID 0x101
        0, 0, 0, 0, // CRC placeholder
    )
    out.write(wrapTs(0x100, pusi = true, cc = 0, pmt))

    // PES carrying 2 ADTS AAC frames starting at PTS = 90000 (1.0 s)
    val adtsPayload = makeAdts(byteArrayOf(1, 2, 3, 4)) + makeAdts(byteArrayOf(5, 6, 7, 8, 9))
    val pes = byteArrayOf(0, 0, 1, 0xC0.toByte(), 0, 0, 0x80.toByte(), 0x80.toByte(), 5) +
        encodePts(90_000L) + adtsPayload
    out.write(wrapTs(0x101, pusi = true, cc = 0, pes))
    return out.toByteArray()
}
