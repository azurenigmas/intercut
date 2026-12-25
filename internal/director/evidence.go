package director

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// Shared scoring and evidence constants from docs/director-upgrade.md.
const (
	BonusContrast      = 0.28
	BonusComplementary = 0.18
	BonusReversalMax   = 0.35
	BonusCumulativeMax = 0.35
	HighlightScoreMin  = 0.60

	HighlightClusterWindowMs = int64(8000)
	ChatPeakHalfWindowMs     = int64(2000)
	chatPeakMinRooms         = 2
	chatPeakMinMessages      = 6

	EvidenceOff uint32 = 1 << iota
	EvidencePeers
	EvidenceChat
	EvidenceCue
)

// ChatPeak is a closed cross-room chat burst from the authorized local chat radar.
type ChatPeak struct {
	TimelineMS int64 `json:"timeline_ms"`
	RoomCount  int   `json:"room_count"`
	Messages   int   `json:"messages"`
}

// BuildGameEnergyCurveWithChat keeps the original game energy curve and inserts the
// optional authorized chat increment before the unchanged 3-second smoothing/clamp.
func BuildGameEnergyCurveWithChat(
	officialID string,
	segments []Segment,
	envOriginMs, envStepMs int64,
	officialRMS []float64,
	winStartMs, winEndMs int64,
	peaks []ChatPeak,
) GameEnergyCurve {
	return buildGameEnergyCurveWithChat(officialID, segments, envOriginMs, envStepMs, officialRMS, winStartMs, winEndMs, peaks)
}

func chatPeakWeight(peak ChatPeak) (float64, bool) {
	if peak.RoomCount < chatPeakMinRooms || peak.Messages < chatPeakMinMessages {
		return 0, false
	}
	bonusMessages := peak.Messages - chatPeakMinMessages
	if bonusMessages > 10 {
		bonusMessages = 10
	}
	if bonusMessages < 0 {
		bonusMessages = 0
	}
	w := 0.10 + 0.05*float64(peak.RoomCount-chatPeakMinRooms) + 0.01*float64(bonusMessages)
	if w > 0.25 {
		w = 0.25
	}
	if w <= 0 || math.IsNaN(w) || math.IsInf(w, 0) {
		return 0, false
	}
	return w, true
}

// SemanticEdge is the single-edge semantic reward used by live relayPath and offline MPC.
// Only one of Relation and Reversal contributes; Bonus is the maximum of contrast 0.28,
// complementary 0.18 and reversal 0.35*score, capped at 0.35.
type SemanticEdge struct {
	Bonus    float64          `json:"bonus"`
	Kind     string           `json:"kind,omitempty"`
	Anchor   string           `json:"anchor,omitempty"`
	Relation TacticalRelation `json:"relation"`
	Reversal *Reversal        `json:"reversal,omitempty"`
}

// ScoreSemanticEdge evaluates the pure M2/M3 edge reward for one sentence pair.
// Callers still apply their own cumulative 0.35 path budget and legality checks.
func ScoreSemanticEdge(prev, next Segment, evidence Evidence) SemanticEdge {
	out := SemanticEdge{Relation: AnalyzeTacticalRelation(prev, next)}
	if out.Relation.Bonus > 0 {
		out.Bonus = out.Relation.Bonus
		out.Kind = out.Relation.Kind
		out.Anchor = out.Relation.Anchor
	}
	if rev, ok := MatchReversal(prev, next, evidence); ok {
		bonus := BonusReversalMax * rev.Score
		if bonus >= out.Bonus {
			copyRev := rev
			out.Bonus = bonus
			out.Kind = "boomerang"
			out.Anchor = rev.Anchor
			out.Reversal = &copyRev
		}
	}
	if out.Bonus > BonusReversalMax {
		out.Bonus = BonusReversalMax
	}
	return out
}

// TacticalRelation describes the relationship between two consecutive co-streamer sentences.
type TacticalRelation struct {
	Kind       string  `json:"kind"`
	Anchor     string  `json:"anchor,omitempty"`
	Redundancy float64 `json:"redundancy"`
	Bonus      float64 `json:"bonus,omitempty"`
}

