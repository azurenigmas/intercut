package director

import (
	"sort"
	"strings"
	"unicode"
)

// Relation kinds returned by AnalyzeTacticalRelation.
const (
	RelationNeutral       = "neutral"
	RelationRedundant     = "redundant"
	RelationContrast      = "contrast"
	RelationComplementary = "complementary"
)

const (
	TacticalMinChars    = 4
	TacticalMaxGapMs    = int64(8000)
	RedundancyHardLimit = 0.42
	RedundancyRawLimit  = 0.72
	ComplementaryMaxRed = 0.35
)

// tacticalObjectLex holds concrete tactical objects only. Role names deliberately
// stay out: sharing "打野" or "射手" alone is not the same tactical object.
var tacticalObjectLex = sortLexByLen([]string{
	"风暴龙王", "暗影暴君", "暗影主宰", "黑暗暴君", "暗影先锋",
	"防御塔", "高地塔", "外塔", "中塔", "内塔", "一塔", "二塔", "水晶", "基地", "高地",
	"主宰", "暴君", "大龙", "小龙", "龙",
	"红buff", "蓝buff", "红区", "蓝区", "反野", "龙坑", "河道", "野区",
	"大招", "闪现", "惩击", "净化", "弱化", "干扰", "传送", "二闪", "一闪",
	"开团", "反打", "先手", "绕后", "切入", "抢龙", "打龙", "控龙", "拿龙",
	"推塔", "拆塔", "带线", "兵线", "推线", "转线", "视野", "蹲草", "布眼",
	"下路", "中路", "上路", "对抗路", "发育路",
	"团战", "这波团", "团灭", "五杀", "四杀", "三杀", "双杀", "单杀",
})

var tacticalTeamLex = sortLexByLen([]string{
	"北京jdg", "北京wb", "成都ag", "重庆狼队", "武汉estar", "苏州ksg", "广州ttg",
	"佛山gk", "上海edgm", "济南rw", "南京hero", "长沙tes", "深圳dyg", "杭州lgd", "西安we", "厦门vg",
	"ag超玩会", "京东", "微博", "狼队", "estar", "ksg", "ttg", "edgm", "hero", "tes", "dyg", "lgd",
	"jdg", "wb", "ag", "rw", "we", "vg",
})

var tacticalLocationLex = sortLexByLen([]string{
	"对抗路", "发育路", "上路", "下路", "中路", "野区", "河道", "暴君坑", "主宰坑", "龙坑",
})

var positiveAssessmentLex = sortLexByLen([]string{
	"打得太漂亮", "打得好", "开得好", "开得漂亮", "神仙操作", "立大功",
	"血赚", "赚翻", "大赚", "小赚", "稳赚", "必赚", "太赚", "很赚", "不亏", "没亏", "不赔",
	"完美", "漂亮", "无解", "神了", "非常值", "值了", "很值", "超值", "太值",
	"正确", "明智", "到位", "成功", "优势", "很强", "太强", "牛逼", "真牛", "稳了", "稳住",
	"赢定了", "稳赢", "必赢", "秀", "强", "赚",
})

var negativeAssessmentLex = sortLexByLen([]string{
	"打得太差", "打得太蠢", "送人头", "送死",
	"血亏", "亏本", "大亏", "太亏", "很亏", "巨亏", "亏了", "亏",
	"太差", "很差", "差劲", "失误", "糟糕", "白给", "送了", "送掉", "葬送",
	"崩了", "崩盘", "炸了", "凉了",
	"失败", "没用", "错了", "太急", "上头", "离谱", "垃圾", "不行", "蠢",
})

var hedgeTokens = []string{
	"如果", "只要", "除非", "要是", "假如", "假设", "万一", "倘若", "一旦", "若是",
	"也许", "或许", "大概", "估计", "不一定", "说不定", "能不能", "是否", "难道",
	"怎么会", "怎么可能", "凭什么", "谁说", "是不是", "他说", "她说", "听说", "据说",
	"转述", "原话", "求稳", "太稳", "感觉", "好像", "似乎", "看起来", "应该",
	"差点儿", "差点", "险些", "差一点", "未遂",
}

