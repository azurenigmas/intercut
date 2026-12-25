package director

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// MPCOptions configures the Utterance-DAG Viterbi DP + Rolling MPC director.
type MPCOptions struct {
	Options
	CommitHorizonMs  int64   // Committed prefix per MPC solve (default 8000ms, clamped to LookaheadMs/2)
	SwitchPenalty    float64 // Base penalty for switching casters to avoid ping-ponging (default 1.35)
	DeadAirPerSec    float64 // Penalty per second of unvoiced bridge gap (default 0.95)
	RedundancyWeight float64 // Penalty multiplier for semantically repeating the previous caster (default 4.8)
	GameResonance    float64 // Objective E_game(t) * excitement modulation weight (default 0.65)
	EnableJLCut      bool    // Enable safe J-Cut audio lead-in on verified quiet seams (default true)
	JCutLeadMs       int64   // Target J-Cut audio lead-in duration (default 200ms)
	// Internal ablation switches used by tests; production defaults keep bonuses on.
	DisableTacticalBonus bool
	DisableReversalBonus bool
}

// DefaultMPCOptions returns KPL-tuned MPC parameters preserving zero speech interruption.
func DefaultMPCOptions() MPCOptions {
	return MPCOptions{
		Options:          DefaultOptions(),
		CommitHorizonMs:  8_000,
		SwitchPenalty:    1.35,
		DeadAirPerSec:    0.95,
		RedundancyWeight: 4.8,
		GameResonance:    0.65,
		EnableJLCut:      true,
		JCutLeadMs:       200,
	}
}

func (o MPCOptions) withDefaults() MPCOptions {
	def := DefaultMPCOptions()
	o.Options = o.Options.withDefaults()
	if o.CommitHorizonMs <= 0 {
		o.CommitHorizonMs = def.CommitHorizonMs
	}
	if o.CommitHorizonMs > o.LookaheadMs/2 && o.LookaheadMs >= 4000 {
		o.CommitHorizonMs = o.LookaheadMs / 2
	}
	if o.SwitchPenalty <= 0 {
		o.SwitchPenalty = def.SwitchPenalty
	}
	if o.DeadAirPerSec <= 0 {
		o.DeadAirPerSec = def.DeadAirPerSec
	}
	if o.RedundancyWeight <= 0 {
		o.RedundancyWeight = def.RedundancyWeight
	}
	if o.GameResonance <= 0 {
		o.GameResonance = def.GameResonance
	}
	if o.JCutLeadMs <= 0 {
		o.JCutLeadMs = def.JCutLeadMs
	}
	return o
}

// MPCStats records solver diagnostics for auditing DP speed, redundancy suppression, and J-Cuts.
type MPCStats struct {
	SolveCalls          int     `json:"solve_calls"`
	TotalSolveMs        float64 `json:"total_solve_ms"`
	AvgSolveMs          float64 `json:"avg_solve_ms"`
	RedundancyPenalties int     `json:"redundancy_penalties"`
	JCutCount           int     `json:"j_cut_count"`
	ContrastRelays      int     `json:"contrast_relays"`
	ComplementaryRelays int     `json:"complementary_relays"`
	BoomerangPayoffs    int     `json:"boomerang_payoffs"`
}

// MPCScheduler implements global Utterance-DAG Viterbi DP with rolling-horizon MPC execution,
// objective game-energy modulation, semantic novelty penalties, and safe J-Cut assignment.
type MPCScheduler struct {
	Opts              MPCOptions
	MatchZeroByCaster map[string]int64
	GameEnergy        GameEnergyCurve
	LastStats         MPCStats
	// EvidenceProvider supplies independent support for offline reversal candidates. When
	// nil, a conservative offline evidence builder is used (OfficialValid=false).
	EvidenceProvider func(anchor Segment) Evidence
}

// NewMPCScheduler constructs a rolling-horizon MPC scheduler.
func NewMPCScheduler(opts MPCOptions, matchZero map[string]int64, gameEnergy GameEnergyCurve) *MPCScheduler {
	cp := make(map[string]int64, len(matchZero))
	for k, v := range matchZero {
		cp[k] = v
	}
	return &MPCScheduler{
		Opts:              opts.withDefaults(),
		MatchZeroByCaster: cp,
		GameEnergy:        gameEnergy,
	}
}

type atomicUtterance struct {
	casterID        string
	startMs         int64
	endMs           int64
	sourceStart     int64
	sourceEnd       int64
	prevUsableEndMs int64
	nextUsableStart int64 // 0 if none
	cleanStart      bool
	cleanEnd        bool
	energy          float64
	rmsDB           float64
	peakDB          float64
	text            string
}

type turnNode struct {
	casterID        string
	speechStartMs   int64
	speechEndMs     int64
	cutInMs         int64
	cutOutMs        int64
	prevUsableEndMs int64
	cleanEnd        bool
	energy          float64
	text            string
	isOfficial      bool
	reason          string
	firstSentence   Segment
	lastSentence    Segment
	atoms           []atomicUtterance // immutable view of this turn's source atoms
}

// Schedule generates a continuous, non-overlapping EDL Plan across [windowStartMs, windowEndMs]
// by solving an Utterance-DAG Viterbi DP over each rolling LookaheadMs horizon.
func (s *MPCScheduler) Schedule(profiles []CasterProfile, segments []Segment, windowStartMs, windowEndMs int64) (Plan, error) {
	return s.schedule(profiles, segments, windowStartMs, windowEndMs, nil)
}

// LiveHistory seeds the rolling solve with committed exposure in the
// scheduler's current time coordinates. All prior cuts end before WindowStart.
type LiveHistory struct {
	CurrentCaster string
	ConsecutiveMs int64
	Committed     []Cut
}

func (s *MPCScheduler) ScheduleLive(profiles []CasterProfile, segments []Segment, windowStartMs, windowEndMs int64, history LiveHistory) (Plan, error) {
	return s.schedule(profiles, segments, windowStartMs, windowEndMs, &history)
}

