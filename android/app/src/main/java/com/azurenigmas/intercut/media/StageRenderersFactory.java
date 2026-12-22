package com.azurenigmas.intercut.media;

import android.content.Context;
import androidx.media3.common.C;
import androidx.media3.common.audio.AudioProcessor;
import androidx.media3.common.audio.BaseAudioProcessor;
import androidx.media3.common.util.UnstableApi;
import androidx.media3.exoplayer.DefaultRenderersFactory;
import androidx.media3.exoplayer.audio.AudioSink;
import androidx.media3.exoplayer.audio.DefaultAudioSink;

import java.nio.ByteBuffer;

/** Uses the custom audio-sink hook from Telegram VideoPlayer.AudioVisualizerRenderersFactory. */
@UnstableApi
public final class StageRenderersFactory extends DefaultRenderersFactory {
    private final MasterProcessor processor = new MasterProcessor();

    public StageRenderersFactory(Context context) {
        super(context);
    }

    /** Arm a sample-exact 30 ms sine fade-in on the next rendered PCM block. */
    public void armFadeIn() {
        processor.armFadeIn();
    }

    /** Arm a sample-exact 30 ms cosine fade-out before switching away or pausing. */
    public void armFadeOut() {
        processor.armFadeOut();
    }

    @Override
    protected AudioSink buildAudioSink(Context context, boolean floats, boolean playbackParameters) {
        return new DefaultAudioSink.Builder(context)
            .setEnableFloatOutput(floats)
            .setEnableAudioOutputPlaybackParameters(playbackParameters)
            .setAudioProcessors(new AudioProcessor[]{processor})
            .build();
    }

    private static final class MasterProcessor extends BaseAudioProcessor {
        private PcmMaster master;
        private volatile int pendingRamp = 0; // 0=none, 1=fadeIn, 2=fadeOut
        private int rampPos = 0;
        private int rampTotal = 1440;
        private int activeRamp = 0;

        void armFadeIn() { pendingRamp = 1; }
        void armFadeOut() { pendingRamp = 2; }

        @Override
        protected AudioFormat onConfigure(AudioFormat input) {
            return input.encoding == C.ENCODING_PCM_16BIT
                && (input.channelCount == 1 || input.channelCount == 2)
                && (input.sampleRate == 44100 || input.sampleRate == 48000)
                ? input : AudioFormat.NOT_SET;
        }

        @Override
        protected void onFlush(AudioProcessor.StreamMetadata metadata) {
            master = isActive() ? new PcmMaster(inputAudioFormat.sampleRate, inputAudioFormat.channelCount) : null;
            if (isActive()) rampTotal = Math.max(1, LiveCrossfader.fadeFrames(inputAudioFormat.sampleRate));
            activeRamp = 0;
            rampPos = 0;
        }

        @Override
        public void queueInput(ByteBuffer input) {
            int bytes = input.remaining();
            ByteBuffer output = replaceOutputBuffer(bytes);
            if (master == null) {
                output.put(input);
                output.flip();
                return;
            }
            int start = output.position();
            master.process(input, output);
            int end = output.position();
            int nextRamp = pendingRamp;
            if (nextRamp != 0) {
                pendingRamp = 0;
                activeRamp = nextRamp;
                rampPos = 0;
            }
            if (activeRamp != 0 && end > start) {
                int ch = Math.max(1, inputAudioFormat.channelCount);
                int frames = (end - start) / (ch * 2);
                double denom = Math.max(1, rampTotal - 1);
                for (int f = 0; f < frames; f++) {
                    double t = Math.min(1.0, (rampPos + f) / denom);
                    double gain = (activeRamp == 1) ? Math.sin(t * Math.PI * 0.5) : Math.cos(t * Math.PI * 0.5);
                    int base = start + f * ch * 2;
                    for (int c = 0; c < ch; c++) {
                        int off = base + c * 2;
                        short s = output.getShort(off);
                        output.putShort(off, (short) Math.round(s * gain));
                    }
                }
                rampPos += frames;
                if (rampPos >= rampTotal && activeRamp == 1) activeRamp = 0;
            }
            output.flip();
        }

        @Override
        protected void onQueueEndOfStream() {
            if (master == null || master.pendingBytes() == 0) return;
            ByteBuffer output = replaceOutputBuffer(master.pendingBytes());
            master.drain(output);
            output.flip();
        }

        @Override
        protected void onReset() {
            master = null;
        }
    }
}
