package com.azurenigmas.intercut.media

/** Lifecycle visibility and the user's pause are independent. Resuming
 * can synchronously commit a prepared slot, so replace the selection first. */
internal class PlaybackGate(
    private val suspendPlayers: () -> Unit,
    private val continuePlayers: () -> Unit,
    private val onUserChange: () -> Unit,
) {
    var userPaused = false
        private set
    private var background = false
    var holdingActive = false
        private set

    // A paused source must remain silent while its replacement is resolving,
    // including intervals with no prepared player yet.
    fun selectReplacement(different: Boolean) {
        val wasHeld = holdingActive
        holdingActive = different && (userPaused || wasHeld)
        if (wasHeld && !holdingActive && !paused) continuePlayers()
    }

    fun finishReplacement(failed: Boolean = false) {
        val wasHeld = holdingActive
        holdingActive = false
        if (failed && wasHeld) setUserPaused(true)
    }

    val paused get() = background || userPaused

    fun setUserPaused(value: Boolean) {
        if (userPaused == value) return
        userPaused = value
        if (!background) {
            if (value) suspendPlayers() else continuePlayers()
        }
        onUserChange()
    }

    fun setBackground(value: Boolean) {
        if (background == value) return
        background = value
        if (!userPaused) {
            if (value) suspendPlayers() else continuePlayers()
        }
    }

    fun playSelection(select: () -> Unit) {
        select()
        setUserPaused(false)
    }
}
