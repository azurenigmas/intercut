package com.azurenigmas.intercut.media

import android.media.AudioFormat
import android.media.MediaCodec
import android.media.MediaFormat
import java.nio.ByteBuffer
import java.nio.ByteOrder
import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.roundToInt
import kotlin.math.sin

/**
 * One worker and one FLV source per decoder. As in Telegram's video/AudioDecoder,
 * queue a single access unit and drain the decoder using its BufferInfo. No AudioTrack.
 */
class AnalysisDecoder(private val onPcm: (ptsUs: Long, samples: ShortArray) -> Unit) : AutoCloseable {
    private val info = MediaCodec.BufferInfo()
    private var codec: MediaCodec? = null
    private lateinit var config: AnalysisAacConfig
    private lateinit var description: ByteArray
    private lateinit var inputClock: AnalysisClock
    private lateinit var converter: AnalysisResampler
    private var scratch = ByteBuffer.allocate(4096).order(ByteOrder.LITTLE_ENDIAN)
    private var closed = false

    fun configure(asc: ByteArray) {
        check(!closed)
        val parsed = AnalysisAacConfig.parse(asc)
        if (codec != null && description.contentEquals(asc)) return
        endEpoch()
        config = parsed
        description = asc.copyOf()
        beginEpoch()
    }

    private fun beginEpoch() {
        val format = MediaFormat.createAudioFormat(MediaFormat.MIMETYPE_AUDIO_AAC, config.rate, config.channels)
        format.setByteBuffer("csd-0", ByteBuffer.wrap(description))
        format.setInteger(MediaFormat.KEY_IS_ADTS, 0)
        format.setInteger(MediaFormat.KEY_PCM_ENCODING, AudioFormat.ENCODING_PCM_16BIT)
        inputClock = AnalysisClock(config.rate)
        converter = AnalysisResampler(config.rate, config.channels, onPcm)
        val decoder = MediaCodec.createDecoderByType(MediaFormat.MIMETYPE_AUDIO_AAC)
        try {
            decoder.configure(format, null, null, 0)
            decoder.start()
            codec = decoder
        } catch (error: Throwable) {
            decoder.release()
            throw error
        }
    }

    fun push(ptsUs: Long, aac: ByteArray) {
        check(codec != null && !closed)
        require(aac.isNotEmpty())
        if (inputClock.discontinuous(ptsUs)) {
            // Do not carry AAC overlap, fractional phase or FIR history across a gap.
            endEpoch()
            beginEpoch()
        }
        val decoder = checkNotNull(codec)
        val index = inputSlot(decoder)
        val buffer = checkNotNull(decoder.getInputBuffer(index))
        buffer.clear()
        require(aac.size <= buffer.remaining())
        buffer.put(aac)
        val time = inputClock.advance(ptsUs, config.frameSamples)
        decoder.queueInputBuffer(index, 0, aac.size, time, 0)
        drain(decoder, false)
    }

    private fun inputSlot(decoder: MediaCodec): Int {
        repeat(40) {
            val index = decoder.dequeueInputBuffer(5_000L)
            if (index >= 0) return index
            drain(decoder, false)
        }
        error("AAC input stalled")
    }

    private fun drain(decoder: MediaCodec, ending: Boolean) {
        var deadline = System.nanoTime() + 250_000_000L
        while (true) {
            val index = decoder.dequeueOutputBuffer(info, if (ending) 5_000L else 0L)
            when (index) {
                MediaCodec.INFO_TRY_AGAIN_LATER -> if (!ending) return
                MediaCodec.INFO_OUTPUT_FORMAT_CHANGED -> {
                    val output = decoder.outputFormat
                    check(output.getInteger(MediaFormat.KEY_SAMPLE_RATE) == config.rate)
                    check(output.getInteger(MediaFormat.KEY_CHANNEL_COUNT) == config.channels)
                    check(output.getInteger(MediaFormat.KEY_PCM_ENCODING, AudioFormat.ENCODING_PCM_16BIT)
                        == AudioFormat.ENCODING_PCM_16BIT)
                }
                else -> if (index >= 0) {
                    val hasPcm = info.size > 0 && info.flags and MediaCodec.BUFFER_FLAG_CODEC_CONFIG == 0
                    try {
                        if (hasPcm) {
                            val pcm = checkNotNull(decoder.getOutputBuffer(index))
                            pcm.limit(info.offset + info.size)
                            pcm.position(info.offset)
                            if (scratch.capacity() < info.size) {
                                scratch = ByteBuffer.allocate(info.size).order(ByteOrder.LITTLE_ENDIAN)
                            }
                            scratch.clear()
                            scratch.put(pcm)
                            scratch.flip()
                        }
                    } finally {
                        decoder.releaseOutputBuffer(index, false)
                    }
                    // Do not hold a codec slot while the downstream pipe is busy.
                    if (hasPcm) converter.accept(info.presentationTimeUs, scratch)
                    if (info.flags and MediaCodec.BUFFER_FLAG_END_OF_STREAM != 0) return
                    deadline = System.nanoTime() + 250_000_000L
                }
            }
            check(System.nanoTime() < deadline) { "AAC drain stalled" }
        }
    }

