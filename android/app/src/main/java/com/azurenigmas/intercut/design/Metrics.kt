package com.azurenigmas.intercut.design

import android.content.Context
import android.util.TypedValue
import kotlin.math.max
import kotlin.math.roundToInt

/**
 * 4dp spatial grid, concentric radius helpers, and minimum touch targets.
 */
object Metrics {
    const val SPACE_4 = 4f
    const val SPACE_8 = 8f
    const val SPACE_12 = 12f
    const val SPACE_16 = 16f
    const val SPACE_20 = 20f
    const val SPACE_24 = 24f

    const val RADIUS_CARD = 18f
    const val RADIUS_MENU = 22f
    const val RADIUS_TRACK = 12f
    const val RADIUS_AVATAR = 12f
    const val RADIUS_SHEET = 24f
    const val RADIUS_PILL = 999f

    const val DOCK_HEIGHT_DP = 56f
    const val MIN_TOUCH_TARGET_DP = 48f

    fun dp(context: Context, value: Float): Int {
        return TypedValue.applyDimension(
            TypedValue.COMPLEX_UNIT_DIP,
            value,
            context.resources.displayMetrics,
        ).roundToInt()
    }

    fun dpF(context: Context, value: Float): Float {
        return TypedValue.applyDimension(
            TypedValue.COMPLEX_UNIT_DIP,
            value,
            context.resources.displayMetrics,
        )
    }

    fun innerRadiusDp(outerRadiusDp: Float, paddingDp: Float): Float {
        return max(4f, outerRadiusDp - paddingDp)
    }
}