func (s *MPCScheduler) schedule(profiles []CasterProfile, segments []Segment, windowStartMs, windowEndMs int64, history *LiveHistory) (Plan, error) {
	if windowEndMs <= windowStartMs {
		return Plan{}, fmt.Errorf("director: invalid window [%d, %d]", windowStartMs, windowEndMs)
	}
	opts := s.Opts.withDefaults()
	s.LastStats = MPCStats{}

	pool := newCasterPool(profiles)
	if pool.pinned != nil || len(pool.active) == 0 {
		return pool.fixedPlan(s.MatchZeroByCaster, windowStartMs, windowEndMs)
	}
	active, byID, officialID := pool.active, pool.byID, pool.officialID
	targetShare := pool.targetShare

	// Semantic bonuses and final EDL statistics are offline-only. Live ScheduleLive keeps
	// producing the original EDL prior and applies relation/reversal scoring in relayPath.
	enableBonuses := history == nil
	var evidenceFor func(Segment) Evidence
	if enableBonuses {
		rawEvidence := s.EvidenceProvider
		if rawEvidence == nil {
			rawEvidence = func(anchor Segment) Evidence {
				return BuildOfflineEvidence(anchor, OfflineEvidenceOptions{
					OfficialID: officialID, OfficialValid: false, Curve: s.GameEnergy, Segments: segments,
				})
			}
		}
		cache := make(map[string]Evidence)
		evidenceFor = func(anchor Segment) Evidence {
			key := SentenceKey(anchor)
			if ev, ok := cache[key]; ok {
				return ev
			}
			ev := rawEvidence(anchor)
			cache[key] = ev
			return ev
		}
	}

	hasBoundaryMeta := false
	for _, seg := range segments {
		if seg.CleanStart || seg.CleanEnd {
			hasBoundaryMeta = true
			break
		}
	}

	segsByCaster := make(map[string][]Segment, len(active))
	allSegsByCaster := make(map[string][]Segment, len(active)+1)
	for _, seg := range segments {
		if seg.EndMs <= windowStartMs || seg.StartMs >= windowEndMs {
			continue
		}
		if !hasBoundaryMeta && history == nil {
			seg.CleanStart = true
			seg.CleanEnd = true
		}
		if seg.CasterID == officialID {
			allSegsByCaster[officialID] = append(allSegsByCaster[officialID], seg)
			continue
		}
		if _, ok := byID[seg.CasterID]; !ok {
			continue
		}
		segsByCaster[seg.CasterID] = append(segsByCaster[seg.CasterID], seg)
		allSegsByCaster[seg.CasterID] = append(allSegsByCaster[seg.CasterID], seg)
	}
	for id := range segsByCaster {
		sort.Slice(segsByCaster[id], func(i, j int) bool {
			return segsByCaster[id][i].StartMs < segsByCaster[id][j].StartMs
		})
	}
	for id := range allSegsByCaster {
		sort.Slice(allSegsByCaster[id], func(i, j int) bool {
			return allSegsByCaster[id][i].StartMs < allSegsByCaster[id][j].StartMs
		})
	}

	defaultFallback := pool.fallback

	// Pre-build all clean candidate turn nodes across [windowStartMs, windowEndMs].
	allNodes := buildAllTurnNodes(segsByCaster, allSegsByCaster, windowStartMs, windowEndMs, opts.Options)

	var (
		cuts              []Cut
		cursor            = windowStartMs
		prevCaster        = ""
		prevSpeechEndMs   = windowStartMs
		consecutivePrevMs = int64(0)
		prevText          = ""
		prevSentence      Segment
		prefixSentences   []Segment
		totalSolveNs      int64
		semanticCaches    = newSemanticSolveCaches()
	)

	var committed []Cut
	if history != nil {
		if _, ok := byID[history.CurrentCaster]; ok || history.CurrentCaster == officialID {
			prevCaster = history.CurrentCaster
			consecutivePrevMs = history.ConsecutiveMs
		}
		committed = history.Committed
	}
	for cursor < windowEndMs {
		horizonEnd := minInt64(windowEndMs, cursor+opts.LookaheadMs)
		exposure := cuts
		if len(committed) > 0 {
			exposure = append(append(make([]Cut, 0, len(committed)+len(cuts)), committed...), cuts...)
		}
		fairness := computeFairnessFactors(exposure, active, targetShare, cursor, opts.FairnessWinMs)
		if enableBonuses && len(prefixSentences) > 0 {
			cutoff := cursor - ReversalMaxGapMs - opts.TailGraceMs - 2000
			keep := 0
			for keep < len(prefixSentences) && prefixSentences[keep].EndMs < cutoff {
				keep++
			}
			if keep > 0 {
				prefixSentences = append(prefixSentences[:0], prefixSentences[keep:]...)
			}
		}

		t0 := time.Now()
		path, redCount := s.solveHorizonDP(
			allNodes,
			active,
			byID,
			segsByCaster,
			allSegsByCaster,
			fairness,
			cursor,
			prevSpeechEndMs,
			horizonEnd,
			windowStartMs,
			windowEndMs,
			prevCaster,
			consecutivePrevMs,
			prevText,
			prevSentence,
			prefixSentences,
			officialID,
			opts,
			evidenceFor,
			enableBonuses,
			semanticCaches,
		)
		totalSolveNs += time.Since(t0).Nanoseconds()
		s.LastStats.SolveCalls++
		s.LastStats.RedundancyPenalties += redCount

		if len(path) == 0 {
			// No clean closed turn node reachable inside this horizon -> advance cleanly by at most
			// CommitHorizonMs (or up to next clean onset) using a bridge caster with clean boundaries.
			nextOnset := findNextCleanOnset(segsByCaster, cursor, windowEndMs)
			cutEnd := minInt64(horizonEnd, cursor+opts.CommitHorizonMs)
			if nextOnset > cursor && nextOnset < cutEnd {
				proposed := nextOnset - opts.LeadGraceMs
				if proposed > cursor {
					cutEnd = proposed
				} else {
					cutEnd = nextOnset
				}
			}
			if cutEnd <= cursor {
				cutEnd = minInt64(windowEndMs, cursor+1000)
			}
			holdCaster, reason, _ := pickCleanBridgeCaster(
				cursor, cutEnd, windowStartMs, windowEndMs, prevCaster, "", 0, 0,
				active, allSegsByCaster, officialID, defaultFallback, opts.ColdSpotMs,
			)
			cuts = appendCut(cuts, holdCaster, cursor, cutEnd, s.MatchZeroByCaster[holdCaster], 0.5, reason)
			if holdCaster == prevCaster {
				consecutivePrevMs += cutEnd - cursor
			} else {
				prevCaster = holdCaster
				consecutivePrevMs = cutEnd - cursor
				prevText = ""
				prevSentence = Segment{}
			}
			prevSpeechEndMs = cutEnd
			cursor = cutEnd
			continue
		}

		// Commit MPC prefix: always commit at least the first chosen node; commit additional
		// nodes whose end falls within cursor + CommitHorizonMs.
		commitLimit := minInt64(windowEndMs, cursor+opts.CommitHorizonMs)
		committed := 0
		for _, node := range path {
			if committed > 0 && node.cutOutMs > commitLimit {
				break
			}

			// Strict zero-opening-clip & fade-clearance invariant:
			// If the previous cut's trailing TailGraceMs pushed cursor too close to node.speechStartMs
			// (within seamFadeMarginMs), trim that silent tail back so the rendered 30ms crossfade
			// + 30fps quantization never touches either outgoing speech end or incoming speech start.
			const seamClearanceMs = int64(45)
			if !node.isOfficial && cursor > node.speechStartMs-seamClearanceMs {
				targetSeam := maxInt64(prevSpeechEndMs+seamClearanceMs, node.speechStartMs-seamClearanceMs)
				if targetSeam > node.speechStartMs-seamClearanceMs {
					targetSeam = node.speechStartMs - seamClearanceMs
				}
				if len(cuts) > 0 && targetSeam <= node.speechStartMs-seamClearanceMs && targetSeam >= prevSpeechEndMs+seamClearanceMs &&
					targetSeam > cuts[len(cuts)-1].TimelineIn+200 &&
					(prevCaster == "" || prevCaster == officialID || !casterAudibleIn(allSegsByCaster[prevCaster], targetSeam-seamClearanceMs, cursor+seamClearanceMs)) {
					trim := cursor - targetSeam
					cuts[len(cuts)-1].TimelineOut -= trim
					cuts[len(cuts)-1].SourceOut -= trim
					consecutivePrevMs -= trim
					if consecutivePrevMs < 0 {
						consecutivePrevMs = 0
					}
					cursor = targetSeam
				} else if cursor > node.speechStartMs-seamClearanceMs {
					// Cannot enter node without touching its opening fade window -> stop prefix commit here.
					break
				}
			}

			// Compute safe entry seam in [cursor, node.speechStartMs-seamClearanceMs] (never cut into
			// node's prior audible segment or let rendered 30ms fade graze node's opening syllable).
			inMs := node.cutInMs
			if inMs < cursor {
				inMs = cursor
			}
			if prevCaster != "" && node.casterID != prevCaster && node.prevUsableEndMs+seamClearanceMs > inMs {
				inMs = minInt64(node.speechStartMs-seamClearanceMs, node.prevUsableEndMs+seamClearanceMs)
				if inMs < cursor {
					inMs = cursor
				}
			}
			if !node.isOfficial && inMs > node.speechStartMs-seamClearanceMs {
				break
			}

			if inMs > cursor {
				bridgeCaster, bridgeReason, pullToNext := pickCleanBridgeCaster(
					cursor, inMs, windowStartMs, windowEndMs, prevCaster, node.casterID, node.speechStartMs, node.cutOutMs,
					active, allSegsByCaster, officialID, defaultFallback, opts.ColdSpotMs,
				)
				if pullToNext {
					inMs = cursor
				} else {
					cuts = appendCut(cuts, bridgeCaster, cursor, inMs, s.MatchZeroByCaster[bridgeCaster], 0.6, bridgeReason)
					if bridgeCaster == prevCaster {
						consecutivePrevMs += inMs - cursor
					} else {
						prevCaster = bridgeCaster
						consecutivePrevMs = inMs - cursor
						prevText = ""
						prevSentence = Segment{}
					}
					prevSpeechEndMs = inMs
					cursor = inMs
				}
			}

			outMs := minInt64(windowEndMs, node.cutOutMs)
			// Strict rolling-horizon causality & HardMaxTurnMs guard:
			// Never commit an unclosed utterance (!cleanEnd) or a turn extending past the visible
			// lookahead horizon (horizonEnd) in one shot; bound by commitLimit / HardMaxTurnMs so
			// e.g. a 12s MPC cannot commit a 50s unclosed monologue at t=0.
			if !node.isOfficial {
				maxAllowedOut := outMs
				if !node.cleanEnd || outMs > horizonEnd+opts.TailGraceMs {
					maxAllowedOut = minInt64(maxAllowedOut, commitLimit)
				}
				if outMs-cursor > opts.HardMaxTurnMs {
					maxAllowedOut = minInt64(maxAllowedOut, cursor+opts.HardMaxTurnMs)
				}
				if maxAllowedOut < outMs {
					outMs = maxAllowedOut
				}
			}
			if outMs <= cursor {
				continue
			}

			score := s.scoreNodeValue(node, byID[node.casterID], fairness[node.casterID], opts)
			reason := node.reason
			if reason == "" {
				reason = "mpc-dp"
			}
			if !node.isOfficial && s.GameEnergy.ValueAt(node.speechStartMs, node.speechEndMs) >= 0.55 && node.energy >= 1.35 {
				reason = "mpc-climax"
			} else if !node.isOfficial && fairness[node.casterID] >= 1.25 {
				reason = "mpc-fairness"
			}

			cuts = appendCut(cuts, node.casterID, cursor, outMs, s.MatchZeroByCaster[node.casterID], round2(score), reason)
			if node.casterID == prevCaster {
				consecutivePrevMs += outMs - cursor
			} else {
				prevCaster = node.casterID
				consecutivePrevMs = outMs - cursor
			}
			prevText = node.text
			prevSentence = Segment{}
			if enableBonuses && !node.isOfficial && node.casterID != officialID {
				// The committed cut can be shorter than the proposed node.
				// Only whole sentences inside its actual interval are history.
				for _, atom := range node.atoms {
					if atom.startMs < cursor || atom.endMs > outMs || atom.endMs <= atom.startMs || !atom.cleanStart || !atom.cleanEnd {
						continue
					}
					prevSentence = atom.segment()
					prefixSentences = append(prefixSentences, prevSentence)
				}
			}
			if node.isOfficial {
				prevSpeechEndMs = outMs
			} else {
				prevSpeechEndMs = minInt64(outMs, node.speechEndMs)
			}
			cursor = outMs
			committed++
		}

		// Guarantee forward progress even on degenerate edge data.
		if committed == 0 {
			nextOnset := findNextCleanOnset(segsByCaster, cursor, windowEndMs)
			nextT := minInt64(windowEndMs, cursor+1000)
			if nextOnset > cursor {
				cand := nextOnset - opts.LeadGraceMs
				if cand > cursor && cand < nextT {
					nextT = cand
				}
			}
			fb := defaultFallback
			if officialID != "" {
				fb = officialID
			}
			cuts = appendCut(cuts, fb, cursor, nextT, s.MatchZeroByCaster[fb], 0.5, "clean-bridge")
			prevSpeechEndMs = nextT
			cursor = nextT
		}
	}

	coalesced := coalesceCuts(cuts)
	if opts.EnableJLCut {
		s.LastStats.JCutCount = assignSafeJLCuts(coalesced, allSegsByCaster, officialID, opts.JCutLeadMs)
	}
	s.LastStats.TotalSolveMs = round2(float64(totalSolveNs) / 1e6)
	if s.LastStats.SolveCalls > 0 {
		s.LastStats.AvgSolveMs = round2(s.LastStats.TotalSolveMs / float64(s.LastStats.SolveCalls))
	}

	plan := Plan{
		WindowStartMs: windowStartMs,
		WindowEndMs:   windowEndMs,
		Cuts:          coalesced,
	}
	if enableBonuses {
		_, relayStats := AnalyzeFinalEDL(plan, segments, officialID, evidenceFor)
		s.LastStats.ContrastRelays = relayStats.ContrastRelays
		s.LastStats.ComplementaryRelays = relayStats.ComplementaryRelays
		s.LastStats.BoomerangPayoffs = relayStats.BoomerangPayoffs
	}
	return plan, nil
}

