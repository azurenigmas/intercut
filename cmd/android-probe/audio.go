package main

import (
	"encoding/binary"
	"errors"
	"hash/maphash"
	"io"
	"math"

	"github.com/azurenigmas/intercut/internal/align"
)

const audioRate = 16000

type audioHeader struct {
	Epoch, NowUs, RefStartUs, SigStartUs int64
	RefCount, SigCount                   int32
}

type audioResult struct {
	State                int32
	OffsetUs, ResidualUs int64
	ScorePPM             int32
}

type audioPair struct {
	tracker          *align.StreamTracker
	seed             maphash.Seed
	lastWall         int64
	seen             bool
	refEnd, sigEnd   int64
	refHash, sigHash uint64
}

func newAudioPair() audioPair {
	// Same acquisition and heartbeat policy as internal/live.newLiveTracker.
	cfg := align.DefaultTrackerConfig()
	cfg.AcquireMaxGapSec = 18
	cfg.DegradeTimeoutSec = 20
	cfg.LockToleranceMs = 80
	return audioPair{tracker: align.NewStreamTracker("candidate", cfg), seed: maphash.MakeSeed(), lastWall: math.MinInt64}
}

func sampleUs(samples int) int64 {
	return int64(samples) * 1_000_000 / audioRate
}

// Search both directions, anchoring a short window at the recent edge,
// as in live.searchAdmittedAudio. Arbitrary source PTS origins are added
// after matching; the 15 s search radius applies to audio, not to the PTS.
func matchPair(ref, sig []float64, deltaMs, prediction float64, locked bool) (align.AudioLagObservation, float64) {
	const recent = 3 * audioRate
	if locked {
		lag := int(math.Round((prediction - deltaMs) * audioRate / 1000))
		// End both blocks at the latest common point in predicted time.
		if lag > -len(ref) && lag < len(sig) {
			re := min(len(ref), len(sig)-lag)
			se := re + lag
			n := min(re, se, recent)
			obs, score := align.MatchLiveAudio(ref[re-n:re], sig[se-n:se], audioRate)
			if obs.Valid && math.Abs(obs.OffsetMs) <= 180 {
				obs.OffsetMs += deltaMs + float64(lag)*1000/audioRate
				return obs, score
			}
		}
	}
	var best align.AudioLagObservation
	var score float64
	for _, start := range [][2]int{{0, max(0, len(sig)-recent)}, {max(0, len(ref)-recent), 0}} {
		r, s := start[0], start[1]
		obs, confidence := align.MatchLiveAudio(ref[r:], sig[s:], audioRate)
		if obs.Valid && confidence > score {
			obs.OffsetMs += deltaMs + float64(s-r)*1000/audioRate
			best, score = obs, confidence
		}
		if len(ref) <= recent && len(sig) <= recent {
			break
		}
	}
	return best, score
}

func (p *audioPair) sample(h audioHeader, pcm []byte, samples []float64) audioResult {
	if h.NowUs < p.lastWall {
		return audioResult{}
	}
	wall := float64(h.NowUs) / 1e6
	st := p.tracker.Tick(wall)
	refN, sigN := int(h.RefCount), int(h.SigCount)
	refEnd, sigEnd := h.RefStartUs+sampleUs(refN), h.SigStartUs+sampleUs(sigN)
	var score float64
	// Do not confirm a lock with a repeated heartbeat, a growing buffer
	// containing the same evidence, or frozen PCM with advancing timestamps.
	spacing := int64(1_500_000)
	if st.State == align.StateLocked {
		spacing = 750_000
	}
	if h.NowUs > p.lastWall && min(refN, sigN) >= 2*audioRate &&
		(!p.seen || (refEnd >= p.refEnd+spacing && sigEnd >= p.sigEnd+spacing)) {
		for i := range samples {
			samples[i] = float64(int16(binary.LittleEndian.Uint16(pcm[2*i:]))) / 32768
		}
		delta := float64(h.SigStartUs-h.RefStartUs) / 1000
		obs, confidence := matchPair(samples[:refN], samples[refN:], delta, p.tracker.PredictOffsetMs(wall), st.State == align.StateLocked)
		if obs.Valid {
			lag := int(math.Round((obs.OffsetMs - delta) * audioRate / 1000))
			re := min(refN, sigN-lag)
			se := re + lag
			// Evidence timestamps must advance on the MATCHED portions of
			// both lanes, not just on unrelated bytes arriving at the edge.
			rEnd, sEnd := h.RefStartUs+sampleUs(re), h.SigStartUs+sampleUs(se)
			rh := maphash.Bytes(p.seed, pcm[2*(re-audioRate):2*re])
			sh := maphash.Bytes(p.seed, pcm[2*(refN+se-audioRate):2*(refN+se)])
			if !p.seen || (rEnd >= p.refEnd+spacing && sEnd >= p.sigEnd+spacing && rh != p.refHash && sh != p.sigHash) {
				p.seen, p.refEnd, p.sigEnd, p.refHash, p.sigHash = true, rEnd, sEnd, rh, sh
				st = p.tracker.ObserveAudio(wall, obs)
				score = confidence
			}
		}
	}
	p.lastWall = h.NowUs
	out := audioResult{
		OffsetUs:   int64(math.Round(p.tracker.PredictOffsetMs(wall) * 1000)),
		ResidualUs: int64(math.Round(math.Abs(st.LastResidualMs) * 1000)),
		ScorePPM:   int32(math.Round(min(1, score) * 1e6)),
	}
	switch st.State {
	case align.StateLocked:
		out.State = 1
		if out.ResidualUs > 1_000_000/30 {
			out.State = 2
		}
	case align.StateDegraded, align.StateReacquiring:
		out.State = 2
	}
	return out
}

func runAudio(r io.Reader, w io.Writer) error {
	var epoch int64
	var pair audioPair
	var pcm []byte
	var samples []float64
	for {
		var h audioHeader
		if err := binary.Read(r, binary.BigEndian, &h); err != nil {
			return err
		}
		if min(h.RefCount, h.SigCount) < 0 || max(h.RefCount, h.SigCount) > 16*audioRate ||
			min(h.RefStartUs, h.SigStartUs) < -1<<52 || max(h.RefStartUs, h.SigStartUs) > 1<<52 {
			return errors.New("invalid audio window")
		}
		n := int(h.RefCount + h.SigCount)
		if cap(samples) < n {
			pcm = make([]byte, 2*n)
			samples = make([]float64, n)
		}
		if _, err := io.ReadFull(r, pcm[:2*n]); err != nil {
			if err == io.EOF {
				return io.ErrUnexpectedEOF
			}
			return err
		}
		if pair.tracker == nil || h.Epoch != epoch {
			pair, epoch = newAudioPair(), h.Epoch
		}
		if err := binary.Write(w, binary.BigEndian, pair.sample(h, pcm[:2*n], samples[:n])); err != nil {
			return err
		}
	}
}
