package com.azurenigmas.intercut.media

import android.content.Context
import android.os.SystemClock
import java.io.DataInputStream
import java.io.DataOutputStream
import java.io.File
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.TimeoutException
import kotlin.math.abs

/** Continuous 16 kHz samples, addressed by media PTS, like internal/ingest/pcm.
 * The reader owns its snapshot, so neither IPC nor matching holds this lock. */
class AudioTimeline {
    private val ring = ShortArray(16 * 16000)
    private var endUs = 0L
    private var write = 0
    private var size = 0
    private var generation = 0L

    @Synchronized fun clear() {
        generation++
        size = 0
        write = 0
    }

    @Synchronized fun append(ptsUs: Long, samples: ShortArray) {
        require(samples.size <= ring.size)
        if (size > 0 && abs(ptsUs - endUs) > 1000) clear()
        val first = minOf(samples.size, ring.size - write)
        samples.copyInto(ring, write, 0, first)
        if (first < samples.size) samples.copyInto(ring, 0, first)
        size = minOf(ring.size, size + samples.size)
        write = (write + samples.size) % ring.size
        endUs = ptsUs + samples.size * 1000L / 16
    }

    @Synchronized fun snapshot(): Snapshot? {
        if (size < 3 * 16000) return null
        val bytes = ByteArray(size * 2)
        val out = ByteBuffer.wrap(bytes).order(ByteOrder.LITTLE_ENDIAN).asShortBuffer()
        val start = (write - size + ring.size) % ring.size
        val first = minOf(size, ring.size - start)
        out.put(ring, start, first)
        out.put(ring, 0, size - first)
        return Snapshot(generation, endUs - size * 1000L / 16, bytes)
    }

    @Synchronized fun current(snapshot: Snapshot) = generation == snapshot.generation

    class Snapshot(val generation: Long, val startUs: Long, val bytes: ByteArray)
}

data class ClockObservation(val state: Int, val offsetUs: Long, val residualUs: Long, val scorePPM: Int)

/** Observation enriched with connection epochs and PTS origins so stale offsets
 * can never be reused across reconnects, re-resolved URLs, or reference switches. */
data class ClockReport(
    val observation: ClockObservation,
    val refConnectionEpoch: Long,
    val sigConnectionEpoch: Long,
    val refPtsStartUs: Long,
    val sigPtsStartUs: Long,
    val refDeadAir: Boolean = false,
    val sigDeadAir: Boolean = false,
    val refSpeaking: Boolean = false,
    val sigSpeaking: Boolean = false,
    val refMeterLevel: Float = 0f,
    val sigMeterLevel: Float = 0f,
    val outQuiet: Boolean = false,
    val inQuiet: Boolean = false,
    val outPauseRisk: Float = 1f,
    val inPauseRisk: Float = 1f,
)

/** Immutable, epoch-bound alignment lock certified for a specific (reference, target) pair. */
data class AlignedClockSnapshot(
    val targetId: String,
    val referenceId: String,
    val monitorToken: Long,
    val refConnectionEpoch: Long,
    val sigConnectionEpoch: Long,
    val refPtsStartUs: Long,
    val sigPtsStartUs: Long,
    val offsetUs: Long,
    val residualUs: Long,
    val scorePPM: Int,
    val observedAtMs: Long,
    val refDeadAir: Boolean = false,
    val sigDeadAir: Boolean = false,
    val refSpeaking: Boolean = false,
    val sigSpeaking: Boolean = false,
    val refMeterLevel: Float = 0f,
    val sigMeterLevel: Float = 0f,
    val outQuiet: Boolean = false,
    val inQuiet: Boolean = false,
    val outPauseRisk: Float = 1f,
    val inPauseRisk: Float = 1f,
)

/** One private tracker per reference/candidate pair, worker thread only. */
class AudioTracker(context: Context, private val timeoutMs: Long) : AutoCloseable {
    constructor(context: Context) : this(context, 3_000L)
    private val worker = ProcessBuilder(
        File(context.applicationInfo.nativeLibraryDir, "libintercut.so").absolutePath, "audio"
    ).apply { environment()["GOMAXPROCS"] = "2" }.start()
    private val writer = DataOutputStream(worker.outputStream.buffered())
    private val reader = DataInputStream(worker.inputStream.buffered())
    private val ipc = Executors.newSingleThreadExecutor { r ->
        Thread(r, "IntercutAudioIpc").apply { isDaemon = true }
    }
    @Volatile private var closed = false
    private var generations: Pair<Long, Long>? = null
    private var epoch = 0L

    fun compare(ref: AudioTimeline, sig: AudioTimeline, nowUs: Long = SystemClock.elapsedRealtimeNanos() / 1000): ClockObservation? {
        if (closed) return null
        val a = ref.snapshot() ?: return null
        val b = sig.snapshot() ?: return null
        val key = a.generation to b.generation
        if (generations != key) {
            generations = key
            epoch++
        }
        val reqEpoch = epoch
        val future = try {
            ipc.submit<ClockObservation> {
                writer.apply {
                    writeLong(reqEpoch)
                    writeLong(nowUs)
                    writeLong(a.startUs)
                    writeLong(b.startUs)
                    writeInt(a.bytes.size / 2)
                    writeInt(b.bytes.size / 2)
                    write(a.bytes)
                    write(b.bytes)
                    flush()
                }
                with(reader) {
                    ClockObservation(readInt(), readLong(), readLong(), readInt())
                }
            }
        } catch (_: Exception) {
            close()
            throw IllegalStateException("audio tracker closed")
        }
        val observation = try {
            future.get(timeoutMs, TimeUnit.MILLISECONDS)
        } catch (e: TimeoutException) {
            future.cancel(true)
            close()
            throw IllegalStateException("audio tracker timed out", e)
        } catch (e: InterruptedException) {
            future.cancel(true)
            close()
            throw e
        } catch (e: Exception) {
            close()
            throw IllegalStateException("audio tracker failed", e)
        }
        return observation.takeIf { ref.current(a) && sig.current(b) }
    }

    override fun close() {
        if (closed) return
        closed = true
        ipc.shutdownNow()
        runCatching { worker.destroyForcibly() }
        runCatching { reader.close() }
        runCatching { writer.close() }
    }
}
