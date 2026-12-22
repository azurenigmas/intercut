package com.azurenigmas.intercut.engine

import com.azurenigmas.intercut.media.AlignedClockSnapshot
import kotlin.math.max

/**
 * Pure-Kotlin live relay director matching internal/live/policy.go,
 * internal/live/relay_path.go, and internal/director/live_turns.go semantics:
 * - Strictly refuses to cut without an epoch-bound locked clock (<= 33.3 ms residual)
 * - Honors pinned caster override, non-match exclusion, dead-air exclusion
 * - Applies per-tier dwell/penalty/residual budgets (12s / 30s / 60s)
 * - Applies preference weights (LESS=0.6, DEFAULT=1.0, MORE=1.5),
 *   60s rolling exposure fairness, and immediate return cooldown
 * - Never falls back to fake round-robin carousel switching
 */
class RelayDirector {
    data class PolicyBudget(
        val minTurnMs: Long,
        val maxTurnMs: Long,
        val commitHorizonMs: Long,
        val switchPenalty: Double,
        val maxResidualUs: Long,
    )

    data class CommittedTurn(val casterId: String, val startMs: Long, val endMs: Long)

    data class CandidateState(
        val source: CasterSource,
        val clock: AlignedClockSnapshot?,
        val deadAir: Boolean,
        val outgoingQuiet: Boolean,
        val incomingQuiet: Boolean,
        val outgoingPauseRisk: Float,
        val incomingPauseRisk: Float,
        val speechScore: Double,
    )

    data class Decision(
        val targetCasterId: String,
        val reason: String,
        val score: Double,
    )

    private val history = ArrayDeque<CommittedTurn>()
    private var activeId: String? = null
    private var activeSinceMs: Long = 0L

    fun snapshotHistory(): List<CommittedTurn> = history.toList()

    fun reset(initialCasterId: String? = null, nowMs: Long = 0L) {
        history.clear()
        activeId = initialCasterId
        activeSinceMs = nowMs
    }

    fun recordCut(casterId: String, nowMs: Long) {
        val prev = activeId
        if (prev != null && prev != casterId && nowMs > activeSinceMs) {
            history.addLast(CommittedTurn(prev, activeSinceMs, nowMs))
            pruneHistory(nowMs)
        }
        activeId = casterId
        activeSinceMs = nowMs
    }

    private fun pruneHistory(nowMs: Long) {
        val cutoff = nowMs - FAIRNESS_WINDOW_MS
        while (history.isNotEmpty() && history.first().endMs < cutoff) {
            history.removeFirst()
        }
    }

    fun budgetFor(tier: DelayTier): PolicyBudget = when (tier) {
        DelayTier.LOW -> PolicyBudget(
            minTurnMs = 5_200L,
            maxTurnMs = 14_000L,
            commitHorizonMs = 2_000L,
            switchPenalty = 2.1,
            maxResidualUs = 33_333L,
        )
        DelayTier.BALANCED -> PolicyBudget(
            minTurnMs = 4_600L,
            maxTurnMs = 12_000L,
            commitHorizonMs = 2_000L,
            switchPenalty = 1.7,
            maxResidualUs = 33_333L,
        )
        DelayTier.SENTENCE -> PolicyBudget(
            minTurnMs = 4_000L,
            maxTurnMs = 10_000L,
            commitHorizonMs = 2_000L,
            switchPenalty = 1.4,
            maxResidualUs = 33_333L,
        )
        DelayTier.DIRECT -> PolicyBudget(
            minTurnMs = Long.MAX_VALUE,
            maxTurnMs = Long.MAX_VALUE,
            commitHorizonMs = 0L,
            switchPenalty = Double.POSITIVE_INFINITY,
            maxResidualUs = 0L,
        )
    }

    fun selectNext(
        tier: DelayTier,
        nowMs: Long,
        currentId: String,
        candidates: List<CandidateState>,
    ): Decision? {
        if (tier == DelayTier.DIRECT) return null
        if (candidates.any { it.source.isPinned }) return null

        if (activeId != currentId) {
            activeId = currentId
            activeSinceMs = nowMs
        }
        pruneHistory(nowMs)

        val budget = budgetFor(tier)
        val heldMs = nowMs - activeSinceMs
        if (heldMs < budget.minTurnMs) return null

        val lastSpeaker = history.lastOrNull()?.casterId
        val eligible = candidates.filter { c ->
            c.source.id != currentId &&
                c.source.verification != RoomVerification.NON_MATCH &&
                !c.deadAir &&
                c.clock != null &&
                c.clock.referenceId == currentId &&
                c.clock.targetId == c.source.id &&
                c.clock.residualUs <= budget.maxResidualUs &&
                c.outgoingQuiet &&
                c.incomingQuiet &&
                max(c.outgoingPauseRisk, c.incomingPauseRisk) <= 1f
        }
        if (eligible.isEmpty()) return null

        val shares = computeExposureShares(nowMs, currentId, eligible.map { it.source.id })
        val excessHold = (max(0L, heldMs - budget.minTurnMs).toDouble() / budget.maxTurnMs)
        val holdBonus = excessHold * excessHold * 4.0

        var best: Decision? = null
        for (c in eligible) {
            val requiredDwell = budget.minTurnMs + if (c.source.id == lastSpeaker) budget.commitHorizonMs else 0L
            if (heldMs < requiredDwell) continue

            val pref = when (c.source.preference) {
                PreferenceWeight.LESS -> 0.6
                PreferenceWeight.DEFAULT -> 1.0
                PreferenceWeight.MORE -> 1.5
            }
            val targetShare = pref / (eligible.size + 1)
            val actualShare = shares[c.source.id] ?: 0.0
            val fairness = (targetShare - actualShare).coerceIn(-0.4, 0.6) * 2.2
            val riskPenalty = max(c.outgoingPauseRisk, c.incomingPauseRisk) * 0.45
            val score = c.speechScore * pref + fairness + holdBonus - budget.switchPenalty - riskPenalty

            if (score > 0.0 && (best == null || score > best.score)) {
                best = Decision(c.source.id, "relay", score)
            }
        }
        return best
    }

    private fun computeExposureShares(nowMs: Long, currentId: String, candidateIds: List<String>): Map<String, Double> {
        val windowStart = nowMs - FAIRNESS_WINDOW_MS
        val totals = mutableMapOf<String, Long>()
        var sum = 0L
        for (t in history) {
            val dur = (t.endMs - max(t.startMs, windowStart)).coerceAtLeast(0L)
            if (dur > 0L) {
                totals[t.casterId] = (totals[t.casterId] ?: 0L) + dur
                sum += dur
            }
        }
        val activeDur = (nowMs - max(activeSinceMs, windowStart)).coerceAtLeast(0L)
        if (activeDur > 0L) {
            totals[currentId] = (totals[currentId] ?: 0L) + activeDur
            sum += activeDur
        }
        if (sum == 0L) return emptyMap()
        val out = mutableMapOf<String, Double>()
        for (id in candidateIds) {
            out[id] = (totals[id] ?: 0L).toDouble() / sum.toDouble()
        }
        return out
    }

    companion object {
        const val FAIRNESS_WINDOW_MS = 60_000L
    }
}
