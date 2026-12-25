package director

import (
	"strings"
	"unicode"
)

// kplTacticalTerms are salient KPL domain concepts used to detect parrot-like
// commentary repetition across casters even when phrasing differs slightly.
var kplTacticalTerms = []string{
	"大招", "闪现", "惩击", "净化", "弱化", "干扰", "传送",
	"风暴龙王", "主宰", "暴君", "龙坑", "抢龙", "反野", "蓝区", "红区",
	"高地", "水晶", "中塔", "外塔", "兵线", "回城", "复活甲", "名刀", "金身",
	"开团", "反打", "绕后", "切后排", "单杀", "双杀", "三杀", "四杀", "五杀", "团灭", "一波",
	"射手", "打野", "辅助", "对抗路", "中路", "边路", "发育路", "经济", "视野", "蹲草",
}

var negationTokens = []string{
	"没有", "没", "不能", "不会", "不要", "别", "不是", "不行", "不可", "不敢", "不好", "不该", "不用", "无法", "空了", "交了",
}

// hasNegation detects negation / unavailability cues around tactical calls
// (e.g. "没闪现" / "不能开团" vs "有闪现" / "可以开团").
func hasNegation(s string) bool {
	for _, tok := range negationTokens {
		if strings.Contains(s, tok) {
			return true
		}
	}
	return false
}

// RedundancyScore measures how much curText repeats prevText on a [0, 1] scale using
// pure-Go character bigram overlap blended with KPL tactical entity overlap.
// Opposite-polarity statements about the same tactical entity (e.g., "有闪现可以开团" vs
// "没闪现不能开团") represent contrasting viewpoints, not repetition, and return 0.
func RedundancyScore(prevText, curText string) float64 {
	r1 := cleanRunes(prevText)
	r2 := cleanRunes(curText)
	if len(r1) < 4 || len(r2) < 4 {
		return 0
	}

	t1 := extractTerms(prevText)
	t2 := extractTerms(curText)
	sharedTerms := 0
	for k := range t1 {
		if _, ok := t2[k]; ok {
			sharedTerms++
		}
	}
	// If two casters reference the same tactical concept with opposite negation/availability polarity,
	// treat it as a viewpoint contrast rather than parrot repetition.
	if sharedTerms >= 1 && hasNegation(prevText) != hasNegation(curText) {
		return 0
	}

	// 1. Character bigram Jaccard + Szymkiewicz-Simpson blend.
	bigramSim := bigramSimilarityRunes(r1, r2)

	// 2. Domain tactical term overlap (catches paraphrased repetition of the same event).
	termSim := 0.0
	if len(t1) >= 2 && len(t2) >= 2 {
		minT := len(t1)
		if len(t2) < minT {
			minT = len(t2)
		}
		termSim = float64(sharedTerms) / float64(minT)
	}

	if termSim > 0 {
		return 0.65*bigramSim + 0.35*termSim
	}
	return bigramSim
}

func bigramSimilarityRunes(r1, r2 []rune) float64 {
	b1 := runeBigrams(r1)
	b2 := runeBigrams(r2)
	if len(b1) == 0 || len(b2) == 0 {
		return 0
	}
	inter := 0
	for k := range b1 {
		if _, ok := b2[k]; ok {
			inter++
		}
	}
	union := len(b1) + len(b2) - inter
	minLen := len(b1)
	if len(b2) < minLen {
		minLen = len(b2)
	}
	jaccard := float64(inter) / float64(union)
	overlap := float64(inter) / float64(minLen)
	return 0.55*jaccard + 0.45*overlap
}

// rawBigramSimilarity is the plain bigram similarity before the legacy negation
// shortcut in RedundancyScore can zero a pair out.
func rawBigramSimilarity(prevText, curText string) float64 {
	r1 := cleanRunes(prevText)
	r2 := cleanRunes(curText)
	if len(r1) < 4 || len(r2) < 4 {
		return 0
	}
	return bigramSimilarityRunes(r1, r2)
}

func cleanRunes(s string) []rune {
	out := make([]rune, 0, len(s))
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Han, r) {
			out = append(out, r)
		}
	}
	return out
}

func runeBigrams(rs []rune) map[string]struct{} {
	if len(rs) < 2 {
		return nil
	}
	m := make(map[string]struct{}, len(rs)-1)
	for i := 0; i < len(rs)-1; i++ {
		m[string(rs[i:i+2])] = struct{}{}
	}
	return m
}

func extractTerms(s string) map[string]struct{} {
	var m map[string]struct{}
	for _, t := range kplTacticalTerms {
		if strings.Contains(s, t) {
			if m == nil {
				m = make(map[string]struct{}, 4)
			}
			m[t] = struct{}{}
		}
	}
	return m
}