func buildAllTurnNodes(segsByCaster, allSegsByCaster map[string][]Segment, winStart, winEnd int64, opts Options) []turnNode {
	var nodes []turnNode
	const seamGuardMs = int64(55) // covers 30fps frame quantization (+/-17ms) + 30ms crossfade (+/-15ms) + margin

	for casterID, list := range segsByCaster {
		atoms := groupAtomicUtterances(casterID, list, opts.HardMaxTurnMs)
		allCasterSegs := allSegsByCaster[casterID]
		for i := 0; i < len(atoms); i++ {
			if !atoms[i].cleanStart {
				continue
			}
			// Find latest audible segment (usable, ad, or official-only) ending before atom i starts.
			prevAudibleEnd := atoms[i].prevUsableEndMs
			for _, s := range allCasterSegs {
				if s.StartMs >= atoms[i].startMs {
					break
				}
				if s.EndMs > prevAudibleEnd && s.EndMs <= atoms[i].startMs {
					prevAudibleEnd = s.EndMs
				}
			}

			// Generate 1-, 2-, and 3-atom turn candidates starting at atom i.
			var sb strings.Builder
			maxEnergy := 0.0
			firstSentence := atoms[i].segment()
			for k := 0; k < 3 && i+k < len(atoms); k++ {
				a := atoms[i+k]
				if k > 0 {
					gap := a.startMs - atoms[i+k-1].endMs
					if gap > 1400 {
						break
					}
					sb.WriteString(" ")
				}
				sb.WriteString(a.text)
				if a.energy > maxEnergy {
					maxEnergy = a.energy
				}

				speechStart := atoms[i].startMs
				speechEnd := a.endMs
				dur := speechEnd - speechStart
				if dur > opts.HardMaxTurnMs {
					break
				}
				// Require a confirmed sentence end (CleanEnd=true) before admitting a candidate turn
				// into DP so ongoing/unclosed utterances are never partially played and chopped mid-thought.
				if !a.cleanEnd {
					continue
				}
				// Enforce substantive turn duration (no 1-second flickering).
				substantive := dur >= 2400 || (maxEnergy >= 1.45 && dur >= 1400)
				if !substantive {
					continue
				}

				// Find earliest next audible segment (usable, ad, or official-only) starting after speechEnd.
				nextAudibleStart := a.nextUsableStart
				for _, s := range allCasterSegs {
					if s.StartMs > speechEnd {
						if nextAudibleStart == 0 || s.StartMs < nextAudibleStart {
							nextAudibleStart = s.StartMs
						}
						break
					}
				}

				cutIn := maxInt64(winStart, speechStart-opts.LeadGraceMs)
				if prevAudibleEnd > 0 {
					minSafeIn := prevAudibleEnd + seamGuardMs
					if minSafeIn > cutIn {
						cutIn = minSafeIn
					}
				}
				// If previous audible speech ends too close to speechStart to leave clean fade clearance,
				// skip this candidate cut-in unless it aligns with winStart.
				if cutIn > winStart && cutIn > speechStart-seamGuardMs {
					continue
				}

				cutOut := minInt64(winEnd, speechEnd+opts.TailGraceMs)
				if nextAudibleStart > speechEnd {
					maxSafeOut := nextAudibleStart - seamGuardMs
					if maxSafeOut < cutOut {
						cutOut = maxSafeOut
					}
				}
				// If next audible speech starts too close to speechEnd to leave clean fade clearance,
				// do not cut out here (let k+1 chain it instead).
				if cutOut < winEnd && cutOut < speechEnd+seamGuardMs {
					continue
				}
				if cutOut <= cutIn || cutOut <= winStart || cutIn >= winEnd {
					continue
				}

				nodes = append(nodes, turnNode{
					casterID:        casterID,
					speechStartMs:   speechStart,
					speechEndMs:     speechEnd,
					cutInMs:         cutIn,
					cutOutMs:        cutOut,
					prevUsableEndMs: prevAudibleEnd,
					cleanEnd:        a.cleanEnd,
					energy:          maxEnergy,
					text:            sb.String(),
					firstSentence:   firstSentence,
					lastSentence:    a.segment(),
					atoms:           atoms[i : i+k+1],
				})

				// Once a chained turn already exceeds MaxTurnMs, stop extending further.
				if cutOut-cutIn >= opts.MaxTurnMs {
					break
				}
			}
		}
	}

	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].cutInMs != nodes[j].cutInMs {
			return nodes[i].cutInMs < nodes[j].cutInMs
		}
		if nodes[i].cutOutMs != nodes[j].cutOutMs {
			return nodes[i].cutOutMs < nodes[j].cutOutMs
		}
		return nodes[i].casterID < nodes[j].casterID
	})
	return nodes
}

