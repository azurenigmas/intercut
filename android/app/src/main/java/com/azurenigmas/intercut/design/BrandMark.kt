package com.azurenigmas.intercut.design

import android.content.Context
import android.graphics.Canvas
import android.graphics.Matrix
import android.graphics.Paint
import android.graphics.Path
import android.graphics.PathMeasure
import android.graphics.RectF
import android.graphics.drawable.Drawable
import android.os.SystemClock
import android.view.View
import androidx.annotation.ColorInt
import androidx.core.content.ContextCompat
import androidx.core.graphics.PathParser
import com.azurenigmas.intercut.R
import com.azurenigmas.intercut.engine.Platform

/**
 * Exact handwritten Intercut wordmark from website/index.html (viewBox 318x104)
 * with smooth ink-draw entrance animation on cold launch.
 */
class IntercutSignatureView(context: Context) : View(context) {
    private val rawPaths: Array<Path> = PATH_DATA.map { PathParser.createPathFromPathData(it) }.toTypedArray()
    private val scaledPaths: Array<Path> = Array(PATH_DATA.size) { Path() }
    private val drawPath = Path()
    private val measure = PathMeasure()
    private val matrix = Matrix()

    private val strokePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeCap = Paint.Cap.ROUND
        strokeJoin = Paint.Join.ROUND
    }

    private var lastW = -1
    private var lastH = -1
    private var scaleFactor = 1f
    private var animStartMs = 0L
    private var durationScale = 1f
    private var animDone = false

    fun setInkColor(@ColorInt color: Int) {
        if (strokePaint.color == color) return
        strokePaint.color = color
        invalidate()
    }

    override fun onDraw(canvas: Canvas) {
        val w = width
        val h = height
        if (w <= 0 || h <= 0) return

        if (w != lastW || h != lastH) {
            lastW = w
            lastH = h
            val sx = w / VIEW_W
            val sy = h / VIEW_H
            scaleFactor = minOf(sx, sy)
            val dx = (w - VIEW_W * scaleFactor) * 0.5f
            val dy = (h - VIEW_H * scaleFactor) * 0.5f
            matrix.reset()
            matrix.setScale(scaleFactor, scaleFactor)
            matrix.postTranslate(dx, dy)
            for (i in rawPaths.indices) {
                scaledPaths[i].set(rawPaths[i])
                scaledPaths[i].transform(matrix)
            }
        }

        val progress = if (animDone) {
            1f
        } else {
            val now = SystemClock.elapsedRealtime()
            if (animStartMs == 0L) {
                durationScale = Motion.durationScale(context)
                animStartMs = now
            }
            if (durationScale <= 0f) {
                animDone = true
                1f
            } else {
                val dur = (Motion.DURATION_SIGNATURE_MS * durationScale).coerceAtLeast(1f)
                val raw = ((now - animStartMs) / dur).coerceIn(0f, 1f)
                if (raw >= 1f) animDone = true
                Motion.EaseOutQuint.getInterpolation(raw)
            }
        }

        for (i in scaledPaths.indices) {
            val segStart = SEG_START[i]
            val segEnd = SEG_END[i]
            if (progress <= segStart) continue
            strokePaint.strokeWidth = STROKE_WIDTHS[i] * scaleFactor
            if (progress >= segEnd) {
                canvas.drawPath(scaledPaths[i], strokePaint)
            } else {
                val localT = ((progress - segStart) / (segEnd - segStart)).coerceIn(0f, 1f)
                measure.setPath(scaledPaths[i], false)
                drawPath.rewind()
                measure.getSegment(0f, measure.length * localT, drawPath, true)
                canvas.drawPath(drawPath, strokePaint)
            }
        }

        if (!animDone) {
            postInvalidateOnAnimation()
        }
    }

    companion object {
        private const val VIEW_W = 318f
        private const val VIEW_H = 104f

        private val PATH_DATA = arrayOf(
            "M14 40C-4 41 18 18 66 15C92 13 80 24 57 29C48 31 43 31 37 30",
            "M66 17C55 30 45 61 30 78C19 92 1 83 12 77C27 69 39 87 58 66",
            "M58 66C63 60 68 50 72 49C76 48 66 68 62 78C72 62 89 44 94 49C98 54 78 81 92 79C104 77 130 31 130 25C124 27 95 90 115 81C126 76 130 68 137 61",
            "M99 46C113 42 134 41 148 41",
            "M137 61C153 68 170 42 153 48C138 53 125 88 149 79C164 74 185 40 176 43C168 47 178 56 192 51C185 60 174 83 186 78C193 75 209 51 217 50C223 48 223 53 218 58",
            "M217 50C205 51 183 91 211 79C226 72 231 57 239 49C228 68 222 92 245 71C256 61 259 50 263 48C241 93 267 86 289 47",
            "M289 47C294 38 302 24 300 24C294 26 269 81 283 81C291 81 303 69 312 64",
            "M271 46C282 43 296 42 314 41",
        )
        private val STROKE_WIDTHS = floatArrayOf(3.4f, 4.3f, 4.1f, 3.1f, 4.0f, 4.2f, 4.0f, 3.0f)
        private val SEG_START = floatArrayOf(0f, 0.105f, 0.226f, 0.43f, 0.471f, 0.676f, 0.858f, 0.961f)
        private val SEG_END = floatArrayOf(0.105f, 0.226f, 0.43f, 0.471f, 0.676f, 0.858f, 0.961f, 1.0f)
    }
}

