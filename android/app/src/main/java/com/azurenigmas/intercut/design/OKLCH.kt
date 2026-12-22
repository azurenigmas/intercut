package com.azurenigmas.intercut.design

import android.graphics.Color
import androidx.annotation.ColorInt
import androidx.core.graphics.ColorUtils
import kotlin.math.PI
import kotlin.math.abs
import kotlin.math.cos
import kotlin.math.pow
import kotlin.math.roundToInt
import kotlin.math.sin

/**
 * Perceptually uniform OKLCH color conversions (adapted from Telegram's OKLCH.java)
 * used to derive equal-perceived-brightness speaker auras across Light and Dark modes.
 */
object OKLCH {
    private val LAB_TO_LMS = doubleArrayOf(
        1.0, 0.3963377773761749, 0.2158037573099136,
        1.0, -0.1055613458156586, -0.0638541728258133,
        1.0, -0.0894841775298119, -1.2914855480194092,
    )
    private val LMS_TO_XYZ = doubleArrayOf(
        1.2268798758459243, -0.5578149944602171, 0.2813910456659647,
        -0.0405757452148008, 1.1122868032803170, -0.0717110580655164,
        -0.0763729366746601, -0.4214933324022432, 1.5869240198367816,
    )
    private val XYZ_TO_LINEAR_RGB = doubleArrayOf(
        3.2409699419045226, -1.5373831775700940, -0.4986107602930034,
        -0.9692436362808796, 1.8759675015077202, 0.0415550574071756,
        0.0556300796969937, -0.2039769588889765, 1.0569715142428786,
    )

    @ColorInt
    fun toColor(lightness: Double, chroma: Double, hueDegrees: Double, alpha: Int = 255): Int {
        val rad = hueDegrees * PI / 180.0
        val a = chroma * cos(rad)
        val b = chroma * sin(rad)

        val lms0 = LAB_TO_LMS[0] * lightness + LAB_TO_LMS[1] * a + LAB_TO_LMS[2] * b
        val lms1 = LAB_TO_LMS[3] * lightness + LAB_TO_LMS[4] * a + LAB_TO_LMS[5] * b
        val lms2 = LAB_TO_LMS[6] * lightness + LAB_TO_LMS[7] * a + LAB_TO_LMS[8] * b

        val l3 = lms0 * lms0 * lms0
        val m3 = lms1 * lms1 * lms1
        val s3 = lms2 * lms2 * lms2

        val x = LMS_TO_XYZ[0] * l3 + LMS_TO_XYZ[1] * m3 + LMS_TO_XYZ[2] * s3
        val y = LMS_TO_XYZ[3] * l3 + LMS_TO_XYZ[4] * m3 + LMS_TO_XYZ[5] * s3
        val z = LMS_TO_XYZ[6] * l3 + LMS_TO_XYZ[7] * m3 + LMS_TO_XYZ[8] * s3

        val lr = XYZ_TO_LINEAR_RGB[0] * x + XYZ_TO_LINEAR_RGB[1] * y + XYZ_TO_LINEAR_RGB[2] * z
        val lg = XYZ_TO_LINEAR_RGB[3] * x + XYZ_TO_LINEAR_RGB[4] * y + XYZ_TO_LINEAR_RGB[5] * z
        val lb = XYZ_TO_LINEAR_RGB[6] * x + XYZ_TO_LINEAR_RGB[7] * y + XYZ_TO_LINEAR_RGB[8] * z

        val r = (linearToSrgb(lr).coerceIn(0.0, 1.0) * 255.0).roundToInt()
        val g = (linearToSrgb(lg).coerceIn(0.0, 1.0) * 255.0).roundToInt()
        val bl = (linearToSrgb(lb).coerceIn(0.0, 1.0) * 255.0).roundToInt()
        return Color.argb(alpha.coerceIn(0, 255), r, g, bl)
    }

    /** Binary-search max in-gamut chroma so perceptual lightness L stays uniform across hues. */
    @ColorInt
    fun toGamutColor(lightness: Double, maxChroma: Double, hueDegrees: Double, alpha: Int = 255): Int {
        if (inGamut(lightness, maxChroma, hueDegrees)) {
            return toColor(lightness, maxChroma, hueDegrees, alpha)
        }
        var lo = 0.0
        var hi = maxChroma
        repeat(14) {
            val mid = (lo + hi) * 0.5
            if (inGamut(lightness, mid, hueDegrees)) lo = mid else hi = mid
        }
        return toColor(lightness, lo, hueDegrees, alpha)
    }

    private fun inGamut(lightness: Double, chroma: Double, hueDegrees: Double): Boolean {
        val rad = hueDegrees * PI / 180.0
        val a = chroma * cos(rad)
        val b = chroma * sin(rad)
        val lms0 = LAB_TO_LMS[0] * lightness + LAB_TO_LMS[1] * a + LAB_TO_LMS[2] * b
        val lms1 = LAB_TO_LMS[3] * lightness + LAB_TO_LMS[4] * a + LAB_TO_LMS[5] * b
        val lms2 = LAB_TO_LMS[6] * lightness + LAB_TO_LMS[7] * a + LAB_TO_LMS[8] * b
        val l3 = lms0 * lms0 * lms0
        val m3 = lms1 * lms1 * lms1
        val s3 = lms2 * lms2 * lms2
        val x = LMS_TO_XYZ[0] * l3 + LMS_TO_XYZ[1] * m3 + LMS_TO_XYZ[2] * s3
        val y = LMS_TO_XYZ[3] * l3 + LMS_TO_XYZ[4] * m3 + LMS_TO_XYZ[5] * s3
        val z = LMS_TO_XYZ[6] * l3 + LMS_TO_XYZ[7] * m3 + LMS_TO_XYZ[8] * s3
        val lr = XYZ_TO_LINEAR_RGB[0] * x + XYZ_TO_LINEAR_RGB[1] * y + XYZ_TO_LINEAR_RGB[2] * z
        val lg = XYZ_TO_LINEAR_RGB[3] * x + XYZ_TO_LINEAR_RGB[4] * y + XYZ_TO_LINEAR_RGB[5] * z
        val lb = XYZ_TO_LINEAR_RGB[6] * x + XYZ_TO_LINEAR_RGB[7] * y + XYZ_TO_LINEAR_RGB[8] * z
        return lr in 0.0..1.0 && lg in 0.0..1.0 && lb in 0.0..1.0
    }

    @ColorInt
    fun withAlpha(@ColorInt color: Int, alphaFraction: Float): Int {
        val a = (alphaFraction.coerceIn(0f, 1f) * 255f).roundToInt()
        return ColorUtils.setAlphaComponent(color, a)
    }

    private fun linearToSrgb(c: Double): Double {
        return if (abs(c) > 0.0031308) {
            val sign = if (c < 0) -1.0 else 1.0
            sign * (1.055 * abs(c).pow(1.0 / 2.4) - 0.055)
        } else {
            12.92 * c
        }
    }
}
