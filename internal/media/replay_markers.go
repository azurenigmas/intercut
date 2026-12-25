package media

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Marker kinds written to timeline.json and premiere.xml. They are stable
// codes; no transcript text or source identifiers are stored here.
const (
	MarkerAnchor = "anchor"
	MarkerSetup  = "setup"
	MarkerPayoff = "payoff"
	MarkerCut    = "cut"
)

// ReplayExportMeta is the bounded, optional summary of a highlight export.
// Normal replay exports leave it nil. EvidenceTags hold enum-style codes only.
type ReplayExportMeta struct {
	Mode         string   `json:"mode"`
	HighlightID  uint64   `json:"highlight_id"`
	Kind         string   `json:"kind"`
	Score        float64  `json:"score"`
	EvidenceTags []string `json:"evidence_tags"`
	StartSample  int64    `json:"start_sample"`
	EndSample    int64    `json:"end_sample"`
	// Text is only present when the caller explicitly enabled a bounded,
	// sanitized heard summary. Default exports and XML never carry text.
	Text string `json:"text,omitempty"`
}

// ReplayMarker is a frame-relative marker in the exported programme timeline.
type ReplayMarker struct {
	ID             uint64   `json:"id"`
	Kind           string   `json:"kind"`
	InFrame        int64    `json:"in_frame"`
	OutFrame       int64    `json:"out_frame"`
	DirectorReason string   `json:"director_reason,omitempty"`
	EvidenceTags   []string `json:"evidence_tags,omitempty"`
}

func validMarkerKind(kind string) bool {
	switch kind {
	case MarkerAnchor, MarkerSetup, MarkerPayoff, MarkerCut:
		return true
	}
	return false
}

