package store

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/Redstonexs/xgzx-score/internal/domain"
	"golang.org/x/crypto/bcrypt"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open("sqlite", ":memory:")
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

func TestSiteConfigAndPasswordVersion(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	cfg, err := st.GetSiteConfig(ctx)
	if err != nil {
		t.Fatalf("GetSiteConfig failed: %v", err)
	}
	if cfg.PasswordVersion != 1 {
		t.Fatalf("expected password_version 1, got %d", cfg.PasswordVersion)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(cfg.AdminPasswordHash), []byte("admin123")); err != nil {
		t.Fatalf("default password mismatch: %v", err)
	}

	newHash, _ := bcrypt.GenerateFromPassword([]byte("newpass456"), bcrypt.DefaultCost)
	ver, err := st.UpdateAdminPassword(ctx, string(newHash))
	if err != nil {
		t.Fatalf("UpdateAdminPassword failed: %v", err)
	}
	if ver != 2 {
		t.Fatalf("expected version 2, got %d", ver)
	}
}

func TestSubmissionsAndPermissions(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	cat, err := st.CreateCategory(ctx, domain.Category{Name: "才艺展示"})
	if err != nil {
		t.Fatalf("CreateCategory failed: %v", err)
	}
	cat2, err := st.CreateCategory(ctx, domain.Category{Name: "演讲答辩", ScoringMode: domain.ScoringModeVote})
	if err != nil {
		t.Fatalf("CreateCategory 2 failed: %v", err)
	}

	p1, err := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "张三", Unit: "计算机学院"})
	if err != nil {
		t.Fatalf("CreateParticipant failed: %v", err)
	}
	p2, err := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat2.ID, Name: "李四"})
	if err != nil {
		t.Fatalf("CreateParticipant 2 failed: %v", err)
	}

	judges, err := st.BatchCreateJudges(ctx, []string{"评委A", "评委B"}, 0, "")
	if err != nil || len(judges) != 2 {
		t.Fatalf("BatchCreateJudges failed: %v", err)
	}

	if err := st.BatchUpdateJudgePermissions(ctx, []int64{judges[0].ID}, []int64{cat.ID}, false); err != nil {
		t.Fatalf("BatchUpdateJudgePermissions failed: %v", err)
	}
	j0, err := st.GetJudgeByToken(ctx, judges[0].Token)
	if err != nil {
		t.Fatalf("GetJudgeByToken failed: %v", err)
	}
	if j0.AllCategoriesAllowed || len(j0.AllowedCategoryIDs) != 1 || j0.AllowedCategoryIDs[0] != cat.ID {
		t.Fatalf("unexpected permissions: %+v", j0)
	}

	err = st.SaveJudgeScores(ctx, j0.ID, cat.ID, []domain.Score{
		{JudgeID: j0.ID, ParticipantID: p1.ID, Score: 9150},
	})
	if err != nil {
		t.Fatalf("SaveJudgeScores failed: %v", err)
	}
	// Duplicate submit should return ErrAlreadySubmitted.
	err = st.SaveJudgeScores(ctx, j0.ID, cat.ID, []domain.Score{
		{JudgeID: j0.ID, ParticipantID: p1.ID, Score: 9200},
	})
	if !errors.Is(err, ErrAlreadySubmitted) {
		t.Fatalf("expected ErrAlreadySubmitted, got %v", err)
	}

	// Vote submission & duplicate check.
	if err := st.SaveJudgeVotes(ctx, judges[1].ID, cat2.ID, []int64{p2.ID}); err != nil {
		t.Fatalf("SaveJudgeVotes failed: %v", err)
	}
	if err := st.SaveJudgeVotes(ctx, judges[1].ID, cat2.ID, []int64{p2.ID}); !errors.Is(err, ErrAlreadySubmitted) {
		t.Fatalf("expected ErrAlreadySubmitted on duplicate vote, got %v", err)
	}

	state, err := st.GetJudgeSubmittedState(ctx, j0.ID)
	if err != nil {
		t.Fatalf("GetJudgeSubmittedState failed: %v", err)
	}
	if len(state.SubmittedCategories) != 1 || state.SubmittedScores[cat.ID][p1.ID] != 9150 {
		t.Fatalf("unexpected submitted state: %+v", state)
	}

	deleted, err := st.DeleteJudgeCategorySubmission(ctx, j0.ID, cat.ID)
	if err != nil || deleted != 1 {
		t.Fatalf("DeleteJudgeCategorySubmission failed: deleted=%d err=%v", deleted, err)
	}
}

func TestBatchImportParticipantsUpsert(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	sum, err := st.BatchImportParticipants(ctx, []domain.ImportParticipantRow{
		{CategoryName: "歌唱组", Name: "张三", SortOrder: 1, Unit: "音乐学院"},
		{CategoryName: "歌唱组", Name: "李四", SortOrder: 2, Unit: "文学院"},
	})
	if err != nil {
		t.Fatalf("first import failed: %v", err)
	}
	if sum.CreatedCategories != 1 || sum.CreatedParticipants != 2 {
		t.Fatalf("unexpected import summary: %+v", sum)
	}

	// Re-importing same participant updates unit instead of duplicating.
	sum2, err := st.BatchImportParticipants(ctx, []domain.ImportParticipantRow{
		{CategoryName: "歌唱组", Name: "张三", SortOrder: 1, Unit: "艺术学院"},
	})
	if err != nil {
		t.Fatalf("second import failed: %v", err)
	}
	if sum2.CreatedParticipants != 0 || sum2.UpdatedParticipants != 1 {
		t.Fatalf("unexpected second import summary: %+v", sum2)
	}
}

func TestEnsureDefaultSiteConfigRandomPassword(t *testing.T) {
	st, err := Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	genPwd, err := st.EnsureDefaultSiteConfig(ctx, "")
	if err != nil {
		t.Fatalf("EnsureDefaultSiteConfig failed: %v", err)
	}
	if genPwd == "" || genPwd == "admin123" {
		t.Fatalf("expected non-default random password, got %q", genPwd)
	}

	cfg, err := st.GetSiteConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(cfg.AdminPasswordHash), []byte(genPwd)); err != nil {
		t.Fatalf("generated password does not match stored bcrypt hash: %v", err)
	}

	// Second call is idempotent and returns empty password.
	gen2, err := st.EnsureDefaultSiteConfig(ctx, "")
	if err != nil || gen2 != "" {
		t.Fatalf("expected idempotent empty generated password on second call, got %q err=%v", gen2, err)
	}
}

