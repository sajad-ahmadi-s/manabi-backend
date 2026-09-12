// Package results owns deterministic scoring, ranking, and release rules.
package results

import (
	"errors"
	"math/big"
	"sort"
)

var ErrInvalidScoringInput = errors.New("invalid scoring input")

// ScoringSettings are frozen with the exam when it opens.
type ScoringSettings struct {
	QuestionCount           int
	NegativeMarkNumerator   int64
	NegativeMarkDenominator int64
}

// Score is an exact objective-exam result. Fractions avoid ranking errors from
// floating-point rounding; display formatting occurs only at the API boundary.
type Score struct {
	Correct    int
	Wrong      int
	Unanswered int
	Value      *big.Rat
	Maximum    *big.Rat
	Percentage *big.Rat
}

// Calculate scores the supplied answer map using the frozen answer key.
func Calculate(answers, answerKey map[int]int, settings ScoringSettings) (Score, error) {
	if settings.QuestionCount <= 0 || settings.NegativeMarkNumerator < 0 || settings.NegativeMarkDenominator <= 0 || len(answerKey) != settings.QuestionCount {
		return Score{}, ErrInvalidScoringInput
	}
	for question := 1; question <= settings.QuestionCount; question++ {
		if option, exists := answerKey[question]; !exists || option < 0 || option > 3 {
			return Score{}, ErrInvalidScoringInput
		}
	}

	result := Score{Maximum: big.NewRat(int64(settings.QuestionCount), 1)}
	for question := 1; question <= settings.QuestionCount; question++ {
		answer, answered := answers[question]
		if !answered {
			result.Unanswered++
			continue
		}
		if answer < 0 || answer > 3 {
			return Score{}, ErrInvalidScoringInput
		}
		if answer == answerKey[question] {
			result.Correct++
		} else {
			result.Wrong++
		}
	}

	result.Value = big.NewRat(int64(result.Correct), 1)
	penalty := big.NewRat(settings.NegativeMarkNumerator*int64(result.Wrong), settings.NegativeMarkDenominator)
	result.Value.Sub(result.Value, penalty)
	result.Percentage = new(big.Rat).Mul(new(big.Rat).Quo(result.Value, result.Maximum), big.NewRat(100, 1))
	return result, nil
}

// RankedResult has the immutable competition rank assigned at finalization.
type RankedResult struct {
	AttemptID string
	Score     *big.Rat
	Rank      int
}

// AssignCompetitionRanks ranks exact, eligible main-attempt scores as
// 1, 2, 2, 4. Attempt ID is only a deterministic display-order tie breaker.
func AssignCompetitionRanks(results []RankedResult) []RankedResult {
	ranked := append([]RankedResult(nil), results...)
	sort.Slice(ranked, func(left, right int) bool {
		comparison := ranked[left].Score.Cmp(ranked[right].Score)
		if comparison == 0 {
			return ranked[left].AttemptID < ranked[right].AttemptID
		}
		return comparison > 0
	})
	for index := range ranked {
		if index == 0 || ranked[index].Score.Cmp(ranked[index-1].Score) != 0 {
			ranked[index].Rank = index + 1
		} else {
			ranked[index].Rank = ranked[index-1].Rank
		}
	}
	return ranked
}