var doubleNegationTokens = []string{
	"不是不", "不是没", "没有不", "没有没", "不会不", "不会没", "不能不", "不能没",
	"不得不", "不可能不", "不可能没", "未必不", "未必没", "并非不", "绝非不", "未尝不",
	"不不", "没没",
}

var complementPointers = []string{
	"这一波", "这波", "接下来", "然后", "所以", "于是", "现在", "此时", "这时候",
	"趁势", "趁机", "顺势", "接着", "随后",
}

var conceptLex = map[string][]string{
	"engage":   {"开团", "大招", "闪现", "惩击", "技能", "先手", "控", "勾", "二闪", "一闪", "反打"},
	"kill":     {"击杀", "单杀", "双杀", "三杀", "四杀", "五杀", "团灭", "秒了", "秒掉", "拿人头", "人头", "死了", "阵亡"},
	"resource": {"风暴龙王", "主宰", "暴君", "大龙", "小龙", "龙", "红区", "蓝区", "反野", "抢龙", "拿龙", "控龙", "打龙", "资源", "先锋"},
	"push":     {"推塔", "防御塔", "外塔", "中塔", "内塔", "塔", "高地", "水晶", "兵线", "带线", "推线", "拆塔", "压塔", "清线"},
	"rotate":   {"转线", "视野", "蹲草", "布眼", "换线", "回防", "游走", "支援"},
}

var conceptDisplay = map[string]string{
	"engage":   "开团",
	"kill":     "击杀",
	"resource": "资源",
	"push":     "推塔",
	"rotate":   "转线",
}

func sortLexByLen(in []string) []string {
	out := append([]string(nil), in...)
	sort.Slice(out, func(i, j int) bool {
		ri, rj := len([]rune(out[i])), len([]rune(out[j]))
		if ri != rj {
			return ri > rj
		}
		return out[i] < out[j]
	})
	return out
}

func extractLocations(text string) []string {
	hits := findLongestTerms(text, tacticalLocationLex)
	seen := make(map[string]struct{}, len(hits))
	var out []string
	for _, h := range hits {
		if _, ok := seen[h.term]; ok {
			continue
		}
		seen[h.term] = struct{}{}
		out = append(out, h.term)
	}
	sort.Strings(out)
	return out
}

func locationsConflict(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return false
			}
		}
	}
	return true
}

func validRunes(text string) []rune {
	return cleanRunes(text)
}

func hasUncertainFrame(text string) bool {
	if strings.ContainsAny(text, "?？") {
		return true
	}
	for _, tok := range hedgeTokens {
		if strings.Contains(text, tok) {
			return true
		}
	}
	if strings.Contains(text, "吗") {
		return true
	}
	// "可能" is uncertain unless it is the emphatic "不可能" prefix.
	for from := 0; from < len(text); {
		i := strings.Index(text[from:], "可能")
		if i < 0 {
			break
		}
		pos := from + i
		if pos == 0 || !strings.HasSuffix(text[:pos], "不") {
			return true
		}
		from = pos + len("可能")
	}
	return false
}

func hasDoubleNegation(text string) bool {
	for _, tok := range doubleNegationTokens {
		if strings.Contains(text, tok) {
			return true
		}
	}
	return false
}

type termHit struct {
	term  string
	start int
	end   int
}

func findLongestTerms(text string, lex []string) []termHit {
	lower := strings.ToLower(text)
	var raw []termHit
	for _, term := range lex {
		lt := strings.ToLower(term)
		if lt == "" {
			continue
		}
		from := 0
		for from <= len(lower)-len(lt) {
			idx := strings.Index(lower[from:], lt)
			if idx < 0 {
				break
			}
			start := from + idx
			raw = append(raw, termHit{term: lt, start: start, end: start + len(lt)})
			from = start + len(lt)
		}
	}
	sort.Slice(raw, func(i, j int) bool {
		li, lj := raw[i].end-raw[i].start, raw[j].end-raw[j].start
		if li != lj {
			return li > lj
		}
		if raw[i].start != raw[j].start {
			return raw[i].start < raw[j].start
		}
		return raw[i].term < raw[j].term
	})
	kept := make([]termHit, 0, len(raw))
	for _, h := range raw {
		clash := false
		for _, k := range kept {
			if h.start < k.end && h.end > k.start {
				clash = true
				break
			}
		}
		if !clash {
			kept = append(kept, h)
		}
	}
	sort.Slice(kept, func(i, j int) bool {
		if kept[i].start != kept[j].start {
			return kept[i].start < kept[j].start
		}
		return kept[i].term < kept[j].term
	})
	return kept
}