func validEvidenceTag(tag string) bool {
	if tag == "" || len(tag) > 32 {
		return false
	}
	for _, r := range tag {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

// CleanEvidenceTags keeps only stable, lowercase enum-style codes and removes
// duplicates while preserving order. It never passes through arbitrary text.
func CleanEvidenceTags(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	out := make([]string, 0, len(tags))
	seen := make(map[string]bool, len(tags))
	for _, tag := range tags {
		tag = strings.ToLower(strings.TrimSpace(tag))
		if !validEvidenceTag(tag) || seen[tag] {
			continue
		}
		seen[tag] = true
		out = append(out, tag)
		if len(out) == 16 {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// normalizeReplayMarkers validates, deduplicates, sorts and bounds markers for
// the given frame count and export metadata.
func normalizeReplayMarkers(meta *ReplayExportMeta, markers []ReplayMarker, frames, span int64) ([]ReplayMarker, error) {
	if meta != nil {
		if err := validateReplayMeta(meta, span); err != nil {
			return nil, err
		}
	} else if len(markers) > 0 {
		return nil, errors.New("replay markers require export metadata")
	}
	if len(markers) > 64 {
		return nil, fmt.Errorf("too many replay markers: %d", len(markers))
	}
	out := make([]ReplayMarker, 0, len(markers))
	seen := make(map[markerKey]ReplayMarker, len(markers))
	for _, m := range markers {
		if m.ID == 0 || !validMarkerKind(m.Kind) {
			return nil, fmt.Errorf("invalid replay marker %d kind %q", m.ID, m.Kind)
		}
		if m.InFrame < 0 || m.OutFrame <= m.InFrame || m.OutFrame > frames {
			return nil, fmt.Errorf("replay marker %d/%s out of range [%d,%d) for %d frames", m.ID, m.Kind, m.InFrame, m.OutFrame, frames)
		}
		if m.Kind == MarkerCut {
			if m.DirectorReason != "" && !validDirectorReason(m.DirectorReason) {
				return nil, fmt.Errorf("invalid replay marker reason %q", m.DirectorReason)
			}
		}
		if len(m.DirectorReason) > 48 {
			return nil, errors.New("replay marker reason too long")
		}
		tags := CleanEvidenceTags(m.EvidenceTags)
		m.EvidenceTags = tags
		key := markerKey{id: m.ID, kind: m.Kind}
		if prev, ok := seen[key]; ok {
			if prev.InFrame != m.InFrame || prev.OutFrame != m.OutFrame || prev.DirectorReason != m.DirectorReason {
				return nil, fmt.Errorf("conflicting replay markers for %d/%s", m.ID, m.Kind)
			}
			continue
		}
		seen[key] = m
		out = append(out, m)
	}
	if meta != nil {
		var anchor, setup, payoff bool
		for _, m := range out {
			if m.ID != meta.HighlightID {
				continue
			}
			switch m.Kind {
			case MarkerAnchor:
				anchor = true
			case MarkerSetup:
				setup = true
			case MarkerPayoff:
				payoff = true
			}
		}
		switch meta.Kind {
		case "climax":
			if !anchor {
				return nil, errors.New("climax highlight export is missing its anchor marker")
			}
		case "boomerang":
			if !setup || !payoff {
				return nil, errors.New("boomerang highlight export needs both setup and payoff markers")
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.InFrame != b.InFrame {
			return a.InFrame < b.InFrame
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.ID != b.ID {
			return a.ID < b.ID
		}
		return a.OutFrame < b.OutFrame
	})
	return out, nil
}

type markerKey struct {
	id   uint64
	kind string
}

func validateReplayMeta(meta *ReplayExportMeta, span int64) error {
	if meta.Mode != "highlight" {
		return fmt.Errorf("invalid replay export mode %q", meta.Mode)
	}
	if meta.Kind != "climax" && meta.Kind != "boomerang" {
		return fmt.Errorf("invalid replay highlight kind %q", meta.Kind)
	}
	if meta.HighlightID == 0 {
		return errors.New("invalid replay highlight id")
	}
	if math.IsNaN(meta.Score) || math.IsInf(meta.Score, 0) || meta.Score < 0 || meta.Score > 1 {
		return fmt.Errorf("invalid replay highlight score %.3f", meta.Score)
	}
	if meta.StartSample < 0 || meta.EndSample <= meta.StartSample {
		return errors.New("invalid replay highlight sample range")
	}
	if meta.EndSample-meta.StartSample != span {
		return fmt.Errorf("replay highlight range %d..%d does not match the %d exported samples", meta.StartSample, meta.EndSample, span)
	}
	for _, tag := range meta.EvidenceTags {
		if !validEvidenceTag(tag) {
			return fmt.Errorf("invalid replay evidence tag %q", tag)
		}
	}
	if len(meta.EvidenceTags) > 16 {
		return errors.New("too many replay evidence tags")
	}
	if meta.Text != "" {
		if !utf8.ValidString(meta.Text) {
			return errors.New("replay summary is not valid UTF-8")
		}
		if utf8.RuneCountInString(meta.Text) > 48 {
			return fmt.Errorf("replay summary exceeds 48 characters: %d", utf8.RuneCountInString(meta.Text))
		}
		for _, r := range meta.Text {
			if unicode.IsControl(r) {
				return errors.New("replay summary contains control characters")
			}
		}
		for _, marker := range []string{"http://", "https://", "www.", "@", "://"} {
			if strings.Contains(strings.ToLower(meta.Text), marker) {
				return errors.New("replay summary contains a link or handle")
			}
		}
	}
	return nil
}

func validDirectorReason(reason string) bool {
	switch reason {
	case "pinned", "mpc-boomerang", "mpc-contrast", "mpc-complementary", "mpc-climax", "mpc-fairness", "mpc-relay",
		"mpc", "start", "delay", "bridge", "media-gap", "mode", "retime", "rendition", "cut", "scene":
		return true
	}
	return false
}

// markerLabel builds the stable, text-free name used in premiere.xml.
func markerLabel(m ReplayMarker) string {
	return fmt.Sprintf("%s-%d", m.Kind, m.ID)
}

// markerComment builds the stable, text-free comment used in premiere.xml.
func markerComment(m ReplayMarker) string {
	parts := []string{fmt.Sprintf("id=%d", m.ID), "kind=" + m.Kind}
	if m.DirectorReason != "" {
		parts = append(parts, "reason="+m.DirectorReason)
	}
	if len(m.EvidenceTags) > 0 {
		parts = append(parts, "tags="+strings.Join(m.EvidenceTags, ","))
	}
	return strings.Join(parts, ";")
}
