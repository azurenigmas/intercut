package com.azurenigmas.intercut.design

import android.content.Context
import android.media.AudioAttributes
import android.media.AudioManager
import android.media.SoundPool
import android.os.SystemClock
import com.azurenigmas.intercut.R

/**
 * Short interface cues through SoundPool. The pool is created lazily on the
 * first permitted cue, so startup never opens or touches the audio device.
 * Every gate (preference, silent_test, mute, background, system silent /
 * media volume, and audible programme audio) is checked before a cue sounds.
 */
object Sfx {
    private const val PREFS = "stage"
    private const val KEY_SOUND = "sound_fx"
    private const val MIN_GAP_MS = 55L

    private val cueRes = intArrayOf(R.raw.ic_tick, R.raw.ic_confirm, R.raw.ic_fold)

    private var appContext: Context? = null
    private var enabled = true
    private var silent = false
    private var muted = false
    private var programAudible = false
    private var foreground = true

    private var pool: SoundPool? = null
    private var sampleIds: IntArray? = null
    private var ready: BooleanArray? = null
    private var pendingCue = -1
    private var lastPlayed = 0L
    private var pendingAt = 0L

    fun init(context: Context) {
        val app = context.applicationContext
        appContext = app
        enabled = isEnabled(context)
    }

    fun isEnabled(context: Context): Boolean =
        context.applicationContext.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
            .getBoolean(KEY_SOUND, true)

    fun setEnabled(context: Context, on: Boolean) {
        enabled = on
        if (!on) pendingCue = -1
        context.applicationContext.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
            .edit().putBoolean(KEY_SOUND, on).apply()
    }

    /** -silent / silent_test / automated tests keep the interface silent. */
    fun setSilent(value: Boolean) {
        silent = value
        if (value) pendingCue = -1
    }

    fun setMuted(value: Boolean) { muted = value; if (value) pendingCue = -1 }
    fun setForeground(value: Boolean) { foreground = value; if (!value) pendingCue = -1 }
    fun setProgramAudible(value: Boolean) { programAudible = value; if (value) pendingCue = -1 }

    fun tick(): Boolean = play(0)
    fun confirm(): Boolean = play(1)
    fun fold(): Boolean = play(2)

    private fun allowed(): Boolean {
        if (!enabled || silent || muted || programAudible || !foreground) return false
        val ctx = appContext ?: return false
        val audio = ctx.getSystemService(Context.AUDIO_SERVICE) as? AudioManager ?: return false
        if (audio.getStreamVolume(AudioManager.STREAM_MUSIC) <= 0) return false
        return audio.ringerMode != AudioManager.RINGER_MODE_SILENT
    }

    private fun play(index: Int): Boolean {
        if (index !in cueRes.indices) return false
        if (!allowed()) return false
        val now = SystemClock.elapsedRealtime()
        if (now - lastPlayed < MIN_GAP_MS) return false
        val p = ensurePool() ?: return false
        val ids = sampleIds ?: return false
        val flags = ready ?: return false
        val id = ids[index]
        if (id == 0) return false
        pendingCue = -1
        if (!flags[index]) {
            pendingAt = now
            pendingCue = index
            return false
        }
        if (p.play(id, 1f, 1f, 1, 0, 1f) == 0) return false
        lastPlayed = now
        return true
    }

    private fun ensurePool(): SoundPool? {
        pool?.let { return it }
        val ctx = appContext ?: return null
        val p = runCatching {
            SoundPool.Builder()
                .setMaxStreams(1)
                .setAudioAttributes(
                    AudioAttributes.Builder()
                        .setUsage(AudioAttributes.USAGE_ASSISTANCE_SONIFICATION)
                        .setContentType(AudioAttributes.CONTENT_TYPE_SONIFICATION)
                        .build()
                )
                .build()
        }.getOrNull() ?: return null
        val ids = IntArray(cueRes.size)
        val flags = BooleanArray(cueRes.size)
        pool = p
        sampleIds = ids
        ready = flags
        p.setOnLoadCompleteListener { _, sampleId, status ->
            if (pool !== p) return@setOnLoadCompleteListener
            val idx = ids.indexOf(sampleId)
            if (idx >= 0 && status == 0) {
                flags[idx] = true
                if (pendingCue == idx) {
                    pendingCue = -1
                    if (SystemClock.elapsedRealtime() - pendingAt <= MIN_GAP_MS) play(idx)
                }
            }
        }
        for (i in cueRes.indices) {
            ids[i] = runCatching { p.load(ctx, cueRes[i], 1) }.getOrDefault(0)
        }
        return p
    }

    /** Releases the native mixer when the activity goes away. */
    fun release() {
        pool?.release()
        pool = null
        sampleIds = null
        ready = null
        pendingCue = -1
    }
}
