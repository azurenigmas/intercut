package com.azurenigmas.intercut.media

import java.io.ByteArrayOutputStream

/**
 * Passive observer for 188-byte MPEG-TS live HLS segments (PAT -> PMT -> ADTS AAC PES).
 * Mirrors FlvTap's callback contract so HLS MPEG-TS streams feed the exact same
 * AnalysisDecoder -> AudioTimeline / SpeechActivityTracker alignment pipeline.
 * Call serially from the reader.
 */
class TsTap(
    private val onConfig: (ByteArray) -> Unit,
    private val onAudio: (ptsUs: Long, rawAac: ByteArray) -> Unit,
    private val anchorPts: (Long) -> Long = { it },
) {
    private val packet = ByteArray(TS_PACKET_SIZE)
    private var packetUsed = 0
    private var synced = false
    private var stopped = false

    private var pmtPid = -1
    private var audioPid = -1
    private var lastAudioCc = -1

    private val pes = ByteArrayOutputStream(8192)
    private var pesStarted = false
    private var currentConfig: ByteArray? = null
    private var originPtsUs: Long? = null

    fun feed(bytes: ByteArray, offset: Int, length: Int) {
        require(offset >= 0 && length >= 0 && offset <= bytes.size - length)
        var pos = offset
        val end = offset + length
        while (pos < end && !stopped) {
            if (!synced) {
                if (bytes[pos] == SYNC_BYTE) {
                    synced = true
                    packet[0] = SYNC_BYTE
                    packetUsed = 1
                }
                pos++
                continue
            }
            val need = TS_PACKET_SIZE - packetUsed
            val take = minOf(need, end - pos)
            bytes.copyInto(packet, packetUsed, pos, pos + take)
            pos += take
            packetUsed += take
            if (packetUsed == TS_PACKET_SIZE) {
                packetUsed = 0
                if (packet[0] != SYNC_BYTE) {
                    stopped = true
                    return
                }
                processPacket(packet)
            }
        }
    }

    fun flush() {
        if (!stopped && pesStarted && pes.size() > 0) {
            drainPes(pes.toByteArray())
            pes.reset()
            pesStarted = false
        }
    }

    private fun processPacket(pkt: ByteArray) {
        val tei = (pkt[1].toInt() and 0x80) != 0
        if (tei) return
        val pusi = (pkt[1].toInt() and 0x40) != 0
        val pid = ((pkt[1].toInt() and 0x1F) shl 8) or (pkt[2].toInt() and 0xFF)
        val afc = (pkt[3].toInt() ushr 4) and 0x03
        val cc = pkt[3].toInt() and 0x0F

        var idx = 4
        if (afc == 0 || afc == 2) return // no payload
        if (afc == 3) {
            val adaptLen = pkt[idx].toInt() and 0xFF
            idx += 1 + adaptLen
            if (idx >= TS_PACKET_SIZE) return
        }

        when (pid) {
            0 -> parsePat(pkt, idx, pusi)
            pmtPid -> if (pmtPid >= 0) parsePmt(pkt, idx, pusi)
            audioPid -> if (audioPid >= 0) {
                if (lastAudioCc >= 0 && ((lastAudioCc + 1) and 0x0F) != cc) {
                    // Continuity break: drop unfinished PES so corrupt ADTS never leaks to decoder.
                    pes.reset()
                    pesStarted = false
                }
                lastAudioCc = cc
                if (pusi) {
                    if (pesStarted && pes.size() > 0) {
                        drainPes(pes.toByteArray())
                        pes.reset()
                    }
                    pesStarted = true
                }
                if (pesStarted) {
                    pes.write(pkt, idx, TS_PACKET_SIZE - idx)
                }
            }
        }
    }

    private fun parsePat(pkt: ByteArray, start: Int, pusi: Boolean) {
        var idx = start
        if (pusi) idx += 1 + (pkt[idx].toInt() and 0xFF) // pointer_field
        if (idx + 8 > TS_PACKET_SIZE || (pkt[idx].toInt() and 0xFF) != 0x00) return
        val sectionLen = ((pkt[idx + 1].toInt() and 0x0F) shl 8) or (pkt[idx + 2].toInt() and 0xFF)
        val end = minOf(TS_PACKET_SIZE, idx + 3 + sectionLen - 4) // drop CRC32
        var p = idx + 8
        while (p + 4 <= end) {
            val programNum = ((pkt[p].toInt() and 0xFF) shl 8) or (pkt[p + 1].toInt() and 0xFF)
            val pid = ((pkt[p + 2].toInt() and 0x1F) shl 8) or (pkt[p + 3].toInt() and 0xFF)
            if (programNum != 0) {
                pmtPid = pid
                return
            }
            p += 4
        }
    }

    private fun parsePmt(pkt: ByteArray, start: Int, pusi: Boolean) {
        var idx = start
        if (pusi) idx += 1 + (pkt[idx].toInt() and 0xFF)
        if (idx + 12 > TS_PACKET_SIZE || (pkt[idx].toInt() and 0xFF) != 0x02) return
        val sectionLen = ((pkt[idx + 1].toInt() and 0x0F) shl 8) or (pkt[idx + 2].toInt() and 0xFF)
        val end = minOf(TS_PACKET_SIZE, idx + 3 + sectionLen - 4)
        val programInfoLen = ((pkt[idx + 10].toInt() and 0x0F) shl 8) or (pkt[idx + 11].toInt() and 0xFF)
        var p = idx + 12 + programInfoLen
        while (p + 5 <= end) {
            val streamType = pkt[p].toInt() and 0xFF
            val elemPid = ((pkt[p + 1].toInt() and 0x1F) shl 8) or (pkt[p + 2].toInt() and 0xFF)
            val esInfoLen = ((pkt[p + 3].toInt() and 0x0F) shl 8) or (pkt[p + 4].toInt() and 0xFF)
            if (streamType == STREAM_TYPE_AAC_ADTS) {
                if (audioPid != elemPid) {
                    audioPid = elemPid
                    lastAudioCc = -1
                    pes.reset()
                    pesStarted = false
                }
                return
            }
            p += 5 + esInfoLen
        }
    }

    private fun drainPes(buf: ByteArray) {
        if (buf.size < 9) return
        if (buf[0] != 0.toByte() || buf[1] != 0.toByte() || buf[2] != 1.toByte()) return
        val flags = buf[7].toInt() and 0xFF
        val hdrLen = buf[8].toInt() and 0xFF
        val payloadStart = 9 + hdrLen
        if (payloadStart >= buf.size) return
        if ((flags and 0x80) == 0 || hdrLen < 5) return // need PTS

        val pts90k =
            (((buf[9].toLong() and 0x0EL) shl 29) or
                ((buf[10].toLong() and 0xFFL) shl 22) or
                ((buf[11].toLong() and 0xFEL) shl 14) or
                ((buf[12].toLong() and 0xFFL) shl 7) or
                ((buf[13].toLong() and 0xFEL) ushr 1))
        val rawPtsUs = pts90k * 1000L / 90L
        val base = originPtsUs ?: anchorPts(rawPtsUs).also { originPtsUs = it }
        var framePtsUs = rawPtsUs - base

        var pos = payloadStart
        while (pos + 7 <= buf.size) {
            if ((buf[pos].toInt() and 0xFF) != 0xFF || (buf[pos + 1].toInt() and 0xF0) != 0xF0) {
                pos++
                continue
            }
            val protectionAbsent = (buf[pos + 1].toInt() and 0x01) == 1
            val adtsHdrLen = if (protectionAbsent) 7 else 9
            val profile = ((buf[pos + 2].toInt() ushr 6) and 0x03) + 1 // 2 = AAC-LC
            val freqIdx = (buf[pos + 2].toInt() ushr 2) and 0x0F
            val chCfg = ((buf[pos + 2].toInt() and 0x01) shl 2) or ((buf[pos + 3].toInt() ushr 6) and 0x03)
            val frameLen = ((buf[pos + 3].toInt() and 0x03) shl 11) or
                ((buf[pos + 4].toInt() and 0xFF) shl 3) or
                ((buf[pos + 5].toInt() ushr 5) and 0x07)
            if (frameLen <= adtsHdrLen || pos + frameLen > buf.size) break
            val rate = SAMPLE_RATES.getOrNull(freqIdx) ?: break
            if (rate !in listOf(44_100, 48_000) || chCfg !in 1..2) break

            val asc = byteArrayOf(
                ((profile shl 3) or (freqIdx ushr 1)).toByte(),
                (((freqIdx and 0x01) shl 7) or (chCfg shl 3)).toByte(),
            )
            if (currentConfig == null || !currentConfig!!.contentEquals(asc)) {
                currentConfig = asc
                onConfig(asc.copyOf())
            }
            val rawAac = buf.copyOfRange(pos + adtsHdrLen, pos + frameLen)
            onAudio(framePtsUs, rawAac)
            framePtsUs += 1024L * 1_000_000L / rate
            pos += frameLen
        }
    }

    private companion object {
        const val TS_PACKET_SIZE = 188
        const val SYNC_BYTE: Byte = 0x47
        const val STREAM_TYPE_AAC_ADTS = 0x0F
        val SAMPLE_RATES = intArrayOf(
            96000, 88200, 64000, 48000, 44100, 32000,
            24000, 22050, 16000, 12000, 11025, 8000, 7350,
        )
    }
}