func groupAtomicUtterances(casterID string, list []Segment, hardMaxMs int64) []atomicUtterance {
	var usable []Segment
	for _, seg := range list {
		if seg.IsUsable() {
			usable = append(usable, seg)
		}
	}
	if len(usable) == 0 {
		return nil
	}

	var atoms []atomicUtterance
	for i := 0; i < len(usable); {
		first := usable[i]
		prevEnd := int64(0)
		if i > 0 {
			prevEnd = usable[i-1].EndMs
		}
		var sb strings.Builder
		sb.WriteString(first.Text)
		endMs := first.EndMs
		cleanEnd := first.CleanEnd
		maxE := first.EnergyScore
		rmsDB, peakDB := first.RMSdB, first.PeakdB
		sourceEnd := first.SourceEnd
		j := i
		for !cleanEnd && j+1 < len(usable) {
			nxt := usable[j+1]
			if nxt.StartMs-endMs >= 300 || nxt.EndMs-first.StartMs > hardMaxMs {
				break
			}
			j++
			endMs = nxt.EndMs
			cleanEnd = nxt.CleanEnd
			if nxt.EnergyScore > maxE {
				maxE = nxt.EnergyScore
			}
			if nxt.RMSdB > rmsDB {
				rmsDB = nxt.RMSdB
			}
			if nxt.PeakdB > peakDB {
				peakDB = nxt.PeakdB
			}
			sourceEnd = nxt.SourceEnd
			sb.WriteString(nxt.Text)
		}
		nextStart := int64(0)
		if j+1 < len(usable) {
			nextStart = usable[j+1].StartMs
		}
		atoms = append(atoms, atomicUtterance{
			casterID:        casterID,
			startMs:         first.StartMs,
			endMs:           endMs,
			sourceStart:     first.SourceStart,
			sourceEnd:       sourceEnd,
			prevUsableEndMs: prevEnd,
			nextUsableStart: nextStart,
			cleanStart:      first.CleanStart,
			cleanEnd:        cleanEnd,
			energy:          maxE,
			rmsDB:           rmsDB,
			peakDB:          peakDB,
			text:            sb.String(),
		})
		i = j + 1
	}
	return atoms
}

func (a atomicUtterance) segment() Segment {
	return Segment{
		CasterID:    a.casterID,
		StartMs:     a.startMs,
		EndMs:       a.endMs,
		SourceStart: a.sourceStart,
		SourceEnd:   a.sourceEnd,
		Text:        a.text,
		RMSdB:       a.rmsDB,
		PeakdB:      a.peakDB,
		EnergyScore: a.energy,
		CleanStart:  a.cleanStart,
		CleanEnd:    a.cleanEnd,
	}
}

func consecBucket(consecMs int64, opts Options) int {
	if consecMs < opts.MinTurnMs {
		return 0
	}
	if consecMs <= opts.MaxTurnMs {
		return 1
	}
	return 2
}

