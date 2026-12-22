package com.azurenigmas.intercut.engine

import android.content.Context
import java.io.DataOutputStream
import java.io.File
import java.io.IOException
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.TimeoutException

/** Result of one 426x240 luma frame inspection: match/non-match classification
 * plus optional KPL game clock OCR coarse/edge-flip reading. */
data class FrameInspection(
    val verification: RoomVerification,
    val clockSec: Int = 0,
    val clockConfidence: Float = 0f,
    val hasClock: Boolean = false,
    val isClockEdge: Boolean = false,
)

/** One private stdio worker per stage. All frame operations run off the UI thread. */
class NativeBridge(context: Context, private val timeoutMs: Long) {
    constructor(context: Context) : this(context, 2_000L)
    private val binary = File(context.applicationInfo.nativeLibraryDir, "libintercut.so")
    private val ipc = Executors.newSingleThreadExecutor { r ->
        Thread(r, "IntercutProbeIpc").apply { isDaemon = true }
    }
    @Volatile private var process: Process? = null
    @Volatile private var closed = false
    private var writer: DataOutputStream? = null

    @Synchronized
    fun inspect(epoch: Long, ptsUs: Long, luma: ByteArray): RoomVerification =
        inspectFrame(epoch, ptsUs, luma).verification

    @Synchronized
    fun inspectFrame(epoch: Long, ptsUs: Long, luma: ByteArray): FrameInspection {
        if (closed || luma.size != 426 * 240) return FrameInspection(RoomVerification.UNKNOWN)
        val future = try {
            ipc.submit<FrameInspection> {
                val worker = process?.takeIf { it.isAlive } ?: ProcessBuilder(binary.absolutePath, "frame").start().also {
                    process = it
                    writer = DataOutputStream(it.outputStream)
                    if (closed) it.destroyForcibly()
                }
                writer!!.apply {
                    writeLong(epoch)
                    writeLong(ptsUs)
                    write(luma)
                    flush()
                }
                val buf = ByteArray(8)
                var read = 0
                while (read < buf.size) {
                    val n = worker.inputStream.read(buf, read, buf.size - read)
                    if (n < 0) throw IOException("probe eof")
                    read += n
                }
                val kind = when (buf[0].toInt() and 0xFF) {
                    1 -> RoomVerification.MATCH_COSTREAM
                    2 -> RoomVerification.NON_MATCH
                    else -> RoomVerification.UNKNOWN
                }
                val flags = buf[1].toInt() and 0xFF
                val confBP = ((buf[2].toInt() and 0xFF) shl 8) or (buf[3].toInt() and 0xFF)
                val sec = ((buf[4].toInt() and 0xFF) shl 24) or
                    ((buf[5].toInt() and 0xFF) shl 16) or
                    ((buf[6].toInt() and 0xFF) shl 8) or
                    (buf[7].toInt() and 0xFF)
                FrameInspection(
                    verification = kind,
                    clockSec = sec,
                    clockConfidence = confBP / 10000f,
                    hasClock = flags >= 1,
                    isClockEdge = flags == 2,
                )
            }
        } catch (_: Exception) {
            return FrameInspection(RoomVerification.UNKNOWN)
        }
        return try {
            future.get(timeoutMs, TimeUnit.MILLISECONDS)
        } catch (_: TimeoutException) {
            future.cancel(true)
            killProcess()
            FrameInspection(RoomVerification.UNKNOWN)
        } catch (_: IOException) {
            killProcess()
            FrameInspection(RoomVerification.UNKNOWN)
        } catch (_: Exception) {
            killProcess()
            FrameInspection(RoomVerification.UNKNOWN)
        }
    }

    private fun killProcess() {
        val worker = process
        process = null
        writer = null
        runCatching { worker?.destroyForcibly() }
    }

    fun close() {
        closed = true
        ipc.shutdownNow()
        killProcess()
    }
}
