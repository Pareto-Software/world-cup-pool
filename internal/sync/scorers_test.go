package sync

import (
	"testing"

	"github.com/oyvhov/world-cup-pool/internal/topscorer"
)

func TestAggregateScorersRanksByGoalsThenName(t *testing.T) {
	matches := []ofLiveMatch{
		{
			Team1:  "France",
			Team2:  "England",
			Goals1: []ofGoal{{Name: "Kylian Mbappé"}, {Name: "Kylian Mbappé"}},
			Goals2: []ofGoal{{Name: "Harry Kane"}},
		},
		{
			Team1:  "France",
			Team2:  "Brazil",
			Goals1: []ofGoal{{Name: "Kylian Mbappé"}},
			Goals2: []ofGoal{{Name: "Vinícius Júnior"}},
		},
	}

	got := aggregateScorers(matches)

	want := []topscorer.OpenfootballScorer{
		{Name: "Kylian Mbappé", TeamName: "France", Goals: 3, Rank: 1},
		{Name: "Harry Kane", TeamName: "England", Goals: 1, Rank: 2},
		{Name: "Vinícius Júnior", TeamName: "Brazil", Goals: 1, Rank: 3},
	}

	assertScorers(t, got, want)
}

func TestAggregateScorersExcludesOwnGoalsCountsPenalties(t *testing.T) {
	matches := []ofLiveMatch{
		{
			Team1: "Mexico",
			Team2: "South Africa",
			// One open-play goal + one penalty for Mexico (both count).
			Goals1: []ofGoal{{Name: "Raúl Jiménez"}, {Name: "Raúl Jiménez", Penalty: true}},
			// An own goal credited to South Africa's array, scored by a Mexican
			// player — must NOT be counted for anyone.
			Goals2: []ofGoal{{Name: "César Montes", OwnGoal: true}},
		},
	}

	got := aggregateScorers(matches)

	want := []topscorer.OpenfootballScorer{
		{Name: "Raúl Jiménez", TeamName: "Mexico", Goals: 2, Rank: 1},
	}

	assertScorers(t, got, want)
}

func assertScorers(t *testing.T, got, want []topscorer.OpenfootballScorer) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d scorers, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("scorer[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}