// solveHorizonDP runs a fast 3-bucket (consec regime) DAG dynamic programming heuristic
// across [cursor, horizonEnd]. Nodes whose utterances have not closed inside the visible
// lookahead horizon (cutOutMs > horizonEnd+TailGraceMs or !cleanEnd) are excluded from full-turn
// selection so rolling MPC obeys strict horizon causality.
type semanticSegKey struct {
	casterID                           string
	text                               string
	cleanStart, cleanEnd, ad, official bool
}

type semanticPairKey struct{ prev, next semanticSegKey }

type semanticSolveCaches struct {
	relation     map[semanticPairKey]TacticalRelation
	lexical      map[semanticPairKey]bool
	reversal     map[[2]string]float64
	tactical     map[string]*tacticalSegmentInfo
	redundancy   map[[2]string]float64
	redundancyIn map[string]*textStats
}

func newSemanticSolveCaches() *semanticSolveCaches {
	return &semanticSolveCaches{
		relation:     make(map[semanticPairKey]TacticalRelation),
		lexical:      make(map[semanticPairKey]bool),
		reversal:     make(map[[2]string]float64),
		tactical:     make(map[string]*tacticalSegmentInfo),
		redundancy:   make(map[[2]string]float64),
		redundancyIn: make(map[string]*textStats),
	}
}

