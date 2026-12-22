package com.azurenigmas.intercut.design

import android.graphics.Canvas
import android.graphics.ColorFilter
import android.graphics.Paint
import android.graphics.Path
import android.graphics.PixelFormat
import android.graphics.RectF
import android.graphics.drawable.Drawable
import androidx.annotation.ColorInt
import androidx.core.graphics.PathParser

/**
 * Unified 24x24 viewport rounded-stroke icon set (1.75dp stroke).
 * Zero external icon packs; no pencil icon anywhere.
 */
enum class IconName {
    PLUS,
    SETTINGS,
    PIP,
    FULLSCREEN,
    EXIT_FULLSCREEN,
    PANEL_RIGHT,
    LOCK,
    CLOSE,
    REFRESH,
    STAR_OUTLINE,
    STAR_FILLED,
    CHECK,
    SLIDERS,
    CHEVRON_DOWN,
    PLAY,
    PAUSE,
    VOLUME,
    MUTED,
    CUT,
    SUN,
    MOON,
    CHEVRON_UP,
    SEARCH,
    LINK,
    TRASH,
    FOLDER_PLUS,
}

class StrokeIconDrawable(
    private val icon: IconName,
    @ColorInt color: Int,
) : Drawable() {
    private val strokePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeCap = Paint.Cap.ROUND
        strokeJoin = Paint.Join.ROUND
        this.color = color
    }
    private val fillPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.FILL
        this.color = color
    }
    private val path = Path()
    private val rect = RectF()

    fun setColor(@ColorInt color: Int) {
        if (strokePaint.color == color) return
        strokePaint.color = color
        fillPaint.color = color
        invalidateSelf()
    }

    override fun draw(canvas: Canvas) {
        val b = bounds
        if (b.isEmpty) return
        val size = minOf(b.width(), b.height()).toFloat()
        val s = size / 24f
        val ox = b.left + (b.width() - size) * 0.5f
        val oy = b.top + (b.height() - size) * 0.5f
        strokePaint.strokeWidth = 1.75f * s

        canvas.save()
        canvas.translate(ox, oy)
        when (icon) {
            IconName.PLUS -> {
                canvas.drawLine(12f * s, 5f * s, 12f * s, 19f * s, strokePaint)
                canvas.drawLine(5f * s, 12f * s, 19f * s, 12f * s, strokePaint)
            }
            IconName.CLOSE -> {
                canvas.drawLine(6f * s, 6f * s, 18f * s, 18f * s, strokePaint)
                canvas.drawLine(18f * s, 6f * s, 6f * s, 18f * s, strokePaint)
            }
            IconName.CHECK -> {
                path.rewind()
                path.moveTo(5f * s, 12.5f * s)
                path.lineTo(10f * s, 17.2f * s)
                path.lineTo(19f * s, 7.5f * s)
                canvas.drawPath(path, strokePaint)
            }
            IconName.CHEVRON_DOWN -> {
                path.rewind()
                path.moveTo(7f * s, 10f * s)
                path.lineTo(12f * s, 15f * s)
                path.lineTo(17f * s, 10f * s)
                canvas.drawPath(path, strokePaint)
            }
            IconName.SETTINGS -> {
                // Minimal 3-slider tune icon (clean, avoids noisy 12-tooth gear at small sizes)
                canvas.drawLine(4f * s, 7f * s, 20f * s, 7f * s, strokePaint)
                canvas.drawLine(4f * s, 12f * s, 20f * s, 12f * s, strokePaint)
                canvas.drawLine(4f * s, 17f * s, 20f * s, 17f * s, strokePaint)
                canvas.drawCircle(9f * s, 7f * s, 2.2f * s, fillPaint)
                canvas.drawCircle(15f * s, 12f * s, 2.2f * s, fillPaint)
                canvas.drawCircle(10f * s, 17f * s, 2.2f * s, fillPaint)
            }
            IconName.SLIDERS -> drawSvgPaths(canvas, s, SLIDERS_PATHS, 1.75f)
            IconName.PIP -> {
                rect.set(3.5f * s, 5f * s, 20.5f * s, 19f * s)
                canvas.drawRoundRect(rect, 2.5f * s, 2.5f * s, strokePaint)
                rect.set(11.5f * s, 11.5f * s, 18f * s, 16.5f * s)
                canvas.drawRoundRect(rect, 1.4f * s, 1.4f * s, fillPaint)
            }
            IconName.FULLSCREEN -> {
                path.rewind()
                path.moveTo(4f * s, 9f * s); path.lineTo(4f * s, 4f * s); path.lineTo(9f * s, 4f * s)
                path.moveTo(15f * s, 4f * s); path.lineTo(20f * s, 4f * s); path.lineTo(20f * s, 9f * s)
                path.moveTo(20f * s, 15f * s); path.lineTo(20f * s, 20f * s); path.lineTo(15f * s, 20f * s)
                path.moveTo(9f * s, 20f * s); path.lineTo(4f * s, 20f * s); path.lineTo(4f * s, 15f * s)
                canvas.drawPath(path, strokePaint)
            }
            IconName.EXIT_FULLSCREEN -> {
                path.rewind()
                path.moveTo(4f * s, 9f * s); path.lineTo(9f * s, 9f * s); path.lineTo(9f * s, 4f * s)
                path.moveTo(15f * s, 4f * s); path.lineTo(15f * s, 9f * s); path.lineTo(20f * s, 9f * s)
                path.moveTo(20f * s, 15f * s); path.lineTo(15f * s, 15f * s); path.lineTo(15f * s, 20f * s)
                path.moveTo(9f * s, 20f * s); path.lineTo(9f * s, 15f * s); path.lineTo(4f * s, 15f * s)
                canvas.drawPath(path, strokePaint)
            }
            IconName.PANEL_RIGHT -> {
                rect.set(3.5f * s, 4.5f * s, 20.5f * s, 19.5f * s)
                canvas.drawRoundRect(rect, 2.5f * s, 2.5f * s, strokePaint)
                canvas.drawLine(14.5f * s, 4.5f * s, 14.5f * s, 19.5f * s, strokePaint)
            }
            IconName.LOCK -> {
                rect.set(5.5f * s, 11f * s, 18.5f * s, 20f * s)
                canvas.drawRoundRect(rect, 2.2f * s, 2.2f * s, strokePaint)
                rect.set(8.5f * s, 5f * s, 15.5f * s, 12.5f * s)
                canvas.drawArc(rect, 180f, 180f, false, strokePaint)
                canvas.drawLine(8.5f * s, 8.7f * s, 8.5f * s, 11f * s, strokePaint)
                canvas.drawLine(15.5f * s, 8.7f * s, 15.5f * s, 11f * s, strokePaint)
            }
            IconName.REFRESH -> drawSvgPaths(canvas, s, REFRESH_PATHS, 1.85f)
            IconName.TRASH -> drawSvgPaths(canvas, s, TRASH_PATHS, 1.85f)
            IconName.FOLDER_PLUS -> drawSvgPaths(canvas, s, FOLDER_PLUS_PATHS, 1.85f)
            IconName.STAR_OUTLINE, IconName.STAR_FILLED -> {
                path.rewind()
                path.moveTo(12f * s, 3.8f * s)
                path.lineTo(14.5f * s, 9f * s)
                path.lineTo(20.2f * s, 9.8f * s)
                path.lineTo(16f * s, 13.8f * s)
                path.lineTo(17f * s, 19.5f * s)
                path.lineTo(12f * s, 16.8f * s)
                path.lineTo(7f * s, 19.5f * s)
                path.lineTo(8f * s, 13.8f * s)
                path.lineTo(3.8f * s, 9.8f * s)
                path.lineTo(9.5f * s, 9f * s)
                path.close()
                if (icon == IconName.STAR_FILLED) {
                    canvas.drawPath(path, fillPaint)
                } else {
                    canvas.drawPath(path, strokePaint)
                }
            }
            // Same 24dp geometry as Pause, Volume2 and VolumeX in internal/ui/icons.
            IconName.PAUSE -> {
                canvas.drawRoundRect(6*s, 4*s, 10*s, 20*s, s, s, strokePaint)
                canvas.drawRoundRect(14*s, 4*s, 18*s, 20*s, s, s, strokePaint)
            }
            IconName.VOLUME, IconName.MUTED -> {
                path.rewind()
                path.moveTo(11*s, 5*s)
                path.lineTo(6*s, 9*s)
                path.lineTo(2*s, 9*s)
                path.lineTo(2*s, 15*s)
                path.lineTo(6*s, 15*s)
                path.lineTo(11*s, 19*s)
                path.close()
                canvas.drawPath(path, strokePaint)
                if (icon == IconName.VOLUME) {
                    canvas.drawArc(7*s, 7*s, 17*s, 17*s, -45f, 90f, false, strokePaint)
                    canvas.drawArc(2*s, 2*s, 22*s, 22*s, -45f, 90f, false, strokePaint)
                } else {
                    canvas.drawLine(22*s, 9*s, 16*s, 15*s, strokePaint)
                    canvas.drawLine(16*s, 9*s, 22*s, 15*s, strokePaint)
                }
            }
            IconName.PLAY -> {
                path.rewind()
                path.moveTo(7.5f * s, 5.5f * s)
                path.lineTo(18.5f * s, 12f * s)
                path.lineTo(7.5f * s, 18.5f * s)
                path.close()
                canvas.drawPath(path, fillPaint)
            }
            IconName.CUT -> {
                // Director cut relay arrow
                path.rewind()
                path.moveTo(4.5f * s, 9f * s); path.lineTo(19.5f * s, 9f * s)
                path.moveTo(15.5f * s, 5.5f * s); path.lineTo(19.5f * s, 9f * s); path.lineTo(15.5f * s, 12.5f * s)
                path.moveTo(19.5f * s, 15f * s); path.lineTo(4.5f * s, 15f * s)
                path.moveTo(8.5f * s, 11.5f * s); path.lineTo(4.5f * s, 15f * s); path.lineTo(8.5f * s, 18.5f * s)
                canvas.drawPath(path, strokePaint)
            }
            IconName.SUN -> drawSvgPaths(canvas, s, SUN_PATHS, 1.75f)
            IconName.MOON -> drawSvgPaths(canvas, s, MOON_PATHS, 1.75f)
            IconName.CHEVRON_UP -> {
                path.rewind()
                path.moveTo(7f * s, 14.5f * s)
                path.lineTo(12f * s, 9.5f * s)
                path.lineTo(17f * s, 14.5f * s)
                canvas.drawPath(path, strokePaint)
            }
            IconName.SEARCH -> {
                canvas.drawCircle(11f * s, 11f * s, 6.5f * s, strokePaint)
                canvas.drawLine(16f * s, 16f * s, 20.5f * s, 20.5f * s, strokePaint)
            }
            IconName.LINK -> drawSvgPaths(canvas, s, LINK_PATHS, 1.75f)
        }
        canvas.restore()
    }

    private fun drawSvgPaths(canvas: Canvas, s: Float, paths: Array<Path>, width: Float = 1.75f) {
        canvas.save()
        canvas.scale(s, s)
        val prevWidth = strokePaint.strokeWidth
        strokePaint.strokeWidth = width
        for (p in paths) canvas.drawPath(p, strokePaint)
        strokePaint.strokeWidth = prevWidth
        canvas.restore()
    }

    private companion object {
        // Exact Lucide 24x24 SVG paths mirrored from internal/ui/icons/icons.go.
        val REFRESH_PATHS: Array<Path> = arrayOf(
            PathParser.createPathFromPathData("M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"),
            PathParser.createPathFromPathData("M21 3v5h-5"),
            PathParser.createPathFromPathData("M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"),
            PathParser.createPathFromPathData("M8 16H3v5"),
        )
        val TRASH_PATHS: Array<Path> = arrayOf(
            PathParser.createPathFromPathData("M3 6h18"),
            PathParser.createPathFromPathData("M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6"),
            PathParser.createPathFromPathData("M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"),
            PathParser.createPathFromPathData("M10 11v6"),
            PathParser.createPathFromPathData("M14 11v6"),
        )
        val FOLDER_PLUS_PATHS: Array<Path> = arrayOf(
            PathParser.createPathFromPathData("M12 10v6"),
            PathParser.createPathFromPathData("M9 13h6"),
            PathParser.createPathFromPathData("M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"),
        )
        val LINK_PATHS: Array<Path> = arrayOf(
            PathParser.createPathFromPathData("M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"),
            PathParser.createPathFromPathData("M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"),
        )
        val SUN_PATHS: Array<Path> = arrayOf(
            PathParser.createPathFromPathData("M12 8a4 4 0 1 0 0 8 4 4 0 1 0 0-8Z"),
            PathParser.createPathFromPathData("M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41"),
        )
        val MOON_PATHS: Array<Path> = arrayOf(
            PathParser.createPathFromPathData("M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"),
        )
        val SLIDERS_PATHS: Array<Path> = arrayOf(
            PathParser.createPathFromPathData("M21 4h-7M10 4H3M21 12h-9M8 12H3M21 20h-5M12 20H3M14 2v4M8 10v4M16 18v4"),
        )
    }

    override fun setAlpha(alpha: Int) {
        strokePaint.alpha = alpha
        fillPaint.alpha = alpha
        invalidateSelf()
    }

    override fun setColorFilter(colorFilter: ColorFilter?) {
        strokePaint.colorFilter = colorFilter
        fillPaint.colorFilter = colorFilter
        invalidateSelf()
    }

    @Deprecated("Deprecated in Java")
    override fun getOpacity(): Int = PixelFormat.TRANSLUCENT
}