func TestLegacySchemaMigrationAndBackfill(t *testing.T) {
	st, err := Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()

	// Create old v1 tables lacking all_categories_allowed, scores.category_id, and submissions.
	legacyDDL := []string{
		`CREATE TABLE site_config (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			site_name TEXT NOT NULL,
			site_subtitle TEXT NOT NULL,
			accent_color TEXT NOT NULL,
			logo_path TEXT NOT NULL,
			base_url TEXT NOT NULL,
			allow_scoring INTEGER NOT NULL,
			scoring_mode TEXT NOT NULL,
			score_min INTEGER NOT NULL,
			score_max INTEGER NOT NULL,
			score_value_type TEXT NOT NULL,
			allow_duplicate_scores INTEGER NOT NULL,
			exclude_extreme_scores INTEGER NOT NULL,
			exclude_lowest_count INTEGER NOT NULL,
			exclude_highest_count INTEGER NOT NULL,
			vote_select_count INTEGER NOT NULL,
			admin_password_hash TEXT NOT NULL,
			password_version INTEGER NOT NULL,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE TABLE categories (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL UNIQUE,
			sort_order INTEGER NOT NULL,
			description TEXT NOT NULL,
			scoring_mode TEXT NOT NULL,
			score_min INTEGER NULL,
			score_max INTEGER NULL,
			score_value_type TEXT NULL,
			allow_duplicate_scores INTEGER NULL,
			exclude_extreme_scores INTEGER NULL,
			exclude_lowest_count INTEGER NULL,
			exclude_highest_count INTEGER NULL,
			vote_select_count INTEGER NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE TABLE participants (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			category_id INTEGER NOT NULL,
			name TEXT NOT NULL,
			sort_order INTEGER NOT NULL,
			unit TEXT NOT NULL,
			description TEXT NOT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY (category_id) REFERENCES categories(id) ON DELETE CASCADE
		)`,
		`CREATE TABLE judges (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			sort_order INTEGER NOT NULL,
			name TEXT NOT NULL,
			token TEXT NOT NULL UNIQUE,
			is_active INTEGER NOT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE TABLE judge_allowed_categories (
			judge_id INTEGER NOT NULL,
			category_id INTEGER NOT NULL,
			PRIMARY KEY (judge_id, category_id),
			FOREIGN KEY (judge_id) REFERENCES judges(id) ON DELETE CASCADE,
			FOREIGN KEY (category_id) REFERENCES categories(id) ON DELETE CASCADE
		)`,
		`CREATE TABLE scores (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			judge_id INTEGER NOT NULL,
			participant_id INTEGER NOT NULL,
			score INTEGER NOT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE (judge_id, participant_id),
			FOREIGN KEY (judge_id) REFERENCES judges(id) ON DELETE CASCADE,
			FOREIGN KEY (participant_id) REFERENCES participants(id) ON DELETE CASCADE
		)`,
		`CREATE TABLE votes (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			judge_id INTEGER NOT NULL,
			category_id INTEGER NOT NULL,
			participant_id INTEGER NOT NULL,
			vote_order INTEGER NOT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE (judge_id, category_id, participant_id),
			FOREIGN KEY (judge_id) REFERENCES judges(id) ON DELETE CASCADE,
			FOREIGN KEY (category_id) REFERENCES categories(id) ON DELETE CASCADE,
			FOREIGN KEY (participant_id) REFERENCES participants(id) ON DELETE CASCADE
		)`,
	}
	for _, stmt := range legacyDDL {
		if _, err := st.db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("legacy DDL failed: %v", err)
		}
	}

	if _, err := st.EnsureDefaultSiteConfig(ctx, "admin123"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO categories (id, name, sort_order, description, scoring_mode) VALUES (1, 'A组', 1, '', 'default'), (2, 'B组', 2, '', 'default')`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO participants (id, category_id, name, sort_order, unit, description) VALUES (1, 1, '甲', 1, '', ''), (2, 2, '乙', 1, '', '')`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO judges (id, sort_order, name, token, is_active) VALUES (1, 1, '全权评委', 'tok-1', 1), (2, 2, '受限评委', 'tok-2', 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO judge_allowed_categories (judge_id, category_id) VALUES (2, 2)`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO scores (judge_id, participant_id, score) VALUES (1, 1, 9300)`); err != nil {
		t.Fatal(err)
	}

	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate on legacy DB failed: %v", err)
	}

	j1, err := st.GetJudgeByID(ctx, 1)
	if err != nil || !j1.AllCategoriesAllowed {
		t.Fatalf("expected judge 1 to remain AllCategoriesAllowed=true, got %+v err=%v", j1, err)
	}
	j2, err := st.GetJudgeByID(ctx, 2)
	if err != nil || j2.AllCategoriesAllowed || len(j2.AllowedCategoryIDs) != 1 || j2.AllowedCategoryIDs[0] != 2 {
		t.Fatalf("expected judge 2 to be AllCategoriesAllowed=false restricted to cat 2, got %+v err=%v", j2, err)
	}

	scores, err := st.ListAllScores(ctx)
	if err != nil || len(scores) != 1 || scores[0].CategoryID != 1 {
		t.Fatalf("expected scores.category_id backfilled to 1, got %+v err=%v", scores, err)
	}

	subs, err := st.ListAllSubmissions(ctx)
	if err != nil || len(subs) != 1 || subs[0].CategoryID != 1 || subs[0].Mode != domain.ScoringModeScore {
		t.Fatalf("expected submissions backfilled, got %+v err=%v", subs, err)
	}

	cat1, err := st.GetCategory(ctx, 1)
	if err != nil || cat1.ScoringMode != domain.ScoringModeScore || !cat1.HasSubmissions {
		t.Fatalf("expected cat 1 frozen to score mode after backfill, got %+v err=%v", cat1, err)
	}
}

