//go:build !windows

package asr

import "errors"

func NewLiveVAD(path string, cfg SidecarConfig) (SpeechDetector, error) {
	return nil, errors.New("the Silero sidecar requires Windows")
}

type FrameVAD struct{}

func NewFrameVAD(path string) (*FrameVAD, error)          { return nil, errors.New("TEN VAD requires Windows") }
func (v *FrameVAD) Probability(samples []float32) float32 { return 1 }
func (v *FrameVAD) Close()                                {}

type SileroFrames struct{}

func NewSileroFrames(runtime, modelPath string) (*SileroFrames, error) {
	return nil, errors.New("Silero frame scoring requires Windows")
}
func (v *SileroFrames) Probability(samples []float32) float32 { return 1 }
func (v *SileroFrames) Close()                                {}
