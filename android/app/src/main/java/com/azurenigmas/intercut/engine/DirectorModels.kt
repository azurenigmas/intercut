package com.azurenigmas.intercut.engine

enum class Platform {
    HUYA,
    DOUYU,
    DOUYIN,
    BILIBILI,
}

enum class DelayTier(val seconds: Int) {
    LOW(12),
    BALANCED(30),
    SENTENCE(60),
    DIRECT(0);

    val label = if (seconds == 0) "实时" else "${seconds}s"
}

enum class PreferenceWeight {
    LESS,
    DEFAULT,
    MORE,
}

enum class RoomVerification {
    UNKNOWN,
    MATCH_COSTREAM,
    NON_MATCH,
    OFFICIAL,
}

data class CasterSource(
    val id: String,
    val name: String,
    val platform: Platform,
    val roomUrl: String,
    val isOfficial: Boolean = false,
    val preference: PreferenceWeight = PreferenceWeight.DEFAULT,
    val verification: RoomVerification = RoomVerification.UNKNOWN,
    val isSpeaking: Boolean = false,
    val isPinned: Boolean = false,
)

data class StageSnapshot(
    val activeCasterId: String? = null,
    val delayTier: DelayTier = DelayTier.BALANCED,
    val isPlaying: Boolean = false,
    val isSingleStreamDirect: Boolean = true,
    val sources: List<CasterSource> = emptyList(),
)