func TestConcurrentVoteSubmissionEnforcesSingleSubmissionPerJudgeCategory(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	sel := 1
	cat, _ := st.CreateCategory(ctx, domain.Category{
		Name:            "并发投票",
		ScoringMode:     domain.ScoringModeVote,
		VoteSelectCount: &sel,
	})
	p1, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "选手1"})
	p2, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "选手2"})
	judges, _ := st.BatchCreateJudges(ctx, []string{"评委1"}, 0, "")
	tok := judges[0].Token

	// Two goroutines race to vote for DIFFERENT participants for the same (judge, category).
	catVer := catVersionForTest(t, st, cat.ID)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, pid := range []int64{p1.ID, p2.ID} {
		wg.Add(1)
		go func(targetPID int64) {
			defer wg.Done()
			_, _, err := st.SubmitJudgeVotesTx(ctx, tok, cat.ID, []int64{targetPID}, catVer)
			errs <- err
		}(pid)
	}
	wg.Wait()
	close(errs)

	successCount := 0
	conflictCount := 0
	for err := range errs {
		switch {
		case err == nil:
			successCount++
		case errors.Is(err, ErrAlreadySubmitted) || errors.Is(err, sql.ErrTxDone):
			conflictCount++
		default:
			t.Fatalf("unexpected concurrent error: %v", err)
		}
	}
	if successCount != 1 || conflictCount != 1 {
		t.Fatalf("expected exactly 1 success and 1 ErrAlreadySubmitted, got success=%d conflict=%d", successCount, conflictCount)
	}

	votes, err := st.ListAllVotes(ctx)
	if err != nil || len(votes) != 1 {
		t.Fatalf("expected exactly 1 persisted vote, got %d err=%v", len(votes), err)
	}
}

