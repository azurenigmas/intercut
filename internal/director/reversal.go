package director

import (
	"strings"
	"unicode"
)

const (
	ReversalMinGapMs      = int64(3000)
	ReversalMaxGapMs      = int64(25000)
	ReversalShortGapMs    = int64(12000)
	ReversalMinSetupChars = 5
)

var reversalCategories = map[string]*reversalCategoryRules{
	"survival": {
		objects: nil, // object comes from explicit subject/team or nearby subject phrase
		setup: []dirPhrase{
			{"不可能死", +1}, {"不会死", +1}, {"死不了", +1}, {"死不掉", +1}, {"不可能被秒", +1}, {"不会被秒", +1},
			{"不可能被杀", +1}, {"不会被杀", +1}, {"绝对不死", +1}, {"肯定不死", +1}, {"稳活", +1},
			{"必死无疑", -1}, {"肯定要死", -1}, {"肯定被秒", -1}, {"一定被秒", -1}, {"肯定被单杀", -1}, {"一定被单杀", -1},
			{"必被单杀", -1}, {"肯定阵亡", -1}, {"必阵亡", -1}, {"不可能活", -1}, {"活不了", -1}, {"死路一条", -1},
			{"必死", -1}, {"肯定死", -1}, {"一定死", -1}, {"绝对死", -1}, {"死定了", -1}, {"必被秒", -1},
		},
		payoff: []dirPhrase{
			{"没有被击杀", +1}, {"没有被秒", +1}, {"没有被单杀", +1}, {"没有阵亡", +1}, {"没有死掉", +1}, {"没有倒下", +1},
			{"没被击杀", +1}, {"没被秒", +1}, {"没被单杀", +1}, {"没阵亡", +1}, {"还活着", +1}, {"活了下来", +1},
			{"活下来", +1}, {"逃掉了", +1}, {"残血跑了", +1}, {"没杀掉", +1}, {"没杀死", +1}, {"没有死", +1}, {"没死", +1},
			{"被击杀了", -1}, {"被单杀了", -1}, {"被秒了", -1}, {"阵亡了", -1}, {"被击杀", -1}, {"被单杀", -1},
			{"被秒", -1}, {"阵亡", -1}, {"死了", -1}, {"倒了", -1},
		},
	},
	"resource": {
		objects: []string{"风暴龙王", "暗影暴君", "暗影主宰", "黑暗暴君", "主宰", "暴君", "大龙", "小龙", "龙", "红buff", "蓝buff", "红区", "蓝区"},
		setup: []dirPhrase{
			{"不可能被抢", +1}, {"不会被抢", +1}, {"不可能被反", +1}, {"不会被反", +1}, {"不可能丢", +1}, {"不会丢", +1},
			{"肯定能拿", +1}, {"肯定能抢", +1}, {"十拿九稳", +1}, {"必拿下", +1}, {"肯定拿下", +1}, {"必能拿", +1},
			{"肯定拿", +1}, {"一定拿", +1}, {"必拿", +1}, {"稳拿", +1}, {"必抢", +1}, {"稳抢", +1}, {"肯定抢", +1},
			{"拿定了", +1},
			{"肯定被抢", -1}, {"一定被抢", -1}, {"必被抢", -1}, {"肯定丢", -1}, {"必丢", -1}, {"会被抢", -1},
			{"要被抢", -1}, {"必被反", -1}, {"要被反", -1}, {"保不住", -1}, {"拿不到", -1}, {"抢不到", -1}, {"拿不了", -1},
		},
		payoff: []dirPhrase{
			{"被我们抢", +1}, {"惩击拿下", +1}, {"收入囊中", +1}, {"拿下了", +1}, {"拿到了", +1}, {"抢到了", +1},
			{"抢下来", +1}, {"拿下来", +1}, {"拿下", +1}, {"抢到", +1},
			{"被对面抢了", -1}, {"被对面抢", -1}, {"被抢走了", -1}, {"被抢走", -1}, {"被抢了", -1}, {"被抢", -1},
			{"被反掉了", -1}, {"被反掉", -1}, {"被反了", -1}, {"被偷了", -1}, {"被偷", -1}, {"被对面拿走", -1},
			{"被拿走", -1}, {"没拿到", -1}, {"没抢到", -1}, {"丢了", -1}, {"掉了", -1},
		},
	},
	"structure": {
		objects: []string{"高地塔", "防御塔", "外塔", "中塔", "内塔", "一塔", "二塔", "高地", "水晶", "基地", "塔"},
		setup: []dirPhrase{
			{"不可能被破", +1}, {"不会被破", +1}, {"肯定守住", +1}, {"肯定能守", +1}, {"守得住", +1}, {"能守住", +1},
			{"必守住", +1}, {"守得下", +1}, {"不会丢", +1}, {"丢不了", +1}, {"不可能丢", +1}, {"稳守", +1}, {"能守", +1},
			{"肯定被破", -1}, {"必被破", -1}, {"会被破", -1}, {"要被破", -1}, {"守不住", -1}, {"守不了", -1},
			{"肯定丢", -1}, {"必丢", -1}, {"肯定掉", -1}, {"必掉", -1}, {"必被推", -1}, {"会被推", -1}, {"保不住", -1},
		},
		payoff: []dirPhrase{
			{"守下来了", +1}, {"守住了", +1}, {"守下来", +1}, {"没被破", +1}, {"保住了", +1}, {"没破", +1},
			{"没掉", +1}, {"没丢", +1}, {"还在", +1},
			{"被拆了", -1}, {"被推掉", -1}, {"被推了", -1}, {"推掉了", -1}, {"被破了", -1}, {"破了", -1},
			{"被破", -1}, {"掉了", -1}, {"丢了", -1}, {"被拆", -1},
		},
	},
	"win": {
		objects: []string{"冠军", "决赛", "赛点", "比赛", "这局", "本局", "这把", "胜利"},
		setup: []dirPhrase{
			{"不可能被翻盘", +1}, {"不会被翻盘", +1}, {"不可能输", +1}, {"不会输", +1},
			{"十拿九稳", +1}, {"肯定能赢", +1}, {"赢定了", +1}, {"拿下比赛", +1}, {"拿下这局", +1},
			{"稳赢", +1}, {"必赢", +1}, {"肯定赢", +1}, {"一定赢", +1}, {"必胜", +1}, {"会赢", +1}, {"稳了", +1},
			{"肯定输", -1}, {"一定输", -1}, {"输定了", -1}, {"必输", -1}, {"赢不了", -1}, {"打不过", -1},
			{"会输", -1}, {"翻不了盘", -1},
		},
		payoff: []dirPhrase{
			{"赢了比赛", +1}, {"拿下比赛", +1}, {"赢了", +1}, {"赢下", +1}, {"获胜", +1}, {"翻盘了", +1},
			{"翻盘", +1}, {"逆转", +1}, {"胜了", +1}, {"捧杯", +1}, {"夺冠", +1},
			{"输了比赛", -1}, {"输掉比赛", -1}, {"被翻盘", -1}, {"被逆转", -1}, {"输了", -1}, {"输掉", -1},
			{"败了", -1}, {"凉了", -1}, {"淘汰", -1}, {"出局", -1}, {"崩盘", -1},
		},
	},
}