func (s *MPCScheduler) solveHorizonDP(
	allNodes []turnNode,
	active []CasterProfile,
	byID map[string]CasterProfile,
	segsByCaster map[string][]Segment,
	allSegsByCaster map[string][]Segment,
	fairness map[string]float64,
	cursor, prevSpeechEndMs, horizonEnd, windowStart, windowEnd int64,
	prevCaster string,
	consecutivePrevMs int64,
	prevText string,
	prevSentence Segment,
	prefixSentences []Segment,
	officialID string,
	opts MPCOptions,
	evidenceFor func(Segment) Evidence,
	enableBonuses bool,
	caches *semanticSolveCaches,
) ([]turnNode, int) {
	// Filter nodes whose speech starts with full fade clearance after prevSpeechEndMs AND whose
	// turn has a confirmed sentence end (cleanEnd=true) closing within the visible horizon.
	const seamClearanceMs = int64(45)
	minStartAllowed := maxInt64(prevSpeechEndMs+2*seamClearanceMs, cursor-opts.TailGraceMs+seamClearanceMs)
	if prevCaster == "" || prevSpeechEndMs >= cursor {
		minStartAllowed = cursor
	}
	var hNodes []turnNode
	for _, n := range allNodes {
		if n.cutInMs >= horizonEnd {
			break
		}
		if n.speechStartMs < minStartAllowed {
			continue
		}
		if n.cutOutMs <= cursor+400 {
			continue
		}
		if !n.isOfficial {
			// Strict unclosed-utterance & rolling-horizon causality guard:
			// never admit an unclosed utterance (!cleanEnd) or one ending past the visible horizon.
			if !n.cleanEnd {
				continue
			}
			if horizonEnd < windowEnd && n.cutOutMs > horizonEnd+opts.TailGraceMs {
				continue
			}
			if n.cutOutMs-n.cutInMs > opts.HardMaxTurnMs {
				continue
			}
		}
		hNodes = append(hNodes, n)
	}
	if len(hNodes) == 0 {
		return nil, 0
	}

	// Inject sparse official-fallback nodes across long dead-air gaps only when the official
	// broadcast has clean non-mid-sentence boundaries at both ends.
	if officialID != "" {
		hNodes = injectOfficialBridgeNodes(hNodes, officialID, allSegsByCaster[officialID], cursor, horizonEnd, windowStart, windowEnd, opts.ColdSpotMs)
	}

	n := len(hNodes)
	const (
		negInf     = -1e18
		numBuckets = 3
	)
	// State is indexed by (nodeIdx, consecBucket) so shorter-consec paths that avoid future
	// MaxTurnMs monopoly penalties are not prematurely pruned by higher-consec paths.
	dp := make([][numBuckets]float64, n)
	usedBonus := make([][numBuckets]float64, n)
	parentNode := make([][numBuckets]int, n)
	parentBucket := make([][numBuckets]int, n)
	consec := make([][numBuckets]int64, n)
	for i := range dp {
		for b := 0; b < numBuckets; b++ {
			dp[i][b] = negInf
			parentNode[i][b] = -2 // unreachable
			parentBucket[i][b] = -1
		}
	}

	redundancyHits := 0
	maxGapMs := int64(14_000)

	// Node scores and semantic comparisons are independent of the
	// incoming duration bucket. Cache only within this horizon.
	values := make([]float64, n)
	for i, node := range hNodes {
		values[i] = s.scoreNodeValue(node, byID[node.casterID], fairness[node.casterID], opts)
	}
	if caches == nil {
		caches = newSemanticSolveCaches()
	}
	redundancyPairs := caches.redundancy
	redundancyTexts := caches.redundancyIn
	similarity := func(a, b string) float64 {
		return redundancyScoreWithCache(a, b, redundancyTexts, redundancyPairs)
	}
	toSegKey := func(seg Segment) semanticSegKey {
		return semanticSegKey{
			casterID: seg.CasterID, text: seg.Text,
			cleanStart: seg.CleanStart, cleanEnd: seg.CleanEnd,
			ad: seg.IsAdOrFiller, official: seg.IsOfficialOnly,
		}
	}
	relationCache := caches.relation
	lexicalCache := caches.lexical
	reversalCache := caches.reversal
	tacticalCache := caches.tactical
	relationEdgeBonus := func(prev, next Segment) float64 {
		if !enableBonuses || opts.DisableTacticalBonus || prev.Text == "" || next.Text == "" || prev.CasterID == "" || next.CasterID == "" || prev.CasterID == next.CasterID {
			return 0
		}
		gap := next.StartMs - prev.EndMs
		if gap < 0 || gap > TacticalMaxGapMs {
			return 0
		}
		spk := semanticPairKey{prev: toSegKey(prev), next: toSegKey(next)}
		rel, ok := relationCache[spk]
		if !ok {
			rel = analyzeTacticalRelationCached(prev, next, tacticalCache)
			relationCache[spk] = rel
		}
		return rel.Bonus
	}
	reversalEdgeBonus := func(prev, next Segment) float64 {
		if !enableBonuses || opts.DisableReversalBonus || evidenceFor == nil || prev.Text == "" || next.Text == "" || prev.CasterID == "" || next.CasterID == "" || prev.CasterID == next.CasterID {
			return 0
		}
		gap := next.StartMs - prev.EndMs
		if gap < ReversalMinGapMs || gap > ReversalMaxGapMs {
			return 0
		}
		spk := semanticPairKey{prev: toSegKey(prev), next: toSegKey(next)}
		lexical, seen := lexicalCache[spk]
		if !seen {
			_, _, lexical = parseReversalPair(prev, next)
			lexicalCache[spk] = lexical
		}
		if !lexical {
			return 0
		}
		pk := [2]string{SentenceKey(prev), SentenceKey(next)}
		b, ok := reversalCache[pk]
		if !ok {
			b = 0
			if rev, matched := MatchReversal(prev, next, evidenceFor(next)); matched {
				b = BonusReversalMax * rev.Score
			}
			reversalCache[pk] = b
		}
		if b > BonusReversalMax {
			b = BonusReversalMax
		}
		return b
	}
	edgeBonus := func(prev, next Segment, allowReversal bool) float64 {
		best := relationEdgeBonus(prev, next)
		if allowReversal {
			if b := reversalEdgeBonus(prev, next); b > best {
				best = b
			}
		}
		if best > BonusReversalMax {
			best = BonusReversalMax
		}
		return best
	}
	// Base edges from virtual root at cursor.
	for j := 0; j < n; j++ {
		nj := hNodes[j]
		gap := nj.cutInMs - cursor
		if gap > maxGapMs {
			continue
		}
		if !nj.isOfficial && nj.speechStartMs < minStartAllowed {
			continue
		}
		// Never cut from prevCaster into another caster whose previous sentence is still talking
		// if prevCaster would also talk during the wait.
		if prevCaster != "" && !nj.isOfficial && nj.casterID != prevCaster && nj.prevUsableEndMs > cursor+120 {
			if casterActiveIn(segsByCaster[prevCaster], cursor+120, nj.prevUsableEndMs) {
				continue
			}
		}

		nodeVal := values[j]
		pen := 0.0
		if gap > 0 {
			pen += opts.DeadAirPerSec * (float64(gap) / 1000.0)
			if !hasCleanBridgeOption(cursor, nj.cutInMs, windowStart, windowEnd, prevCaster, nj.casterID, nj.speechStartMs, nj.cutOutMs, active, allSegsByCaster, officialID) {
				pen += 30.0
			}
		}
		effIn := minInt64(nj.speechStartMs, maxInt64(cursor, nj.cutInMs))
		var newConsec int64
		if prevCaster != "" {
			if nj.casterID == prevCaster {
				newConsec = consecutivePrevMs + (nj.cutOutMs - effIn)
				if newConsec > opts.MaxTurnMs {
					overSec := float64(newConsec-opts.MaxTurnMs) / 1000.0
					pen += 0.95 * overSec
				}
			} else {
				pen += opts.SwitchPenalty
				if prevCaster != officialID && consecutivePrevMs > 0 && consecutivePrevMs < opts.MinTurnMs {
					pen += 1.6 * float64(opts.MinTurnMs-consecutivePrevMs) / 1000.0
				}
				if prevText != "" && !nj.isOfficial && nj.speechStartMs-cursor <= 8000 {
					if sim := RedundancyScore(prevText, nj.text); sim >= 0.42 {
						pen += opts.RedundancyWeight * sim
						redundancyHits++
					}
				}
				newConsec = nj.cutOutMs - effIn
			}
		} else {
			newConsec = nj.cutOutMs - effIn
		}

		b := consecBucket(newConsec, opts.Options)
		bonus := 0.0
		if enableBonuses && !nj.isOfficial {
			if prevSentence.Text != "" {
				bonus = relationEdgeBonus(prevSentence, nj.firstSentence)
			}
			if !opts.DisableReversalBonus && evidenceFor != nil {
				for _, setup := range prefixSentences {
					if setup.Text == "" {
						continue
					}
					gap := nj.firstSentence.StartMs - setup.EndMs
					if gap < ReversalMinGapMs || gap > ReversalMaxGapMs {
						continue
					}
					if rb := reversalEdgeBonus(setup, nj.firstSentence); rb > bonus {
						bonus = rb
					}
				}
			}
			if bonus > BonusCumulativeMax {
				bonus = BonusCumulativeMax
			}
		}
		cand := nodeVal - pen + bonus
		if cand > dp[j][b] {
			dp[j][b] = cand
			usedBonus[j][b] = bonus
			parentNode[j][b] = -1 // root
			parentBucket[j][b] = -1
			consec[j][b] = newConsec
		}
	}

	// Forward DP relaxation over topologically sorted turn nodes across all consec buckets.
	for i := 0; i < n; i++ {
		ni := hNodes[i]
		for bi := 0; bi < numBuckets; bi++ {
			if dp[i][bi] <= negInf/2 {
				continue
			}
			for j := i + 1; j < n; j++ {
				nj := hNodes[j]
				// Strict zero-overlap + fade-clearance constraint: nj's speech must begin after ni's speech
				// with enough silence for 30fps quantization (+/-17ms) + 30ms crossfade (+/-15ms).
				if !nj.isOfficial && !ni.isOfficial && nj.speechStartMs < ni.speechEndMs+90 {
					continue
				}
				if (nj.isOfficial || ni.isOfficial) && nj.cutInMs < ni.cutOutMs-40 {
					continue
				}
				gap := nj.cutInMs - ni.cutOutMs
				if gap > maxGapMs {
					// Because nodes are sorted by cutInMs, later j will only have larger gaps.
					break
				}
				if nj.casterID != ni.casterID && !nj.isOfficial && nj.prevUsableEndMs > ni.cutOutMs+80 {
					if !ni.isOfficial && casterActiveIn(segsByCaster[ni.casterID], ni.cutOutMs+80, nj.prevUsableEndMs) {
						continue
					}
				}

				nodeVal := values[j]
				pen := 0.0
				if gap > 0 {
					pen += opts.DeadAirPerSec * (float64(gap) / 1000.0)
					if !hasCleanBridgeOption(ni.cutOutMs, nj.cutInMs, windowStart, windowEnd, ni.casterID, nj.casterID, nj.speechStartMs, nj.cutOutMs, active, allSegsByCaster, officialID) {
						pen += 30.0
					}
				}

				effIn := maxInt64(ni.speechEndMs+20, nj.cutInMs)
				if !nj.isOfficial && effIn > nj.speechStartMs {
					effIn = nj.speechStartMs
				}
				turnDur := nj.cutOutMs - effIn
				if turnDur < 0 {
					turnDur = 0
				}

				var nextConsec int64
				if nj.casterID == ni.casterID {
					nextConsec = consec[i][bi] + turnDur
					if !nj.isOfficial && nextConsec > opts.MaxTurnMs {
						overSec := float64(nextConsec-opts.MaxTurnMs) / 1000.0
						pen += 0.95 * overSec
					}
				} else {
					nextConsec = turnDur
					pen += opts.SwitchPenalty
					if !ni.isOfficial && consec[i][bi] < opts.MinTurnMs {
						pen += 1.6 * float64(opts.MinTurnMs-consec[i][bi]) / 1000.0
					}
					// Semantic redundancy penalty against immediately preceding caster.
					if !ni.isOfficial && !nj.isOfficial && nj.speechStartMs-ni.speechEndMs <= 8000 {
						if sim := similarity(ni.text, nj.text); sim >= 0.42 {
							pen += opts.RedundancyWeight * sim
							redundancyHits++
						}
					}
				}

				bj := consecBucket(nextConsec, opts.Options)
				bonus := 0.0
				if enableBonuses && !ni.isOfficial && !nj.isOfficial {
					raw := edgeBonus(ni.lastSentence, nj.firstSentence, false)
					if raw > 0 {
						avail := BonusCumulativeMax - usedBonus[i][bi]
						if avail < 0 {
							avail = 0
						}
						if raw > avail {
							raw = avail
						}
						bonus = raw
					}
				}
				cand := dp[i][bi] + nodeVal - pen + bonus
				usedNew := usedBonus[i][bi] + bonus
				if cand > dp[j][bj] || (cand == dp[j][bj] && usedNew < usedBonus[j][bj]) {
					dp[j][bj] = cand
					usedBonus[j][bj] = usedNew
					parentNode[j][bj] = i
					parentBucket[j][bj] = bi
					consec[j][bj] = nextConsec
				}
			}
		}
	}

	// Pick best terminal (node, bucket), gently penalizing uncovered tail before horizonEnd.
	bestIdx := -1
	bestB := -1
	bestTotal := negInf
	for i := 0; i < n; i++ {
		tailGap := horizonEnd - hNodes[i].cutOutMs
		if tailGap < 0 {
			tailGap = 0
		}
		tailPen := 0.55 * opts.DeadAirPerSec * (float64(tailGap) / 1000.0)
		for b := 0; b < numBuckets; b++ {
			if dp[i][b] <= negInf/2 {
				continue
			}
			total := dp[i][b] - tailPen
			if total > bestTotal {
				bestTotal = total
				bestIdx = i
				bestB = b
			}
		}
	}
	if bestIdx < 0 {
		return nil, redundancyHits
	}

	var rev []turnNode
	curI, curB := bestIdx, bestB
	for curI >= 0 {
		rev = append(rev, hNodes[curI])
		pI := parentNode[curI][curB]
		pB := parentBucket[curI][curB]
		curI, curB = pI, pB
	}
	// Reverse into chronological order.
	for l, r := 0, len(rev)-1; l < r; l, r = l+1, r-1 {
		rev[l], rev[r] = rev[r], rev[l]
	}
	return rev, redundancyHits
}

