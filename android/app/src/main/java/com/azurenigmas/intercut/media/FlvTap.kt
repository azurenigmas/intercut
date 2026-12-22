package com.azurenigmas.intercut.media

/**
 * Passive observer for one continuous FLV connection. Like Media3 1.11.1
 * FlvExtractor / AudioTagPayloadReader / VideoTagPayloadReader, anchor live
 * sample times at the first emitted DTS, adding signed CTS only for video.
 * Call serially from the reader. Callback arrays belong to the recipient.
 * A broken stream disables this tap until the next connection creates a new one.
 */
class FlvTap(
    val onConfig: (ByteArray) -> Unit,
    val onAudio: (Long, ByteArray) -> Unit,
    val onVideoConfig: (ByteArray) -> Unit,
    val onKeyframe: (Long, ByteArray) -> Unit,
    val captureVideo: Boolean = true,
) {
    private enum class Part { FILE, EXTRA, SIZE, TAG, DATA, STOPPED }

    private var part = Part.FILE
    private var need = 9
    private var used = 0
    private val header = ByteArray(11)
    private var flags = 0
    private var tag = 0
    private var size = 0
    private var data = ByteArray(0)
    private var dtsUs = 0L
    private var originUs: Long? = null
    private var mediaSeen = false
    private var audioConfigured = false
    private var nalWidth = 0
    private var nalLength = 0
    private var nalBytes = 0
    private var nalRemaining = 0

    fun feed(bytes: ByteArray, offset: Int, length: Int) {
        require(offset >= 0 && length >= 0 && offset <= bytes.size - length)
        var pos = offset
        val end = offset + length
        while (pos < end && part != Part.STOPPED) {
            val count = minOf(need - used, end - pos)
            if (part == Part.DATA && tag == 9 && !captureVideo) {
                if (!videoPrefix(bytes, pos, count)) {
                    part = Part.STOPPED
                    return
                }
            } else if (part != Part.EXTRA) {
                val dst = if (part == Part.DATA) data else header
                bytes.copyInto(dst, used, pos, pos + count)
            }
            pos += count
            used += count
            if (used == need && !advance()) {
                part = Part.STOPPED
                data = ByteArray(0)
            }
        }
    }

    // Audio-only observers need the first playable AVC frame for the time
    // origin. Read lengths in place, skipping NAL bytes even across chunks.
    private fun videoPrefix(bytes: ByteArray, offset: Int, length: Int): Boolean {
        val prefix = minOf(length, (5 - used).coerceAtLeast(0))
        if (prefix > 0) bytes.copyInto(data, used, offset, offset + prefix)
        if (length == prefix || data.uint(0, 1) and 15 != 7) return true
        var pos = offset + prefix
        val end = offset + length
        if (data.uint(1, 1) == 0) {
            if (size > 65541) return false
            reserve(size)
            bytes.copyInto(data, used + prefix, pos, end)
        } else if (data.uint(0, 1) == 0x17 && data.uint(1, 1) == 1 && nalWidth != 0) {
            while (pos < end) {
                if (nalRemaining > 0) {
                    val n = minOf(nalRemaining, end - pos)
                    nalRemaining -= n
                    pos += n
                } else {
                    nalLength = (nalLength shl 8) or (bytes[pos++].toInt() and 255)
                    if (++nalBytes == nalWidth) {
                        if (nalLength <= 0 || nalLength > size - used - (pos - offset)) return false
                        nalRemaining = nalLength
                        nalBytes = 0
                        nalLength = 0
                    }
                }
            }
        }
        return true
    }

    private fun reserve(n: Int) {
        if (data.size < n) data = data.copyOf(maxOf(n, (data.size * 2).coerceAtMost(4 * 1024 * 1024)))
    }

    private fun next(state: Part, length: Int): Boolean {
        part = state
        need = length
        used = 0
        return true
    }

    private fun advance(): Boolean {
        when (part) {
            Part.FILE -> {
                if (header.uint(0, 4) != 0x464c5601) return false
                flags = header.uint(4, 1)
                if (flags and 0xfa != 0) return false
                val start = header.uint(5, 4)
                if (start !in 9..65536) return false
                return if (start > 9) next(Part.EXTRA, start - 9) else next(Part.SIZE, 4)
            }
            Part.EXTRA -> return next(Part.SIZE, 4)
            Part.SIZE -> {
                // Verify PreviousTagSize before exposing any bytes of that tag.
                if (header.uint(0, 4) != (if (tag == 0) 0 else 11 + size)) return false
                if (tag != 0 && !emit()) return false
                return next(Part.TAG, 11)
            }
            Part.TAG -> {
                tag = header.uint(0, 1)
                size = header.uint(1, 3)
                if (header.uint(8, 3) != 0) return false
                val limit = when (tag) {
                    8 -> 64 * 1024
                    9 -> 4 * 1024 * 1024
                    18 -> 512 * 1024
                    else -> return false
                }
                if (size !in 1..limit) return false
                dtsUs = ((header.uint(7, 1) shl 24) or header.uint(4, 3)) * 1000L
                reserve(if (!captureVideo && tag == 9) 5 else size)
                return next(Part.DATA, size)
            }
            Part.DATA -> return next(Part.SIZE, 4)
            Part.STOPPED -> return false
        }
    }

    private fun sampleTime(): Long {
        val start = originUs ?: dtsUs.also { originUs = it }
        return dtsUs - start
    }

    private fun emit(): Boolean {
        if (tag == 18) {
            if (!mediaSeen && originUs == null && Metadata(data, size).hasDuration()) originUs = 0L
            return true
        }
        if ((tag == 8 && flags and 4 == 0) || (tag == 9 && flags and 1 == 0)) return true
        mediaSeen = true
        val format = data.uint(0, 1)
        if (tag == 8) {
            if (format ushr 4 != 10) {
                // Other Media3 audio readers can establish the clock before AVC.
                if (format ushr 4 in 7..8 || format ushr 4 == 2) sampleTime()
                return true
            }
            if (size < 3) return false
            when (data.uint(1, 1)) {
                0 -> {
                    if (size !in 4..4098) return false
                    if (!audioConfigured) onConfig(data.copyOfRange(2, size))
                    audioConfigured = true
                }
                1 -> {
                    val time = sampleTime()
                    if (audioConfigured) onAudio(time, data.copyOfRange(2, size))
                }
            }
            return true
        }
        val frameType = format ushr 4
        if (format and 15 != 7 || frameType == 5) return true
        if (size < 5) return false
        when (data.uint(1, 1)) {
            0 -> if (nalWidth == 0) {
                if (!readAvcConfig()) return false
                if (captureVideo) onVideoConfig(data.copyOfRange(5, size))
            }
            1 -> if (nalWidth != 0 && frameType == 1) {
                var pos = 5
                if (pos == size) return false
                if (!captureVideo) {
                    if (nalBytes != 0 || nalRemaining != 0) return false
                    sampleTime()
                    return true
                }
                while (pos < size) {
                    if (size - pos < nalWidth) return false
                    val n = data.uint(pos, nalWidth)
                    pos += nalWidth
                    if (n <= 0 || n > size - pos) return false
                    pos += n
                }
                val cts = (data.uint(2, 3) shl 8) shr 8
                onKeyframe(sampleTime() + cts * 1000L, data.copyOfRange(5, size))
            }
        }
        return true
    }

    private fun readAvcConfig(): Boolean {
        if (size !in 12..65541 || data.uint(5, 1) != 1) return false
        val width = (data.uint(9, 1) and 3) + 1
        if (width == 3) return false
        var pos = 10
        repeat(2) { group ->
            if (pos >= size) return false
            val count = data.uint(pos++, 1) and (if (group == 0) 31 else 255)
            if (count == 0) return false
            repeat(count) {
                if (size - pos < 2) return false
                val n = data.uint(pos, 2)
                pos += 2
                if (n <= 0 || n > size - pos) return false
                pos += n
            }
        }
        nalWidth = width
        return true
    }

    private fun ByteArray.uint(pos: Int, count: Int): Int {
        var result = 0
        for (i in pos until pos + count) result = (result shl 8) or (this[i].toInt() and 255)
        return result
    }

    // ScriptTagPayloadReader keeps absolute timestamps only when a positive
    // onMetaData.duration precedes media. Skip AMF0 values without a map.
    private inner class Metadata(val bytes: ByteArray, val end: Int) {
        private var pos = 0

        private fun take(n: Int): Int {
            if (n < 0 || n > end - pos) return -1
            val start = pos
            pos += n
            return start
        }

        private fun number(n: Int): Int {
            val start = take(n)
            return if (start < 0) -1 else bytes.uint(start, n)
        }

        private fun name(expected: String): Boolean {
            val n = number(2)
            val start = take(n)
            return start >= 0 && n == expected.length &&
                expected.indices.all { bytes[start + it].toInt() == expected[it].code }
        }

        fun hasDuration(): Boolean {
            if (number(1) != 2 || !name("onMetaData") || number(1) != 8) return false
            val count = number(4)
            if (count !in 1..end) return false
            repeat(count) {
                val duration = name("duration")
                val type = number(1)
                if (duration && type == 0) {
                    if (end - pos < 8) return false
                    var bits = 0L
                    repeat(8) { bits = (bits shl 8) or number(1).toLong() }
                    return Double.fromBits(bits) > 0.0
                }
                if (!skip(type, 0)) return false
            }
            return false
        }

        private fun skip(type: Int, depth: Int): Boolean {
            if (depth > 12) return false
            return when (type) {
                0 -> take(8) >= 0
                1 -> take(1) >= 0
                2 -> take(number(2)) >= 0
                3 -> {
                    while (true) {
                        if (take(number(2)) < 0) return false
                        val nested = number(1)
                        if (nested == 9) break
                        if (!skip(nested, depth + 1)) return false
                    }
                    true
                }
                5, 6 -> true
                8, 10 -> {
                    val count = number(4)
                    if (count !in 0..end) return false
                    repeat(count) {
                        if (type == 8 && take(number(2)) < 0) return false
                        if (!skip(number(1), depth + 1)) return false
                    }
                    true
                }
                11 -> take(10) >= 0
                else -> false
            }
        }
    }
}