type dirPhrase struct {
	phrase string
	dir    int
}

type reversalCategoryRules struct {
	objects []string
	setup   []dirPhrase
	payoff  []dirPhrase
}

type phraseHit struct {
	phrase string
	start  int
	end    int
	dir    int
}

type reversalAssertion struct {
	category string
	object   string
	dir      int
	teams    []string
	hasWe    bool
}

func allPhraseHits(text string, phrases []dirPhrase) []phraseHit {
	lower := strings.ToLower(text)
	var raw []phraseHit
	for _, p := range phrases {
		lp := strings.ToLower(p.phrase)
		from := 0
		for from <= len(lower)-len(lp) {
			idx := strings.Index(lower[from:], lp)
			if idx < 0 {
				break
			}
			start := from + idx
			raw = append(raw, phraseHit{phrase: p.phrase, start: start, end: start + len(lp), dir: p.dir})
			from = start + len(lp)
		}
	}
	// Longest phrase wins and suppresses contained shorter phrases (e.g. "没被秒" over "被秒").
	for i := 0; i < len(raw); i++ {
		for j := i + 1; j < len(raw); j++ {
			li, lj := raw[i].end-raw[i].start, raw[j].end-raw[j].start
			if lj > li || (lj == li && raw[j].start < raw[i].start) || (lj == li && raw[j].start == raw[i].start && raw[j].phrase < raw[i].phrase) {
				raw[i], raw[j] = raw[j], raw[i]
			}
		}
	}
	var kept []phraseHit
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
	return kept
}