func TestRound2StoreInvariants(t *testing.T) {
	t.Run("P1-2 first score submission freezes complete score scale against global changes", func(t *testing.T) {
		st := openTestStore(t)
		ctx := context.Background()

		cat, _ := st.CreateCategory(ctx, domain.Category{Name: "继承尺度", ScoringMode: domain.ScoringModeDefault})
		p1, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "甲"})
		p2, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "乙"})
		judges, _ := st.BatchCreateJudges(ctx, []string{"评委A", "评委B"}, 0, "")

		// Global is 1..100 integer; Judge A submits 100 and 80.
		if _, _, err := st.SubmitJudgeScoresTx(ctx, judges[0].Token, cat.ID, []ScoreSubmitEntry{
			{ParticipantID: p1.ID, Score: ptrCenti(10000)},
			{ParticipantID: p2.ID, Score: ptrCenti(8000)},
		}, catVersionForTest(t, st, cat.ID)); err != nil {
			t.Fatalf("judge A submit failed: %v", err)
		}

		// Admin changes global max to 10; cat must stay frozen at 1..100!
		if _, err := st.UpdateSiteConfigChecked(ctx, func(cfg *domain.SiteConfig) error {
			cfg.ScoreMax = 1000
			return nil
		}); err != nil {
			t.Fatalf("updating global config failed unexpectedly (cat was frozen): %v", err)
		}

		catReloaded, _ := st.GetCategory(ctx, cat.ID)
		if catReloaded.ScoringMode != domain.ScoringModeScore || catReloaded.ScoreMax == nil || *catReloaded.ScoreMax != 10000 {
			t.Fatalf("expected category score scale frozen at 1..100, got %+v", catReloaded)
		}

		// Judge B submits 95 and 85 on frozen 1..100 scale -> succeeds; 9000 still valid!
		if _, _, err := st.SubmitJudgeScoresTx(ctx, judges[1].Token, cat.ID, []ScoreSubmitEntry{
			{ParticipantID: p1.ID, Score: ptrCenti(9500)},
			{ParticipantID: p2.ID, Score: ptrCenti(8500)},
		}, catVersionForTest(t, st, cat.ID)); err != nil {
			t.Fatalf("judge B should submit on frozen 100-point scale, got: %v", err)
		}
	})

	t.Run("P1-3 deleting voted participant atomically rolls back affected judge ballots", func(t *testing.T) {
		st := openTestStore(t)
		ctx := context.Background()

		sel := 2
		cat, _ := st.CreateCategory(ctx, domain.Category{
			Name:            "三选二",
			ScoringMode:     domain.ScoringModeVote,
			VoteSelectCount: &sel,
		})
		pA, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "甲"})
		pB, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "乙"})
		pC, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "丙"})
		judges, _ := st.BatchCreateJudges(ctx, []string{"评委A", "评委B"}, 0, "")

		// Judge A votes {甲, 乙}; Judge B votes {乙, 丙}.
		ver3 := catVersionForTest(t, st, cat.ID)
		if _, _, err := st.SubmitJudgeVotesTx(ctx, judges[0].Token, cat.ID, []int64{pA.ID, pB.ID}, ver3); err != nil {
			t.Fatal(err)
		}
		if _, _, err := st.SubmitJudgeVotesTx(ctx, judges[1].Token, cat.ID, []int64{pB.ID, pC.ID}, ver3); err != nil {
			t.Fatal(err)
		}

		// Delete 甲 -> Judge A's ballot is cleanly rolled back (not partial 1/2!), while Judge B remains intact.
		_, rolledBack, err := st.DeleteParticipant(ctx, pA.ID, true)
		if err != nil || rolledBack != 1 {
			t.Fatalf("expected rolledBack=1, got %d err=%v", rolledBack, err)
		}

		stateA, _ := st.GetJudgeSubmittedState(ctx, judges[0].ID)
		stateB, _ := st.GetJudgeSubmittedState(ctx, judges[1].ID)
		if len(stateA.SubmittedCategories) != 0 || len(stateA.SubmittedVotes[cat.ID]) != 0 {
			t.Fatalf("expected Judge A ballot completely rolled back, got %+v", stateA)
		}
		if len(stateB.SubmittedCategories) != 1 || len(stateB.SubmittedVotes[cat.ID]) != 2 {
			t.Fatalf("expected Judge B ballot intact, got %+v", stateB)
		}

		// Judge A can now re-vote {乙, 丙} cleanly!
		if _, _, err := st.SubmitJudgeVotesTx(ctx, judges[0].Token, cat.ID, []int64{pB.ID, pC.ID}, catVersionForTest(t, st, cat.ID)); err != nil {
			t.Fatalf("expected Judge A to re-vote cleanly after rollback, got: %v", err)
		}
	})

	t.Run("P1-5 pausing scoring succeeds despite unrelated infeasible vote category", func(t *testing.T) {
		st := openTestStore(t)
		ctx := context.Background()

		// Global default is score, set vote_select_count=3 and create a default-vote category with only 2 participants.
		cat, _ := st.CreateCategory(ctx, domain.Category{Name: "人数暂不足", ScoringMode: domain.ScoringModeVote})
		_, _ = st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "甲"})
		_, _ = st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "乙"})

		// Global VoteSelectCount is already 3 (> 2 participants). Pausing allow_scoring and changing site_name must SUCCEED!
		updated, err := st.UpdateSiteConfigChecked(ctx, func(cfg *domain.SiteConfig) error {
			cfg.AllowScoring = false
			cfg.SiteName = "紧急暂停"
			return nil
		})
		if err != nil || updated.AllowScoring || updated.SiteName != "紧急暂停" {
			t.Fatalf("expected pausing scoring and renaming site to succeed, got %+v err=%v", updated, err)
		}
	})

	t.Run("P1-6 legacy migration skips incomplete scores and mixed-mode categories", func(t *testing.T) {
		st, err := Open("sqlite", ":memory:")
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
		cInc, _ := st.CreateCategory(ctx, domain.Category{Name: "残缺评分", ScoringMode: domain.ScoringModeDefault})
		p1, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cInc.ID, Name: "A"})
		p2, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cInc.ID, Name: "B"})
		_, _ = st.CreateParticipant(ctx, domain.Participant{CategoryID: cInc.ID, Name: "C"})

		cMix, _ := st.CreateCategory(ctx, domain.Category{Name: "混杂记录", ScoringMode: domain.ScoringModeDefault})
		pm1, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cMix.ID, Name: "M1"})

		judges, _ := st.BatchCreateJudges(ctx, []string{"评委1", "评委2"}, 0, "")

		// Inject raw incomplete score (2/3 participants) and mixed score+vote rows directly.
		_, _ = st.db.ExecContext(ctx, `INSERT INTO scores (judge_id, category_id, participant_id, score) VALUES (?, ?, ?, 9000), (?, ?, ?, 8500)`,
			judges[0].ID, cInc.ID, p1.ID, judges[0].ID, cInc.ID, p2.ID)
		_, _ = st.db.ExecContext(ctx, `INSERT INTO scores (judge_id, category_id, participant_id, score) VALUES (?, ?, ?, 9200)`,
			judges[0].ID, cMix.ID, pm1.ID)
		_, _ = st.db.ExecContext(ctx, `INSERT INTO votes (judge_id, category_id, participant_id, vote_order) VALUES (?, ?, ?, 0)`,
			judges[1].ID, cMix.ID, pm1.ID)

		if err := st.Migrate(ctx); err != nil {
			t.Fatalf("re-migrate failed: %v", err)
		}

		subs, _ := st.ListAllSubmissions(ctx)
		if len(subs) != 0 {
			t.Fatalf("expected 0 backfilled submissions for incomplete/mixed legacy data, got %+v", subs)
		}
		cMixAfter, _ := st.GetCategory(ctx, cMix.ID)
		if cMixAfter.ScoringMode != domain.ScoringModeDefault {
			t.Fatalf("expected mixed-mode category to retain original mode, got %s", cMixAfter.ScoringMode)
		}
	})

	t.Run("P2-5 stale vote_select_count on default category is overwritten on first vote submission", func(t *testing.T) {
		st := openTestStore(t)
		ctx := context.Background()

		// Simulate a category that previously had vote_select_count=1 and was set back to 'default' while global VoteSelectCount=2.
		_, _ = st.UpdateSiteConfigChecked(ctx, func(cfg *domain.SiteConfig) error {
			cfg.ScoringMode = domain.ScoringModeVote
			cfg.VoteSelectCount = 2
			return nil
		})
		res, err := st.db.ExecContext(ctx, `
			INSERT INTO categories (name, sort_order, description, scoring_mode, vote_select_count)
			VALUES ('遗留名额', 1, '', 'default', 1)
		`)
		if err != nil {
			t.Fatal(err)
		}
		cid, _ := res.LastInsertId()
		p1, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cid, Name: "A"})
		p2, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cid, Name: "B"})
		p3, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cid, Name: "C"})
		judges, _ := st.BatchCreateJudges(ctx, []string{"J1", "J2"}, 0, "")

		// Judge 1 votes 2 people (global rule); frozen category MUST store vote_select_count=2!
		ver := catVersionForTest(t, st, cid)
		if _, _, err := st.SubmitJudgeVotesTx(ctx, judges[0].Token, cid, []int64{p1.ID, p2.ID}, ver); err != nil {
			t.Fatalf("J1 vote failed: %v", err)
		}
		catReloaded, _ := st.GetCategory(ctx, cid)
		if catReloaded.VoteSelectCount == nil || *catReloaded.VoteSelectCount != 2 {
			t.Fatalf("expected frozen vote_select_count=2, got %+v", catReloaded.VoteSelectCount)
		}
		// Judge 2 trying to vote 1 person must be rejected!
		if _, _, err := st.SubmitJudgeVotesTx(ctx, judges[1].Token, cid, []int64{p3.ID}, catVersionForTest(t, st, cid)); err == nil {
			t.Fatal("expected J2 voting 1 participant to be rejected")
		}
	})
}

func ptrCenti(v domain.CentiScore) *domain.CentiScore { return &v }