// AnalyzeTacticalRelation classifies a legal co-streamer sentence pair. It never returns a
// positive bonus for repetition, conditions, reported speech, rhetoric or unknown boundaries.
func AnalyzeTacticalRelation(prev, next Segment) TacticalRelation {
	return analyzeTacticalRelation(prev, next)
}

// Evidence carries independent support signals for a heard anchor sentence. OfficialBase is
// read from the un-chat-enhanced official curve; OfficialValid also asserts actual RMS coverage
// and that the official branch was really used. PeerRooms and the extra fields are optional
// adapters for invalidation and the cue/peer room-exclusion rule.
type Evidence struct {
	OfficialBase    float64  `json:"official_base,omitempty"`
	OfficialValid   bool     `json:"official_valid,omitempty"`
	ConsensusCount  int      `json:"consensus_count,omitempty"`
	ChatRooms       int      `json:"chat_rooms,omitempty"`
	ChatMessages    int      `json:"chat_messages,omitempty"`
	HeardCue        bool     `json:"heard_cue,omitempty"`
	Tags            []string `json:"tags,omitempty"`
	PeerRooms       []string `json:"peer_rooms,omitempty"`
	WindowStartMs   int64    `json:"window_start_ms,omitempty"`
	WindowEndMs     int64    `json:"window_end_ms,omitempty"`
	Boundary        bool     `json:"boundary,omitempty"`
	ContextMismatch bool     `json:"context_mismatch,omitempty"`
}