var reversalCategoryOrder = []string{"survival", "resource", "structure", "win"}

var obligationTokens = []string{"必须", "应该", "应当", "需要", "务必", "非得", "得去", "得拿", "得赢", "得守"}

func hasObligationFrame(text string) bool {
	for _, tok := range obligationTokens {
		if strings.Contains(text, tok) {
			return true
		}
	}
	return false
}

// phraseModifierBefore inspects the local clause immediately before a matched
// phrase. Attempt markers (差点/险些/几乎/未能...) mean the phrase is not a
// completed assertion/outcome; local negators flip the phrase direction (e.g.
// 不能赢 contains positive 能赢 but predicts a loss).
func phraseModifierBefore(text string, startByte int) (negated, attempt bool) {
	if startByte <= 0 || startByte > len(text) {
		return false, false
	}
	rs := []rune(text[:startByte])
	start := len(rs) - 6
	if start < 0 {
		start = 0
	}
	for i := len(rs) - 1; i >= start; i-- {
		if unicode.IsSpace(rs[i]) || strings.ContainsRune("，,。.！!？?；;、：:", rs[i]) {
			start = i + 1
			break
		}
	}
	window := string(rs[start:])
	for _, tok := range []string{"差点儿", "差点", "险些", "差一点", "几乎", "未遂", "没能", "未能", "没有成功"} {
		if strings.Contains(window, tok) {
			return false, true
		}
	}
	for _, tok := range []string{"没有", "不能", "不会", "不可能", "无法", "并未", "尚未", "绝不", "决不", "并不", "没", "不", "未", "别"} {
		if strings.HasSuffix(window, tok) || strings.Contains(window, tok) {
			return true, false
		}
	}
	return false, false
}

func filteredPhraseHits(text string, phrases []dirPhrase) []phraseHit {
	raw := allPhraseHits(text, phrases)
	out := make([]phraseHit, 0, len(raw))
	for _, h := range raw {
		negated, attempt := phraseModifierBefore(text, h.start)
		if attempt {
			continue
		}
		if negated {
			h.dir = -h.dir
		}
		out = append(out, h)
	}
	return out
}

func selectHitFromHits(hits []phraseHit) (phraseHit, int, bool) {
	if len(hits) == 0 {
		return phraseHit{}, 0, false
	}
	dir := hits[0].dir
	for _, h := range hits[1:] {
		if h.dir != dir {
			return phraseHit{}, 0, false
		}
	}
	best := hits[0]
	for _, h := range hits[1:] {
		li, lb := h.end-h.start, best.end-best.start
		if li > lb || (li == lb && h.start < best.start) {
			best = h
		}
	}
	return best, dir, true
}

func selectDirectionalHit(text string, phrases []dirPhrase) (phraseHit, int, bool) {
	return selectHitFromHits(filteredPhraseHits(text, phrases))
}

func assertionSpecificity(category, object string, teams []string) int {
	switch category {
	case "resource", "structure":
		return 3
	case "survival":
		if len(teams) == 1 && object == teams[0] {
			return 1
		}
		return 3
	case "win":
		return 1
	}
	return 0
}

// parseReversalAssertion tries all categories and disambiguates shared phrases
// (for example 十拿九稳) by which concrete object the sentence actually names.
func parseReversalAssertion(seg Segment, setup bool) (reversalAssertion, bool) {
	text := seg.Text
	if setup && hasObligationFrame(text) {
		return reversalAssertion{}, false
	}
	teams := extractTeamSet(text)
	hasWe := hasWePronoun(text)
	bestSpec := -1
	bestLen := 0
	bestStart := 1 << 30
	var best reversalAssertion
	okAny := false
	for _, category := range reversalCategoryOrder {
		rules := reversalCategories[category]
		phrases := rules.payoff
		if setup {
			phrases = rules.setup
		}
		hits := filteredPhraseHits(text, phrases)
		if len(hits) == 0 {
			continue
		}
		hit, dir, ok := selectHitFromHits(hits)
		if !ok {
			return reversalAssertion{}, false
		}
		object, ok := reversalObjectFor(text, category, hit.start)
		if !ok {
			continue
		}
		spec := assertionSpecificity(category, object, teams)
		l := hit.end - hit.start
		if !okAny || spec > bestSpec || (spec == bestSpec && l > bestLen) || (spec == bestSpec && l == bestLen && hit.start < bestStart) {
			best = reversalAssertion{category: category, object: object, dir: dir, teams: teams, hasWe: hasWe}
			bestSpec, bestLen, bestStart = spec, l, hit.start
			okAny = true
		}
	}
	if !okAny {
		return reversalAssertion{}, false
	}
	return best, true
}

