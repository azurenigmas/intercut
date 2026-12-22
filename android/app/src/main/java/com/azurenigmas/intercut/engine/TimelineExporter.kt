package com.azurenigmas.intercut.engine

/**
 * Pure-Kotlin port of internal/media/premiere.go.
 * Generates Final Cut Pro 7 XML v5 (xmeml) importable by Adobe Premiere Pro,
 * DaVinci Resolve, and Final Cut Pro with zero proprietary effects.
 */
object TimelineExporter {
    data class Shot(
        val sourceName: String,
        val mediaFileName: String,
        val startFrame: Long,
        val durationFrames: Long,
    )

    fun toPremiereXml(
        sequenceName: String,
        shots: List<Shot>,
        width: Int = 1920,
        height: Int = 1080,
        fps: Int = 30,
        sampleRate: Int = 48_000,
        mediaDirUri: String = "file://localhost/intercut/",
    ): String {
        val safeFps = fps.coerceAtLeast(1)
        val totalFrames = shots.maxOfOrNull { it.startFrame + it.durationFrames } ?: 0L
        val baseDir = if (mediaDirUri.endsWith("/")) mediaDirUri else "$mediaDirUri/"
        val sb = StringBuilder(2048)
        sb.append("""<?xml version="1.0" encoding="UTF-8"?>""").append('\n')
        sb.append("<!DOCTYPE xmeml>\n")
        sb.append("""<xmeml version="5">""").append('\n')
        sb.append("""  <sequence id="sequence-1">""").append('\n')
        sb.append("    <name>").append(xmlEscape(sequenceName)).append("</name>\n")
        sb.append("    <duration>").append(totalFrames).append("</duration>\n")
        sb.append("    <rate><ntsc>FALSE</ntsc><timebase>").append(safeFps).append("</timebase></rate>\n")
        sb.append("    <media>\n")
        sb.append("      <video>\n")
        sb.append("        <format><samplecharacteristics>")
            .append("<rate><ntsc>FALSE</ntsc><timebase>").append(safeFps).append("</timebase></rate>")
            .append("<width>").append(width).append("</width>")
            .append("<height>").append(height).append("</height>")
            .append("<pixelaspectratio>square</pixelaspectratio>")
            .append("<fielddominance>none</fielddominance>")
            .append("</samplecharacteristics></format>\n")
        sb.append("        <track>\n")
        shots.forEachIndexed { idx, shot ->
            val n = idx + 1
            val fileUrl = baseDir + "media/" + xmlEscape(shot.mediaFileName)
            sb.append("""          <clipitem id="shot-""").append(n).append("""">""").append('\n')
            sb.append("            <name>").append(xmlEscape(shot.sourceName)).append("</name>\n")
            sb.append("            <duration>").append(shot.durationFrames).append("</duration>\n")
            sb.append("            <rate><ntsc>FALSE</ntsc><timebase>").append(safeFps).append("</timebase></rate>\n")
            sb.append("            <start>").append(shot.startFrame).append("</start>\n")
            sb.append("            <end>").append(shot.startFrame + shot.durationFrames).append("</end>\n")
            sb.append("            <in>0</in>\n")
            sb.append("            <out>").append(shot.durationFrames).append("</out>\n")
            sb.append("""            <file id="file-v""").append(n).append("""">""")
                .append("<name>").append(xmlEscape(shot.mediaFileName)).append("</name>")
                .append("<pathurl>").append(fileUrl).append("</pathurl>")
                .append("<duration>").append(shot.durationFrames).append("</duration>")
                .append("</file>\n")
            sb.append("          </clipitem>\n")
        }
        sb.append("          <enabled>TRUE</enabled>\n")
        sb.append("          <locked>FALSE</locked>\n")
        sb.append("        </track>\n")
        sb.append("      </video>\n")
        sb.append("      <audio>\n")
        sb.append("        <format><samplecharacteristics><depth>16</depth><samplerate>")
            .append(sampleRate).append("</samplerate></samplecharacteristics></format>\n")
        for (ch in 1..2) {
            sb.append("        <track>\n")
            sb.append("""          <clipitem id="programme-""").append(ch).append("""">""").append('\n')
            sb.append("            <name>programme.wav</name>\n")
            sb.append("            <duration>").append(totalFrames).append("</duration>\n")
            sb.append("            <rate><ntsc>FALSE</ntsc><timebase>").append(safeFps).append("</timebase></rate>\n")
            sb.append("            <start>0</start>\n")
            sb.append("            <end>").append(totalFrames).append("</end>\n")
            sb.append("            <in>0</in>\n")
            sb.append("            <out>").append(totalFrames).append("</out>\n")
            if (ch == 1) {
                sb.append("""            <file id="file-audio"><name>programme.wav</name><pathurl>""")
                    .append(baseDir).append("programme.wav</pathurl><duration>")
                    .append(totalFrames).append("</duration></file>\n")
            } else {
                sb.append("""            <file id="file-audio"/>""").append('\n')
            }
            sb.append("            <sourcetrack><mediatype>audio</mediatype><trackindex>").append(ch).append("</trackindex></sourcetrack>\n")
            sb.append("          </clipitem>\n")
            sb.append("          <enabled>TRUE</enabled>\n")
            sb.append("          <locked>FALSE</locked>\n")
            sb.append("        </track>\n")
        }
        sb.append("      </audio>\n")
        sb.append("    </media>\n")
        sb.append("  </sequence>\n")
        sb.append("</xmeml>\n")
        return sb.toString()
    }

    fun fromTurns(
        turns: List<RelayDirector.CommittedTurn>,
        nameLookup: (String) -> String,
        fps: Int = 30,
    ): List<Shot> {
        var cursorFrame = 0L
        return turns.mapIndexedNotNull { idx, turn ->
            val durMs = (turn.endMs - turn.startMs).coerceAtLeast(0L)
            val frames = (durMs * fps / 1000L).coerceAtLeast(1L)
            val shot = Shot(
                sourceName = nameLookup(turn.casterId),
                mediaFileName = "%04d.mp4".format(idx + 1),
                startFrame = cursorFrame,
                durationFrames = frames,
            )
            cursorFrame += frames
            shot
        }
    }

    private fun xmlEscape(s: String): String = buildString(s.length) {
        for (c in s) {
            when (c) {
                '&' -> append("&amp;")
                '<' -> append("&lt;")
                '>' -> append("&gt;")
                '"' -> append("&quot;")
                '\'' -> append("&apos;")
                else -> append(c)
            }
        }
    }
}
