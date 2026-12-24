package sfx

import _ "embed"

// The WAV cues are 48 kHz PCM16 mono, about -25 dBFS peak.

//go:embed ic_tick.wav
var tickWAV []byte

//go:embed ic_confirm.wav
var confirmWAV []byte

//go:embed ic_fold.wav
var foldWAV []byte

func asset(k Kind) []byte {
	switch k {
	case Tick:
		return tickWAV
	case Confirm:
		return confirmWAV
	case Fold:
		return foldWAV
	}
	return nil
}