func extractTeamSet(text string) []string {
	hits := findLongestTerms(text, tacticalTeamLex)
	seen := make(map[string]struct{}, len(hits))
	var out []string
	for _, h := range hits {
		if _, ok := seen[h.term]; ok {
			continue
		}
		seen[h.term] = struct{}{}
		out = append(out, h.term)
	}
	sort.Strings(out)
	return out
}

func hasWePronoun(text string) bool {
	return strings.Contains(text, "我们") || strings.Contains(text, "咱们") || strings.Contains(text, "我方")
}

func sharedTeams(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}
	return false
}

type tacticalFeatures struct {
	objects    map[string]struct{}
	objectList []string
	concepts   map[string]struct{}
	teams      []string
	locations  []string
	hasWe      bool
	polarity   int // +1 positive assessment, -1 negative, 0 none/ambiguous
	uncertain  bool
	mixed      bool
}

func analyzeTextFeatures(text string) tacticalFeatures {
	f := tacticalFeatures{
		objects:   map[string]struct{}{},
		concepts:  map[string]struct{}{},
		teams:     extractTeamSet(text),
		locations: extractLocations(text),
		hasWe:     hasWePronoun(text),
	}
	for _, h := range findLongestTerms(text, tacticalObjectLex) {
		if _, ok := f.objects[h.term]; !ok {
			f.objects[h.term] = struct{}{}
			f.objectList = append(f.objectList, h.term)
		}
	}
	lower := strings.ToLower(text)
	for concept, terms := range conceptLex {
		for _, term := range terms {
			if strings.Contains(lower, strings.ToLower(term)) {
				f.concepts[concept] = struct{}{}
				break
			}
		}
	}
	f.uncertain = hasUncertainFrame(text) || hasDoubleNegation(text)
	f.polarity, f.mixed = assessmentPolarity(text)
	return f
}

func hasConcept(c map[string]struct{}, name string) bool {
	_, ok := c[name]
	return ok
}

func sharedObjectAnchor(a, b map[string]struct{}) string {
	var best string
	for term := range a {
		if _, ok := b[term]; !ok {
			continue
		}
		if best == "" {
			best = term
			continue
		}
		rt, rb := len([]rune(term)), len([]rune(best))
		if rt > rb || (rt == rb && term < best) {
			best = term
		}
	}
	return best
}

type signedLexEntry struct {
	term []rune
	sign int
}

func buildSignedLex(lex []string, sign int) []signedLexEntry {
	out := make([]signedLexEntry, 0, len(lex))
	for _, term := range lex {
		out = append(out, signedLexEntry{term: []rune(strings.ToLower(term)), sign: sign})
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i].term) != len(out[j].term) {
			return len(out[i].term) > len(out[j].term)
		}
		return string(out[i].term) < string(out[j].term)
	})
	return out
}

var combinedAssessmentLex = append(buildSignedLex(positiveAssessmentLex, +1), buildSignedLex(negativeAssessmentLex, -1)...)

func runesMatchAt(rs, term []rune, pos int) bool {
	if len(term) == 0 || pos < 0 || pos+len(term) > len(rs) {
		return false
	}
	for i := range term {
		if rs[pos+i] != term[i] {
			return false
		}
	}
	return true
}

func assessmentPolarity(text string) (polarity int, mixed bool) {
	rs := []rune(text)
	pos, neg := 0, 0
	for i := 0; i < len(rs); {
		matched := 0
		termSign := 0
		for _, entry := range combinedAssessmentLex {
			if !runesMatchAt(rs, entry.term, i) {
				continue
			}
			matched = len(entry.term)
			termSign = entry.sign
			if localNegation(rs, i) {
				termSign = -termSign
			}
			break
		}
		if matched > 0 {
			if termSign > 0 {
				pos++
			} else {
				neg++
			}
			i += matched
			continue
		}
		i++
	}
	if pos > 0 && neg > 0 {
		return 0, true
	}
	if pos > 0 {
		return +1, false
	}
	if neg > 0 {
		return -1, false
	}
	return 0, false
}