// Reversal is a text reversal candidate between a prediction and a later opposite outcome.
type Reversal struct {
	SetupKey      string   `json:"setup_key"`
	PayoffKey     string   `json:"payoff_key"`
	SetupCaster   string   `json:"setup_caster,omitempty"`
	PayoffCaster  string   `json:"payoff_caster,omitempty"`
	SetupStartMs  int64    `json:"setup_start_ms,omitempty"`
	SetupEndMs    int64    `json:"setup_end_ms,omitempty"`
	PayoffStartMs int64    `json:"payoff_start_ms,omitempty"`
	PayoffEndMs   int64    `json:"payoff_end_ms,omitempty"`
	Kind          string   `json:"kind,omitempty"`
	Anchor        string   `json:"anchor,omitempty"`
	Sources       uint32   `json:"sources,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	GapMs         int64    `json:"gap_ms,omitempty"`
	Score         float64  `json:"score"`
}

// Candidate is a pure highlight candidate before publication, heard certification or deduplication.
type Candidate struct {
	Kind         string    `json:"kind"`
	Score        float64   `json:"score"`
	Tags         []string  `json:"tags,omitempty"`
	Key          string    `json:"key,omitempty"`
	PlayKey      string    `json:"play_key,omitempty"`
	ContinuityID string    `json:"continuity_id,omitempty"`
	CasterID     string    `json:"caster_id,omitempty"`
	PeakMs       int64     `json:"peak_ms,omitempty"`
	CoreStartMs  int64     `json:"core_start_ms,omitempty"`
	CoreEndMs    int64     `json:"core_end_ms,omitempty"`
	StartMs      int64     `json:"start_ms,omitempty"`
	EndMs        int64     `json:"end_ms,omitempty"`
	Sources      uint32    `json:"sources,omitempty"`
	Reversal     *Reversal `json:"reversal,omitempty"`
}

// CandidateCluster is one deduplicated highlight cluster. Representative is chosen from Members
// without raising its score or merging tags from other members.
type CandidateCluster struct {
	FirstPeakMs    int64       `json:"first_peak_ms"`
	PeakMs         int64       `json:"peak_ms"`
	Representative Candidate   `json:"representative"`
	Members        []Candidate `json:"members"`
	Merged         int         `json:"merged"`
}

// SentenceKey returns a stable pure-director identity for a sentence. Live adapters may prefix
// their own source/generation key when certifying actual playback.
func SentenceKey(seg Segment) string {
	return fmt.Sprintf("%s:%d:%d", seg.CasterID, seg.StartMs, seg.EndMs)
}

// MatchReversal matches a prediction and a later explicit opposite outcome, requiring at least
// one independent Off/Peers/Chat corroboration. It never claims verified game truth.
func MatchReversal(setup, payoff Segment, evidence Evidence) (Reversal, bool) {
	if evidence.Boundary || evidence.ContextMismatch {
		return Reversal{}, false
	}
	gap := payoff.StartMs - setup.EndMs
	if gap < ReversalMinGapMs || gap > ReversalMaxGapMs {
		return Reversal{}, false
	}
	sa, _, ok := parseReversalPair(setup, payoff)
	if !ok {
		return Reversal{}, false
	}
	verdict := evaluateEvidence(evidence, "", "", false)
	if !verdict.off && !verdict.peers && !verdict.chat {
		return Reversal{}, false
	}
	score := reversalScore(gap, verdict.off, verdict.peers, verdict.chat)
	return Reversal{
		SetupKey:      SentenceKey(setup),
		PayoffKey:     SentenceKey(payoff),
		SetupCaster:   setup.CasterID,
		PayoffCaster:  payoff.CasterID,
		SetupStartMs:  setup.StartMs,
		SetupEndMs:    setup.EndMs,
		PayoffStartMs: payoff.StartMs,
		PayoffEndMs:   payoff.EndMs,
		Kind:          sa.category,
		Anchor:        sa.object,
		Sources:       verdict.sourceMask(),
		Tags:          verdict.tags,
		GapMs:         gap,
		Score:         score,
	}, true
}

// SelectBestReversal chooses among multiple candidate pairs using the documented order:
// highest score, then shortest gap, then smallest setup/payoff sentence key.
func SelectBestReversal(candidates []Reversal) (Reversal, bool) {
	if len(candidates) == 0 {
		return Reversal{}, false
	}
	best := candidates[0]
	for _, c := range candidates[1:] {
		if c.Score > best.Score ||
			(c.Score == best.Score && c.GapMs < best.GapMs) ||
			(c.Score == best.Score && c.GapMs == best.GapMs && c.SetupKey < best.SetupKey) ||
			(c.Score == best.Score && c.GapMs == best.GapMs && c.SetupKey == best.SetupKey && c.PayoffKey < best.PayoffKey) {
			best = c
		}
	}
	return best, true
}

func reversalScore(gapMs int64, off, peers, chat bool) float64 {
	score := 0.50
	if off {
		score += 0.25
	}
	if peers {
		score += 0.20
	}
	if chat {
		score += 0.20
	}
	if gapMs <= ReversalShortGapMs {
		score += 0.05
	}
	if score > 1 {
		score = 1
	}
	return round4(score)
}

// HasHighlightCue reports an explicit event keyword in a complete sentence, excluding
// conditional, hypothetical and negated event mentions.
func HasHighlightCue(text string) bool {
	return hasHighlightCue(text)
}

// ClassifyHighlight converts a pure evidence snapshot into an ordinary climax candidate or a
// dedicated reversal candidate. Evidence sources are counted independently and never reweighted.
func ClassifyHighlight(anchor Segment, evidence Evidence, pair *Reversal) (Candidate, bool) {
	// Ordinary and reversal anchors must be complete, cleanly closed sentences.
	// IsUsable alone only excludes ads and official-only bleed, so a truncated
	// CleanEnd=false transcript could otherwise enter the index with Off only.
	if !anchor.IsUsable() || !anchor.CleanStart || !anchor.CleanEnd || len(validRunes(anchor.Text)) == 0 {
		return Candidate{}, false
	}
	verdict := evaluateEvidence(evidence, anchor.CasterID, anchor.Text, pair == nil && evidence.HeardCue)
	if pair != nil {
		if pair.SetupKey == "" || pair.PayoffKey == "" {
			return Candidate{}, false
		}
		if !verdict.off && !verdict.peers && !verdict.chat {
			return Candidate{}, false
		}
		score := reversalScore(pair.GapMs, verdict.off, verdict.peers, verdict.chat)
		tags := append(append([]string(nil), verdict.tags...), "reversal")
		tags = sortedUniqueStrings(tags)
		rev := *pair
		rev.Sources = verdict.sourceMask() &^ EvidenceCue
		rev.Tags = append([]string(nil), verdict.tags...)
		rev.Score = score
		peak := (rev.PayoffStartMs + rev.PayoffEndMs) / 2
		if rev.PayoffEndMs <= rev.PayoffStartMs {
			peak = (anchor.StartMs + anchor.EndMs) / 2
		}
		coreStart := rev.SetupStartMs
		coreEnd := rev.PayoffEndMs
		if coreEnd <= coreStart {
			coreStart, coreEnd = anchor.StartMs, anchor.EndMs
		}
		return Candidate{
			Kind:        "boomerang",
			Score:       score,
			Tags:        tags,
			Key:         rev.SetupKey + "->" + rev.PayoffKey,
			CasterID:    anchor.CasterID,
			PeakMs:      peak,
			CoreStartMs: coreStart,
			CoreEndMs:   coreEnd,
			StartMs:     coreStart,
			EndMs:       coreEnd,
			Sources:     rev.Sources,
			Reversal:    &rev,
		}, true
	}

	if !evaluateEvidenceThreshold(evidence, verdict, anchor) {
		return Candidate{}, false
	}
	score := 0.40*b2f(verdict.off) + 0.35*b2f(verdict.peers) + 0.25*b2f(verdict.chat) + 0.25*b2f(verdict.cue)
	if score > 1 {
		score = 1
	}
	score = round4(score)
	if score < HighlightScoreMin-1e-9 {
		return Candidate{}, false
	}
	mid := (anchor.StartMs + anchor.EndMs) / 2
	return Candidate{
		Kind:        "climax",
		Score:       score,
		Tags:        append([]string(nil), verdict.tags...),
		Key:         SentenceKey(anchor),
		CasterID:    anchor.CasterID,
		PeakMs:      mid,
		CoreStartMs: anchor.StartMs,
		CoreEndMs:   anchor.EndMs,
		StartMs:     anchor.StartMs,
		EndMs:       anchor.EndMs,
		Sources:     verdict.sourceMask(),
	}, true
}

func evaluateEvidenceThreshold(evidence Evidence, verdict evidenceVerdict, anchor Segment) bool {
	types := 0
	for _, on := range []bool{verdict.off, verdict.peers, verdict.chat, verdict.cue} {
		if on {
			types++
		}
	}
	if types < 2 || (!verdict.off && !verdict.peers) {
		return false
	}
	return true
}

// DedupeCandidates removes repeated actual-playback keys deterministically.
func DedupeCandidates(in []Candidate) []Candidate {
	byKey := make(map[string]Candidate, len(in))
	order := make([]string, 0, len(in))
	for _, c := range in {
		key := candidatePlayKey(c)
		if existing, ok := byKey[key]; ok {
			if betterCandidate(c, existing) {
				byKey[key] = cloneCandidate(c)
			}
			continue
		}
		byKey[key] = cloneCandidate(c)
		order = append(order, key)
	}
	out := make([]Candidate, 0, len(order))
	for _, key := range order {
		out = append(out, byKey[key])
	}
	SortCandidates(out)
	return out
}

func candidatePlayKey(c Candidate) string {
	if c.PlayKey != "" {
		return "play:" + c.PlayKey
	}
	if c.Key != "" {
		return "key:" + c.Key
	}
	return fmt.Sprintf("anon:%s|%s|%d|%d", c.Kind, c.CasterID, c.PeakMs, c.CoreStartMs)
}

// SortCandidates orders candidates by peak time ascending, then stable key.
func SortCandidates(in []Candidate) {
	sort.SliceStable(in, func(i, j int) bool {
		if in[i].PeakMs != in[j].PeakMs {
			return in[i].PeakMs < in[j].PeakMs
		}
		ki, kj := candidateStableKey(in[i]), candidateStableKey(in[j])
		return ki < kj
	})
}

func candidateStableKey(c Candidate) string {
	if c.Key != "" {
		return c.Key
	}
	if c.PlayKey != "" {
		return c.PlayKey
	}
	return fmt.Sprintf("%s|%s|%d", c.Kind, c.CasterID, c.PeakMs)
}

func candidateReversalRank(c Candidate) int {
	if c.Reversal == nil {
		return 0
	}
	if c.Reversal.SetupKey != "" && c.Reversal.PayoffKey != "" {
		return 2
	}
	return 1
}

func betterCandidate(a, b Candidate) bool {
	ra, rb := candidateReversalRank(a), candidateReversalRank(b)
	if ra != rb {
		return ra > rb
	}
	if a.Score != b.Score {
		return a.Score > b.Score
	}
	if a.PeakMs != b.PeakMs {
		return a.PeakMs < b.PeakMs
	}
	ka, kb := candidateStableKey(a), candidateStableKey(b)
	if ka != kb {
		return ka < kb
	}
	return candidatePlayKey(a) < candidatePlayKey(b)
}

func cloneCandidate(c Candidate) Candidate {
	out := c
	out.Tags = append([]string(nil), c.Tags...)
	if c.Reversal != nil {
		rev := *c.Reversal
		rev.Tags = append([]string(nil), c.Reversal.Tags...)
		out.Reversal = &rev
	}
	return out
}

// ClusterCandidates first deduplicates by actual playback key, then clusters within each
// continuity by ascending peak time. A candidate only joins a cluster while it stays within
// windowMs of that cluster's first peak; adjacency chaining is deliberately forbidden.
func ClusterCandidates(in []Candidate, windowMs int64) []CandidateCluster {
	if windowMs <= 0 {
		windowMs = HighlightClusterWindowMs
	}
	uniq := DedupeCandidates(in)
	groups := make(map[string][]Candidate)
	groupOrder := make([]string, 0)
	for _, c := range uniq {
		key := c.ContinuityID
		if _, ok := groups[key]; !ok {
			groupOrder = append(groupOrder, key)
		}
		groups[key] = append(groups[key], c)
	}
	sort.Strings(groupOrder)
	var clusters []CandidateCluster
	for _, key := range groupOrder {
		list := groups[key]
		SortCandidates(list)
		var cur *CandidateCluster
		for _, c := range list {
			if cur == nil || c.PeakMs-cur.FirstPeakMs > windowMs {
				clusters = append(clusters, CandidateCluster{
					FirstPeakMs:    c.PeakMs,
					PeakMs:         c.PeakMs,
					Representative: cloneCandidate(c),
					Members:        []Candidate{cloneCandidate(c)},
				})
				cur = &clusters[len(clusters)-1]
				continue
			}
			cur.Members = append(cur.Members, cloneCandidate(c))
			if betterCandidate(c, cur.Representative) {
				cur.Representative = cloneCandidate(c)
				cur.PeakMs = c.PeakMs
			}
			cur.Merged = len(cur.Members) - 1
		}
	}
	sort.SliceStable(clusters, func(i, j int) bool {
		if clusters[i].Representative.PeakMs != clusters[j].Representative.PeakMs {
			return clusters[i].Representative.PeakMs < clusters[j].Representative.PeakMs
		}
		return candidateStableKey(clusters[i].Representative) < candidateStableKey(clusters[j].Representative)
	})
	return clusters
}

// OfflineEvidenceOptions are the caller-verified provenance inputs for BuildOfflineEvidence.
type OfflineEvidenceOptions struct {
	OfficialID    string
	OfficialValid bool
	Curve         GameEnergyCurve
	Segments      []Segment
}

// BuildOfflineEvidence computes pure evidence from a local segment cache. It never fabricates
// chat peaks; old schema-6 callers should pass OfficialValid=false unless provenance proves
// official bucket coverage and the official branch was actually used.
func BuildOfflineEvidence(anchor Segment, opts OfflineEvidenceOptions) Evidence {
	return buildOfflineEvidence(anchor, opts)
}

// RelayStats counts only relationships retained in the final EDL, never DP search attempts.
type RelayStats struct {
	ContrastRelays      int `json:"contrast_relays"`
	ComplementaryRelays int `json:"complementary_relays"`
	BoomerangPayoffs    int `json:"boomerang_payoffs"`
}

// RetainedRelay is one retained relation or reversal pair in final program order.
type RetainedRelay struct {
	Prev     Segment          `json:"prev"`
	Next     Segment          `json:"next"`
	Relation TacticalRelation `json:"relation"`
	Reversal *Reversal        `json:"reversal,omitempty"`
}

// AnalyzeFinalEDL recomputes retained relays and reversal pairs after all merge/bridge/J-Cut
// decisions. evidenceFor may be nil when only M2 relations are needed.
func AnalyzeFinalEDL(plan Plan, segments []Segment, officialID string, evidenceFor func(anchor Segment) Evidence) ([]RetainedRelay, RelayStats) {
	return analyzeFinalEDL(plan, segments, officialID, evidenceFor)
}

func b2f(v bool) float64 {
	if v {
		return 1
	}
	return 0
}

func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}

func sortedUniqueStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