func (s *MPCScheduler) scoreNodeValue(node turnNode, p CasterProfile, fairness float64, opts MPCOptions) float64 {
	durSec := float64(node.cutOutMs-node.cutInMs) / 1000.0
	if durSec < 0.5 {
		durSec = 0.5
	}
	if node.isOfficial {
		// Low baseline value so official fallback fills genuine cold spots without stealing active turns.
		return 0.45 * math.Pow(durSec, 0.85)
	}

	// Sub-linear duration scaling prevents one rambling 24s monologue from overpowering crisp relays.
	durWeight := math.Pow(math.Min(durSec, float64(opts.MaxTurnMs)/1000.0), 0.84)
	if durSec > float64(opts.MaxTurnMs)/1000.0 {
		durWeight += 0.35 * (durSec - float64(opts.MaxTurnMs)/1000.0)
	}

	return s.turnQuality(node, p, fairness, opts) * durWeight
}

func (s *MPCScheduler) turnQuality(node turnNode, p CasterProfile, fairness float64, opts MPCOptions) float64 {
	energy := node.energy
	if energy <= 0 {
		energy = 1.0
	}
	if fairness <= 0 {
		fairness = 1.0
	}

	nChars := utf8.RuneCountInString(node.text)
	infoFactor := 1.0
	switch {
	case nChars >= 12 && nChars <= 140:
		infoFactor = 1.15
	case nChars < 6:
		infoFactor = 0.70
	}

	// Objective game-energy modulation:
	// - High E_game (>=0.45): reward excited commentary strongly.
	// - Low E_game (<0.30): damp unmotivated yelling, reward calm informative analysis.
	gameE := s.GameEnergy.ValueAt(node.speechStartMs, node.speechEndMs)
	resonance := 1.0
	if gameE >= 0.45 {
		resonance = 1.0 + opts.GameResonance*gameE*math.Max(0.0, energy-0.75)
	} else if gameE < 0.30 {
		if energy > 1.50 {
			resonance = 0.88
		} else if nChars >= 15 {
			resonance = 1.08
		}
	}

	return p.QualityFactor * infoFactor * fairness * resonance
}

func injectOfficialBridgeNodes(hNodes []turnNode, officialID string, officialSegs []Segment, cursor, horizonEnd, winStart, winEnd, coldSpotMs int64) []turnNode {
	var extra []turnNode
	maybeAdd := func(s, e int64) {
		if e-s < coldSpotMs {
			return
		}
		if !isCleanCutBoundaries(officialSegs, s, e, winStart, winEnd) {
			return
		}
		extra = append(extra, turnNode{
			casterID:      officialID,
			speechStartMs: s,
			speechEndMs:   e,
			cutInMs:       s,
			cutOutMs:      e,
			cleanEnd:      true,
			isOfficial:    true,
			reason:        "official-fallback",
		})
	}
	if len(hNodes) > 0 {
		maybeAdd(cursor, hNodes[0].cutInMs)
	}
	maxCovered := cursor
	for _, n := range hNodes {
		maybeAdd(maxCovered, n.cutInMs)
		if n.cutOutMs > maxCovered {
			maxCovered = n.cutOutMs
		}
	}
	maybeAdd(maxCovered, horizonEnd)
	if len(extra) == 0 {
		return hNodes
	}
	merged := append(hNodes, extra...)
	sort.Slice(merged, func(i, j int) bool {
		if merged[i].cutInMs != merged[j].cutInMs {
			return merged[i].cutInMs < merged[j].cutInMs
		}
		return merged[i].cutOutMs < merged[j].cutOutMs
	})
	return merged
}

// hasCleanBridgeOption reports whether [startMs, endMs] can be bridged without cutting into
// or out of ANY stream's ongoing speech (via incoming pre-roll, outgoing silent hold, clean
// official boundaries, or another silent co-streamer).
func hasCleanBridgeOption(
	startMs, endMs, winStart, winEnd int64,
	prevCaster, nextCaster string,
	nextSpeechStartMs, nextCutOutMs int64,
	active []CasterProfile,
	allSegsByCaster map[string][]Segment,
	officialID string,
) bool {
	if endMs <= startMs {
		return true
	}
	if nextCaster != "" && nextCaster != officialID && nextSpeechStartMs >= endMs &&
		!casterAudibleIn(allSegsByCaster[nextCaster], startMs-55, nextSpeechStartMs-55) &&
		isCleanCutBoundaries(allSegsByCaster[nextCaster], startMs, nextCutOutMs, winStart, winEnd) {
		return true
	}
	if prevCaster != "" && prevCaster != officialID &&
		!casterAudibleIn(allSegsByCaster[prevCaster], startMs+20, endMs+55) &&
		isCleanCutBoundaries(allSegsByCaster[prevCaster], startMs, endMs, winStart, winEnd) {
		return true
	}
	if officialID != "" && isCleanCutBoundaries(allSegsByCaster[officialID], startMs, endMs, winStart, winEnd) {
		return true
	}
	for _, p := range active {
		if isCleanCutBoundaries(allSegsByCaster[p.CasterID], startMs, endMs, winStart, winEnd) {
			return true
		}
	}
	return false
}