var reversalObjectSets = map[string]map[string]struct{}{
	"resource":  toSet(reversalCategories["resource"].objects),
	"structure": toSet(reversalCategories["structure"].objects),
	"win":       toSet(reversalCategories["win"].objects),
}

func toSet(list []string) map[string]struct{} {
	m := make(map[string]struct{}, len(list))
	for _, v := range list {
		m[strings.ToLower(v)] = struct{}{}
	}
	return m
}

func reversalObjectFor(text, category string, phraseStartByte int) (string, bool) {
	teams := extractTeamSet(text)
	if len(teams) > 1 {
		return "", false
	}
	switch category {
	case "resource", "structure":
		allowed := reversalObjectSets[category]
		hits := findLongestTerms(text, tacticalObjectLex)
		seen := map[string]struct{}{}
		var objs []string
		for _, h := range hits {
			if _, ok := allowed[h.term]; !ok {
				continue
			}
			if _, ok := seen[h.term]; ok {
				continue
			}
			seen[h.term] = struct{}{}
			objs = append(objs, h.term)
		}
		if len(objs) != 1 {
			return "", false
		}
		return objs[0], true
	case "win":
		if len(teams) == 1 {
			return teams[0], true
		}
		allowed := reversalObjectSets["win"]
		hits := findLongestTerms(text, tacticalObjectLex)
		seen := map[string]struct{}{}
		var objs []string
		for _, h := range hits {
			if _, ok := allowed[h.term]; !ok {
				continue
			}
			if _, ok := seen[h.term]; ok {
				continue
			}
			seen[h.term] = struct{}{}
			objs = append(objs, h.term)
		}
		if len(objs) == 1 {
			return objs[0], true
		}
		// Match-context words may not be in tacticalObjectLex; scan directly.
		lower := strings.ToLower(text)
		for _, term := range reversalCategories["win"].objects {
			if strings.Contains(lower, strings.ToLower(term)) {
				if len(objs) > 0 && objs[0] != term {
					return "", false
				}
				objs = append([]string{term}, objs...)
			}
		}
		if len(objs) == 1 {
			return objs[0], true
		}
		return "", false
	case "survival":
		subj := subjectBeforePhrase(text, phraseStartByte)
		if subj != "" && !isAmbiguousSubject(subj) {
			return subj, true
		}
		if len(teams) == 1 {
			return teams[0], true
		}
		return "", false
	}
	return "", false
}

var subjectTrimTokens = []string{
	"这一波", "这个位置", "这波", "现在", "此时", "这边", "那边", "这里", "那里", "位置",
	"我觉得", "我感觉", "我看", "我认为", "感觉", "觉得", "应该", "肯定", "一定", "绝对", "基本",
	"已经", "刚刚", "刚才", "马上", "赶紧", "直接", "只要", "如果", "因为", "所以", "然后",
	"但是", "而且", "不过", "我跟你说", "跟你说", "你看", "大家看", "注意", "兄弟们",
	"我们", "咱们", "我方", "你们", "他们", "哥哥", "这个", "那个", "没有", "没能",
}

var subjectKeepDouble = map[string]bool{"哥哥": true}

