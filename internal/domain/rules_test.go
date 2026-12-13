package domain

import "testing"

func TestJudgeCanAccessCategoryExplicitAllAllowed(t *testing.T) {
	jAll := Judge{ID: 1, AllCategoriesAllowed: true, AllowedCategoryIDs: []int64{}}
	if !JudgeCanAccessCategory(jAll, 99) {
		t.Fatal("judge with AllCategoriesAllowed=true should access any category")
	}

	jNone := Judge{ID: 2, AllCategoriesAllowed: false, AllowedCategoryIDs: []int64{}}
	if JudgeCanAccessCategory(jNone, 1) {
		t.Fatal("judge with AllCategoriesAllowed=false and empty list must NOT access category")
	}

	jRestricted := Judge{ID: 3, AllCategoriesAllowed: false, AllowedCategoryIDs: []int64{2, 5}}
	if !JudgeCanAccessCategory(jRestricted, 2) || JudgeCanAccessCategory(jRestricted, 3) {
		t.Fatalf("unexpected category access result for %+v", jRestricted)
	}
}

func TestCountValidScoreValuesAndFeasibility(t *testing.T) {
	// Integer 1..2 => exactly 2 values (1, 2).
	if got := CountValidScoreValues(100, 200, ScoreTypeInteger); got != 2 {
		t.Fatalf("expected 2 integer values in 1..2, got %d", got)
	}
	// Decimal only in 1.00..2.00 => 101 total slots minus 2 integers = 99 decimal values.
	if got := CountValidScoreValues(100, 200, ScoreTypeDecimal); got != 99 {
		t.Fatalf("expected 99 decimal values in 1..2, got %d", got)
	}
	// Integer + decimal in 1.00..2.00 => 101 values.
	if got := CountValidScoreValues(100, 200, ScoreTypeIntegerDecimal); got != 101 {
		t.Fatalf("expected 101 total values in 1..2, got %d", got)
	}
	// Decimal only inside 0.01..0.99 => 99 decimal values (no integers).
	if got := CountValidScoreValues(1, 99, ScoreTypeInteger); got != 0 {
		t.Fatalf("expected 0 integer values in 0.01..0.99, got %d", got)
	}
	if got := CountValidScoreValues(-150, 150, ScoreTypeInteger); got != 3 {
		t.Fatalf("expected 3 integers (-1, 0, 1) in -1.5..1.5, got %d", got)
	}

	// Feasibility: 3 participants, integer 1..2 without duplicates => rejected!
	badScoreRule := EffectiveRule{
		Mode:                 ScoringModeScore,
		ScoreMin:             100,
		ScoreMax:             200,
		ScoreValueType:       ScoreTypeInteger,
		AllowDuplicateScores: false,
	}
	if err := ValidateScoreRuleFeasibility(badScoreRule, 3); err == nil {
		t.Fatal("expected infeasibility error for 3 participants with 2 distinct integer scores")
	}
	badScoreRule.AllowDuplicateScores = true
	if err := ValidateScoreRuleFeasibility(badScoreRule, 3); err != nil {
		t.Fatalf("expected duplicate-allowed rule to pass, got: %v", err)
	}

	// Feasibility: range has 0 valid integers (1.10..1.90 integer-only) => rejected even with 0 participants!
	emptyIntRule := EffectiveRule{
		Mode:           ScoringModeScore,
		ScoreMin:       110,
		ScoreMax:       190,
		ScoreValueType: ScoreTypeInteger,
	}
	if err := ValidateScoreRuleFeasibility(emptyIntRule, 0); err == nil {
		t.Fatal("expected error when no valid integer exists in 1.10..1.90")
	}

	// Feasibility: vote select count > participant count => rejected when participantCount > 0.
	voteRule := EffectiveRule{
		Mode:            ScoringModeVote,
		VoteSelectCount: 3,
	}
	if err := ValidateScoreRuleFeasibility(voteRule, 2); err == nil {
		t.Fatal("expected error when vote_select_count > participantCount")
	}
	if err := ValidateScoreRuleFeasibility(voteRule, 3); err != nil {
		t.Fatalf("expected vote_select_count == participantCount to pass, got: %v", err)
	}
}
