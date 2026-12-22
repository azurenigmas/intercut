package com.azurenigmas.intercut.media

import android.graphics.Bitmap
import android.graphics.SurfaceTexture
import android.os.Handler
import android.os.Looper
import android.util.Log
import android.view.PixelCopy
import android.view.Surface
import android.view.TextureView
import androidx.annotation.OptIn
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.video.VideoFrameMetadataListener
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlin.coroutines.resume
import kotlin.coroutines.suspendCoroutine

/** Owned on the application looper. No view access from the readback worker. */
@OptIn(UnstableApi::class)
internal class StageLumaSampler {
    private val main = Handler(Looper.getMainLooper())
    private val scope = CoroutineScope(Dispatchers.Main.immediate)
    private val worker = Dispatchers.Default.limitedParallelism(1)
    private var task: Job? = null
    private var owner: ExoPlayer? = null
    private var metadata: VideoFrameMetadataListener? = null

    @Volatile private var burstRemaining = 0

    /** Briefly switch to 100 ms sampling (bounded to 12 frames = 1.2 s) to catch
     * a KPL game clock second flip-edge tick without burning idle GPU/battery. */
    fun requestEdgeBurst(frames: Int = 12) {
        burstRemaining = frames.coerceIn(1, 15)
    }

    fun start(player: ExoPlayer, view: TextureView, id: String, emit: (String, Long, ByteArray) -> Unit) {
        if (owner === player) return
        stop()
        val clock = FrameClock()
        val listener = VideoFrameMetadataListener { ptsUs, _, _, _ -> clock.ptsUs = ptsUs }
        owner = player
        metadata = listener
        player.setVideoFrameMetadataListener(listener)
        task = scope.launch(worker) {
            val bitmap = Bitmap.createBitmap(WIDTH, HEIGHT, Bitmap.Config.ARGB_8888)
            val pixels = IntArray(WIDTH * HEIGHT)
            var previous = Long.MIN_VALUE
            try {
                while (isActive) {
                    val bursting = burstRemaining > 0
                    if (bursting) burstRemaining--
                    delay(if (bursting) 100L else 1_000L)
                    val texture = withContext(Dispatchers.Main.immediate) {
                        if (player.isPlaying && view.isAvailable) view.surfaceTexture else null
                    } ?: continue
                    val ptsUs = clock.ptsUs
                    if (ptsUs == previous || !copy(texture, bitmap)) continue
                    ensureActive()
                    bitmap.getPixels(pixels, 0, WIDTH, 0, 0, WIDTH, HEIGHT)
                    val luma = ByteArray(pixels.size)
                    for (i in pixels.indices) {
                        val rgb = pixels[i]
                        val r = (rgb ushr 16) and 255
                        val g = (rgb ushr 8) and 255
                        val b = rgb and 255
                        luma[i] = ((77 * r + 150 * g + 29 * b + 128) ushr 8).toByte()
                    }
                    ensureActive()
                    previous = ptsUs
                    try {
                        emit(id, ptsUs, luma)
                    } catch (e: CancellationException) {
                        throw e
                    } catch (e: Exception) {
                        // A local analyser outage must not stop direct playback.
                        Log.w("StageLumaSampler", e.javaClass.simpleName)
                    }
                }
            } finally {
                bitmap.recycle()
            }
        }
    }

    // PixelCopy cannot be cancelled. Wait for completion before recycling its
    // destination, even if the stage was closed while the GPU was reading.
    private suspend fun copy(texture: SurfaceTexture, bitmap: Bitmap): Boolean {
        if (texture.isReleased) return false
        return try {
            val surface = Surface(texture)
            try {
                suspendCoroutine { continuation ->
                    PixelCopy.request(surface, bitmap, { result ->
                        continuation.resume(result == PixelCopy.SUCCESS)
                    }, main)
                }
            } finally {
                surface.release()
            }
        } catch (e: CancellationException) {
            throw e
        } catch (_: RuntimeException) {
            // A rotation or PiP change can detach the surface after isReleased.
            false
        }
    }

    fun stop() {
        task?.cancel()
        task = null
        metadata?.let { owner?.clearVideoFrameMetadataListener(it) }
        metadata = null
        owner = null
    }

    fun release() {
        stop()
        scope.cancel()
    }

    private class FrameClock {
        @Volatile var ptsUs = Long.MIN_VALUE
    }

    private companion object {
        const val WIDTH = 426
        const val HEIGHT = 240
    }
}
