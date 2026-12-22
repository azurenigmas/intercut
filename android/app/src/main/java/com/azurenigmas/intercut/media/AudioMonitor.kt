package com.azurenigmas.intercut.media

import android.content.Context
import android.net.Uri
import androidx.annotation.OptIn
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.DataSource
import androidx.media3.datasource.DataSpec
import androidx.media3.datasource.DefaultHttpDataSource
import com.azurenigmas.intercut.data.RoomResolver
import com.azurenigmas.intercut.engine.CasterSource
import kotlinx.coroutines.*
import kotlinx.coroutines.channels.Channel
import java.util.concurrent.atomic.AtomicLong
import java.util.concurrent.atomic.AtomicReference

/** One instance per delayed player load. The loader never waits on a codec,
 * the network for a second room, or the alignment worker. */
@OptIn(UnstableApi::class)
class AudioMonitor(private val http: DataSource.Factory) : DataSource.Factory {
    class Packet(val connection: Long, val config: ByteArray, val pts: Long, val data: ByteArray)
    @Volatile private var queue: Channel<Packet>? = null
    private val connectionEpoch = AtomicLong(0L)
    private val sigConnectionEpoch = AtomicLong(0L)
    private val refTsOriginPtsUs = java.util.concurrent.atomic.AtomicReference<Long?>(null)
    val currentRefConnectionEpoch: Long get() = connectionEpoch.get()

    override fun createDataSource(): DataSource {
        val source = http.createDataSource()
        return object : DataSource by source {
            private var flvTap: FlvTap? = null
            private var tsTap: TsTap? = null
            override fun open(dataSpec: DataSpec): Long {
                val path = dataSpec.uri.path.orEmpty().lowercase()
                flvTap = null
                tsTap = null
                if (path.endsWith(".m3u8")) {
                    return source.open(dataSpec)
                }
                if (path.endsWith(".ts")) {
                    // Reuse one reference connection epoch and shared PTS origin across consecutive HLS segments.
                    val conn = connectionEpoch.get().let { if (it == 0L) connectionEpoch.incrementAndGet() else it }
                    var config: ByteArray? = null
                    tsTap = TsTap(
                        onConfig = { config = it },
                        onAudio = { pts, raw -> queue?.let { q -> config?.let { q.trySend(Packet(conn, it, pts, raw)) } } },
                        anchorPts = { rawPts ->
                            refTsOriginPtsUs.compareAndSet(null, rawPts)
                            refTsOriginPtsUs.get() ?: rawPts
                        },
                    )
                    return source.open(dataSpec)
                }
                var config: ByteArray? = null
                refTsOriginPtsUs.set(null)
                val conn = connectionEpoch.incrementAndGet()
                flvTap = if (dataSpec.position != 0L) null else FlvTap(
                    { config = it },
                    { pts, raw -> queue?.let { q -> config?.let { q.trySend(Packet(conn, it, pts, raw)) } } },
                    {}, { _, _ -> }, captureVideo = false
                )
                return source.open(dataSpec)
            }

            override fun read(buffer: ByteArray, offset: Int, length: Int): Int {
                val n = source.read(buffer, offset, length)
                if (n > 0) try {
                    flvTap?.feed(buffer, offset, n)
                    tsTap?.feed(buffer, offset, n)
                } catch (_: Exception) {
                    flvTap = null
                    tsTap = null
                }
                return n
            }

            override fun close() {
                runCatching { tsTap?.flush() }
                tsTap = null
                flvTap = null
                source.close()
            }
        }
    }

    suspend fun observe(
        context: Context,
        candidate: CasterSource,
        biliCookie: String? = null,
        report: (ClockObservation?) -> Unit,
    ) = observeReport(context, candidate, biliCookie) { report(it?.observation) }