func catVersionForTest(t *testing.T, st *Store, catID int64) string {
	t.Helper()
	ctx := context.Background()
	cfg, err := st.GetSiteConfig(ctx)
	if err != nil {
		t.Fatalf("GetSiteConfig failed: %v", err)
	}
	cat, err := st.GetCategory(ctx, catID)
	if err != nil {
		t.Fatalf("GetCategory(%d) failed: %v", catID, err)
	}
	parts, err := st.ListParticipants(ctx, &catID)
	if err != nil {
		t.Fatalf("ListParticipants(%d) failed: %v", catID, err)
	}
	rule := domain.ResolveEffectiveRule(cfg, cat, len(parts))
	return domain.CategoryVersion(rule, parts)
}

func TestRound3StoreInvariants(t *testing.T) {
	t.Run("P1-1 partial UpdateJudge preserves restricted permissions", func(t *testing.T) {
		st := openTestStore(t)
		ctx := context.Background()

		catA, _ := st.CreateCategory(ctx, domain.Category{Name: "项目A", SortOrder: 1})
		_, _ = st.CreateCategory(ctx, domain.Category{Name: "项目B", SortOrder: 2})
		judges, _ := st.BatchCreateJudges(ctx, []string{"王老师"}, 0, "")
		jid := judges[0].ID

		if err := st.BatchUpdateJudgePermissions(ctx, []int64{jid}, []int64{catA.ID}, false); err != nil {
			t.Fatal(err)
		}
		f := false
		if _, err := st.UpdateJudge(ctx, jid, nil, nil, &f, nil, false, false, ""); err != nil {
			t.Fatal(err)
		}
		tr := true
		updated, err := st.UpdateJudge(ctx, jid, nil, nil, &tr, nil, false, false, "")
		if err != nil {
			t.Fatal(err)
		}
		if !updated.IsActive || updated.AllCategoriesAllowed || len(updated.AllowedCategoryIDs) != 1 || updated.AllowedCategoryIDs[0] != catA.ID {
			t.Fatalf("expected restricted perms preserved when toggling active, got %+v", updated)
		}
	})

	t.Run("P1-2 non-force delete returns 409 requires_force inside transaction", func(t *testing.T) {
		st := openTestStore(t)
		ctx := context.Background()

		cat, _ := st.CreateCategory(ctx, domain.Category{Name: "删前校验", ScoringMode: domain.ScoringModeScore})
		p1, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "甲", SortOrder: 1})
		judges, _ := st.BatchCreateJudges(ctx, []string{"评委"}, 0, "")
		sc := domain.CentiScore(9000)
		if _, _, err := st.SubmitJudgeScoresTx(ctx, judges[0].Token, cat.ID, []ScoreSubmitEntry{{ParticipantID: p1.ID, Score: &sc}}, catVersionForTest(t, st, cat.ID)); err != nil {
			t.Fatal(err)
		}

		for _, err := range []error{
			func() error { _, _, e := st.DeleteParticipant(ctx, p1.ID, false); return e }(),
			func() error { _, e := st.DeleteJudge(ctx, judges[0].ID, false); return e }(),
			func() error { _, e := st.DeleteCategory(ctx, cat.ID, false); return e }(),
		} {
			var re *RequestError
			if !errors.As(err, &re) || re.Status != http.StatusConflict || re.Extra["requires_force"] != true {
				t.Fatalf("expected 409 requires_force error, got %v", err)
			}
		}

		if _, _, err := st.DeleteParticipant(ctx, p1.ID, true); err != nil {
			t.Fatalf("force DeleteParticipant failed: %v", err)
		}
	})

	t.Run("P2-2 opening scoring checks category rule feasibility while closing succeeds", func(t *testing.T) {
		st := openTestStore(t)
		ctx := context.Background()

		// Pause scoring, configure infeasible default vote quota=3 with 2 participants, then try opening scoring.
		if _, err := st.UpdateSiteConfigChecked(ctx, func(cfg *domain.SiteConfig) error {
			cfg.AllowScoring = false
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpdateSiteConfigChecked(ctx, func(cfg *domain.SiteConfig) error {
			cfg.ScoringMode = domain.ScoringModeVote
			cfg.VoteSelectCount = 3
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		cat, _ := st.CreateCategory(ctx, domain.Category{Name: "两人组", ScoringMode: domain.ScoringModeDefault})
		_, _ = st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "A", SortOrder: 1})
		_, _ = st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "B", SortOrder: 2})

		// Opening scoring MUST fail 400!
		if _, err := st.UpdateSiteConfigChecked(ctx, func(cfg *domain.SiteConfig) error {
			cfg.AllowScoring = true
			return nil
		}); err == nil {
			t.Fatal("expected opening scoring with 3-of-2 vote rule to fail")
		} else {
			var re *RequestError
			if !errors.As(err, &re) || re.Status != http.StatusBadRequest {
				t.Fatalf("expected 400 RequestError, got %v", err)
			}
		}

		// Adding 3rd participant resolves conflict -> opening scoring succeeds.
		_, _ = st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "C", SortOrder: 3})
		if _, err := st.UpdateSiteConfigChecked(ctx, func(cfg *domain.SiteConfig) error {
			cfg.AllowScoring = true
			return nil
		}); err != nil {
			t.Fatalf("expected opening scoring to succeed after fixing participant count, got: %v", err)
		}
	})

	t.Run("P1-4 expectedVersion mismatch returns 409 RULE_OR_ROSTER_CHANGED before locking category", func(t *testing.T) {
		st := openTestStore(t)
		ctx := context.Background()

		cat, _ := st.CreateCategory(ctx, domain.Category{Name: "版本校验证", ScoringMode: domain.ScoringModeDefault})
		p1, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "旧名", SortOrder: 1})
		judges, _ := st.BatchCreateJudges(ctx, []string{"评委"}, 0, "")

		cfg, _ := st.GetSiteConfig(ctx)
		parts, _ := st.ListParticipants(ctx, &cat.ID)
		rule := domain.ResolveEffectiveRule(cfg, cat, len(parts))
		staleVer := domain.CategoryVersion(rule, parts)

		// Rename participant (same ID, same count, no submissions yet -> version changes!).
		if _, err := st.UpdateParticipantChecked(ctx, domain.Participant{ID: p1.ID, CategoryID: cat.ID, Name: "新名", SortOrder: 1}, nil); err != nil {
			t.Fatal(err)
		}

		sc := domain.CentiScore(900) // 9.00
		_, _, err := st.SubmitJudgeScoresTx(ctx, judges[0].Token, cat.ID, []ScoreSubmitEntry{{ParticipantID: p1.ID, Score: &sc}}, staleVer)
		var re *RequestError
		if !errors.As(err, &re) || re.Status != http.StatusConflict || re.Extra["code"] != "RULE_OR_ROSTER_CHANGED" {
			t.Fatalf("expected 409 RULE_OR_ROSTER_CHANGED on stale roster version, got %v", err)
		}

		// Fresh version succeeds cleanly.
		partsNow, _ := st.ListParticipants(ctx, &cat.ID)
		freshVer := domain.CategoryVersion(domain.ResolveEffectiveRule(cfg, cat, len(partsNow)), partsNow)
		if _, _, err := st.SubmitJudgeScoresTx(ctx, judges[0].Token, cat.ID, []ScoreSubmitEntry{{ParticipantID: p1.ID, Score: &sc}}, freshVer); err != nil {
			t.Fatalf("expected submit with fresh version to succeed, got %v", err)
		}
	})
}

