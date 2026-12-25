package director

import (
	"testing"
)

func ts(caster string, start, end int64, text string) Segment {
	return Segment{
		CasterID: caster, StartMs: start, EndMs: end,
		SourceStart: start, SourceEnd: end,
		Text: text, EnergyScore: 1.2,
		CleanStart: true, CleanEnd: true,
	}
}

func TestAnalyzeTacticalRelationTable(t *testing.T) {
	type tc struct {
		name     string
		prev     Segment
		next     Segment
		kind     string
		bonus    float64
		anchor   string
		redCheck bool
	}
	cases := []tc{
		{
			name: "contrast_resources_diff_wording", kind: RelationContrast, bonus: BonusContrast, anchor: "风暴龙王",
			prev: ts("a", 0, 3000, "这波风暴龙王我们打得太赚了"),
			next: ts("b", 3500, 6500, "对面风暴龙王这一波血亏"),
		},
		{
			name: "contrast_short_same_object", kind: RelationContrast, bonus: BonusContrast, anchor: "开团",
			prev: ts("a", 0, 3000, "这波开团赚了"),
			next: ts("b", 3500, 6500, "这波开团亏了"),
		},
		{
			name: "contrast_teamfight_diff_wording", kind: RelationContrast, bonus: BonusContrast, anchor: "开团",
			prev: ts("a", 0, 3000, "京东这波开团打得太赚了"),
			next: ts("b", 3500, 6500, "这波开团亏惨了太蠢了"),
		},
		{
			name: "same_polarity_neutral", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "京东这波开团打得太赚了"),
			next: ts("b", 3500, 6500, "这波开团真是漂亮得很"),
		},
		{
			name: "shared_role_only_neutral", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "打野这个位置这波赚到了"),
			next: ts("b", 3500, 6500, "打野那个点亏得太厉害了"),
		},
		{
			name: "different_resource_object_neutral", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "风暴龙王这波打得太赚了"),
			next: ts("b", 3500, 6500, "主宰这一波血亏得离谱"),
		},
		{
			name: "negation_words_alone_neutral", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "这波大招已经交了"),
			next: ts("b", 3500, 6500, "这波大招没有交出去"),
		},
		{
			name: "conditional_excluded", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "如果这波开团打得太赚了"),
			next: ts("b", 3500, 6500, "这波开团亏惨了太蠢了"),
		},
		{
			name: "reported_excluded", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "他说这波开团打得太赚了"),
			next: ts("b", 3500, 6500, "这波开团亏惨了太蠢了"),
		},
		{
			name: "rhetorical_excluded", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "这波开团打得太赚了吗"),
			next: ts("b", 3500, 6500, "这波开团亏惨了太蠢了"),
		},
		{
			name: "double_negation_excluded", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "这波开团不是不赚"),
			next: ts("b", 3500, 6500, "这波开团亏惨了太蠢了"),
		},
		{
			name: "mixed_polarity_excluded", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "这波开团打得太赚了但兵线亏了"),
			next: ts("b", 3500, 6500, "这波开团亏惨了太蠢了"),
		},
		{
			name: "opposing_team_conflict_excluded", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "京东这波开团打得太赚了"),
			next: ts("b", 3500, 6500, "微博这一波开团血亏"),
		},
		{
			name: "paraphrase_redundant", kind: RelationRedundant, redCheck: true,
			prev: ts("a", 0, 3000, "白起闪现大招直接秒了对面射手这一波团灭了"),
			next: ts("b", 3500, 6500, "白起闪现大招直接秒了对面射手这波团灭了"),
		},
		{
			name: "raw_bigram_guard_overrides_legacy_negation_zero", kind: RelationRedundant,
			prev: ts("a", 0, 3000, "白起闪现大招秒了对面射手"),
			next: ts("b", 3500, 6500, "白起没闪现大招秒了对面射手"),
		},
		{
			name: "complementary_kill_to_push", kind: RelationComplementary, bonus: BonusComplementary, anchor: "下路",
			prev: ts("a", 0, 3000, "下路团灭对方"),
			next: ts("b", 3500, 6500, "下路趁机带兵线推高地"),
		},
		{
			name: "complementary_resource_to_vision", kind: RelationComplementary, bonus: BonusComplementary, anchor: "视野",
			prev: ts("a", 0, 3000, "风暴龙王已经稳稳拿到了"),
			next: ts("b", 3500, 6500, "接下来把视野布一下"),
		},
		{
			name: "complementary_engage_to_resource", kind: RelationComplementary, bonus: BonusComplementary, anchor: "风暴龙王",
			prev: ts("a", 0, 3000, "先手开团打一波漂亮"),
			next: ts("b", 3500, 6500, "趁势把风暴龙王拿下来"),
		},
		{
			name: "broad_same_domain_not_complementary", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "下路团灭对方"),
			next: ts("b", 3500, 6500, "打野去红区刷野"),
		},
		{
			name: "complementary_needs_pointer_or_shared_object", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "下路团灭对方"),
			next: ts("b", 3500, 6500, "兵线推进高地"),
		},
		{
			name: "gap_zero_allowed_contrast", kind: RelationContrast, bonus: BonusContrast, anchor: "开团",
			prev: ts("a", 0, 3000, "京东这波开团打得太赚了"),
			next: ts("b", 3000, 6000, "这波开团亏惨了太蠢了"),
		},
		{
			name: "gap_8000_allowed_complementary", kind: RelationComplementary, bonus: BonusComplementary, anchor: "下路",
			prev: ts("a", 0, 3000, "下路团灭对方"),
			next: ts("b", 11000, 14000, "下路趁机带兵线推高地"),
		},
		{
			name: "gap_8001_rejected", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "下路团灭对方"),
			next: ts("b", 11001, 14000, "下路趁机带兵线推高地"),
		},
		{
			name: "overlap_gap_rejected", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "下路团灭对方"),
			next: ts("b", 2999, 6000, "下路趁机带兵线推高地"),
		},
		{
			name: "same_caster_rejected", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "下路团灭对方"),
			next: ts("a", 3500, 6500, "下路趁机带兵线推高地"),
		},
		{
			name: "unclean_start_rejected", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "这波风暴龙王我们打得太赚了"),
			next: func() Segment {
				s := ts("b", 3500, 6500, "对面风暴龙王这一波血亏")
				s.CleanStart = false
				return s
			}(),
		},
		{
			name: "unclean_end_rejected", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "这波风暴龙王我们打得太赚了"),
			next: func() Segment {
				s := ts("b", 3500, 6500, "对面风暴龙王这一波血亏")
				s.CleanEnd = false
				return s
			}(),
		},
		{
			name: "ad_rejected", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "这波风暴龙王我们打得太赚了"),
			next: func() Segment {
				s := ts("b", 3500, 6500, "对面风暴龙王这一波血亏")
				s.IsAdOrFiller = true
				return s
			}(),
		},
		{
			name: "official_bleed_rejected", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "这波风暴龙王我们打得太赚了"),
			next: func() Segment {
				s := ts("b", 3500, 6500, "对面风暴龙王这一波血亏")
				s.IsOfficialOnly = true
				return s
			}(),
		},
		{
			name: "too_short_rejected", kind: RelationNeutral,
			prev: ts("a", 0, 3000, "打赚了"),
			next: ts("b", 3500, 6500, "打亏了"),
		},
	}
	for _, c := range cases {
		got := AnalyzeTacticalRelation(c.prev, c.next)
		if got.Kind != c.kind {
			t.Errorf("%s: kind=%q want %q (%+v)", c.name, got.Kind, c.kind, got)
			continue
		}
		if got.Bonus != c.bonus {
			t.Errorf("%s: bonus=%.3f want %.3f", c.name, got.Bonus, c.bonus)
		}
		if c.anchor != "" && got.Anchor != c.anchor {
			t.Errorf("%s: anchor=%q want %q", c.name, got.Anchor, c.anchor)
		}
		if c.redCheck && got.Redundancy == 0 {
			t.Errorf("%s: expected redundancy context", c.name)
		}
	}
}

func TestRawBigramGuardWithLegacyNegationZero(t *testing.T) {
	prev := "白起闪现大招秒了对面射手"
	next := "白起没闪现大招秒了对面射手"
	if RedundancyScore(prev, next) != 0 {
		t.Fatalf("expected legacy negation rule to zero redundancy, got %.3f", RedundancyScore(prev, next))
	}
	if raw := rawBigramSimilarity(prev, next); raw < .72 {
		t.Fatalf("fixture raw bigram %.3f should exceed .72", raw)
	}
	rel := AnalyzeTacticalRelation(ts("a", 0, 3000, prev), ts("b", 3500, 6500, next))
	if rel.Kind != RelationRedundant || rel.Bonus != 0 {
		t.Fatalf("raw bigram guard failed: %+v", rel)
	}
}