    suspend fun observeReport(
        context: Context,
        candidate: CasterSource,
        biliCookie: String? = null,
        report: (ClockReport?) -> Unit,
    ) = withContext(Dispatchers.IO) {
        val packets = Channel<Packet>(128)
        queue = packets
        try {
            coroutineScope {
                val reference = AudioTimeline()
                val signal = AudioTimeline()
                val refVad = SpeechActivityTracker()
                val sigVad = SpeechActivityTracker()
                launch {
                    AnalysisDecoder { pts, samples ->
                        reference.append(pts, samples)
                        refVad.append(pts, samples)
                    }.use { decoder ->
                        var asc: ByteArray? = null
                        var conn = -1L
                        for (packet in packets) {
                            ensureActive()
                            if (conn != packet.connection) {
                                reference.clear()
                                refVad.clear()
                                conn = packet.connection
                                asc = null
                            }
                            if (asc !== packet.config) {
                                decoder.configure(packet.config)
                                asc = packet.config
                            }
                            decoder.push(packet.pts, packet.data)
                        }
                    }
                }
                // Wait for real PCM before spending bandwidth on another room.
                withTimeoutOrNull(15_000) {
                    while (reference.snapshot() == null) delay(500)
                    true
                } ?: error("reference unavailable")
                val stream = RoomResolver.resolve(candidate, "low", biliCookie) ?: error("candidate unavailable")
                val readerJob = launch { readCandidate(stream, signal, sigVad) }
                AudioTracker(context).use { tracker ->
                    // Cancel immediately when observe() is cancelled rather than waiting for blocked IPC.
                    val trackerWatch = launch {
                        try {
                            awaitCancellation()
                        } finally {
                            Thread { runCatching { tracker.close() } }.apply { isDaemon = true }.start()
                        }
                    }
                    try {
                        var misses = 0
                        var noEvidenceWindows = 0
                        while (isActive && readerJob.isActive) {
                            delay(2000)
                            val refSnap = reference.snapshot()
                            val sigSnap = signal.snapshot()
                            val refEpoch = connectionEpoch.get()
                            val sigEpoch = sigConnectionEpoch.get()
                            val result = tracker.compare(reference, signal)
                            if (result == null) {
                                if (++misses >= 8) error("candidate unavailable")
                                report(null)
                            } else {
                                misses = 0
                                if (result.state == 1 && result.scorePPM > 0) {
                                    noEvidenceWindows = 0
                                } else if (++noEvidenceWindows >= 12) {
                                    // Stop pulling candidate video+audio if ~24s pass without new lock evidence.
                                    error("no alignment evidence")
                                }
                                report(
                                    if (refSnap != null && sigSnap != null && refEpoch == connectionEpoch.get() && sigEpoch == sigConnectionEpoch.get()) {
                                        val refCov = refVad.coverage()
                                        val sigCov = sigVad.coverage()
                                        val seamRefUs = refCov?.let { (it.second - 250_000L).coerceAtLeast(it.first) } ?: 0L
                                        val seamSigUs = seamRefUs + result.offsetUs
                                        val outQuiet = refCov != null && refVad.isQuietRange(seamRefUs, seamRefUs)
                                        val inQuiet = sigCov != null && sigVad.isQuietRange(seamSigUs, seamSigUs)
                                        ClockReport(
                                            observation = result,
                                            refConnectionEpoch = refEpoch,
                                            sigConnectionEpoch = sigEpoch,
                                            refPtsStartUs = refSnap.startUs,
                                            sigPtsStartUs = sigSnap.startUs,
                                            refDeadAir = refVad.isDeadAir(),
                                            sigDeadAir = sigVad.isDeadAir(),
                                            refSpeaking = refVad.isSpeakingNow(),
                                            sigSpeaking = sigVad.isSpeakingNow(),
                                            refMeterLevel = refVad.meterLevel(),
                                            sigMeterLevel = sigVad.meterLevel(),
                                            outQuiet = outQuiet,
                                            inQuiet = inQuiet,
                                            outPauseRisk = if (refCov != null) refVad.pauseRisk(seamRefUs) else 1f,
                                            inPauseRisk = if (sigCov != null) sigVad.pauseRisk(seamSigUs) else 1f,
                                        )
                                    } else {
                                        null
                                    }
                                )
                            }
                        }
                    } finally {
                        trackerWatch.cancel()
                    }
                }
            }
        } finally {
            if (queue === packets) queue = null
            packets.cancel()
        }
    }

