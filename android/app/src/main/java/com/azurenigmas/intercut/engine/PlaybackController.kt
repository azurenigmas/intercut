package com.azurenigmas.intercut.engine

import kotlinx.coroutines.flow.StateFlow

/**
 * Boundary between the Android native UI/media host and the Go director engine.
 */
interface PlaybackController {
    val state: StateFlow<StageSnapshot>

    fun setDelayTier(tier: DelayTier)
    fun setPreference(casterId: String, weight: PreferenceWeight)
    fun setPinned(casterId: String?)
    fun submitLink(rawText: String)
    fun pause()
    fun resume()
    fun release()
}
