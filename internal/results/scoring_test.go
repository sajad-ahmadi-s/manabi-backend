package results

import (
	"math/big"
	"testing"
)

func TestCalculateUsesExactNegativeMarking(t *testing.T) {
	result, err := Calculate(
		map[int]int{1: 0, 2: 1, 3: 2},
		map[int]int{1: 0, 2: 0, 3: 2, 4: 3},
		ScoringSettings{QuestionCount: 4, NegativeMarkNumerator: 1, NegativeMarkDenominator: 3},
	)
	if err != nil {
		t.Fatalf("Calculate() error = %v", err)
	}
	if result.Value.Cmp(big.NewRat(5, 3)) != 0 || result.Correct != 2 || result.Wrong != 1 || result.Unanswered != 1 {
		t.Fatalf("Calculate() = %#v, want 2 correct, 1 wrong, 1 unanswered, score 5/3", result)
	}
}

func TestAssignCompetitionRanksUsesUnroundedScores(t *testing.T) {
	ranked := AssignCompetitionRanks([]RankedResult{
		{AttemptID: "c", Score: big.NewRat(19, 10)},
		{AttemptID: "b", Score: big.NewRat(2, 1)},
		{AttemptID: "a", Score: big.NewRat(2, 1)},
		{AttemptID: "d", Score: big.NewRat(1, 1)},
	})
	if ranked[0].Rank != 1 || ranked[1].Rank != 1 || ranked[2].Rank != 3 || ranked[3].Rank != 4 {
		t.Fatalf("AssignCompetitionRanks() = %#v, want competition ranks", ranked)
	}
}

func TestDisplayRoundingDoesNotCreateTies(t *testing.T) {
	ranked := AssignCompetitionRanks([]RankedResult{{AttemptID: "lower", Score: big.NewRat(1001, 1000)}, {AttemptID: "higher", Score: big.NewRat(1002, 1000)}})
	if ranked[0].Score.FloatString(2) != ranked[1].Score.FloatString(2) || ranked[0].AttemptID != "higher" || ranked[0].Rank != 1 || ranked[1].Rank != 2 {
		t.Fatalf("display tie affected ranks: %+v", ranked)
	}
	if got := percentageString(big.NewRat(-100, 9)); got != "-11.11110000" {
		t.Fatalf("stored percentage: %s", got)
	}
}