func TestAdminUsersAndSuperAdminProtection(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	if _, err := st.EnsureDefaultSiteConfig(ctx, "init-pass"); err != nil {
		t.Fatalf("EnsureDefaultSiteConfig failed: %v", err)
	}
	cfg, err := st.GetSiteConfig(ctx)
	if err != nil {
		t.Fatalf("GetSiteConfig failed: %v", err)
	}

	superUser, err := st.GetSuperAdmin(ctx)
	if err != nil {
		t.Fatalf("GetSuperAdmin failed: %v", err)
	}
	if superUser.Username != "admin" || superUser.Role != domain.UserRoleSuperAdmin || !superUser.IsActive {
		t.Fatalf("unexpected super admin: %+v", superUser)
	}
	if superUser.PasswordHash != cfg.AdminPasswordHash || superUser.PasswordVersion != cfg.PasswordVersion {
		t.Fatalf("expected super admin hash/version synced with site_config")
	}

	// Super admin cannot be deleted, demoted, disabled, or password-reset via UpdateAdminUser.
	if _, err := st.DeleteAdminUser(ctx, superUser.ID); err == nil {
		t.Fatal("expected deleting super_admin to fail")
	} else {
		var re *RequestError
		if !errors.As(err, &re) || re.Status != http.StatusForbidden {
			t.Fatalf("expected 403 deleting super_admin, got %v", err)
		}
	}
	demoteRole := domain.UserRoleAdmin
	if _, _, err := st.UpdateAdminUser(ctx, superUser.ID, nil, &demoteRole, nil, nil, ""); err == nil {
		t.Fatal("expected demoting super_admin to fail")
	}
	inactive := false
	if _, _, err := st.UpdateAdminUser(ctx, superUser.ID, nil, nil, &inactive, nil, ""); err == nil {
		t.Fatal("expected disabling super_admin to fail")
	}

	// Create viewer and admin users.
	teach, err := st.CreateAdminUser(ctx, "Teach", "教师账号", domain.UserRoleViewer, "hash-teach")
	if err != nil {
		t.Fatalf("CreateAdminUser teach failed: %v", err)
	}
	if teach.Username != "teach" || teach.Role != domain.UserRoleViewer {
		t.Fatalf("unexpected teach user: %+v", teach)
	}
	if _, err := st.CreateAdminUser(ctx, "teach", "dup", domain.UserRoleViewer, "hash"); err == nil {
		t.Fatal("expected duplicate username conflict")
	}

	coAdmin, err := st.CreateAdminUser(ctx, "coadmin", "副管理员", domain.UserRoleAdmin, "hash-co")
	if err != nil {
		t.Fatalf("CreateAdminUser coAdmin failed: %v", err)
	}

	// Changing role bumps PasswordVersion and reports authChanged=true.
	newRole := domain.UserRoleAdmin
	updatedTeach, authChanged, err := st.UpdateAdminUser(ctx, teach.ID, nil, &newRole, nil, nil, domain.AdminUserVersion(teach))
	if err != nil || !authChanged || updatedTeach.PasswordVersion != teach.PasswordVersion+1 {
		t.Fatalf("expected role update authChanged=true and version bump, err=%v changed=%v user=%+v", err, authChanged, updatedTeach)
	}

	// Own password change bumps PasswordVersion; UpdateAdminPassword syncs super_admin + site_config.
	if _, err := st.UpdateOwnPassword(ctx, coAdmin.ID, "hash-co-2"); err != nil {
		t.Fatalf("UpdateOwnPassword failed: %v", err)
	}
	coAfter, err := st.GetAdminUserByID(ctx, coAdmin.ID)
	if err != nil || coAfter.PasswordVersion != coAdmin.PasswordVersion+1 || coAfter.PasswordHash != "hash-co-2" {
		t.Fatalf("unexpected coAfter: err=%v user=%+v", err, coAfter)
	}

	if _, err := st.UpdateAdminPassword(ctx, "new-super-hash"); err != nil {
		t.Fatalf("UpdateAdminPassword failed: %v", err)
	}
	superAfter, err := st.GetSuperAdmin(ctx)
	if err != nil || superAfter.PasswordHash != "new-super-hash" || superAfter.PasswordVersion != superUser.PasswordVersion+1 {
		t.Fatalf("expected super_admin synced with UpdateAdminPassword, err=%v user=%+v", err, superAfter)
	}

	if deletedName, err := st.DeleteAdminUser(ctx, teach.ID); err != nil || deletedName != "teach" {
		t.Fatalf("expected deleting teach to succeed, got name=%q err=%v", deletedName, err)
	}
}

