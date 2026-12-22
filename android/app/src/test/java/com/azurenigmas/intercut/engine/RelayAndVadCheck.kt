package com.azurenigmas.intercut.engine

import com.azurenigmas.intercut.media.AlignedClockSnapshot
import com.azurenigmas.intercut.media.LiveCrossfader
import com.azurenigmas.intercut.media.SpeechActivityTracker
import kotlin.math.PI
import kotlin.math.abs
import kotlin.math.sin

fun main() {
    testSpeechActivityTracker()
    testLiveCrossfader()
    testRelayDirector()
    testTimelineExporter()
    println("RelayAndVadCheck: all VAD, 30ms crossfade, relay director and Premiere XML export checks passed")
}

private fun testTimelineExporter() {
    val turns = listOf(
        RelayDirector.CommittedTurn("a", 0L, 5_000L),
        RelayDirector.CommittedTurn("b", 5_000L, 11_000L),
    )
    val shots = TimelineExporter.fromTurns(turns, { if (it == "a") "A & B" else "<C>" }, fps = 30)
    check(shots.size == 2)
    check(shots[0].startFrame == 0L && shots[0].durationFrames == 150L)
    check(shots[1].startFrame == 150L && shots[1].durationFrames == 180L)
    val xml = TimelineExporter.toPremiereXml("Intercut KPL", shots, fps = 30)
    check(xml.contains("""<xmeml version="5">"""))
    check(xml.contains("<duration>330</duration>"))
    check(xml.contains("A &amp; B"))
    check(xml.contains("&lt;C&gt;"))
    check(xml.contains("0001.mp4") && xml.contains("0002.mp4"))
    check(xml.contains("programme.wav"))
    check(xml.contains("""<file id="file-audio"/>"""))
}

private fun tone(rate: Int, samples: Int, amp: Double, freq: Double = 440.0): ShortArray =
    ShortArray(samples) { i -> (sin(2.0 * PI * freq * i / rate) * amp * 32767.0).toInt().toShort() }

private fun testSpeechActivityTracker() {
    val vad = SpeechActivityTracker(sampleRate = 16_000)
    // 2.2 s of complete silence -> deadAir = true, quietRange = true
    vad.append(0L, ShortArray(16_000 * 2 + 3_200))
    check(vad.isDeadAir(2_000L)) { "expected dead air on silence" }
    check(vad.isQuietRange(500_000L, 600_000L, 56L)) { "expected quiet range on silence" }
    check(vad.pauseRisk(550_000L) < 0.2f) { "expected low pause risk on silence" }

    // Inject 200 ms loud speech at 2.2 s..2.4 s
    vad.append(2_200_000L, tone(16_000, 3_200, 0.25))
    check(!vad.isDeadAir(2_000L)) { "speech should clear dead air" }
    check(vad.isSpeakingNow()) { "expected active speech" }
    // 56 ms onset guard must reject seam right before speech onset (2.17 s -> 2.17+0.056 > 2.20)
    check(!vad.isQuietRange(2_170_000L, 2_170_000L, 56L)) { "onset guard must block seam within 56ms of speech" }
    check(vad.pauseRisk(2_200_000L) == 1f) { "expected max pause risk during speech" }

    // Append 400 ms silence after speech -> hangover ends and returns to quiet
    vad.append(2_400_000L, ShortArray(6_400))
    check(!vad.isSpeakingNow()) { "expected speech release after 400ms silence" }
    check(vad.isQuietRange(2_700_000L, 2_720_000L, 56L)) { "expected quiet range after release" }

    // Timestamp discontinuity must reset coverage cleanly
    vad.append(9_000_000L, ShortArray(1_600))
    val cov = vad.coverage() ?: error("coverage missing")
    check(cov.first >= 8_990_000L) { "expected reset on discontinuity, got $cov" }
}

private fun testLiveCrossfader() {
    val n = LiveCrossfader.fadeFrames(48_000)
    check(n == 1440) { "expected 1440 fade frames @ 48 kHz, got $n" }

    val sigA = tone(48_000, n * 2, 0.5, 440.0)
    val corrSame = LiveCrossfader.correlation(sigA, sigA, sigA.size)
    check(corrSame > 0.999) { "identical signals should have corr ~1, got $corrSame" }

    // Identical constant signal blended at midpoint must stay near 0.5 (no +3 dB bump!)
    val constOld = ShortArray(n * 2) { 10_000 }
    val constNew = ShortArray(n * 2) { 10_000 }
    val dst = ShortArray(n * 2)
    LiveCrossfader.blendPcm16(dst, constOld, constNew, 2, 0, n, 1.0)
    val mid = dst[(n / 2) * 2]
    check(abs(mid - 10_000) <= 5) { "correlated blend must preserve unity gain, got $mid" }

    // Uncorrelated signals (cos vs sin) should blend cleanly with corr ~0
    val ortho = ShortArray(n * 2) { i -> (sin(2.0 * PI * 440.0 * i / 48_000.0 + PI / 2.0) * 0.5 * 32767.0).toInt().toShort() }
    val corrOrtho = LiveCrossfader.correlation(sigA, ortho, sigA.size)
    check(abs(corrOrtho) < 0.05) { "orthogonal signals should have corr ~0, got $corrOrtho" }
}

