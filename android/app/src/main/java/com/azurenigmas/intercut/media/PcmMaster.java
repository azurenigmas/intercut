package com.azurenigmas.intercut.media;

import java.nio.ByteBuffer;

/**
 * Mobile port of internal/media/{live_master,audio_master}.go for interleaved
 * PCM16. Causal loudness history replaces the director's multi-second lookahead.
 * Only the true-peak attack needs queued samples. All storage is per stream.
 */
final class PcmMaster {
    private static final int TAPS = 24, CENTER = 11, HALF = 12;
    private static final int MASK = 2047;
    private static final double CEILING = Math.pow(10, -1.05 / 20);
    private static final double[][] FIR = makeTaps();
    private final int channels, hop, look;
    private final Filter[] filters;
    private final double[] history = new double[9];
    private int hopIndex, hopCount, frames;
    private double power, gainDb, scale = 1, ratio = 1;
    private final double[] relative = new double[TAPS];
    private final double attack, safe;
    private final double[][] pcm;
    private final double[] caps = new double[MASK + 1], minima = new double[MASK + 1];
    private final long[] indices = new long[MASK + 1];
    private int head, tail, hot;
    private long cursor, written;
    private double past;

    PcmMaster(int rate, int channels) {
        this.channels = channels;
        hop = rate / 10;
        pcm = new double[channels][MASK + 1];
        filters = new Filter[channels];
        for (int ch = 0; ch < channels; ch++) filters[ch] = new Filter(rate);
        attack = Math.log(10) * 1000 / (20 * rate);
        for (int k = 0; k < TAPS; k++) relative[k] = Math.expm1(attack * Math.abs(k - CENTER));
        double bound = 1;
        for (double[] phase : FIR) {
            double sum = 0;
            for (int k = 0; k < TAPS; k++) sum += Math.abs(phase[k]) * (1 + relative[k]);
            bound = Math.max(bound, sum);
        }
        safe = CEILING / bound;
        // PCM16 cannot exceed unity, and normalization is capped at +12 dB.
        look = 1 + (int) Math.ceil(Math.log(4 * bound / CEILING) / attack);
        if (look + TAPS >= MASK) throw new IllegalStateException();
    }

    void process(ByteBuffer input, ByteBuffer output) {
        while (input.hasRemaining()) {
            int pos = (int) cursor & MASK;
            scale *= ratio;
            for (int ch = 0; ch < channels; ch++) {
                double x = input.getShort() / 32768.0;
                double weighted = filters[ch].step(x);
                power += weighted * weighted;
                pcm[ch][pos] = x * scale;
            }
            if (++frames == hop) updateGain();
            advance(output);
        }
    }

    private void updateGain() {
        history[hopIndex] = power / hop;
        hopIndex = (hopIndex + 1) % history.length;
        hopCount = Math.min(hopCount + 1, history.length);
        double sum = 0;
        for (double p : history) sum += p;
        double lufs = -0.691 + 10 * Math.log10(sum / hopCount);
        double target = gainDb;
        if (lufs >= -45) target = Math.max(-14, Math.min(12, -14 - lufs));
        double step = Math.max(-0.3, Math.min(0.3, target - gainDb));
        scale = Math.pow(10, gainDb / 20);
        ratio = Math.pow(10, step / (20 * hop));
        gainDb += step;
        frames = 0;
        power = 0;
    }

    int pendingBytes() {
        return (int) (cursor - written) * channels * 2;
    }

    void drain(ByteBuffer output) {
        long end = cursor;
        while (written < end) {
            for (double[] stream : pcm) stream[(int) cursor & MASK] = 0;
            advance(output);
        }
        cursor = end;
    }

    private void advance(ByteBuffer output) {
        int pos = (int) cursor & MASK;
        for (double[] stream : pcm) if (Math.abs(stream[pos]) > safe) hot = TAPS;
        long center = cursor++ - HALF;
        // Include the leading zero-padded FIR centers for transients at sample 0.
        double cap = hot > 0 ? bound((int) center) : 0;
        if (hot > 0) hot--;
        caps[(int) center & MASK] = cap;
        if (center < 0) {
            past = Math.min(past + attack / 3, cap);
            return;
        }
        long out = center - look;
        while (head != tail && indices[head] < out) head = (head + 1) & MASK;
        double candidate = cap + center * attack;
        while (head != tail && minima[(tail - 1) & MASK] >= candidate) tail = (tail - 1) & MASK;
        minima[tail] = candidate;
        indices[tail] = center;
        tail = (tail + 1) & MASK;
        if (out < 0) return;
        int index = (int) out & MASK;
        past = Math.min(past + attack / 3, caps[index]);
        double reduction = Math.min(past, minima[head] - out * attack);
        double gain = reduction < 0 ? Math.exp(reduction) : 1;
        for (double[] stream : pcm) output.putShort((short) Math.round(stream[index] * gain * 32768));
        written++;
    }

    private double bound(int center) {
        double peak = 0;
        for (double[] stream : pcm) {
            peak = Math.max(peak, Math.abs(stream[center & MASK]));
            for (double[] phase : FIR) {
                double sum = 0, margin = 0;
                for (int k = 0; k < TAPS; k++) {
                    double v = stream[(center + k - CENTER) & MASK] * phase[k];
                    sum += v;
                    margin += Math.abs(v) * relative[k];
                }
                peak = Math.max(peak, Math.abs(sum) + margin);
            }
        }
        return peak <= CEILING ? 0 : Math.log(CEILING / peak);
    }

    // Phase zero is the input itself. Other phases use the desktop Kaiser-sinc.
    private static double[][] makeTaps() {
        double[][] taps = new double[3][TAPS];
        for (int p = 0; p < 3; p++) {
            double sum = 0;
            for (int k = 0; k < TAPS; k++) {
                double x = (p + 1) / 4.0 - (k - CENTER);
                double u = x / HALF;
                double a = 3.5 * 3.5 * (1 - u * u) / 4;
                double win = 1, term = 1;
                for (int j = 1; j <= 20; j++) {
                    term *= a / (j * j);
                    win += term;
                }
                taps[p][k] = win * Math.sin(Math.PI * x) / (Math.PI * x);
                sum += taps[p][k];
            }
            for (int k = 0; k < TAPS; k++) taps[p][k] /= sum;
        }
        return taps;
    }

    private static final class Filter {
        final Biquad shelf, highpass;
        Filter(int rate) {
            shelf = new Biquad(rate, 1.53512485958697, -2.69169618940638, 1.19839281085285,
                -1.69065929318241, 0.73248077421585);
            highpass = new Biquad(rate, 1, -2, 1, -1.99004745483398, 0.99007225036621);
        }
        double step(double x) { return highpass.step(shelf.step(x)); }
    }

    private static final class Biquad {
        final double b0, b1, b2, a1, a2;
        double z1, z2;
        Biquad(int rate, double p, double q, double r, double s, double t) {
            // Bilinear substitution from the desktop's 48 kHz coefficients.
            double v = (48000.0 - rate) / (48000.0 + rate);
            double d = 1 + s*v + t*v*v;
            b0 = (p + q*v + r*v*v) / d;
            b1 = (2*v*(p+r) + q*(1+v*v)) / d;
            b2 = (p*v*v + q*v + r) / d;
            a1 = (2*v*(1+t) + s*(1+v*v)) / d;
            a2 = (v*v + s*v + t) / d;
        }
        double step(double x) {
            double y = b0*x + z1;
            z1 = b1*x - a1*y + z2;
            z2 = b2*x - a2*y;
            return y;
        }
    }
}