    private suspend fun readCandidate(stream: RoomResolver.Stream, timeline: AudioTimeline, vad: SpeechActivityTracker) {
        val uri = Uri.parse(stream.url)
        require(uri.scheme in listOf("http", "https") && uri.host != null && uri.userInfo == null)
        if (uri.path?.endsWith(".m3u8", true) == true) {
            readHlsCandidate(uri, stream.headers, timeline, vad)
            return
        }
        val source = DefaultHttpDataSource.Factory()
            .setConnectTimeoutMs(5000).setReadTimeoutMs(5000)
            .setDefaultRequestProperties(stream.headers.filterKeys {
                it.lowercase() in setOf("user-agent", "referer", "origin")
            }).createDataSource()
        val activeSource = AtomicReference<DataSource?>(source)
        coroutineScope {
            // awaitCancellation() unblocks immediately when cancelled so socket.read() aborts promptly.
            val closeWatch = launch {
                try {
                    awaitCancellation()
                } finally {
                    val s = activeSource.getAndSet(null)
                    if (s != null) Thread { runCatching { s.close() } }.apply { isDaemon = true }.start()
                }
            }
            try {
                sigConnectionEpoch.incrementAndGet()
                timeline.clear()
                vad.clear()
                source.open(DataSpec(uri))
                val buffer = ByteArray(32768)
                AnalysisDecoder { pts, samples ->
                    timeline.append(pts, samples)
                    vad.append(pts, samples)
                }.use { decoder ->
                    val tap = FlvTap(decoder::configure, decoder::push, {}, { _, _ -> }, captureVideo = false)
                    while (currentCoroutineContext().isActive) {
                        val n = source.read(buffer, 0, buffer.size)
                        if (n < 0) error("candidate ended")
                        tap.feed(buffer, 0, n)
                    }
                }
            } finally {
                closeWatch.cancel()
                activeSource.getAndSet(null)?.let { runCatching { it.close() } }
            }
        }
    }

    private suspend fun readHlsCandidate(
        playlistUri: Uri,
        headers: Map<String, String>,
        timeline: AudioTimeline,
        vad: SpeechActivityTracker,
    ) {
        val safeHeaders = headers.filterKeys { it.lowercase() in setOf("user-agent", "referer", "origin") }
        val factory = DefaultHttpDataSource.Factory()
            .setConnectTimeoutMs(5000).setReadTimeoutMs(5000)
            .setDefaultRequestProperties(safeHeaders)
        val seen = LinkedHashSet<String>()
        val buffer = ByteArray(32768)
        sigConnectionEpoch.incrementAndGet()
        timeline.clear()
        vad.clear()
        AnalysisDecoder { pts, samples ->
            timeline.append(pts, samples)
            vad.append(pts, samples)
        }.use { decoder ->
            val tap = TsTap(decoder::configure, decoder::push)
            while (currentCoroutineContext().isActive) {
                val playlistText = fetchSmallText(factory, playlistUri) ?: error("hls playlist unavailable")
                val base = java.net.URI(playlistUri.toString())
                val segUris = playlistText.lineSequence()
                    .map { it.trim() }
                    .filter { it.isNotEmpty() && !it.startsWith("#") }
                    .mapNotNull { line -> runCatching { Uri.parse(base.resolve(line).toString()) }.getOrNull() }
                    .filter { it.scheme in listOf("http", "https") && it.host != null && it.userInfo == null }
                    .filter { it.path?.endsWith(".ts", true) == true }
                    .toList()
                var fetchedAny = false
                for (seg in segUris) {
                    val key = seg.toString()
                    if (!seen.add(key)) continue
                    while (seen.size > 64) seen.iterator().let { it.next(); it.remove() }
                    val segSource = factory.createDataSource()
                    try {
                        segSource.open(DataSpec(seg))
                        while (currentCoroutineContext().isActive) {
                            val n = segSource.read(buffer, 0, buffer.size)
                            if (n < 0) break
                            tap.feed(buffer, 0, n)
                        }
                        tap.flush()
                        fetchedAny = true
                    } finally {
                        runCatching { segSource.close() }
                    }
                }
                delay(if (fetchedAny) 500L else 1_000L)
            }
        }
    }

    private fun fetchSmallText(factory: DataSource.Factory, uri: Uri): String? {
        val source = factory.createDataSource()
        val out = java.io.ByteArrayOutputStream()
        val buf = ByteArray(8192)
        return try {
            source.open(DataSpec(uri))
            while (out.size() < 256 * 1024) {
                val n = source.read(buf, 0, buf.size)
                if (n < 0) break
                out.write(buf, 0, n)
            }
            out.toString("UTF-8")
        } catch (_: Exception) {
            null
        } finally {
            runCatching { source.close() }
        }
    }
}
