package com.azurenigmas.intercut.media

import kotlin.math.ln
import kotlin.math.max
import kotlin.math.sqrt

/**
 * Pure-Kotlin 16 kHz mono pre-AEC speech activity & pause-safety tracker.
 * Mirrors the acoustic safety semantics of internal/live/policy.go:
 * - 10 ms RMS blocks (160 samples @ 16 kHz)
 * - Causal noise-floor estimate so quiet commentators over game audio remain eligible
 * - Dual-side 56 ms onset guard (55 ms native guard + 1 ms rounding margin)
 * - deadAir check (< 0.0001 RMS over 2 s) matching policy.go:227
 */
class SpeechActivityTracker(
    private val sampleRate: Int = 16_000,
    private val capacityBlocks: Int = 1_600, // 16 s @ 10 ms/block
) {
    private val blockSamples = sampleRate / 100 // 160 @ 16 kHz
    private val blockUs = 10_000L
    private val rms = FloatArray(capacityBlocks)
    private val speech = BooleanArray(capacityBlocks)
    private val scratch = FloatArray(capacityBlocks)

    private var write = 0
    private var count = 0
    private var endUs = 0L
    private var hangRemain = 0
    private var activeSpeech = false
    private var noiseFloorRms = 0.003f

    private var accumSq = 0.0
    private var accumCount = 0
    private var accumStartUs = Long.MIN_VALUE

    @Synchronized
    fun clear() {
        write = 0
        count = 0
        endUs = 0L
        hangRemain = 0
        activeSpeech = false
        accumSq = 0.0
        accumCount = 0
        accumStartUs = Long.MIN_VALUE
    }

    @Synchronized
    fun append(ptsUs: Long, samples: ShortArray) {
        if (samples.isEmpty()) return
        if (accumStartUs == Long.MIN_VALUE) {
            accumStartUs = ptsUs
        } else if (count > 0 && kotlin.math.abs(ptsUs - (accumStartUs + accumCount * 1_000_000L / sampleRate)) > 2_000L) {
            clear()
            accumStartUs = ptsUs
        }
        for (s in samples) {
            val v = s / 32768.0
            accumSq += v * v
            accumCount++
            if (accumCount == blockSamples) {
                val blockRms = sqrt(accumSq / blockSamples).toFloat()
                pushBlock(accumStartUs + blockUs, blockRms)
                accumStartUs += blockUs
                accumSq = 0.0
                accumCount = 0
            }
        }
    }

    private fun pushBlock(blockEndUs: Long, blockRms: Float) {
        rms[write] = blockRms
        val enterThresh = max(MIN_SPEECH_RMS, noiseFloorRms * ENTER_RATIO)
        val exitThresh = max(MIN_SPEECH_RMS * 0.65f, noiseFloorRms * EXIT_RATIO)
        if (blockRms >= enterThresh) {
            activeSpeech = true
            hangRemain = HANG_BLOCKS
        } else if (activeSpeech) {
            if (blockRms >= exitThresh) {
                hangRemain = HANG_BLOCKS
            } else if (--hangRemain <= 0) {
                activeSpeech = false
            }
        }
        speech[write] = activeSpeech
        write = (write + 1) % capacityBlocks
        count = minOf(capacityBlocks, count + 1)
        endUs = blockEndUs
        if (count % 50 == 0) updateNoiseFloor()
    }

    private fun updateNoiseFloor() {
        val n = minOf(count, 1_000) // last 10 s
        if (n < 20) return
        val start = (write - n + capacityBlocks) % capacityBlocks
        var out = 0
        for (i in 0 until n) {
            val v = rms[(start + i) % capacityBlocks]
            if (v > 0.0001f) scratch[out++] = v
        }
        if (out < 10) return
        scratch.sort(0, out)
        val p15 = scratch[(out * 0.15f).toInt().coerceIn(0, out - 1)]
        noiseFloorRms = noiseFloorRms * 0.7f + p15 * 0.3f
    }

    @Synchronized
    fun latestRms(): Float = if (count == 0) 0f else rms[(write - 1 + capacityBlocks) % capacityBlocks]

    @Synchronized
    fun isSpeakingNow(): Boolean = count > 0 && speech[(write - 1 + capacityBlocks) % capacityBlocks]

    /** Returns true if every 10 ms block across [endUs - windowMs, endUs] is silent (< 0.0001 RMS). */
    @Synchronized
    fun isDeadAir(windowMs: Long = 2_000L): Boolean {
        val bins = ((windowMs * 1_000L) / blockUs).toInt()
        if (count < bins || bins <= 0) return false
        for (i in 1..bins) {
            val idx = (write - i + capacityBlocks) % capacityBlocks
            val v = rms[idx]
            if (v >= DEAD_AIR_RMS && v.isFinite()) return false
        }
        return true
    }

    /** Returns true if [startUs - guardMs, endUs + guardMs] is covered and free of detected speech. */
    @Synchronized
    fun isQuietRange(startUs: Long, endUsQuery: Long, guardMs: Long = ONSET_GUARD_MS): Boolean {
        if (count == 0 || startUs > endUsQuery) return false
        val firstUs = endUs - count * blockUs
        val qStart = startUs - guardMs * 1_000L
        val qEnd = endUsQuery + guardMs * 1_000L
        if (qStart < firstUs || qEnd > endUs) return false
        val i0 = ((qStart - firstUs) / blockUs).toInt().coerceIn(0, count - 1)
        val i1 = ((qEnd - firstUs) / blockUs).toInt().coerceIn(0, count - 1)
        val base = (write - count + capacityBlocks) % capacityBlocks
        for (i in i0..i1) {
            if (speech[(base + i) % capacityBlocks]) return false
        }
        return true
    }

    /** Normalized acoustic risk [0..1] across +-30 ms around a candidate seam (higher = riskier cut). */
    @Synchronized
    fun pauseRisk(atUs: Long): Float {
        if (count == 0) return 1f
        val firstUs = endUs - count * blockUs
        val qStart = atUs - 30_000L
        val qEnd = atUs + 30_000L
        if (qStart < firstUs || qEnd > endUs) return 1f
        val i0 = ((qStart - firstUs) / blockUs).toInt().coerceIn(0, count - 1)
        val i1 = ((qEnd - firstUs) / blockUs).toInt().coerceIn(0, count - 1)
        val base = (write - count + capacityBlocks) % capacityBlocks
        var maxRms = 0f
        var anySpeech = false
        for (i in i0..i1) {
            val idx = (base + i) % capacityBlocks
            if (speech[idx]) anySpeech = true
            if (rms[idx] > maxRms) maxRms = rms[idx]
        }
        if (anySpeech) return 1f
        val dbAboveFloor = (20.0 * ln((max(maxRms, 1e-6f) / max(noiseFloorRms, 1e-4f)).toDouble()) / ln(10.0)).toFloat()
        return (dbAboveFloor / 12f).coerceIn(0f, 1f)
    }

    /** Visual meter level mapped cleanly to [0..1] over [-48 dBFS .. -6 dBFS]. */
    @Synchronized
    fun meterLevel(): Float {
        val v = latestRms()
        if (v <= 1e-5f) return 0f
        val db = 20.0 * ln(v.toDouble()) / ln(10.0)
        return ((db + 48.0) / 42.0).toFloat().coerceIn(0f, 1f)
    }

    @Synchronized
    fun coverage(): Pair<Long, Long>? = if (count == 0) null else (endUs - count * blockUs) to endUs

    companion object {
        const val ONSET_GUARD_MS = 56L
        const val DEAD_AIR_RMS = 0.0001f
        private const val MIN_SPEECH_RMS = 0.008f // ~ -42 dBFS
        private const val ENTER_RATIO = 2.51f     // +8 dB
        private const val EXIT_RATIO = 1.58f      // +4 dB
        private const val HANG_BLOCKS = 18        // 180 ms hang-over
    }
}
