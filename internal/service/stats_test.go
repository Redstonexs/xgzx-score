package service

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/Redstonexs/xgzx-score/internal/domain"
	"github.com/Redstonexs/xgzx-score/internal/store"
	_ "modernc.org/sqlite"
)

func openServiceTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite memory failed: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("migrate failed: %v", err)
	}
	if _, err := st.EnsureDefaultSiteConfig(ctx, "admin123"); err != nil {
		t.Fatalf("seed site config failed: %v", err)
	}
	return st
}

func TestApplyExtremeRuleAndStats(t *testing.T) {
	p := domain.Participant{ID: 1, Name: "选手A", SortOrder: 1, Unit: "文学院"}
	rule := domain.EffectiveRule{
		Mode:                 domain.ScoringModeScore,
		ExcludeExtremeScores: true,
		ExcludeLowestCount:   1,
		ExcludeHighestCount:  2,
	}

	// Ported from ujn-score ScoreRuleTests.test_calculation_drops_configured_extreme_counts
	raw := []domain.CentiScore{7000, 8000, 9000, 9500, 10000}
	stat := CalculateParticipantStat(p, raw, nil, rule)
	if stat == nil {
		t.Fatal("expected non-nil stat")
	}
	if !stat.RuleApplied {
		t.Fatal("expected rule applied")
	}
	if len(stat.DroppedLows) != 1 || stat.DroppedLows[0] != 7000 {
		t.Fatalf("unexpected dropped lows: %v", stat.DroppedLows)
	}
	if len(stat.DroppedHighs) != 2 || stat.DroppedHighs[0] != 9500 || stat.DroppedHighs[1] != 10000 {
		t.Fatalf("unexpected dropped highs: %v", stat.DroppedHighs)
	}
	if stat.EffectiveCount != 2 || stat.Total != 17000 || stat.Average != 8500 {
		t.Fatalf("unexpected stat totals: %+v", stat)
	}

	// Ported from ScoreRuleTests.test_calculation_keeps_scores_when_not_enough_scores_remain
	rawShort := []domain.CentiScore{8000, 9000, 10000}
	statShort := CalculateParticipantStat(p, rawShort, nil, rule)
	if statShort.RuleApplied || len(statShort.DroppedLows) != 0 || len(statShort.DroppedHighs) != 0 {
		t.Fatalf("expected extreme rule not applied when count <= drop count: %+v", statShort)
	}
	if statShort.EffectiveCount != 3 || statShort.Total != 27000 {
		t.Fatalf("unexpected short totals: %+v", statShort)
	}
}

