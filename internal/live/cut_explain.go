package live

import (
	"slices"

	"github.com/azurenigmas/intercut/internal/director"
)

// maskTags converts an evidence mask to the stable tag list used in cut
// events, monitor spans and highlight evidence.
func maskTags(mask uint32) []string {
	tags := []string{}
	if mask&EvidenceBoomerang != 0 {
		tags = append(tags, "boomerang")
	}
	if mask&EvidenceContrast != 0 {
		tags = append(tags, "contrast")
	}
	if mask&EvidenceComplementary != 0 {
		tags = append(tags, "complementary")
	}
	if mask&EvidenceClimax != 0 {
		tags = append(tags, "climax")
	}
	if mask&EvidenceFairness != 0 {
		tags = append(tags, "fairness")
	}
	if mask&EvidenceRelay != 0 {
		tags = append(tags, "relay")
	}
	if mask&EvidencePinned != 0 {
		tags = append(tags, "pinned")
	}
	slices.Sort(tags)
	return tags
}

// reasonMask returns the mask bit matching a director reason.
func reasonBit(reason string) uint32 {
	switch reason {
	case ReasonBoomerang:
		return EvidenceBoomerang
	case ReasonContrast:
		return EvidenceContrast
	case ReasonComplementary:
		return EvidenceComplementary
	case ReasonClimax:
		return EvidenceClimax
	case ReasonFairness:
		return EvidenceFairness
	case ReasonRelay:
		return EvidenceRelay
	case ReasonPinned:
		return EvidencePinned
	}
	return EvidenceNone
}

// mpcReason picks the director reason for an MPC edge. The highest bonus
// actually applied to the first hop wins, then conditions provable from the
// existing EDL reason, and finally an ordinary relay.
func mpcReason(bonusKind string, edlReason string) (string, uint32) {
	switch bonusKind {
	case "boomerang":
		return ReasonBoomerang, EvidenceBoomerang
	case "contrast":
		return ReasonContrast, EvidenceContrast
	case "complementary":
		return ReasonComplementary, EvidenceComplementary
	}
	switch edlReason {
	case "mpc-climax":
		return ReasonClimax, EvidenceClimax
	case "mpc-fairness":
		return ReasonFairness, EvidenceFairness
	}
	return ReasonRelay, EvidenceRelay
}

// edlReasonFor finds the reason the EDL attached to the chosen turn. A
// re-solved prefix or a bridge never proves a climax or fairness condition.
func edlReasonFor(cuts []director.Cut, caster string, startMS int64) string {
	for _, cut := range cuts {
		if cut.CasterID != caster {
			continue
		}
		if cut.TimelineIn <= startMS && cut.TimelineOut >= startMS {
			return cut.Reason
		}
	}
	return ""
}
