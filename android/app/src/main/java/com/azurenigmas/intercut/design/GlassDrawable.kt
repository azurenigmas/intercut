package com.azurenigmas.intercut.design

import android.content.Context
import android.graphics.Canvas
import android.graphics.ColorFilter
import android.graphics.LinearGradient
import android.graphics.Paint
import android.graphics.PixelFormat
import android.graphics.Rect
import android.graphics.RectF
import android.graphics.Shader
import android.graphics.drawable.Drawable

/**
 * Crisp elevated floating surface with subtle directional hairline border.
 * Uses high-opacity frosted fill (97%) so underlying text never bleeds through.
 */
class GlassSurfaceDrawable(
    context: Context,
    private var cornerRadiusPx: Float,
) : Drawable() {
    private val fillPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val strokePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.STROKE }
    private val rect = RectF()
    private val strokeWidthPx = Metrics.dpF(context, 0.75f)

    private var strokeTopColor: Int = 0
    private var strokeBottomColor: Int = 0
    private var lastLeft: Int = Int.MIN_VALUE
    private var lastTop: Int = Int.MIN_VALUE
    private var lastRight: Int = Int.MIN_VALUE
    private var lastBottom: Int = Int.MIN_VALUE

    fun applyPalette(palette: ColorPalette) {
        fillPaint.color = palette.surfaceFloating
        strokeTopColor = palette.glassStrokeTop
        strokeBottomColor = palette.glassStrokeBottom
        lastTop = Int.MIN_VALUE
        invalidateSelf()
    }

    fun setCornerRadius(radiusPx: Float) {
        if (cornerRadiusPx == radiusPx) return
        cornerRadiusPx = radiusPx
        invalidateSelf()
    }

    override fun onBoundsChange(bounds: Rect) {
        super.onBoundsChange(bounds)
        lastTop = Int.MIN_VALUE
    }

    override fun draw(canvas: Canvas) {
        val b = bounds
        if (b.isEmpty) return
        if (b.left != lastLeft || b.top != lastTop || b.right != lastRight || b.bottom != lastBottom) {
            lastLeft = b.left
            lastTop = b.top
            lastRight = b.right
            lastBottom = b.bottom
            strokePaint.strokeWidth = strokeWidthPx
            strokePaint.shader = LinearGradient(
                0f, b.top.toFloat(), 0f, b.bottom.toFloat(),
                strokeTopColor, strokeBottomColor, Shader.TileMode.CLAMP,
            )
        }
        val inset = strokeWidthPx * 0.5f
        rect.set(b.left + inset, b.top + inset, b.right - inset, b.bottom - inset)
        val r = cornerRadiusPx.coerceAtMost(minOf(rect.width(), rect.height()) * 0.5f)
        canvas.drawRoundRect(rect, r, r, fillPaint)
        canvas.drawRoundRect(rect, r, r, strokePaint)
    }

    override fun setAlpha(alpha: Int) {
        fillPaint.alpha = alpha
        strokePaint.alpha = alpha
        invalidateSelf()
    }

    override fun setColorFilter(colorFilter: ColorFilter?) {
        fillPaint.colorFilter = colorFilter
        strokePaint.colorFilter = colorFilter
        invalidateSelf()
    }

    @Deprecated("Deprecated in Java")
    override fun getOpacity(): Int = PixelFormat.TRANSLUCENT
}
