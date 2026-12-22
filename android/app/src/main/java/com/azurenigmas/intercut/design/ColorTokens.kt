package com.azurenigmas.intercut.design

import androidx.annotation.ColorInt

/**
 * Refined editorial Light & Dark semantic tokens.
 * - Sheets are 100% opaque for razor-sharp readability (no muddy bleed-through).
 * - Floating dock/menus use 97% frosted surfaces with crisp hairline rims.
 * - Primary CTA is high-contrast monochrome so speaker OKLCH auras stay the sole color accent.
 */
data class ColorPalette(
    val isDark: Boolean,
    @ColorInt val background: Int,
    @ColorInt val sheetBackground: Int,
    @ColorInt val surface: Int,
    @ColorInt val surfaceElevated: Int,
    @ColorInt val surfaceTrack: Int,
    @ColorInt val surfaceFloating: Int,
    @ColorInt val cardStroke: Int,
    @ColorInt val glassStrokeTop: Int,
    @ColorInt val glassStrokeBottom: Int,
    @ColorInt val stageWell: Int,
    @ColorInt val inkPrimary: Int,
    @ColorInt val inkSecondary: Int,
    @ColorInt val inkMuted: Int,
    @ColorInt val inkOnStage: Int,
    @ColorInt val primaryActionBg: Int,
    @ColorInt val primaryActionInk: Int,
    @ColorInt val divider: Int,
    @ColorInt val scrimSheet: Int,
    @ColorInt val scrimMenu: Int,
    @ColorInt val accent: Int,
    @ColorInt val liveDot: Int,
    @ColorInt val warning: Int,
    @ColorInt val danger: Int,
    val speakerAuras: IntArray,
    val speakerAuraFillAlpha: Float,
) {
    @ColorInt
    fun auraFor(slot: Int): Int = speakerAuras[slot.floorMod(speakerAuras.size)]

    fun stableSlotFor(id: String): Int = (id.hashCode() and 0x7fffffff) % speakerAuras.size

    @ColorInt
    fun auraFillFor(slot: Int): Int = OKLCH.withAlpha(auraFor(slot), speakerAuraFillAlpha)

    private fun Int.floorMod(m: Int): Int = ((this % m) + m) % m
}

object ColorTokens {
    private val SPEAKER_HUES = doubleArrayOf(255.0, 158.0, 55.0, 305.0)

    const val WHITE: Int = 0xFFFFFFFF.toInt()
    const val STAGE_PILL_BG: Int = 0xDB000000.toInt()
    const val STAGE_BUTTON_BG: Int = 0x80000000.toInt()
    const val STAGE_GRID_LINE: Int = 0x0BFFFFFF
    const val STAGE_HINT_INK: Int = 0x56F3F5F8
    const val SHADOW_DARK: Int = 0x80000000.toInt()
    const val SHADOW_LIGHT: Int = 0x26000000
    const val SHADOW_SOFT: Int = 0x1A000000
    const val BRAND_HUYA: Int = 0xFFF59E0B.toInt()
    const val BRAND_DOUYU: Int = 0xFFFF5A26.toInt()
    const val BRAND_DOUYIN: Int = 0xFF18181B.toInt()
    const val BRAND_BILIBILI: Int = 0xFF00AEEC.toInt()

    val Light = ColorPalette(
        isDark = false,
        background = 0xFFF3F4F6.toInt(),
        sheetBackground = 0xFFF2F3F6.toInt(),
        surface = 0xFFFFFFFF.toInt(),
        surfaceElevated = 0xFFECEEF2.toInt(),
        surfaceTrack = 0xFFE9ECF1.toInt(),
        surfaceFloating = 0xFAFFFFFF.toInt(),
        cardStroke = 0x10000000,
        glassStrokeTop = 0x1A000000,
        glassStrokeBottom = 0x12000000,
        stageWell = 0xFF0A0B0D.toInt(),
        inkPrimary = 0xFF111318.toInt(),
        inkSecondary = 0xFF5D6575.toInt(),
        inkMuted = 0xFF949CA9.toInt(),
        inkOnStage = 0xFFF2F4F8.toInt(),
        primaryActionBg = 0xFF14161B.toInt(),
        primaryActionInk = 0xFFFFFFFF.toInt(),
        divider = 0x10000000,
        scrimSheet = 0x33000000,
        scrimMenu = 0x24000000,
        accent = 0xFF2563EB.toInt(),
        liveDot = 0xFF16A34A.toInt(),
        warning = 0xFFD97706.toInt(),
        danger = 0xFFDC2626.toInt(),
        speakerAuras = IntArray(SPEAKER_HUES.size) { i ->
            OKLCH.toGamutColor(lightness = 0.56, maxChroma = 0.14, hueDegrees = SPEAKER_HUES[i])
        },
        speakerAuraFillAlpha = 0.08f,
    )

    val Dark = ColorPalette(
        isDark = true,
        background = 0xFF0A0B0D.toInt(),
        sheetBackground = 0xFF121418.toInt(),
        surface = 0xFF16181D.toInt(),
        surfaceElevated = 0xFF20232B.toInt(),
        surfaceTrack = 0xFF0E1014.toInt(),
        surfaceFloating = 0xF7191C22.toInt(),
        cardStroke = 0x16FFFFFF,
        glassStrokeTop = 0x24FFFFFF,
        glassStrokeBottom = 0x0EFFFFFF,
        stageWell = 0xFF050607.toInt(),
        inkPrimary = 0xFFF3F5F8.toInt(),
        inkSecondary = 0xFF949CAD.toInt(),
        inkMuted = 0xFF5D6575.toInt(),
        inkOnStage = 0xFFF3F5F8.toInt(),
        primaryActionBg = 0xFFF2F4F8.toInt(),
        primaryActionInk = 0xFF111318.toInt(),
        divider = 0x14FFFFFF,
        scrimSheet = 0x4D000000,
        scrimMenu = 0x3D000000,
        accent = 0xFF6096FF.toInt(),
        liveDot = 0xFF34D399.toInt(),
        warning = 0xFFFBBF24.toInt(),
        danger = 0xFFF87171.toInt(),
        speakerAuras = IntArray(SPEAKER_HUES.size) { i ->
            OKLCH.toGamutColor(lightness = 0.72, maxChroma = 0.14, hueDegrees = SPEAKER_HUES[i])
        },
        speakerAuraFillAlpha = 0.12f,
    )
}