// isCleanCutBoundaries reports whether cutting into a stream at startMs (when startMs > winStart)
// and exiting at endMs (when endMs < winEnd) leaves full clearance (+/- 55ms, covering 30fps frame
// quantization +/-17ms + 30ms crossfade +/-15ms) so rendered audio seams and fades never graze ANY
// audible speech segment.
func isCleanCutBoundaries(segs []Segment, startMs, endMs, winStart, winEnd int64) bool {
	const guardMs = int64(55)
	checkStart := startMs > winStart
	checkEnd := endMs < winEnd
	for _, s := range segs {
		if s.StartMs >= endMs+guardMs {
			break
		}
		if checkStart && s.StartMs < startMs+guardMs && s.EndMs > startMs-guardMs {
			return false
		}
		if checkEnd && s.StartMs < endMs+guardMs && s.EndMs > endMs-guardMs {
			return false
		}
	}
	return true
}

// pickCleanBridgeCaster selects a bridge strategy for [startMs, endMs] that avoids cutting into
// or out of ANY stream's ongoing speech (including official commentary).
func pickCleanBridgeCaster(
	startMs, endMs, winStart, winEnd int64,
	prevCaster, nextCaster string,
	nextSpeechStartMs, nextCutOutMs int64,
	active []CasterProfile,
	allSegsByCaster map[string][]Segment,
	officialID, defaultFallback string,
	coldSpotMs int64,
) (casterID string, reason string, pullToNext bool) {
	gap := endMs - startMs

	// 1. Genuine cold spot where official broadcast has clean non-mid-sentence boundaries.
	if officialID != "" && gap >= coldSpotMs && isCleanCutBoundaries(allSegsByCaster[officialID], startMs, endMs, winStart, winEnd) {
		return officialID, "official-fallback", false
	}

	// 2. Hold prevCaster quietly if prevCaster has zero audible speech in (startMs+20, endMs+55):
	// keeps the cut seam near nextCaster's natural LeadGraceMs onset so safe J-Cuts have ample quiet room.
	if prevCaster != "" && prevCaster != officialID &&
		!casterAudibleIn(allSegsByCaster[prevCaster], startMs+20, endMs+55) &&
		isCleanCutBoundaries(allSegsByCaster[prevCaster], startMs, endMs, winStart, winEnd) {
		return prevCaster, "lead-bridge", false
	}

	// 3. If prevCaster is empty (opening) or busy in the gap, pull nextCaster earlier to startMs
	// whenever nextCaster is completely silent across [startMs-55, nextSpeechStartMs-55].
	if nextCaster != "" && nextCaster != officialID && nextSpeechStartMs >= endMs &&
		!casterAudibleIn(allSegsByCaster[nextCaster], startMs-55, nextSpeechStartMs-55) &&
		isCleanCutBoundaries(allSegsByCaster[nextCaster], startMs, nextCutOutMs, winStart, winEnd) {
		return nextCaster, "pull-in", true
	}

	// 4. Use official if official has clean boundaries at both ends.
	if officialID != "" && isCleanCutBoundaries(allSegsByCaster[officialID], startMs, endMs, winStart, winEnd) {
		return officialID, "official-fallback", false
	}

	// 5. Pick any co-streamer who is completely silent across [startMs-55, endMs+55] (zero voice interruption).
	for _, p := range active {
		if !casterAudibleIn(allSegsByCaster[p.CasterID], startMs-55, endMs+55) {
			return p.CasterID, "clean-bridge", false
		}
	}

	// 6. Pick any co-streamer with clean cut-in and cut-out boundaries (preferring nextCaster at opening
	// so adjacent cuts coalesce cleanly with zero seam).
	if nextCaster != "" && isCleanCutBoundaries(allSegsByCaster[nextCaster], startMs, endMs, winStart, winEnd) {
		return nextCaster, "clean-bridge", false
	}
	for _, p := range active {
		if isCleanCutBoundaries(allSegsByCaster[p.CasterID], startMs, endMs, winStart, winEnd) {
			return p.CasterID, "clean-bridge", false
		}
	}

	// 7. Last resort when every single stream is mid-sentence simultaneously.
	if officialID != "" {
		return officialID, "official-fallback", false
	}
	if prevCaster != "" {
		return prevCaster, "lead-bridge", false
	}
	return defaultFallback, "clean-bridge", false
}

// casterAudibleIn checks whether ANY recorded speech segment (including ads, fillers,
// and official-only bleed) is audible during (fromMs, toMs). Unlike casterActiveIn (which
// filters by IsUsable() for turn selection), this represents actual acoustic voice occupancy.
func casterAudibleIn(list []Segment, fromMs, toMs int64) bool {
	if toMs <= fromMs {
		return false
	}
	for _, seg := range list {
		if seg.StartMs >= toMs {
			break
		}
		if seg.EndMs > fromMs {
			return true
		}
	}
	return false
}

// assignSafeJLCuts attaches J-Cut audio lead-in offsets only on verified quiet seams where
// NO audible speech of any kind (usable commentary, official voice, ad read, or official-only bleed)
// occupies the rendered 30ms crossfade + 30fps quantization zone on either side.
// Using fadeGuardMs = 55ms (> 16.7ms frame quantization + 15ms half-fade + 23ms margin) ensures
// that after exact 48kHz sample-level quantization in AssembleMasterWAV, ZERO speech ms touches the fade.
func assignSafeJLCuts(cuts []Cut, allSegsByCaster map[string][]Segment, officialID string, leadMs int64) int {
	if len(cuts) < 2 || leadMs <= 0 {
		return 0
	}
	const fadeGuardMs = int64(55) // covers 30fps quantization (+/-17ms) + 30ms fade (+/-15ms) + safety margin
	count := 0
	for i := 1; i < len(cuts); i++ {
		prev := &cuts[i-1]
		cur := &cuts[i]
		if prev.CasterID == cur.CasterID {
			continue
		}
		if prev.TimelineOut-prev.TimelineIn < 2000 || cur.TimelineOut-cur.TimelineIn < 2000 {
			continue
		}
		if cur.SourceIn < leadMs+50 {
			continue
		}
		seam := cur.TimelineIn
		audioSeam := seam - leadMs

		// Conservative safety: if official stream has no ASR transcript annotations, never assume
		// official broadcast is silent during a J-Cut seam.
		prevSegs, hasPrevSegs := allSegsByCaster[prev.CasterID]
		curSegs, hasCurSegs := allSegsByCaster[cur.CasterID]
		if (prev.CasterID == officialID && !hasPrevSegs) || (cur.CasterID == officialID && !hasCurSegs) {
			continue
		}

		// Outgoing stream must be quiet from fade-out start (with quantization margin) through visual seam.
		if casterAudibleIn(prevSegs, audioSeam-fadeGuardMs, seam+fadeGuardMs) {
			continue
		}
		// Incoming stream must be quiet across the entire rendered audio crossfade + quantization window
		// [audioSeam - fadeGuardMs, audioSeam + fadeGuardMs] (even when leadMs is small, e.g. 40ms).
		curCheckEnd := audioSeam + fadeGuardMs
		if curCheckEnd < seam-fadeGuardMs {
			curCheckEnd = seam - fadeGuardMs
		}
		if casterAudibleIn(curSegs, audioSeam-fadeGuardMs, curCheckEnd) {
			continue
		}
		cur.AudioLeadInMs = leadMs
		count++
	}
	return count
}