/**
 * Official desktop platform brand VectorDrawables (1:1 converted from
 * internal/ui/icons/{huya,douyu,douyin,bilibili}.svg), cached once at app launch.
 */
object PlatformBadgePainter {
    private val bgPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val ringPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.STROKE }
    private val drawables = HashMap<Platform, Drawable>(4)

    fun init(context: Context) {
        val app = context.applicationContext
        drawables[Platform.HUYA] = checkNotNull(ContextCompat.getDrawable(app, R.drawable.ic_platform_huya)).mutate()
        drawables[Platform.DOUYU] = checkNotNull(ContextCompat.getDrawable(app, R.drawable.ic_platform_douyu)).mutate()
        drawables[Platform.DOUYIN] = checkNotNull(ContextCompat.getDrawable(app, R.drawable.ic_platform_douyin)).mutate()
        drawables[Platform.BILIBILI] = checkNotNull(ContextCompat.getDrawable(app, R.drawable.ic_platform_bilibili)).mutate()
    }

    @ColorInt
    fun brandColor(platform: Platform): Int = when (platform) {
        Platform.HUYA -> ColorTokens.BRAND_HUYA
        Platform.DOUYU -> ColorTokens.BRAND_DOUYU
        Platform.DOUYIN -> ColorTokens.BRAND_DOUYIN
        Platform.BILIBILI -> ColorTokens.BRAND_BILIBILI
    }

    fun drawBadge(
        canvas: Canvas,
        cx: Float,
        cy: Float,
        radius: Float,
        platform: Platform,
        @ColorInt cutoutColor: Int,
    ) {
        ringPaint.color = cutoutColor
        ringPaint.strokeWidth = radius * 0.28f
        canvas.drawCircle(cx, cy, radius + radius * 0.08f, ringPaint)

        // Authentic multi-color SVGs sit cleanly on crisp white (or dark #18181B for Douyin).
        bgPaint.color = if (platform == Platform.DOUYIN) ColorTokens.BRAND_DOUYIN else ColorTokens.WHITE
        canvas.drawCircle(cx, cy, radius, bgPaint)

        val d = drawables[platform] ?: return
        val inset = if (platform == Platform.DOUYIN) radius * 0.28f else radius * 0.16f
        val r = (radius - inset).coerceAtLeast(1f)
        d.setBounds((cx - r).toInt(), (cy - r).toInt(), (cx + r).toInt(), (cy + r).toInt())
        d.draw(canvas)
    }
}
