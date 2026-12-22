package com.azurenigmas.intercut.data

fun main() {
    val base = 1_760_000_000_000L
    val m = 60_000L
    val h = 3_600_000L
    fun game(status: KplMatchStatus, startOffset: Long, endOffset: Long = 0L) = KplMatch(
        id = "$status:$startOffset",
        league = "KPL",
        stage = "常规赛",
        startTimeMs = base + startOffset,
        status = status,
        bo = 5,
        teamA = KplTeam("A", "A", "", 0, false),
        teamB = KplTeam("B", "B", "", 0, false),
        endTimeMs = if (endOffset == 0L) 0L else base + endOffset,
    )

    // Empty calendar -> OUTSIDE
    check(KplScheduleClient.evaluateWindow(emptyList(), base) == KplMatchWindow.OUTSIDE)

    // Live match window: [-30m, +8h]
    check(KplScheduleClient.evaluateWindow(listOf(game(KplMatchStatus.LIVE, 0)), base) == KplMatchWindow.LIVE)
    check(KplScheduleClient.evaluateWindow(listOf(game(KplMatchStatus.LIVE, 29 * m)), base) == KplMatchWindow.LIVE)
    check(KplScheduleClient.evaluateWindow(listOf(game(KplMatchStatus.LIVE, -7 * h)), base) == KplMatchWindow.LIVE)
    check(KplScheduleClient.evaluateWindow(listOf(game(KplMatchStatus.LIVE, -9 * h)), base) == KplMatchWindow.OUTSIDE)

    // Upcoming window: [-10m, +30m] around start (age = now - start)
    check(KplScheduleClient.evaluateWindow(listOf(game(KplMatchStatus.UPCOMING, 9 * m)), base) == KplMatchWindow.NEAR)
    check(KplScheduleClient.evaluateWindow(listOf(game(KplMatchStatus.UPCOMING, 15 * m)), base) == KplMatchWindow.OUTSIDE)
    check(KplScheduleClient.evaluateWindow(listOf(game(KplMatchStatus.UPCOMING, -25 * m)), base) == KplMatchWindow.NEAR)
    check(KplScheduleClient.evaluateWindow(listOf(game(KplMatchStatus.UPCOMING, -35 * m)), base) == KplMatchWindow.OUTSIDE)

    // Finished window: [0, +10m] post-end
    check(KplScheduleClient.evaluateWindow(listOf(game(KplMatchStatus.FINISHED, -2 * h, -5 * m)), base) == KplMatchWindow.NEAR)
    check(KplScheduleClient.evaluateWindow(listOf(game(KplMatchStatus.FINISHED, -2 * h, -15 * m)), base) == KplMatchWindow.OUTSIDE)
    // Missing/invalid endTime must not produce NEAR
    check(KplScheduleClient.evaluateWindow(listOf(game(KplMatchStatus.FINISHED, -2 * h, 0L)), base) == KplMatchWindow.OUTSIDE)

    // LIVE overrides NEAR
    check(
        KplScheduleClient.evaluateWindow(
            listOf(game(KplMatchStatus.UPCOMING, 5 * m), game(KplMatchStatus.LIVE, -1 * h)),
            base,
        ) == KplMatchWindow.LIVE
    )

    println("KplScheduleCheck: all window boundaries passed")
}
