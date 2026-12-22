package com.azurenigmas.intercut.media;

/**
 * Exact mobile port of BlendLive & LiveCorrelation in internal/media/live_master.go.
 * Correlation-adaptive 30 ms crossfade eliminates both +3 dB bump on shared game
 * audio and volume dip on uncorrelated commentary handoffs.
 */
public final class LiveCrossfader {
    private LiveCrossfader() {}

    public static int fadeFrames(int sampleRate) {
        return (int) Math.round(sampleRate * 0.030); // 1440 @ 48 kHz, 1323 @ 44.1 kHz
    }

    public static double correlation(short[] a, short[] b, int length) {
        int n = Math.min(length, Math.min(a.length, b.length));
        double aa = 0, bb = 0, ab = 0;
        for (int i = 0; i < n; i++) {
            double x = a[i] / 32768.0;
            double y = b[i] / 32768.0;
            aa += x * x;
            bb += y * y;
            ab += x * y;
        }
        if (aa * bb < 1e-20) return 0;
        return Math.max(-1, Math.min(1, ab / Math.sqrt(aa * bb)));
    }

    public static void blendPcm16(
        short[] dst,
        short[] oldSamples,
        short[] nextSamples,
        int channels,
        int firstFrame,
        int totalFadeFrames,
        double correlation
    ) {
        int frames = dst.length / channels;
        double denom = Math.max(1, totalFadeFrames - 1);
        double posCorr = Math.max(0, correlation);
        for (int i = 0; i < frames; i++) {
            double t = Math.max(0, Math.min(1, (firstFrame + i) / denom));
            double a = Math.cos(t * Math.PI * 0.5);
            double b = Math.sin(t * Math.PI * 0.5);
            double norm = Math.sqrt(1.0 + 2.0 * a * b * posCorr);
            for (int ch = 0; ch < channels; ch++) {
                int k = i * channels + ch;
                double mixed = (a * oldSamples[k] + b * nextSamples[k]) / norm;
                dst[k] = (short) Math.max(-32768, Math.min(32767, Math.round(mixed)));
            }
        }
    }
}