private fun clock(ref: String, target: String, residualUs: Long = 8_000L) = AlignedClockSnapshot(
    targetId = target,
    referenceId = ref,
    monitorToken = 1L,
    refConnectionEpoch = 1L,
    sigConnectionEpoch = 1L,
    refPtsStartUs = 0L,
    sigPtsStartUs = 0L,
    offsetUs = -2_000_000L,
    residualUs = residualUs,
    scorePPM = 550_000,
    observedAtMs = 10_000L,
)

private fun caster(id: String, pref: PreferenceWeight = PreferenceWeight.DEFAULT, pinned: Boolean = false, ver: RoomVerification = RoomVerification.MATCH_COSTREAM) =
    CasterSource(id = id, name = id, platform = Platform.HUYA, roomUrl = "https://huya.com/1", preference = pref, isPinned = pinned, verification = ver)

private fun candidate(
    src: CasterSource,
    clk: AlignedClockSnapshot?,
    deadAir: Boolean = false,
    outQuiet: Boolean = true,
    inQuiet: Boolean = true,
    score: Double = 3.0,
) = RelayDirector.CandidateState(src, clk, deadAir, outQuiet, inQuiet, 0.1f, 0.1f, score)

private fun testRelayDirector() {
    val d = RelayDirector()
    d.reset("a", nowMs = 0L)

    // Direct tier never cuts
    val okCand = candidate(caster("b"), clock("a", "b"))
    check(d.selectNext(DelayTier.DIRECT, 20_000L, "a", listOf(okCand)) == null) { "DIRECT must never auto-cut" }

    // Respect min dwell (4600 ms for BALANCED)
    check(d.selectNext(DelayTier.BALANCED, 3_000L, "a", listOf(okCand)) == null) { "must respect min dwell" }

    // Unaligned, stale-ref, excessive residual (>33.3ms), dead-air, non-match, or unsafe seam must NOT cut
    check(d.selectNext(DelayTier.BALANCED, 10_000L, "a", listOf(candidate(caster("b"), null))) == null) { "must not cut without clock" }
    check(d.selectNext(DelayTier.BALANCED, 10_000L, "a", listOf(candidate(caster("b"), clock("other", "b")))) == null) { "must reject mismatched reference clock" }
    check(d.selectNext(DelayTier.BALANCED, 10_000L, "a", listOf(candidate(caster("b"), clock("a", "b", residualUs = 40_000L)))) == null) { "must reject residual > 33.3ms" }
    check(d.selectNext(DelayTier.BALANCED, 10_000L, "a", listOf(candidate(caster("b"), clock("a", "b"), deadAir = true))) == null) { "must reject dead air" }
    check(d.selectNext(DelayTier.BALANCED, 10_000L, "a", listOf(candidate(caster("b", ver = RoomVerification.NON_MATCH), clock("a", "b")))) == null) { "must reject NON_MATCH" }
    check(d.selectNext(DelayTier.BALANCED, 10_000L, "a", listOf(candidate(caster("b"), clock("a", "b"), outQuiet = false))) == null) { "must reject unsafe outgoing seam" }
    check(d.selectNext(DelayTier.BALANCED, 10_000L, "a", listOf(candidate(caster("b"), clock("a", "b"), inQuiet = false))) == null) { "must reject unsafe incoming seam" }

    // Pinned caster freezes auto-director
    val pinned = candidate(caster("b", pinned = true), clock("a", "b"))
    check(d.selectNext(DelayTier.BALANCED, 10_000L, "a", listOf(pinned)) == null) { "pinned caster must block auto-cut" }

    // Valid aligned quiet candidates pick higher preference weight
    val less = candidate(caster("b", pref = PreferenceWeight.LESS), clock("a", "b"), score = 3.0)
    val more = candidate(caster("c", pref = PreferenceWeight.MORE), clock("a", "c"), score = 3.0)
    val pick = d.selectNext(DelayTier.BALANCED, 8_000L, "a", listOf(less, more))
    check(pick?.targetCasterId == "c") { "expected MORE-preferred caster c, got $pick" }

    // Return cooldown: right after cutting a -> c at 8000ms, returning to a requires minTurn + commitHorizon (6600ms)
    d.recordCut("c", 8_000L)
    val backToA = candidate(caster("a"), clock("c", "a"), score = 3.0)
    check(d.selectNext(DelayTier.BALANCED, 13_000L, "c", listOf(backToA)) == null) { "must enforce return cooldown" }
    check(d.selectNext(DelayTier.BALANCED, 15_000L, "c", listOf(backToA))?.targetCasterId == "a") { "return allowed after cooldown" }
}
