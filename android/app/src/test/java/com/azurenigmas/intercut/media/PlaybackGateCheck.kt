package com.azurenigmas.intercut.media

fun main() {
    var ready: String? = "obsolete"
    val events = mutableListOf<String>()
    val gate = PlaybackGate(
        { events.add("suspend") },
        { events.add("play:$ready") },
        { events.add("change") },
    )
    gate.setUserPaused(true)
    gate.setUserPaused(true)
    gate.setBackground(true)
    gate.setBackground(false)
    check(gate.paused && gate.userPaused && events == listOf("suspend", "change"))
    gate.playSelection {
        check(gate.paused)
        ready = "selected"
    }
    check(events.takeLast(2) == listOf("play:selected", "change"))
    check(events.none { it == "play:obsolete" })

    events.clear()
    gate.setBackground(true)
    gate.setBackground(true)
    gate.setUserPaused(true)
    gate.playSelection { ready = "new" }
    check(gate.paused && !gate.userPaused)
    check(events == listOf("suspend", "change", "change"))
    gate.setBackground(false)
    gate.setBackground(false)
    check(events.drop(3) == listOf("play:new"))

    gate.setUserPaused(true)
    events.clear()
    ready = null
    // An automatic replacement after removal is not a play command.
    ready = "replacement"
    gate.setBackground(true)
    gate.setBackground(false)
    check(gate.paused && events.isEmpty())
    check(runCatching { gate.playSelection { error("cancelled") } }.isFailure)
    check(gate.paused && events.isEmpty())
    gate.setUserPaused(false)
    check(events == listOf("play:replacement", "change"))

    // Paused switch from A -> B keeps A held silent while B resolves.
    events.clear()
    gate.setUserPaused(true)
    events.clear()
    ready = "sourceA"
    gate.playSelection {
        check(gate.paused)
        gate.selectReplacement(different = true)
        ready = "sourceB_pending"
    }
    check(!gate.userPaused && gate.holdingActive)
    check(events == listOf("play:sourceB_pending", "change"))

    // Replacing a held switch back to the already-active source releases the hold.
    events.clear()
    gate.selectReplacement(different = false)
    check(!gate.holdingActive && !gate.paused)
    check(events == listOf("play:sourceB_pending"))

    // Failed replacement while held restores userPaused=true before notifying listeners,
    // and clears holdingActive first so listeners observe the settled state.
    events.clear()
    var heldDuringChange = false
    lateinit var heldGate: PlaybackGate
    heldGate = PlaybackGate(
        { events.add("suspend") },
        { events.add("play:$ready") },
        {
            heldDuringChange = heldGate.holdingActive
            events.add("change")
        },
    )
    heldGate.setUserPaused(true)
    events.clear()
    heldGate.playSelection {
        heldGate.selectReplacement(different = true)
    }
    check(heldGate.holdingActive && !heldGate.userPaused)
    events.clear()
    heldGate.finishReplacement(failed = true)
    check(!heldGate.holdingActive && heldGate.userPaused && heldGate.paused)
    check(events == listOf("suspend", "change") && !heldDuringChange)

    // Same failure path while backgrounded: stays paused without calling suspend twice.
    events.clear()
    heldGate.setBackground(true)
    heldGate.playSelection {
        heldGate.selectReplacement(different = true)
    }
    check(heldGate.paused && !heldGate.userPaused && heldGate.holdingActive)
    events.clear()
    heldGate.finishReplacement(failed = true)
    check(!heldGate.holdingActive && heldGate.userPaused && heldGate.paused)
    check(events == listOf("change"))
    heldGate.setBackground(false)
    check(events == listOf("change") && heldGate.userPaused)

    // Closing or cancelling active clears holdingActive without forcing pause.
    events.clear()
    heldGate.playSelection {
        heldGate.selectReplacement(different = true)
    }
    check(heldGate.holdingActive && !heldGate.userPaused)
    heldGate.finishReplacement(failed = false)
    check(!heldGate.holdingActive && !heldGate.userPaused)
    println("PlaybackGate: pending selection, pause, replacement and lifecycle passed")
}
