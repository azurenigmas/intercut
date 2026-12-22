package com.azurenigmas.intercut.media

import android.app.Activity
import android.app.Instrumentation
import android.os.Bundle
import android.os.SystemClock
import java.io.File
import kotlin.math.abs

/** Local KPL recordings supplied by check-device-audio.sh. No audio output. */
class AudioCheck : Instrumentation() {
    override fun onCreate(arguments: Bundle?) {
        super.onCreate(arguments)
        start()
    }

    private fun decode(name: String): ArrayDeque<Pair<Long, ShortArray>> {
        val chunks = ArrayDeque<Pair<Long, ShortArray>>()
        AnalysisDecoder { pts, samples -> chunks.addLast(pts to samples.copyOf()) }.use { decoder ->
            val tap = FlvTap(decoder::configure, decoder::push, {}, { _, _ -> }, captureVideo = false)
            File(targetContext.cacheDir, "audio-$name.flv").inputStream().use { input ->
                val buf = ByteArray(4093)
                while (true) {
                    val n = input.read(buf)
                    if (n < 0) break
                    tap.feed(buf, 0, n)
                }
            }
        }
        check(chunks.sumOf { it.second.size } in 479000..482000) { "$name PCM length" }
        return chunks
    }

    override fun onStart() {
        val stats = StringBuilder()
        val outcome = runCatching {
            val start = SystemClock.elapsedRealtime()
            val ref = decode("ref")
            val sig = decode("sig")
            val weak = decode("weak")
            stats.append("decode90sMs=").append(SystemClock.elapsedRealtime() - start)
            AudioTracker(targetContext).use { tracker ->
                val a = AudioTimeline()
                val b = AudioTimeline()
                for (test in listOf(sig, weak)) {
                    a.clear()
                    b.clear()
                    val refCopy = ArrayDeque(ref)
                    var locks = 0
                    for (sec in 16..30 step 2) {
                        for ((chunks, lane) in listOf(refCopy to a, test to b)) {
                            while (chunks.isNotEmpty() && chunks.first().first < sec * 1000000L) {
                                val (pts, data) = chunks.removeFirst()
                                lane.append(pts, data)
                            }
                        }
                        val now = SystemClock.elapsedRealtime()
                        val r = checkNotNull(tracker.compare(a, b, sec * 1000000L))
                        stats.append(" ").append(r.state).append("/").append(r.offsetUs)
                            .append("/").append(SystemClock.elapsedRealtime() - now)
                        if (r.state == 1) {
                            check(test === sig && abs(r.offsetUs + 2467625) < 33333) { "false lock" }
                            if (r.scorePPM > 0) locks++
                        }
                    }
                    if (test === sig) check(locks >= 3) { "no stable lock" }
                }
            }
        }
        val error = outcome.exceptionOrNull()
        finish(if (error == null) Activity.RESULT_OK else Activity.RESULT_CANCELED, Bundle().apply {
            putString("stream", "$stats\n" + (error?.stackTraceToString() ?: "AudioCheck PASS"))
        })
    }
}