func subjectBeforePhrase(text string, phraseStartByte int) string {
	if phraseStartByte > len(text) {
		phraseStartByte = len(text)
	}
	prefix := text[:phraseStartByte]
	// Cut at the last punctuation or whitespace.
	cut := 0
	for i, r := range prefix {
		if unicode.IsSpace(r) || strings.ContainsRune("，,。.！!？?；;、：:", r) {
			cut = i + len(string(r))
		}
	}
	prefix = prefix[cut:]
	prefix = strings.TrimSpace(prefix)
	changed := true
	for changed && prefix != "" {
		changed = false
		for _, tok := range subjectTrimTokens {
			if subjectKeepDouble[tok] {
				continue
			}
			if strings.HasPrefix(prefix, tok) {
				prefix = strings.TrimSpace(strings.TrimPrefix(prefix, tok))
				changed = true
			}
			if strings.HasSuffix(prefix, tok) {
				prefix = strings.TrimSpace(strings.TrimSuffix(prefix, tok))
				changed = true
			}
		}
		lowerPrefix := strings.ToLower(prefix)
		for _, team := range tacticalTeamLex {
			if strings.HasPrefix(lowerPrefix, team) {
				prefix = strings.TrimSpace(prefix[len(team):])
				lowerPrefix = strings.ToLower(prefix)
				changed = true
			}
			if strings.HasSuffix(lowerPrefix, team) {
				prefix = strings.TrimSpace(prefix[:len(prefix)-len(team)])
				lowerPrefix = strings.ToLower(prefix)
				changed = true
			}
		}
	}
	rs := []rune(prefix)
	// Trim leading/trailing particles and connectors.
	trimSet := setOfRunes("的了着就都也还被给让在是要会能啊吧吗呢和与跟把对向从")
	for len(rs) > 0 && trimSet[rs[0]] {
		rs = rs[1:]
	}
	for len(rs) > 0 && trimSet[rs[len(rs)-1]] {
		rs = rs[:len(rs)-1]
	}
	if len(rs) == 0 {
		return ""
	}
	if len(rs) > 4 {
		rs = rs[len(rs)-4:]
	}
	return string(rs)
}

func setOfRunes(s string) map[rune]bool {
	m := map[rune]bool{}
	for _, r := range s {
		m[r] = true
	}
	return m
}

func isAmbiguousSubject(s string) bool {
	switch s {
	case "", "他", "她", "它", "这", "那", "这波", "个人", "有人", "大家", "对面", "对方", "敌人", "我们", "你们", "他们":
		return true
	}
	return false
}

func parseReversalPair(setup, payoff Segment) (reversalAssertion, reversalAssertion, bool) {
	if !setup.IsUsable() || !payoff.IsUsable() || !setup.CleanStart || !setup.CleanEnd || !payoff.CleanStart || !payoff.CleanEnd {
		return reversalAssertion{}, reversalAssertion{}, false
	}
	if strings.TrimSpace(setup.Text) == "" || strings.TrimSpace(payoff.Text) == "" {
		return reversalAssertion{}, reversalAssertion{}, false
	}
	if len(validRunes(setup.Text)) < ReversalMinSetupChars {
		return reversalAssertion{}, reversalAssertion{}, false
	}
	for _, text := range []string{setup.Text, payoff.Text} {
		if hasUncertainFrame(text) || hasDoubleNegation(text) {
			return reversalAssertion{}, reversalAssertion{}, false
		}
	}
	sa, ok := parseReversalAssertion(setup, true)
	if !ok {
		return reversalAssertion{}, reversalAssertion{}, false
	}
	pa, ok := parseReversalAssertion(payoff, false)
	if !ok {
		return reversalAssertion{}, reversalAssertion{}, false
	}
	if sa.category != pa.category || sa.dir == pa.dir || sa.object != pa.object || sa.object == "" {
		return reversalAssertion{}, reversalAssertion{}, false
	}
	if !reversalSubjectsCompatible(setup, payoff, sa, pa) {
		return reversalAssertion{}, reversalAssertion{}, false
	}
	return sa, pa, true
}

func reversalSubjectsCompatible(setup, payoff Segment, sa, pa reversalAssertion) bool {
	if len(sa.teams) > 0 && len(pa.teams) > 0 && !sharedTeams(sa.teams, pa.teams) {
		return false
	}
	if sa.category != "win" && locationsConflict(extractLocations(setup.Text), extractLocations(payoff.Text)) {
		return false
	}
	if setup.CasterID == payoff.CasterID {
		return true
	}
	shared := sharedTeams(sa.teams, pa.teams)
	if sa.hasWe && pa.hasWe && !shared {
		return false
	}
	if sa.category == "win" && !shared {
		return false
	}
	if sa.category == "resource" {
		// A unique resource with explicitly opposite ownership is sufficient.
		if !sa.hasWe && !pa.hasWe {
			return true
		}
		if shared || hasOppositeOwnership(payoff.Text) || hasOppositeOwnership(setup.Text) {
			return true
		}
		return false
	}
	if (sa.hasWe || pa.hasWe) && !shared {
		return false
	}
	return true
}

func hasOppositeOwnership(text string) bool {
	for _, tok := range []string{"对面", "对方", "敌方", "被抢", "被对面", "被偷", "被反"} {
		if strings.Contains(text, tok) {
			return true
		}
	}
	return false
}