// localNegation looks back a few runes inside the current clause for a negator.
func localNegation(rs []rune, pos int) bool {
	start := pos - 3
	if start < 0 {
		start = 0
	}
	// Do not cross punctuation or a space.
	for i := pos - 1; i >= start; i-- {
		if unicode.IsSpace(rs[i]) || strings.ContainsRune("，,。.！!？?；;、：:", rs[i]) {
			start = i + 1
			break
		}
	}
	if start >= pos {
		return false
	}
	prefix := string(rs[start:pos])
	for _, neg := range []string{"不可能", "没有", "不能", "不会", "无法", "未能", "没能", "不要", "差点", "几乎", "险些", "不曾", "并未", "没", "不", "未", "别", "无", "非", "莫"} {
		if strings.Contains(prefix, neg) {
			return true
		}
	}
	return false
}

func hasContinuationPointer(text string) bool {
	for _, p := range complementPointers {
		if strings.Contains(text, p) {
			return true
		}
	}
	return false
}

func firstConceptTerm(text, concept string) string {
	lower := strings.ToLower(text)
	var best string
	for _, term := range conceptLex[concept] {
		if !strings.Contains(lower, strings.ToLower(term)) {
			continue
		}
		if best == "" || len([]rune(term)) > len([]rune(best)) {
			best = term
		}
	}
	return best
}

type textStats struct {
	runes    []rune
	bigrams  map[string]struct{}
	terms    map[string]struct{}
	negation bool
}

type tacticalSegmentInfo struct {
	textStats
	features tacticalFeatures
}

func buildTextStats(text string) textStats {
	runes := cleanRunes(text)
	return textStats{
		runes:    runes,
		bigrams:  runeBigrams(runes),
		terms:    extractTerms(text),
		negation: hasNegation(text),
	}
}

func buildTacticalSegmentInfo(text string) *tacticalSegmentInfo {
	return &tacticalSegmentInfo{
		textStats: buildTextStats(text),
		features:  analyzeTextFeatures(text),
	}
}

func cachedTextStats(cache map[string]*textStats, text string) *textStats {
	if cache != nil {
		if info, ok := cache[text]; ok {
			return info
		}
	}
	info := buildTextStats(text)
	infoCopy := info
	if cache != nil {
		cache[text] = &infoCopy
	}
	return &infoCopy
}

func redundancyScoreWithCache(a, b string, stats map[string]*textStats, pairs map[[2]string]float64) float64 {
	key := [2]string{a, b}
	if pairs != nil {
		if v, ok := pairs[key]; ok {
			return v
		}
	}
	v := redundancyFromInfo(cachedTextStats(stats, a), cachedTextStats(stats, b))
	if pairs != nil {
		pairs[key] = v
	}
	return v
}

func cachedTacticalSegmentInfo(cache map[string]*tacticalSegmentInfo, text string) *tacticalSegmentInfo {
	if cache != nil {
		if info, ok := cache[text]; ok {
			return info
		}
	}
	info := buildTacticalSegmentInfo(text)
	if cache != nil {
		cache[text] = info
	}
	return info
}