func TestBuildScoreboardSnapshotScoreAndVote(t *testing.T) {
	st := openServiceTestStore(t)
	ctx := context.Background()

	cfg, err := st.GetSiteConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ExcludeExtremeScores = true
	cfg.ExcludeLowestCount = 2
	cfg.ExcludeHighestCount = 2
	if err := st.UpdateSiteConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	catScore, err := st.CreateCategory(ctx, domain.Category{Name: "综合素质", SortOrder: 1})
	if err != nil {
		t.Fatal(err)
	}
	catVote, err := st.CreateCategory(ctx, domain.Category{
		Name:            "最佳人气",
		SortOrder:       2,
		ScoringMode:     domain.ScoringModeVote,
		VoteSelectCount: ptrInt(1),
	})
	if err != nil {
		t.Fatal(err)
	}

	pA, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: catScore.ID, Name: "选手A", SortOrder: 1, Unit: "文学院"})
	pV1, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: catVote.ID, Name: "候选1", SortOrder: 1})
	pV2, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: catVote.ID, Name: "候选2", SortOrder: 2})

	judges, err := st.BatchCreateJudges(ctx, nil, 5, "评委")
	if err != nil {
		t.Fatal(err)
	}
	// Restrict judge 5 to score category only.
	if err := st.BatchUpdateJudgePermissions(ctx, []int64{judges[4].ID}, []int64{catScore.ID}, false); err != nil {
		t.Fatal(err)
	}

	rawScores := []domain.CentiScore{300, 500, 5100, 8700, 10000}
	for i, j := range judges {
		if err := st.SaveJudgeScores(ctx, j.ID, catScore.ID, []domain.Score{
			{JudgeID: j.ID, ParticipantID: pA.ID, Score: rawScores[i]},
		}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 3; i++ {
		if err := st.SaveJudgeVotes(ctx, judges[i].ID, catVote.ID, []int64{pV1.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SaveJudgeVotes(ctx, judges[3].ID, catVote.ID, []int64{pV2.ID}); err != nil {
		t.Fatal(err)
	}

	snap, err := BuildScoreboardSnapshot(ctx, st)
	if err != nil {
		t.Fatalf("BuildScoreboardSnapshot failed: %v", err)
	}

	if len(snap.Categories) != 2 {
		t.Fatalf("expected 2 categories, got %d", len(snap.Categories))
	}
	scCat := snap.Categories[0]
	if len(scCat.ScoreRankings) != 1 {
		t.Fatalf("expected 1 score ranking, got %d", len(scCat.ScoreRankings))
	}
	r0 := scCat.ScoreRankings[0]
	if r0.Count != 5 || r0.EffectiveCount != 1 || r0.Total != 5100 {
		t.Fatalf("unexpected ranking stat: %+v", r0)
	}
	if len(r0.DroppedLows) != 2 || r0.DroppedLows[0] != 300 || r0.DroppedLows[1] != 500 {
		t.Fatalf("unexpected dropped lows: %v", r0.DroppedLows)
	}
	if len(r0.DroppedHighs) != 2 || r0.DroppedHighs[0] != 8700 || r0.DroppedHighs[1] != 10000 {
		t.Fatalf("unexpected dropped highs: %v", r0.DroppedHighs)
	}

	vCat := snap.Categories[1]
	if len(vCat.VoteRankings) != 2 {
		t.Fatalf("expected 2 vote rankings, got %d", len(vCat.VoteRankings))
	}
	if vCat.VoteRankings[0].ParticipantID != pV1.ID || vCat.VoteRankings[0].VoteCount != 3 || vCat.VoteRankings[0].VoteRate != "75.00%" {
		t.Fatalf("unexpected top vote ranking: %+v", vCat.VoteRankings[0])
	}
	// Judge 5 was excluded from vote category, so ExpectedSubmissions = 5 (score) + 4 (vote) = 9.
	if snap.Summary.ExpectedSubmissions != 9 || snap.Summary.CompletedSubmissions != 9 {
		t.Fatalf("unexpected summary submissions: %+v", snap.Summary)
	}
}

func TestEmptyVoteCategoryExcludedFromExpectedSubmissions(t *testing.T) {
	st := openServiceTestStore(t)
	ctx := context.Background()

	_, _ = st.CreateCategory(ctx, domain.Category{
		Name:        "空投票组",
		ScoringMode: domain.ScoringModeVote,
	})
	_, _ = st.BatchCreateJudges(ctx, []string{"评委1", "评委2"}, 0, "")

	snap, err := BuildScoreboardSnapshot(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Summary.ExpectedSubmissions != 0 || snap.Summary.CompletedSubmissions != 0 {
		t.Fatalf("empty vote category should not add expected submissions, got %+v", snap.Summary)
	}
}

func TestUnsubmittedAndMismatchedRecordsExcludedFromOfficialRankings(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy_stats.db")
	st, err := store.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnsureDefaultSiteConfig(ctx, "admin123"); err != nil {
		t.Fatal(err)
	}

	scCat, _ := st.CreateCategory(ctx, domain.Category{Name: "异常评分", SortOrder: 1, ScoringMode: domain.ScoringModeScore})
	sp1, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: scCat.ID, Name: "S1", SortOrder: 1})
	sp2, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: scCat.ID, Name: "S2", SortOrder: 2})
	sp3, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: scCat.ID, Name: "S3", SortOrder: 3})

	sel := 2
	vtCat, _ := st.CreateCategory(ctx, domain.Category{Name: "异常投票", SortOrder: 2, ScoringMode: domain.ScoringModeVote, VoteSelectCount: &sel})
	vp1, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: vtCat.ID, Name: "V1", SortOrder: 1})
	_, _ = st.CreateParticipant(ctx, domain.Participant{CategoryID: vtCat.ID, Name: "V2", SortOrder: 2})

	judges, _ := st.BatchCreateJudges(ctx, []string{"异常评委", "正常评委"}, 0, "")
	badJ := judges[0]
	goodJ := judges[1]

	// Valid submission from goodJ in scCat.
	cfg, err := st.GetSiteConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	scParts := []domain.Participant{sp1, sp2, sp3}
	scVer := domain.CategoryVersion(ResolveEffectiveRule(cfg, scCat, len(scParts)), scParts)
	if _, _, err := st.SubmitJudgeScoresTx(ctx, goodJ.Token, scCat.ID, []store.ScoreSubmitEntry{
		{ParticipantID: sp1.ID, Score: ptrCenti(7000)},
		{ParticipantID: sp2.ID, Score: ptrCenti(7500)},
		{ParticipantID: sp3.ID, Score: ptrCenti(8500)},
	}, scVer); err != nil {
		t.Fatal(err)
	}

	// Inject raw unsubmitted partial scores (2/3) and partial vote (1/2) directly as left by skipped legacy migration,
	// plus a mode-mismatched submission row in vtCat.
	rawDB, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	if _, err := rawDB.ExecContext(ctx, `INSERT INTO scores (judge_id, category_id, participant_id, score) VALUES (?, ?, ?, 9900), (?, ?, ?, 9800)`,
		badJ.ID, scCat.ID, sp1.ID, badJ.ID, scCat.ID, sp2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.ExecContext(ctx, `INSERT INTO votes (judge_id, category_id, participant_id, vote_order) VALUES (?, ?, ?, 0)`,
		badJ.ID, vtCat.ID, vp1.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.ExecContext(ctx, `INSERT INTO submissions (judge_id, category_id, mode, vote_select_count) VALUES (?, ?, 'score', 0)`,
		goodJ.ID, vtCat.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.ExecContext(ctx, `INSERT INTO votes (judge_id, category_id, participant_id, vote_order) VALUES (?, ?, ?, 0)`,
		goodJ.ID, vtCat.ID, vp1.ID); err != nil {
		t.Fatal(err)
	}

	snap, err := BuildScoreboardSnapshot(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Summary.CompletedSubmissions != 1 {
		t.Fatalf("expected only 1 valid completed submission, got %d", snap.Summary.CompletedSubmissions)
	}

	// Verify official scCat rankings ignore badJ's raw 99/98 scores and ScoresByJudge omits badJ, while JudgeProgress retains HasRecords=true.
	scBoard := snap.Categories[0]
	for _, r := range scBoard.ScoreRankings {
		if r.ParticipantID == sp1.ID && (r.Total != 7000 || r.Count != 1) {
			t.Fatalf("expected sp1 total=70.00 count=1 (ignoring unsubmitted 99.00), got %+v", r)
		}
	}
	if _, ok := scBoard.ScoresByJudge[badJ.ID]; ok {
		t.Fatalf("expected unsubmitted badJ omitted from ScoresByJudge detail export")
	}
	if !scBoard.JudgeProgress[0].HasRecords || scBoard.JudgeProgress[0].Submitted || scBoard.JudgeProgress[0].CompletedCount != 2 {
		t.Fatalf("expected badJ flagged in JudgeProgress with HasRecords=true CompletedCount=2 Submitted=false, got %+v", scBoard.JudgeProgress[0])
	}

	// Verify official vtCat rankings ignore both unsubmitted badJ vote and mode-mismatched goodJ vote.
	vtBoard := snap.Categories[1]
	for _, r := range vtBoard.VoteRankings {
		if r.VoteCount != 0 {
			t.Fatalf("expected 0 valid votes in vtCat, got %+v", r)
		}
	}
	if len(vtBoard.VotesByJudge) != 0 {
		t.Fatalf("expected empty VotesByJudge when no valid vote submissions exist, got %+v", vtBoard.VotesByJudge)
	}
}

func TestRound4ScoreHubEpochAndVersion(t *testing.T) {
	st := openServiceTestStore(t)
	ctx := context.Background()
	hub := NewScoreHub()

	snap0, raw0, ver0, err := hub.GetSnapshot(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if snap0.Epoch == "" || snap0.Version != 0 || ver0 != 0 {
		t.Fatalf("expected non-empty epoch and version=0, got epoch=%q snapVer=%d ver=%d", snap0.Epoch, snap0.Version, ver0)
	}

	hub.Notify()
	snap1, raw1, ver1, err := hub.GetSnapshot(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if snap1.Epoch != snap0.Epoch || snap1.Version != 1 || ver1 != 1 || len(raw0) == 0 || len(raw1) == 0 {
		t.Fatalf("expected same epoch and monotonic version=1, got epoch0=%q epoch1=%q snapVer=%d ver=%d", snap0.Epoch, snap1.Epoch, snap1.Version, ver1)
	}
	restarted, _, _, err := NewScoreHub().GetSnapshot(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.Epoch <= snap1.Epoch || restarted.Version != 0 {
		t.Fatalf("new hub must start a later epoch at version 0, got %s/%d", restarted.Epoch, restarted.Version)
	}
}

func ptrInt(v int) *int { return &v }
func ptrCenti(v domain.CentiScore) *domain.CentiScore { return &v }
