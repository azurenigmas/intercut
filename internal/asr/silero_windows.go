package asr

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"os"

	"github.com/azurenigmas/intercut/internal/ort"
)

// SileroFrames reads pre-AEC probabilities without the segmentation
// hysteresis. The recurrent state belongs to a single microphone.
type SileroFrames struct {
	session                            *ort.Session
	pcm                                [512]float32
	hidden, cell, nextHidden, nextCell [128]float32
	score                              [1]float32
}

func NewSileroFrames(runtime, modelPath string) (*SileroFrames, error) {
	model, err := os.ReadFile(modelPath)
	if err != nil {
		return nil, err
	}
	// Only the bundled 16 kHz 512-sample model has this h/c signature.
	if fmt.Sprintf("%x", sha256.Sum256(model)) != "9e2449e1087496d8d4caba907f23e0bd3f78d91fa552479bb9c23ac09cbb1fd6" {
		return nil, errors.New("unrecognized Silero frame model")
	}
	v := new(SileroFrames)
	state := []int64{2, 1, 64}
	v.session, err = ort.Open(runtime, model, []ort.Tensor{
		{Name: "x", Data: v.pcm[:], Shape: []int64{1, 512}},
		{Name: "h", Data: v.hidden[:], Shape: state},
		{Name: "c", Data: v.cell[:], Shape: state},
	}, []ort.Tensor{
		{Name: "prob", Data: v.score[:], Shape: []int64{1, 1}},
		{Name: "new_h", Data: v.nextHidden[:], Shape: state},
		{Name: "new_c", Data: v.nextCell[:], Shape: state},
	})
	if err != nil {
		return nil, err
	}
	return v, nil
}

func (v *SileroFrames) Probability(samples []float32) float32 {
	if len(samples) != len(v.pcm) {
		return float32(math.NaN())
	}
	copy(v.pcm[:], samples)
	if !v.session.Run() || !(v.score[0] >= 0 && v.score[0] <= 1) {
		return float32(math.NaN())
	}
	v.hidden, v.cell = v.nextHidden, v.nextCell
	return v.score[0]
}

func (v *SileroFrames) Close() { v.session.Close() }
