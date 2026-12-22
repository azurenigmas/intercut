package com.azurenigmas.intercut.media

import java.nio.ByteBuffer
import java.nio.ByteOrder
import kotlin.math.*

private fun tone(rate: Int, hz: Int, channels: Int, step: Int, invert: Boolean = false): ShortArray {
    val chunks = mutableListOf<ShortArray>()
    var produced = 0L
    val origin = 17_000_000L
    val resampler = AnalysisResampler(rate, channels) { time, samples ->
        check(time == origin + (produced * 1000000L + 8000) / 16000)
        check(samples.isNotEmpty() && samples !== chunks.lastOrNull())
        chunks.add(samples)
        produced += samples.size
    }
    val length = rate * 2
    for (at in 0 until length step step) {
        val count = min(step, length - at)
        val pcm = ByteBuffer.allocate(count * channels * 2).order(ByteOrder.LITTLE_ENDIAN)
        repeat(count) {
            val x = (24000 * sin(2 * PI * (at + it) * hz / rate)).roundToInt()
            pcm.putShort(x.toShort())
            if (channels == 2) pcm.putShort((if (invert) -x else x).toShort())
        }
        val pts = origin + (at * 1000L / rate) * 1000
        pcm.flip()
        resampler.accept(pts, pcm)
    }
    resampler.finish()
    resampler.finish()
    check(produced == 32000L)
    val result = ShortArray(32000)
    var start = 0
    for (chunk in chunks) {
        chunk.copyInto(result, start)
        start += chunk.size
    }
    return result
}

private fun db(x: ShortArray): Double {
    var power = 0.0
    for (i in 128 until x.size - 128) power += x[i].toDouble() * x[i]
    return 10 * log10(power / (x.size - 256) / (24000.0 * 24000.0 * 0.5))
}

fun main() {
    check(AnalysisAacConfig.parse(byteArrayOf(0x12, 0x10)) == AnalysisAacConfig(44100, 2, 1024))
    check(AnalysisAacConfig.parse(byteArrayOf(0x11, 0x88.toByte())) == AnalysisAacConfig(48000, 1, 1024))
    check(runCatching { AnalysisAacConfig.parse(byteArrayOf(0x2a, 0x10)) }.isFailure)
    for (rate in listOf(44100, 48000)) {
        val clock = AnalysisClock(rate)
        repeat(100_000) { i ->
            val predicted = (i * 1024_000_000L + rate / 2) / rate
            val timestamp = if (i == 0) 0L else predicted + (if (i % 2 == 0) 1000 else -1000)
            check(clock.advance(timestamp, 1024) == predicted)
        }
        check(clock.discontinuous(clock.nextUs + 1001))
        check(clock.discontinuous(clock.nextUs - 1001))
        val sound = tone(rate, 1000, 1, 1024)
        check(sound.contentEquals(tone(rate, 1000, 2, 71)))
        check(tone(rate, 1000, 2, 1024, true).all { it == 0.toShort() })
        check((128 until sound.size - 128).all {
            abs(sound[it] - 24000 * sin(2 * PI * it / 16)) < 3
        })
        val pass = db(tone(rate, 6400, 1, 1011))
        val stop = db(tone(rate, 8500, 2, 997))
        check(abs(pass) < 0.05 && stop < -65)
        val output = mutableListOf<Pair<Long, ShortArray>>()
        val r = AnalysisResampler(rate, 1) { pts, samples -> output.add(pts to samples) }
        r.accept(0L, ByteBuffer.wrap(ByteArray(2048) { 42 }))
        r.accept(1_000_000L, ByteBuffer.allocate(2048))
        r.finish()
        val afterGap = output.filter { it.first >= 1_000_000L }
        check(afterGap.first().first == 1_000_000L)
        check(afterGap.all { (_, samples) -> samples.all { it == 0.toShort() } })
        println("$rate Hz -> 16000 Hz: 6.4 kHz $pass dB, 8.5 kHz $stop dB")
    }
}
