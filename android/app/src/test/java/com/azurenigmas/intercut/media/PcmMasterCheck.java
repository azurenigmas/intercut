package com.azurenigmas.intercut.media;

import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.util.Arrays;
import java.util.Random;

/** Pure-JDK sample-count, loudness, true-peak and streaming regression suite. */
public final class PcmMasterCheck {
    private static void require(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    private static short[] run(int rate, int channels, short[] samples, int chunk) {
        PcmMaster master = new PcmMaster(rate, channels);
        ByteBuffer in = ByteBuffer.allocate(samples.length * 2).order(ByteOrder.nativeOrder());
        ByteBuffer out = ByteBuffer.allocate(in.capacity()).order(ByteOrder.nativeOrder());
        in.asShortBuffer().put(samples);
        while (in.position() < in.capacity()) {
            in.limit(Math.min(in.capacity(), in.position() + chunk * channels * 2));
            master.process(in, out);
            require(in.position() - out.position() == master.pendingBytes(), "pending frame count");
            require(master.pendingBytes() <= rate * channels * 2 / 30, "lookahead exceeds 33.3 ms");
        }
        master.drain(out);
        require(out.position() == in.capacity() && master.pendingBytes() == 0, "lost samples");
        short[] result = new short[samples.length];
        out.flip().asShortBuffer().get(result);
        for (short v : result) require(Math.abs((int) v) <= 29205, "sample ceiling");
        return result;
    }

    private static double energyDb(short[] data, int from, int to, int channels) {
        double sum = 0;
        for (int i = from; i < to; i++) {
            double x = data[i] / 32768.0;
            sum += x * x;
        }
        return 10 * Math.log10(sum * channels / (to - from));
    }

    public static void main(String[] args) {
        for (int rate : new int[]{44100, 48000}) for (int channels : new int[]{1, 2}) {
            int second = rate * channels;
            short[] silent = new short[second];
            require(Arrays.equals(silent, run(rate, channels, silent, 127)), "silence");
            short[] single = new short[channels];
            single[0] = Short.MIN_VALUE;
            require(run(rate, channels, single, 1)[0] < -24000, "single-frame drain");

            short[] noise = new short[second + 13 * channels];
            Random random = new Random(77);
            for (int i = 0; i < noise.length; i++) noise[i] = (short) random.nextInt();
            require(Arrays.equals(run(rate, channels, noise, 1), run(rate, channels, noise, noise.length)),
                "output depends on decoder boundaries");

            short[] signal = new short[second * 6];
            for (int i = 0; i < signal.length; i++) {
                signal[i] = (short) Math.round(3276 * Math.sin(2 * Math.PI * 1000 * (i / channels) / rate));
            }
            short[] leveled = run(rate, channels, signal, 1024);
            double db = energyDb(leveled, 5 * second, 6 * second, channels);
            require(Math.abs(db + 14) < 0.2, "1 kHz level " + db);
            double previous = energyDb(leveled, 0, second / 10, channels);
            for (int n = 1; n < 50; n++) {
                double current = energyDb(leveled, n * second / 10, (n + 1) * second / 10, channels);
                require(Math.abs(current - previous) <= 0.302, "slew");
                previous = current;
            }

            // A loud transient after quiet commentary must be attenuated even
            // after the normalizer has settled at its +12 dB gain ceiling.
            for (int i = 0; i < signal.length; i++) signal[i] /= 5;
            int burst = 5 * second;
            signal[burst] = Short.MIN_VALUE;
            signal[signal.length - channels] = Short.MAX_VALUE;
            short[] spikes = run(rate, channels, signal, 73);
            require(spikes[burst] < -24576 && spikes[signal.length-channels] > 24576,
                "peak attack or drain muted transient");
            require(Arrays.equals(spikes, run(rate, channels, signal, 1024)), "burst crossed packet boundary");

            // Fs/4 at pi/4 has intersample peaks 3.01 dB above every stored sample.
            for (int i = 0; i < signal.length; i++) signal[i] = (short) (((i / channels) & 2) == 0 ? 28000 : -28000);
            short[] limited = run(rate, channels, signal, 513);
            double reconstructed = energyDb(limited, second / 40, second / 12, 1) + 10 * Math.log10(2);
            require(reconstructed <= -1 && reconstructed > -2, "intersample peak " + reconstructed);
            System.out.printf("%d Hz x%d  1kHz %.3f dB  Fs/4 peak %.3f dB%n", rate, channels, db, reconstructed);
        }
    }
}
