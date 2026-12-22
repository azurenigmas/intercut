package com.azurenigmas.intercut.design

import android.graphics.Typeface
import android.text.TextUtils
import android.widget.TextView

/**
 * Strict 5-tier typography scale matching docs/android-design-system.md §4.
 */
object Typography {
    private val mediumTypeface: Typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
    private val regularTypeface: Typeface = Typeface.create("sans-serif", Typeface.NORMAL)

    fun title(view: TextView) {
        view.textSize = 18f
        view.typeface = mediumTypeface
        view.fontFeatureSettings = "tnum"
        view.maxLines = 1
        view.ellipsize = TextUtils.TruncateAt.END
    }

    fun rowTitle(view: TextView) {
        view.textSize = 15f
        view.typeface = mediumTypeface
        view.maxLines = 1
        view.ellipsize = TextUtils.TruncateAt.END
    }

    fun control(view: TextView) {
        view.textSize = 14f
        view.typeface = mediumTypeface
        view.fontFeatureSettings = "tnum"
        view.maxLines = 1
    }

    fun meta(view: TextView) {
        view.textSize = 12f
        view.typeface = regularTypeface
        view.fontFeatureSettings = "tnum"
        view.maxLines = 1
        view.ellipsize = TextUtils.TruncateAt.END
    }

    fun micro(view: TextView) {
        view.textSize = 11f
        view.typeface = mediumTypeface
        view.fontFeatureSettings = "tnum"
        view.maxLines = 1
    }
}