func TestParticipantRemarkCRUDImportAndLegacyMigration(t *testing.T) {
	t.Run("CRUD and BatchImport preserve remark", func(t *testing.T) {
		st := openTestStore(t)
		ctx := context.Background()

		cat, err := st.CreateCategory(ctx, domain.Category{Name: "备注测试组", SortOrder: 1})
		if err != nil {
			t.Fatal(err)
		}
		p, err := st.CreateParticipantChecked(ctx, domain.Participant{
			CategoryID:  cat.ID,
			Name:        "1号选手",
			SortOrder:   1,
			Unit:        "信息学院",
			Description: "科研展示",
			Remark:      "张三",
		}, "")
		if err != nil {
			t.Fatalf("CreateParticipantChecked failed: %v", err)
		}
		if p.Remark != "张三" || p.Description != "科研展示" {
			t.Fatalf("unexpected created participant: %+v", p)
		}

		newRemark := "李四"
		updated, err := st.UpdateParticipantChecked(ctx, domain.Participant{
			ID:          p.ID,
			CategoryID:  cat.ID,
			Name:        p.Name,
			SortOrder:   p.SortOrder,
			Unit:        p.Unit,
			Description: p.Description,
		}, &newRemark)
		if err != nil || updated.Remark != "李四" {
			t.Fatalf("UpdateParticipantChecked remark failed: err=%v p=%+v", err, updated)
		}

		sum, err := st.BatchImportParticipants(ctx, []domain.ImportParticipantRow{
			{CategoryName: "备注测试组", Name: "1号选手", SortOrder: 1, Remark: "王五"},
			{CategoryName: "备注测试组", Name: "2号选手", SortOrder: 2, Unit: "文学院", Description: "演讲", Remark: "赵六"},
		})
		if err != nil {
			t.Fatalf("BatchImportParticipants failed: %v", err)
		}
		if sum.CreatedParticipants != 1 || sum.UpdatedParticipants != 1 {
			t.Fatalf("unexpected import summary: %+v", sum)
		}

		list, err := st.ListParticipants(ctx, &cat.ID)
		if err != nil || len(list) != 2 {
			t.Fatalf("ListParticipants failed: err=%v len=%d", err, len(list))
		}
		if list[0].Remark != "王五" || list[1].Remark != "赵六" || list[1].Description != "演讲" {
			t.Fatalf("unexpected imported remarks: %+v", list)
		}
	})

	t.Run("Legacy participants table without remark column migrates cleanly", func(t *testing.T) {
		st, err := Open("sqlite", ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		ctx := context.Background()

		legacyDDL := []string{
			`CREATE TABLE site_config (id INTEGER PRIMARY KEY CHECK (id = 1), site_name TEXT NOT NULL DEFAULT '评分', site_subtitle TEXT NOT NULL DEFAULT '', accent_color TEXT NOT NULL DEFAULT 'indigo', logo_path TEXT NOT NULL DEFAULT '', base_url TEXT NOT NULL DEFAULT '', allow_scoring INTEGER NOT NULL DEFAULT 1, scoring_mode TEXT NOT NULL DEFAULT 'score', score_min INTEGER NOT NULL DEFAULT 0, score_max INTEGER NOT NULL DEFAULT 10000, score_value_type TEXT NOT NULL DEFAULT 'integer', allow_duplicate_scores INTEGER NOT NULL DEFAULT 1, exclude_extreme_scores INTEGER NOT NULL DEFAULT 0, exclude_lowest_count INTEGER NOT NULL DEFAULT 1, exclude_highest_count INTEGER NOT NULL DEFAULT 1, vote_select_count INTEGER NOT NULL DEFAULT 3, admin_password_hash TEXT NOT NULL DEFAULT 'h', password_version INTEGER NOT NULL DEFAULT 1, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
			`CREATE TABLE categories (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, sort_order INTEGER NOT NULL DEFAULT 0, description TEXT NOT NULL DEFAULT '', scoring_mode TEXT NOT NULL DEFAULT 'default', score_min INTEGER NULL, score_max INTEGER NULL, score_value_type TEXT NULL, allow_duplicate_scores INTEGER NULL, exclude_extreme_scores INTEGER NULL, exclude_lowest_count INTEGER NULL, exclude_highest_count INTEGER NULL, vote_select_count INTEGER NULL, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
			`CREATE TABLE participants (id INTEGER PRIMARY KEY AUTOINCREMENT, category_id INTEGER NOT NULL, name TEXT NOT NULL, sort_order INTEGER NOT NULL DEFAULT 0, unit TEXT NOT NULL DEFAULT '', description TEXT NOT NULL DEFAULT '', created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
		}
		for _, stmt := range legacyDDL {
			if _, err := st.db.ExecContext(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		if err := st.Migrate(ctx); err != nil {
			t.Fatalf("Migrate failed on legacy DB without remark: %v", err)
		}
		hasCol, err := st.hasColumn(ctx, "participants", "remark")
		if err != nil || !hasCol {
			t.Fatalf("expected participants.remark after Migrate, hasCol=%v err=%v", hasCol, err)
		}
	})
}

func TestRound4StoreInvariants(t *testing.T) {
	t.Run("P1-1 optimistic locking rejects stale user and judge edits", func(t *testing.T) {
		st := openTestStore(t)
		ctx := context.Background()

		u, err := st.CreateAdminUser(ctx, "alice", "Alice", domain.UserRoleAdmin, "h1")
		if err != nil {
			t.Fatal(err)
		}
		staleUserVer := domain.AdminUserVersion(u)
		viewerRole := domain.UserRoleViewer
		if _, _, err := st.UpdateAdminUser(ctx, u.ID, nil, &viewerRole, nil, nil, staleUserVer); err != nil {
			t.Fatalf("first update failed: %v", err)
		}
		disp := "Alice New"
		if _, _, err := st.UpdateAdminUser(ctx, u.ID, &disp, nil, nil, nil, staleUserVer); err == nil {
			t.Fatal("expected 409 conflict on stale admin user version")
		} else {
			var re *RequestError
			if !errors.As(err, &re) || re.Status != http.StatusConflict {
				t.Fatalf("expected 409 RequestError, got %v", err)
			}
		}

		cat, _ := st.CreateCategory(ctx, domain.Category{Name: "A", SortOrder: 1})
		judges, _ := st.BatchCreateJudges(ctx, []string{"评委甲"}, 0, "")
		staleJudgeVer := judges[0].Version
		if staleJudgeVer == "" {
			t.Fatal("expected non-empty Judge.Version")
		}
		if _, err := st.UpdateJudge(ctx, judges[0].ID, nil, nil, nil, []int64{cat.ID}, false, true, staleJudgeVer); err != nil {
			t.Fatalf("first judge update failed: %v", err)
		}
		newName := "评委甲改名"
		if _, err := st.UpdateJudge(ctx, judges[0].ID, &newName, nil, nil, nil, false, false, staleJudgeVer); err == nil {
			t.Fatal("expected 409 conflict on stale judge version")
		} else {
			var re *RequestError
			if !errors.As(err, &re) || re.Status != http.StatusConflict {
				t.Fatalf("expected 409 RequestError, got %v", err)
			}
		}
	})

	t.Run("P1-2 & P2-2 submissions require a version and ignore the other mode's rules", func(t *testing.T) {
		st := openTestStore(t)
		ctx := context.Background()

		catScore, _ := st.CreateCategory(ctx, domain.Category{Name: "打分组", ScoringMode: domain.ScoringModeScore})
		p1, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: catScore.ID, Name: "甲", SortOrder: 1})
		sel := 1
		catVote, _ := st.CreateCategory(ctx, domain.Category{Name: "投票组", ScoringMode: domain.ScoringModeVote, VoteSelectCount: &sel})
		pv1, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: catVote.ID, Name: "V1", SortOrder: 1})
		judges, _ := st.BatchCreateJudges(ctx, []string{"评委1"}, 0, "")

		scoreVer := catVersionForTest(t, st, catScore.ID)
		voteVer := catVersionForTest(t, st, catVote.ID)
		if _, err := st.UpdateSiteConfigChecked(ctx, func(cfg *domain.SiteConfig) error {
			cfg.VoteSelectCount = 5
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if scoreVer != catVersionForTest(t, st, catScore.ID) {
			t.Fatal("changing vote quota invalidated a score draft")
		}
		if _, err := st.UpdateSiteConfigChecked(ctx, func(cfg *domain.SiteConfig) error {
			cfg.ScoreMin = 200
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if voteVer != catVersionForTest(t, st, catVote.ID) || scoreVer == catVersionForTest(t, st, catScore.ID) {
			t.Fatal("changing score range must invalidate only the score draft")
		}

		sc := domain.CentiScore(9000)
		_, _, err := st.SubmitJudgeScoresTx(ctx, judges[0].Token, catScore.ID, []ScoreSubmitEntry{{ParticipantID: p1.ID, Score: &sc}}, "")
		var re *RequestError
		if !errors.As(err, &re) || re.Status != http.StatusConflict || re.Extra["code"] != "RULE_OR_ROSTER_CHANGED" {
			t.Fatalf("expected 409 RULE_OR_ROSTER_CHANGED on empty expectedVersion (score), got %v", err)
		}

		_, _, err = st.SubmitJudgeVotesTx(ctx, judges[0].Token, catVote.ID, []int64{pv1.ID}, "")
		if !errors.As(err, &re) || re.Status != http.StatusConflict || re.Extra["code"] != "RULE_OR_ROSTER_CHANGED" {
			t.Fatalf("expected 409 RULE_OR_ROSTER_CHANGED on empty expectedVersion (vote), got %v", err)
		}
	})

	t.Run("P2-1 open voting quota and P2-3 & P2-4 remark preservation and length", func(t *testing.T) {
		st := openTestStore(t)
		ctx := context.Background()

		sel := 2
		cat, _ := st.CreateCategory(ctx, domain.Category{Name: "二选投票", ScoringMode: domain.ScoringModeVote, VoteSelectCount: &sel})
		p1, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "甲", SortOrder: 1, Remark: "原始备注"})
		_, _ = st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "乙", SortOrder: 2})

		// While allow_scoring=true, deleting down to 1 (< VoteSelectCount=2) must fail 400.
		for _, force := range []bool{false, true} {
			_, _, err := st.DeleteParticipant(ctx, p1.ID, force)
			var re *RequestError
			if !errors.As(err, &re) || re.Status != http.StatusBadRequest {
				t.Fatalf("expected 400 deleting below vote quota with force=%t, got %v", force, err)
			}
		}

		// P2-3: UpdateParticipantChecked with nil remark keeps existing remark.
		kept, err := st.UpdateParticipantChecked(ctx, domain.Participant{
			ID:         p1.ID,
			CategoryID: cat.ID,
			Name:       "甲新名",
			SortOrder:  1,
		}, nil)
		if err != nil || kept.Remark != "原始备注" {
			t.Fatalf("expected nil remark to preserve '原始备注', got err=%v p=%+v", err, kept)
		}

		limit := strings.Repeat("字", 500)
		if updated, err := st.UpdateParticipantChecked(ctx, kept, &limit); err != nil || updated.Remark != limit {
			t.Fatalf("500 characters must be accepted intact, got %v", err)
		}
		tooLong := limit + "字"
		checkTooLong := func(err error) {
			t.Helper()
			var re *RequestError
			if !errors.As(err, &re) || re.Status != http.StatusBadRequest || !strings.Contains(re.Message, "500") {
				t.Fatalf("expected 400 mentioning the 500-character limit, got %v", err)
			}
		}
		_, err = st.CreateParticipantChecked(ctx, domain.Participant{CategoryID: cat.ID, Name: "超长", Remark: tooLong}, "")
		checkTooLong(err)
		_, err = st.UpdateParticipantChecked(ctx, kept, &tooLong)
		checkTooLong(err)
		_, err = st.BatchImportParticipants(ctx, []domain.ImportParticipantRow{{CategoryName: cat.Name, Name: "丙", SortOrder: 3, Remark: tooLong}})
		checkTooLong(err)

		// Pausing scoring allows deleting down to 1 participant cleanly.
		if _, err := st.UpdateSiteConfigChecked(ctx, func(cfg *domain.SiteConfig) error {
			cfg.AllowScoring = false
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := st.DeleteParticipant(ctx, p1.ID, false); err != nil {
			t.Fatalf("expected delete to succeed when scoring paused, got %v", err)
		}
	})
}
