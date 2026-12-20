package domain

import (
	"math"
	"testing"
)

func uniformGroups(p float64) ([]GroupMastery, map[string]float64) {
	weights := map[string]float64{}
	var groups []GroupMastery
	for _, g := range TopicGroups {
		weights[g.Key] = 1
		groups = append(groups, GroupMastery{Key: g.Key, Mastery: p})
	}
	return groups, weights
}

func TestExamCompositionSumsToTotal(t *testing.T) {
	weights := map[string]float64{"signs": 0.31, "intersections": 0.22, "signals": 0.17, "general": 0.3}
	c := ExamComposition(weights, 20)
	sum := 0
	for _, n := range c {
		sum += n
	}
	if sum != 20 {
		t.Fatalf("composition sums to %d, want 20: %v", sum, c)
	}
	if c["signs"] != 6 || c["general"] != 6 {
		t.Fatalf("unexpected composition %v", c)
	}
}

func TestPassProbabilityMatchesBinomial(t *testing.T) {
	groups, weights := uniformGroups(0.9)
	comp := ExamComposition(weights, 20)
	// P(Bin(20, 0.9) >= 18) = 0.676927...
	got := PassProbability(groups, comp, 18)
	if math.Abs(got-0.6769) > 0.0005 {
		t.Fatalf("PassProbability = %.4f, want ~0.6769", got)
	}

	sure, _ := uniformGroups(1)
	if p := PassProbability(sure, comp, 18); p < 0.9999 {
		t.Fatalf("perfect learner passes with %.4f", p)
	}
	guess, _ := uniformGroups(0.5)
	if p := PassProbability(guess, comp, 18); p > 0.001 {
		t.Fatalf("a coin-flipper passes with %.4f", p)
	}
}

func TestGroupsFromTopicsAndLevels(t *testing.T) {
	groups := GroupsFromTopics([]TopicAnswers{
		{Category: "signs_warning", Answered: 8, Correct: 8},
		{Category: "signs_priority", Answered: 2, Correct: 2},
		{Category: "intersections_general", Answered: 4, Correct: 0},
		{Category: "not_a_topic", Answered: 50, Correct: 0},
	}, map[string]float64{"signs": 0.5})

	if len(groups) != len(TopicGroups) {
		t.Fatalf("got %d groups, want %d", len(groups), len(TopicGroups))
	}
	signs, inter, signals := groups[0], groups[1], groups[2]
	if signs.Answered != 10 || signs.Level != LevelStrong || signs.Weight != 0.5 {
		t.Fatalf("signs = %+v", signs)
	}
	if inter.Level != LevelWeak {
		t.Fatalf("intersections = %+v", inter)
	}
	// Overall 10/14 right, (10+1)/(14+2): an untouched group is assumed that good.
	if signals.Level != LevelUnknown || math.Abs(signals.Mastery-0.688) > 0.001 {
		t.Fatalf("an untouched group should be unknown at the overall rate: %+v", signals)
	}
}

func TestPlacementScoresGiveSensiblePassChances(t *testing.T) {
	weights := map[string]float64{}
	for _, g := range TopicGroups {
		weights[g.Key] = 1
	}
	comp := ExamComposition(weights, 20)
	chance := func(rightPerGroup int) float64 {
		var topics []TopicAnswers
		for _, topic := range []string{"signs_warning", "intersections_general", "signals_traffic_lights", "speed",
			"pedestrian_crossings", "general_rules", "towing", "first_aid"} {
			topics = append(topics, TopicAnswers{Category: topic, Answered: 2, Correct: rightPerGroup})
		}
		return PassProbability(GroupsFromTopics(topics, weights), comp, 18)
	}
	if p := chance(2); p < 0.85 {
		t.Fatalf("16/16 on the placement test gives only %.2f", p)
	}
	if p := chance(1); p > 0.05 {
		t.Fatalf("8/16 on the placement test gives %.2f", p)
	}
}