func bigramSimFromSets(a, b map[string]struct{}) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for k := range a {
		if _, ok := b[k]; ok {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	minLen := len(a)
	if len(b) < minLen {
		minLen = len(b)
	}
	jaccard := float64(inter) / float64(union)
	overlap := float64(inter) / float64(minLen)
	return 0.55*jaccard + 0.45*overlap
}

// redundancyFromInfo mirrors RedundancyScore while reusing per-sentence parsing.
func redundancyFromInfo(a, b *textStats) float64 {
	if len(a.runes) < 4 || len(b.runes) < 4 {
		return 0
	}
	sharedTerms := 0
	for k := range a.terms {
		if _, ok := b.terms[k]; ok {
			sharedTerms++
		}
	}
	if sharedTerms >= 1 && a.negation != b.negation {
		return 0
	}
	bigramSim := bigramSimFromSets(a.bigrams, b.bigrams)
	termSim := 0.0
	if len(a.terms) >= 2 && len(b.terms) >= 2 {
		minT := len(a.terms)
		if len(b.terms) < minT {
			minT = len(b.terms)
		}
		termSim = float64(sharedTerms) / float64(minT)
	}
	if termSim > 0 {
		return 0.65*bigramSim + 0.35*termSim
	}
	return bigramSim
}

func analyzeTacticalRelation(prev, next Segment) TacticalRelation {
	return analyzeTacticalRelationCached(prev, next, nil)
}

func analyzeTacticalRelationCached(prev, next Segment, cache map[string]*tacticalSegmentInfo) TacticalRelation {
	if !prev.IsUsable() || !next.IsUsable() ||
		!prev.CleanStart || !prev.CleanEnd || !next.CleanStart || !next.CleanEnd ||
		prev.CasterID == "" || next.CasterID == "" || prev.CasterID == next.CasterID {
		return TacticalRelation{Kind: RelationNeutral}
	}
	gap := next.StartMs - prev.EndMs
	if gap < 0 || gap > TacticalMaxGapMs {
		return TacticalRelation{Kind: RelationNeutral}
	}
	pi := cachedTacticalSegmentInfo(cache, prev.Text)
	ninfo := cachedTacticalSegmentInfo(cache, next.Text)
	if len(pi.runes) < TacticalMinChars || len(ninfo.runes) < TacticalMinChars {
		return TacticalRelation{Kind: RelationNeutral}
	}

	redundancy := redundancyFromInfo(&pi.textStats, &ninfo.textStats)
	rawSim := bigramSimFromSets(pi.bigrams, ninfo.bigrams)
	rel := TacticalRelation{Kind: RelationNeutral, Redundancy: redundancy}
	// Raw bigram near-duplication is a hard guard: no positive bonus even when the
	// legacy negation shortcut zeroed RedundancyScore.
	if rawSim >= RedundancyRawLimit {
		rel.Kind = RelationRedundant
		return rel
	}

	pf := pi.features
	nf := ninfo.features
	if pf.uncertain || nf.uncertain || pf.mixed || nf.mixed {
		if redundancy >= RedundancyHardLimit {
			rel.Kind = RelationRedundant
		}
		return rel
	}

	anchor := sharedObjectAnchor(pf.objects, nf.objects)
	if anchor != "" && pf.polarity != 0 && nf.polarity != 0 && pf.polarity == -nf.polarity {
		// Opposing explicit sides/locations are different objects, not one contrast.
		if (len(pf.teams) > 0 && len(nf.teams) > 0 && !sharedTeams(pf.teams, nf.teams)) || locationsConflict(pf.locations, nf.locations) {
			if redundancy >= RedundancyHardLimit {
				rel.Kind = RelationRedundant
			}
			return rel
		}
		rel.Kind = RelationContrast
		rel.Anchor = anchor
		rel.Bonus = BonusContrast
		return rel
	}

	if redundancy >= RedundancyHardLimit {
		rel.Kind = RelationRedundant
		return rel
	}
	if redundancy >= ComplementaryMaxRed {
		return rel
	}
	if anchor == "" && !hasContinuationPointer(next.Text) {
		return rel
	}
	var targets []string
	if hasConcept(pf.concepts, "engage") {
		targets = append(targets, "kill", "resource")
	}
	if hasConcept(pf.concepts, "kill") {
		targets = append(targets, "push")
	}
	if hasConcept(pf.concepts, "resource") {
		targets = append(targets, "rotate")
	}
	target := ""
	for _, name := range targets {
		if hasConcept(nf.concepts, name) && !hasConcept(pf.concepts, name) {
			target = name
			break
		}
	}
	if target == "" {
		return rel
	}
	rel.Kind = RelationComplementary
	if anchor != "" {
		rel.Anchor = anchor
	} else if term := firstConceptTerm(next.Text, target); term != "" {
		rel.Anchor = term
	} else {
		rel.Anchor = conceptDisplay[target]
	}
	rel.Bonus = BonusComplementary
	return rel
}