    private fun endEpoch() {
        val decoder = codec ?: return
        codec = null
        try {
            if (inputClock.frames > 0) {
                decoder.queueInputBuffer(inputSlot(decoder), 0, 0, inputClock.nextUs, MediaCodec.BUFFER_FLAG_END_OF_STREAM)
                drain(decoder, true)
                converter.finish()
            }
        } finally {
            decoder.release()
        }
    }

    override fun close() {
        closed = true
        endEpoch()
    }
}

internal data class AnalysisAacConfig(val rate: Int, val channels: Int, val frameSamples: Int) {
    companion object {
        fun parse(asc: ByteArray): AnalysisAacConfig {
            require(asc.size in 2..4096)
            val bits = ((asc[0].toInt() and 255) shl 8) or (asc[1].toInt() and 255)
            require(bits ushr 11 == 2) { "Expected AAC-LC" }
            val rate = when ((bits ushr 7) and 15) {
                3 -> 48_000
                4 -> 44_100
                else -> throw IllegalArgumentException("Unsupported AAC sampling index")
            }
            val channels = (bits ushr 3) and 15
            require(channels in 1..2)
            return AnalysisAacConfig(rate, channels, if (bits and 4 == 0) 1024 else 960)
        }
    }
}

/** Like internal/ingest/decode.go audioClock: never accumulate FLV timestamp rounding. */
internal class AnalysisClock(private val rate: Int) {
    var originUs = 0L
        private set
    var frames = 0L
        private set
    val nextUs get() = originUs + (frames * 1_000_000L + rate / 2) / rate

    fun discontinuous(ptsUs: Long) = frames != 0L && ptsUs - nextUs !in -1000L..1000L

    fun advance(ptsUs: Long, count: Int): Long {
        if (frames == 0L || discontinuous(ptsUs)) {
            originUs = ptsUs
            frames = 0
        }
        val start = nextUs
        frames += count
        return start
    }
}

/**
 * Rational polyphase Blackman-windowed sinc. Read 80 future input samples to
 * center the FIR on each output timestamp, with zero extension only at boundaries.
 */
internal class AnalysisResampler(
    private val rate: Int,
    private val channels: Int,
    private val emit: (Long, ShortArray) -> Unit,
) {
    private val clock = AnalysisClock(rate)
    private val taps = if (rate == 48_000) taps48 else taps44
    private val history = FloatArray(256)
    private var received = 0L
    private var produced = 0L

    fun accept(ptsUs: Long, pcm: ByteBuffer) {
        require(pcm.remaining() % (2 * channels) == 0)
        val frames = pcm.remaining() / (2 * channels)
        if (frames == 0) return
        if (clock.discontinuous(ptsUs)) {
            finish()
            history.fill(0f)
            received = 0
            produced = 0
        }
        clock.advance(ptsUs, frames)
        consume(pcm, frames)
    }

    fun finish() {
        if (received == clock.frames && received > 0) consume(null, HALF)
    }

    private fun consume(pcm: ByteBuffer?, count: Int) {
        val end = ((received + count - HALF).coerceAtLeast(0L) * OUT + rate - 1) / rate
        val output = if (end > produced) ShortArray((end - produced).toInt()) else null
        val startUs = clock.originUs + (produced * 1_000_000L + OUT / 2) / OUT
        var index = 0
        repeat(count) {
            val mono = when {
                pcm == null -> 0f
                channels == 1 -> pcm.short.toFloat()
                else -> (pcm.short.toInt() + pcm.short.toInt()) * 0.5f
            }
            history[received.toInt() and 255] = mono
            received++
            val position = produced * rate
            val center = position / OUT
            if (center + HALF < received) {
                val filter = taps[((position % OUT) * taps.size / OUT).toInt()]
                var value = 0f
                for (k in filter.indices) {
                    value += filter[k] * history[(center.toInt() - HALF + k) and 255]
                }
                output!![index++] = value.roundToInt().coerceIn(-32768, 32767).toShort()
                produced++
            }
        }
        if (output != null) emit(startUs, output)
    }

    private companion object {
        const val OUT = 16_000
        const val HALF = 80
        val taps44 by lazy { kernels(44_100, 160) }
        val taps48 by lazy { kernels(48_000, 1) }

        fun kernels(rate: Int, phases: Int) = Array(phases) { phase ->
            val cutoff = 2.0 * 7200 / rate
            val coefficients = DoubleArray(2 * HALF + 1) { k ->
                val x = k - HALF - phase.toDouble() / phases
                val sinc = if (x == 0.0) cutoff else sin(PI * cutoff * x) / (PI * x)
                val angle = PI * (k - HALF) / HALF
                sinc * (0.42 + 0.5 * cos(angle) + 0.08 * cos(2 * angle))
            }
            val sum = coefficients.sum()
            FloatArray(coefficients.size) { k -> (coefficients[k] / sum).toFloat() }
        }
    }
}
