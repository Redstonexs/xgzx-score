package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Redstonexs/xgzx-score/internal/domain"
	"github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"
)

var mysqlStoreTestSeq atomic.Int64

func openMySQLTestStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("TEST_MYSQL_DSN is not set; skipping real MySQL integration test")
	}

	parsed, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse TEST_MYSQL_DSN failed: %v", err)
	}
	baseDB := strings.TrimSpace(parsed.DBName)
	if baseDB == "" || !strings.Contains(strings.ToLower(baseDB), "test") {
		t.Fatalf("refusing to run destructive MySQL tests on non-test database %q (database name must contain 'test')", baseDB)
	}

	isoDB := fmt.Sprintf("%s_store_%d_%d", baseDB, os.Getpid(), mysqlStoreTestSeq.Add(1))
	adminCfg := *parsed
	adminCfg.DBName = ""
	adminDB, err := sql.Open("mysql", adminCfg.FormatDSN())
	if err != nil {
		t.Fatalf("open mysql admin connection failed: %v", err)
	}
	ctx := context.Background()
	if _, err := adminDB.ExecContext(ctx, fmt.Sprintf("CREATE DATABASE IF NOT EXISTS `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci", isoDB)); err != nil {
		_ = adminDB.Close()
		t.Fatalf("create isolated test database %s failed: %v", isoDB, err)
	}

	isoCfg := *parsed
	isoCfg.DBName = isoDB
	st, err := Open("mysql", isoCfg.FormatDSN())
	if err != nil {
		_, _ = adminDB.ExecContext(ctx, fmt.Sprintf("DROP DATABASE IF EXISTS `%s`", isoDB))
		_ = adminDB.Close()
		t.Fatalf("open isolated mysql db %s failed: %v", isoDB, err)
	}
	st.db.SetMaxOpenConns(25)
	st.db.SetMaxIdleConns(10)
	t.Cleanup(func() {
		_ = st.Close()
		_, _ = adminDB.ExecContext(context.Background(), fmt.Sprintf("DROP DATABASE IF EXISTS `%s`", isoDB))
		_ = adminDB.Close()
	})

	return st
}

func resetMySQLSchema(t *testing.T, st *Store) {
	t.Helper()
	ctx := context.Background()
	if _, err := st.db.ExecContext(ctx, `SET FOREIGN_KEY_CHECKS = 0`); err != nil {
		t.Fatalf("disable foreign key checks failed: %v", err)
	}
	tables := []string{
		"votes",
		"scores",
		"submissions",
		"judge_allowed_categories",
		"judges",
		"participants",
		"categories",
		"admin_users",
		"site_config",
	}
	for _, tbl := range tables {
		if _, err := st.db.ExecContext(ctx, "DROP TABLE IF EXISTS "+tbl); err != nil {
			_, _ = st.db.ExecContext(ctx, `SET FOREIGN_KEY_CHECKS = 1`)
			t.Fatalf("drop table %s failed: %v", tbl, err)
		}
	}
	if _, err := st.db.ExecContext(ctx, `SET FOREIGN_KEY_CHECKS = 1`); err != nil {
		t.Fatalf("re-enable foreign key checks failed: %v", err)
	}
}

func TestMySQLFreshMigrateAndNoopConfigUpdate(t *testing.T) {
	st := openMySQLTestStore(t)
	ctx := context.Background()

	// Migrate twice to verify schema + backfill idempotency on clean MySQL.
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("first Migrate failed: %v", err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("second Migrate failed: %v", err)
	}

	pwd1, err := st.EnsureDefaultSiteConfig(ctx, "admin123")
	if err != nil {
		t.Fatalf("first EnsureDefaultSiteConfig failed: %v", err)
	}
	if pwd1 != "" {
		t.Fatalf("expected empty generated password when explicit password given, got %q", pwd1)
	}
	seededCfg, err := st.GetSiteConfig(ctx)
	if err != nil {
		t.Fatalf("GetSiteConfig failed: %v", err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(seededCfg.AdminPasswordHash), []byte("admin123")); err != nil {
		t.Fatalf("seeded password mismatch: %v", err)
	}
	pwd2, err := st.EnsureDefaultSiteConfig(ctx, "admin123")
	if err != nil {
		t.Fatalf("second EnsureDefaultSiteConfig failed: %v", err)
	}
	if pwd2 != "" {
		t.Fatalf("expected empty password on existing config, got %q", pwd2)
	}

	// MySQL returns RowsAffected() == 0 when values match existing row; ensure no ErrNotFound.
	if _, err := st.UpdateSiteConfigChecked(ctx, func(cfg *domain.SiteConfig) error {
		return nil
	}); err != nil {
		t.Fatalf("no-op UpdateSiteConfigChecked failed on MySQL: %v", err)
	}
	if err := st.UpdateLogoPath(ctx, ""); err != nil {
		t.Fatalf("no-op UpdateLogoPath failed on MySQL: %v", err)
	}

	updated, err := st.UpdateSiteConfigChecked(ctx, func(cfg *domain.SiteConfig) error {
		cfg.SiteName = "MySQL 决赛"
		cfg.AccentColor = "teal"
		return nil
	})
	if err != nil {
		t.Fatalf("UpdateSiteConfigChecked modify failed: %v", err)
	}
	if updated.SiteName != "MySQL 决赛" || updated.AccentColor != "teal" {
		t.Fatalf("unexpected updated site config: %+v", updated)
	}
}

func TestMySQLLegacyMigrationAndBackfill(t *testing.T) {
	st := openMySQLTestStore(t)
	ctx := context.Background()

	// Create a v1-style MySQL schema missing judges.all_categories_allowed, scores.category_id, and submissions.
	v1DDL := []string{
		`CREATE TABLE site_config (
			id BIGINT PRIMARY KEY,
			site_name VARCHAR(200) NOT NULL DEFAULT '评分系统',
			site_subtitle VARCHAR(300) NOT NULL DEFAULT '公平 · 公正 · 公开',
			accent_color VARCHAR(32) NOT NULL DEFAULT 'indigo',
			logo_path VARCHAR(500) NOT NULL DEFAULT '',
			base_url VARCHAR(500) NOT NULL DEFAULT '',
			allow_scoring TINYINT(1) NOT NULL DEFAULT 1,
			scoring_mode VARCHAR(20) NOT NULL DEFAULT 'score',
			score_min BIGINT NOT NULL DEFAULT 0,
			score_max BIGINT NOT NULL DEFAULT 10000,
			score_value_type VARCHAR(24) NOT NULL DEFAULT 'integer',
			allow_duplicate_scores TINYINT(1) NOT NULL DEFAULT 1,
			exclude_extreme_scores TINYINT(1) NOT NULL DEFAULT 0,
			exclude_lowest_count INT NOT NULL DEFAULT 1,
			exclude_highest_count INT NOT NULL DEFAULT 1,
			vote_select_count INT NOT NULL DEFAULT 2,
			admin_password_hash VARCHAR(255) NOT NULL,
			password_version INT NOT NULL DEFAULT 1,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE categories (
			id BIGINT PRIMARY KEY AUTO_INCREMENT,
			name VARCHAR(120) NOT NULL UNIQUE,
			sort_order INT NOT NULL DEFAULT 0,
			description TEXT NOT NULL,
			scoring_mode VARCHAR(20) NOT NULL DEFAULT 'default',
			score_min BIGINT NULL,
			score_max BIGINT NULL,
			score_value_type VARCHAR(24) NULL,
			allow_duplicate_scores TINYINT(1) NULL,
			exclude_extreme_scores TINYINT(1) NULL,
			exclude_lowest_count INT NULL,
			exclude_highest_count INT NULL,
			vote_select_count INT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE participants (
			id BIGINT PRIMARY KEY AUTO_INCREMENT,
			category_id BIGINT NOT NULL,
			name VARCHAR(120) NOT NULL,
			sort_order INT NOT NULL DEFAULT 0,
			unit VARCHAR(200) NOT NULL DEFAULT '',
			description TEXT NOT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			CONSTRAINT fk_v1_part_cat FOREIGN KEY (category_id) REFERENCES categories(id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE judges (
			id BIGINT PRIMARY KEY AUTO_INCREMENT,
			sort_order INT NOT NULL DEFAULT 1,
			name VARCHAR(120) NOT NULL,
			token VARCHAR(64) NOT NULL UNIQUE,
			is_active TINYINT(1) NOT NULL DEFAULT 1,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE judge_allowed_categories (
			judge_id BIGINT NOT NULL,
			category_id BIGINT NOT NULL,
			PRIMARY KEY (judge_id, category_id),
			CONSTRAINT fk_v1_jac_judge FOREIGN KEY (judge_id) REFERENCES judges(id) ON DELETE CASCADE,
			CONSTRAINT fk_v1_jac_cat FOREIGN KEY (category_id) REFERENCES categories(id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE scores (
			id BIGINT PRIMARY KEY AUTO_INCREMENT,
			judge_id BIGINT NOT NULL,
			participant_id BIGINT NOT NULL,
			score BIGINT NOT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE KEY uq_v1_scores_judge_participant (judge_id, participant_id),
			CONSTRAINT fk_v1_sc_judge FOREIGN KEY (judge_id) REFERENCES judges(id) ON DELETE CASCADE,
			CONSTRAINT fk_v1_sc_part FOREIGN KEY (participant_id) REFERENCES participants(id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE votes (
			id BIGINT PRIMARY KEY AUTO_INCREMENT,
			judge_id BIGINT NOT NULL,
			category_id BIGINT NOT NULL,
			participant_id BIGINT NOT NULL,
			vote_order INT NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE KEY uq_v1_votes_jcp (judge_id, category_id, participant_id),
			CONSTRAINT fk_v1_vt_judge FOREIGN KEY (judge_id) REFERENCES judges(id) ON DELETE CASCADE,
			CONSTRAINT fk_v1_vt_cat FOREIGN KEY (category_id) REFERENCES categories(id) ON DELETE CASCADE,
			CONSTRAINT fk_v1_vt_part FOREIGN KEY (participant_id) REFERENCES participants(id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	}
	for _, ddl := range v1DDL {
		if _, err := st.db.ExecContext(ctx, ddl); err != nil {
			t.Fatalf("create v1 ddl failed: %v\n%s", err, ddl)
		}
	}

	hash, _ := bcrypt.GenerateFromPassword([]byte("admin123"), bcrypt.MinCost)
	if _, err := st.db.ExecContext(ctx, `
		INSERT INTO site_config (id, admin_password_hash) VALUES (1, ?)
	`, string(hash)); err != nil {
		t.Fatalf("seed v1 site_config failed: %v", err)
	}

	// Insert categories: 1=complete score, 2=incomplete score (2/3), 3=mixed score+vote
	for _, c := range []struct {
		id   int64
		name string
	}{
		{1, "完整历史评分组"},
		{2, "缺失历史评分组"},
		{3, "混合异常组"},
	} {
		if _, err := st.db.ExecContext(ctx, `
			INSERT INTO categories (id, name, sort_order, description, scoring_mode) VALUES (?, ?, ?, '', 'default')
		`, c.id, c.name, c.id); err != nil {
			t.Fatalf("insert v1 category failed: %v", err)
		}
	}

	// Participants: cat1 -> 1,2 ; cat2 -> 3,4,5 ; cat3 -> 6,7
	for _, p := range []struct {
		id, catID int64
		name      string
	}{
		{1, 1, "C1-P1"}, {2, 1, "C1-P2"},
		{3, 2, "C2-P1"}, {4, 2, "C2-P2"}, {5, 2, "C2-P3"},
		{6, 3, "C3-P1"}, {7, 3, "C3-P2"},
	} {
		if _, err := st.db.ExecContext(ctx, `
			INSERT INTO participants (id, category_id, name, sort_order, unit, description) VALUES (?, ?, ?, ?, '', '')
		`, p.id, p.catID, p.name, p.id); err != nil {
			t.Fatalf("insert v1 participant failed: %v", err)
		}
	}

	// Judges: 1=all allowed, 2=restricted to cat 1
	if _, err := st.db.ExecContext(ctx, `
		INSERT INTO judges (id, sort_order, name, token, is_active) VALUES
		(1, 1, '全项目评委', 'tok_all_legacy', 1),
		(2, 2, '受限评委', 'tok_res_legacy', 1)
	`); err != nil {
		t.Fatalf("insert v1 judges failed: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO judge_allowed_categories (judge_id, category_id) VALUES (2, 1)`); err != nil {
		t.Fatalf("insert v1 acl failed: %v", err)
	}

	// Historical scores: complete in cat1 (judge 1), partial in cat2 (only P3,P4), mixed in cat3.
	if _, err := st.db.ExecContext(ctx, `
		INSERT INTO scores (judge_id, participant_id, score) VALUES
		(1, 1, 9000), (1, 2, 8500),
		(1, 3, 7000), (1, 4, 7500),
		(1, 6, 8000)
	`); err != nil {
		t.Fatalf("insert v1 scores failed: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `
		INSERT INTO votes (judge_id, category_id, participant_id, vote_order) VALUES (2, 3, 7, 1)
	`); err != nil {
		t.Fatalf("insert v1 votes failed: %v", err)
	}

	// Run Migrate to upgrade v1 MySQL schema + backfill.
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate v1 -> v2 on MySQL failed: %v", err)
	}
	// Idempotent second run.
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("second Migrate v1 -> v2 on MySQL failed: %v", err)
	}

	hasAllAllowed, err := st.hasColumn(ctx, "judges", "all_categories_allowed")
	if err != nil || !hasAllAllowed {
		t.Fatalf("expected judges.all_categories_allowed after migration (has=%v, err=%v)", hasAllAllowed, err)
	}
	hasScoreCatID, err := st.hasColumn(ctx, "scores", "category_id")
	if err != nil || !hasScoreCatID {
		t.Fatalf("expected scores.category_id after migration (has=%v, err=%v)", hasScoreCatID, err)
	}
	hasIdx, err := st.hasMySQLIndex(ctx, "scores", "idx_scores_category")
	if err != nil || !hasIdx {
		t.Fatalf("expected idx_scores_category on scores (has=%v, err=%v)", hasIdx, err)
	}

	jAll, err := st.GetJudgeByID(ctx, 1)
	if err != nil {
		t.Fatalf("GetJudgeByID(1) failed: %v", err)
	}
	if !jAll.AllCategoriesAllowed {
		t.Fatalf("expected judge 1 all_categories_allowed=true")
	}
	jRestricted, err := st.GetJudgeByID(ctx, 2)
	if err != nil {
		t.Fatalf("GetJudgeByID(2) failed: %v", err)
	}
	if jRestricted.AllCategoriesAllowed {
		t.Fatalf("expected restricted judge 2 all_categories_allowed=false")
	}

	subs, err := st.ListAllSubmissions(ctx)
	if err != nil {
		t.Fatalf("ListAllSubmissions failed: %v", err)
	}
	if len(subs) != 1 || subs[0].JudgeID != 1 || subs[0].CategoryID != 1 || subs[0].Mode != domain.ScoringModeScore {
		t.Fatalf("expected only complete score cat 1 backfilled as submission, got %+v", subs)
	}

	cat1, _ := st.GetCategory(ctx, 1)
	if cat1.ScoringMode != domain.ScoringModeScore || cat1.ScoreMax == nil || *cat1.ScoreMax != 10000 {
		t.Fatalf("expected cat 1 frozen to score mode with max=10000, got %+v", cat1)
	}
	cat2, _ := st.GetCategory(ctx, 2)
	if cat2.ScoringMode != domain.ScoringModeDefault || !cat2.HasSubmissions {
		t.Fatalf("expected incomplete cat 2 to stay default (with raw partial rows flagged), got %+v", cat2)
	}
	cat3, _ := st.GetCategory(ctx, 3)
	if cat3.ScoringMode != domain.ScoringModeDefault || !cat3.HasSubmissions {
		t.Fatalf("expected mixed cat 3 to stay default (with raw mixed rows flagged), got %+v", cat3)
	}
}

func TestMySQLConcurrencyVoteRace(t *testing.T) {
	st := openMySQLTestStore(t)
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if _, err := st.EnsureDefaultSiteConfig(ctx, "admin123"); err != nil {
		t.Fatalf("EnsureDefaultSiteConfig failed: %v", err)
	}

	vCount := 2
	cat, err := st.CreateCategory(ctx, domain.Category{
		Name:            "并发投票组",
		ScoringMode:     domain.ScoringModeVote,
		VoteSelectCount: &vCount,
	})
	if err != nil {
		t.Fatalf("CreateCategory failed: %v", err)
	}
	var pIDs []int64
	for i := 1; i <= 4; i++ {
		p, err := st.CreateParticipant(ctx, domain.Participant{
			CategoryID: cat.ID,
			Name:       fmt.Sprintf("选手%d", i),
			SortOrder:  i,
		})
		if err != nil {
			t.Fatalf("CreateParticipant failed: %v", err)
		}
		pIDs = append(pIDs, p.ID)
	}
	judges, err := st.BatchCreateJudges(ctx, []string{"并发评委"}, 0, "")
	if err != nil {
		t.Fatalf("BatchCreateJudges failed: %v", err)
	}
	tok := judges[0].Token

	// 10 goroutines concurrently submit different valid 2-participant combinations.
	var okCount, errCount atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	combos := [][]int64{
		{pIDs[0], pIDs[1]},
		{pIDs[1], pIDs[2]},
		{pIDs[2], pIDs[3]},
		{pIDs[0], pIDs[3]},
		{pIDs[0], pIDs[2]},
	}
	ver := catVersionForTest(t, st, cat.ID)
	for g := 0; g < 10; g++ {
		wg.Add(1)
		pair := combos[g%len(combos)]
		go func(ids []int64) {
			defer wg.Done()
			<-start
			if _, _, err := st.SubmitJudgeVotesTx(ctx, tok, cat.ID, ids, ver); err == nil {
				okCount.Add(1)
			} else {
				errCount.Add(1)
			}
		}(pair)
	}
	close(start)
	wg.Wait()

	if okCount.Load() != 1 || errCount.Load() != 9 {
		t.Fatalf("expected 1 success and 9 conflicts in concurrent vote race, got ok=%d err=%d", okCount.Load(), errCount.Load())
	}

	votes, err := st.ListAllVotes(ctx)
	if err != nil {
		t.Fatalf("ListAllVotes failed: %v", err)
	}
	if len(votes) != 2 {
		t.Fatalf("expected exact 2 votes stored, got %d", len(votes))
	}
	subs, err := st.ListAllSubmissions(ctx)
	if err != nil {
		t.Fatalf("ListAllSubmissions failed: %v", err)
	}
	if len(subs) != 1 || subs[0].VoteSelectCount != 2 {
		t.Fatalf("expected 1 submission with vote_select_count=2, got %+v", subs)
	}
}

func TestMySQLConcurrencyScoreVsParticipantAdd(t *testing.T) {
	st := openMySQLTestStore(t)
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if _, err := st.EnsureDefaultSiteConfig(ctx, "admin123"); err != nil {
		t.Fatalf("EnsureDefaultSiteConfig failed: %v", err)
	}

	judges, err := st.BatchCreateJudges(ctx, []string{"评分并发评委"}, 0, "")
	if err != nil {
		t.Fatalf("BatchCreateJudges failed: %v", err)
	}
	tok := judges[0].Token
	sc := domain.CentiScore(9000)

	for iter := 0; iter < 15; iter++ {
		cat, err := st.CreateCategory(ctx, domain.Category{
			Name:        fmt.Sprintf("补录竞争组-%d", iter),
			SortOrder:   iter + 1,
			ScoringMode: domain.ScoringModeDefault,
		})
		if err != nil {
			t.Fatalf("CreateCategory failed: %v", err)
		}
		p1, err := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "甲", SortOrder: 1})
		if err != nil {
			t.Fatalf("CreateParticipant p1 failed: %v", err)
		}
		p2, err := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "乙", SortOrder: 2})
		if err != nil {
			t.Fatalf("CreateParticipant p2 failed: %v", err)
		}

		catVer := catVersionForTest(t, st, cat.ID)
		var submitErr, addErr error
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, _, submitErr = st.SubmitJudgeScoresTx(ctx, tok, cat.ID, []ScoreSubmitEntry{
				{ParticipantID: p1.ID, Score: &sc},
				{ParticipantID: p2.ID, Score: &sc},
			}, catVer)
		}()
		go func() {
			defer wg.Done()
			<-start
			_, addErr = st.CreateParticipantChecked(ctx, domain.Participant{
				CategoryID: cat.ID,
				Name:       "丙-并发补录",
				SortOrder:  3,
			}, cat.Name)
		}()
		close(start)
		wg.Wait()

		parts, err := st.ListParticipants(ctx, &cat.ID)
		if err != nil {
			t.Fatalf("ListParticipants failed: %v", err)
		}
		subs, err := st.ListAllSubmissions(ctx)
		if err != nil {
			t.Fatalf("ListAllSubmissions failed: %v", err)
		}
		var catSubs int
		for _, sub := range subs {
			if sub.CategoryID == cat.ID {
				catSubs++
			}
		}

		// Invariant: both operations cannot both succeed in leaving a 2/3 incomplete submission!
		if submitErr == nil && addErr == nil {
			t.Fatalf("iter %d: both SubmitJudgeScoresTx and CreateParticipantChecked succeeded! parts=%d subs=%d", iter, len(parts), catSubs)
		}
		if catSubs > 0 {
			scores, err := st.ListAllScores(ctx)
			if err != nil {
				t.Fatalf("ListAllScores failed: %v", err)
			}
			var count int
			for _, rec := range scores {
				if rec.CategoryID == cat.ID {
					count++
				}
			}
			if count != len(parts) {
				t.Fatalf("iter %d: partial submission detected! scores=%d participants=%d", iter, count, len(parts))
			}
		}
	}
}

func TestMySQLConcurrencyConfigVsScoreSubmit(t *testing.T) {
	st := openMySQLTestStore(t)
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if _, err := st.EnsureDefaultSiteConfig(ctx, "admin123"); err != nil {
		t.Fatalf("EnsureDefaultSiteConfig failed: %v", err)
	}
	judges, err := st.BatchCreateJudges(ctx, []string{"尺度竞态评委"}, 0, "")
	if err != nil {
		t.Fatalf("BatchCreateJudges failed: %v", err)
	}
	tok := judges[0].Token
	sc90 := domain.CentiScore(9000) // valid under [0, 100], invalid once score_max becomes 10

	for iter := 0; iter < 15; iter++ {
		// Reset site_config to 100 scale before each round in a fresh DB reset or clean category.
		resetMySQLSchema(t, st)
		if err := st.Migrate(ctx); err != nil {
			t.Fatalf("Migrate failed: %v", err)
		}
		if _, err := st.EnsureDefaultSiteConfig(ctx, "admin123"); err != nil {
			t.Fatalf("EnsureDefaultSiteConfig failed: %v", err)
		}
		// Need to recreate judge after reset
		js, err := st.BatchCreateJudges(ctx, []string{"尺度竞态评委"}, 0, "")
		if err != nil {
			t.Fatalf("BatchCreateJudges failed: %v", err)
		}
		tok = js[0].Token

		cat, err := st.CreateCategory(ctx, domain.Category{
			Name:        fmt.Sprintf("尺度锁定组-%d", iter),
			ScoringMode: domain.ScoringModeDefault,
		})
		if err != nil {
			t.Fatalf("CreateCategory failed: %v", err)
		}
		p1, err := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "甲", SortOrder: 1})
		if err != nil {
			t.Fatalf("CreateParticipant failed: %v", err)
		}

		catVer := catVersionForTest(t, st, cat.ID)
		var submitErr, cfgErr error
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, _, submitErr = st.SubmitJudgeScoresTx(ctx, tok, cat.ID, []ScoreSubmitEntry{
				{ParticipantID: p1.ID, Score: &sc90},
			}, catVer)
		}()
		go func() {
			defer wg.Done()
			<-start
			_, cfgErr = st.UpdateSiteConfigChecked(ctx, func(cfg *domain.SiteConfig) error {
				cfg.ScoreMax = 1000 // 10.00
				return nil
			})
		}()
		close(start)
		wg.Wait()

		// Invariant: cannot have a 90-point submission while global ScoreMax became 10.00 and category wasn't frozen first.
		cfg, _ := st.GetSiteConfig(ctx)
		catAfter, _ := st.GetCategory(ctx, cat.ID)
		if submitErr == nil && cfgErr == nil {
			// If both succeeded, submission MUST have happened first and frozen catAfter.ScoreMax=10000?
			// Actually UpdateSiteConfigChecked allows global ScoreMax change because catAfter had its scale frozen on submit!
			// Wait: verify if catAfter IS frozen to ScoreMax=10000 whenever a 90-point score exists!
			if catAfter.ScoreMax == nil || *catAfter.ScoreMax < 9000 {
				t.Fatalf("iter %d: 90pt submission + config change both succeeded without freezing cat ScoreMax! cfg.ScoreMax=%v cat=%+v", iter, cfg.ScoreMax, catAfter)
			}
		}
		if submitErr == nil && (catAfter.ScoreMax == nil || *catAfter.ScoreMax != 10000) {
			t.Fatalf("iter %d: submitted 90pt score must correspond to cat ScoreMax=10000, got %+v", iter, catAfter.ScoreMax)
		}
	}
}

func TestMySQLConcurrencyVoteDeleteRollbackVsSubmit(t *testing.T) {
	st := openMySQLTestStore(t)
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if _, err := st.EnsureDefaultSiteConfig(ctx, "admin123"); err != nil {
		t.Fatalf("EnsureDefaultSiteConfig failed: %v", err)
	}
	vCount := 2
	judges, err := st.BatchCreateJudges(ctx, []string{"评委甲", "评委乙"}, 0, "")
	if err != nil {
		t.Fatalf("BatchCreateJudges failed: %v", err)
	}

	for iter := 0; iter < 10; iter++ {
		cat, err := st.CreateCategory(ctx, domain.Category{
			Name:            fmt.Sprintf("删人回退竞态-%d", iter),
			SortOrder:       iter + 1,
			ScoringMode:     domain.ScoringModeVote,
			VoteSelectCount: &vCount,
		})
		if err != nil {
			t.Fatalf("CreateCategory failed: %v", err)
		}
		p1, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "目标选手", SortOrder: 1})
		p2, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "保留甲", SortOrder: 2})
		p3, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "保留乙", SortOrder: 3})

		// Judge 0 votes for P1, P2 before race.
		if _, _, err := st.SubmitJudgeVotesTx(ctx, judges[0].Token, cat.ID, []int64{p1.ID, p2.ID}, catVersionForTest(t, st, cat.ID)); err != nil {
			t.Fatalf("initial vote failed: %v", err)
		}

		// Race: Judge 1 submits vote for P1, P3 while Admin force-deletes P1.
		raceVer := catVersionForTest(t, st, cat.ID)
		start := make(chan struct{})
		var wg sync.WaitGroup
		var delErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, _, _ = st.SubmitJudgeVotesTx(ctx, judges[1].Token, cat.ID, []int64{p1.ID, p3.ID}, raceVer)
		}()
		go func() {
			defer wg.Done()
			<-start
			_, _, delErr = st.DeleteParticipant(ctx, p1.ID, true)
		}()
		close(start)
		wg.Wait()

		if delErr != nil && !errors.Is(delErr, ErrNotFound) {
			t.Fatalf("iter %d: unexpected DeleteParticipant error: %v", iter, delErr)
		}

		// Verify P1 is deleted and ZERO votes or submissions exist in partial state for this category.
		votes, _ := st.ListAllVotes(ctx)
		subs, _ := st.ListAllSubmissions(ctx)
		catVotes := 0
		for _, v := range votes {
			if v.CategoryID == cat.ID {
				catVotes++
			}
		}
		catSubs := 0
		for _, s := range subs {
			if s.CategoryID == cat.ID {
				catSubs++
			}
		}
		if catVotes != 0 || catSubs != 0 {
			t.Fatalf("iter %d: expected complete vote rollback after P1 delete, got votes=%d subs=%d", iter, catVotes, catSubs)
		}
	}
}

func TestMySQLReadOnlySnapshotConsistency(t *testing.T) {
	st := openMySQLTestStore(t)
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if _, err := st.EnsureDefaultSiteConfig(ctx, "admin123"); err != nil {
		t.Fatalf("EnsureDefaultSiteConfig failed: %v", err)
	}

	cat, err := st.CreateCategory(ctx, domain.Category{
		Name:        "快照一致性组",
		ScoringMode: domain.ScoringModeScore,
	})
	if err != nil {
		t.Fatalf("CreateCategory failed: %v", err)
	}
	var pIDs []int64
	for i := 1; i <= 5; i++ {
		p, err := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: fmt.Sprintf("选手%d", i), SortOrder: i})
		if err != nil {
			t.Fatalf("CreateParticipant failed: %v", err)
		}
		pIDs = append(pIDs, p.ID)
	}
	judges, err := st.BatchCreateJudges(ctx, nil, 12, "快照评委")
	if err != nil {
		t.Fatalf("BatchCreateJudges failed: %v", err)
	}

	stopReaders := make(chan struct{})
	var readerErr error
	var readerMu sync.Mutex
	var readers sync.WaitGroup

	for r := 0; r < 4; r++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stopReaders:
					return
				default:
				}
				snap, err := st.LoadScoreboardData(ctx)
				if err != nil {
					readerMu.Lock()
					if readerErr == nil {
						readerErr = err
					}
					readerMu.Unlock()
					return
				}
				// Count scores per judge inside snapshot: for every score row belonging to a judge,
				// either 0 scores or all 5 scores must appear, AND submission row count must match!
				scoreCountByJudge := make(map[int64]int)
				for _, sc := range snap.Scores {
					scoreCountByJudge[sc.JudgeID]++
				}
				subByJudge := make(map[int64]bool)
				for _, sub := range snap.Submissions {
					subByJudge[sub.JudgeID] = true
				}
				for jid, cnt := range scoreCountByJudge {
					if cnt != len(pIDs) || !subByJudge[jid] {
						readerMu.Lock()
						if readerErr == nil {
							readerErr = fmt.Errorf("inconsistent snapshot for judge %d: scores=%d subExists=%v", jid, cnt, subByJudge[jid])
						}
						readerMu.Unlock()
						return
					}
				}
				if len(snap.Submissions) != len(scoreCountByJudge) {
					readerMu.Lock()
					if readerErr == nil {
						readerErr = fmt.Errorf("submission count %d != judge score sets %d", len(snap.Submissions), len(scoreCountByJudge))
					}
					readerMu.Unlock()
					return
				}
			}
		}()
	}

	var writers sync.WaitGroup
	catVer := catVersionForTest(t, st, cat.ID)
	for _, j := range judges {
		j := j
		writers.Add(1)
		go func() {
			defer writers.Done()
			entries := make([]ScoreSubmitEntry, 0, len(pIDs))
			for idx, pid := range pIDs {
				sc := domain.CentiScore(7000 + idx*500)
				entries = append(entries, ScoreSubmitEntry{ParticipantID: pid, Score: &sc})
			}
			if _, _, err := st.SubmitJudgeScoresTx(ctx, j.Token, cat.ID, entries, catVer); err != nil {
				readerMu.Lock()
				if readerErr == nil {
					readerErr = fmt.Errorf("judge %d submit failed: %w", j.ID, err)
				}
				readerMu.Unlock()
			}
		}()
	}
	writers.Wait()
	close(stopReaders)
	readers.Wait()

	if readerErr != nil {
		t.Fatalf("snapshot consistency violation: %v", readerErr)
	}
}

func TestMySQLConcurrencyJudgePermsVsActive(t *testing.T) {
	st := openMySQLTestStore(t)
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if _, err := st.EnsureDefaultSiteConfig(ctx, "admin123"); err != nil {
		t.Fatalf("EnsureDefaultSiteConfig failed: %v", err)
	}

	catA, _ := st.CreateCategory(ctx, domain.Category{Name: "项目A", SortOrder: 1})
	catB, _ := st.CreateCategory(ctx, domain.Category{Name: "项目B", SortOrder: 2})

	for iter := 0; iter < 15; iter++ {
		judges, err := st.BatchCreateJudges(ctx, []string{fmt.Sprintf("竞态评委-%d", iter)}, 0, "")
		if err != nil {
			t.Fatalf("BatchCreateJudges failed: %v", err)
		}
		jid := judges[0].ID
		f := false
		if _, err := st.UpdateJudge(ctx, jid, nil, nil, &f, nil, false, false, ""); err != nil {
			t.Fatalf("disable judge failed: %v", err)
		}

		start := make(chan struct{})
		var wg sync.WaitGroup
		var permErr, activeErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			permErr = st.BatchUpdateJudgePermissions(ctx, []int64{jid}, []int64{catA.ID}, false)
		}()
		go func() {
			defer wg.Done()
			<-start
			tr := true
			_, activeErr = st.UpdateJudge(ctx, jid, nil, nil, &tr, nil, false, false, "")
		}()
		close(start)
		wg.Wait()

		if permErr != nil || activeErr != nil {
			t.Fatalf("iter %d: unexpected error perm=%v active=%v", iter, permErr, activeErr)
		}
		jAfter, err := st.GetJudgeByID(ctx, jid)
		if err != nil {
			t.Fatalf("GetJudgeByID failed: %v", err)
		}
		if !jAfter.IsActive || jAfter.AllCategoriesAllowed || len(jAfter.AllowedCategoryIDs) != 1 || jAfter.AllowedCategoryIDs[0] != catA.ID {
			t.Fatalf("iter %d: concurrent active toggle clobbered restricted permissions: %+v", iter, jAfter)
		}
	}

	t.Run("only one permission edit may use the same version", func(t *testing.T) {
		judges, err := st.BatchCreateJudges(ctx, []string{"并发授权"}, 0, "")
		if err != nil {
			t.Fatal(err)
		}
		judge := judges[0]
		start := make(chan struct{})
		results := make(chan error, 2)
		for _, cid := range []int64{catA.ID, catB.ID} {
			go func() {
				<-start
				_, err := st.UpdateJudge(ctx, judge.ID, nil, nil, nil, []int64{cid}, false, true, judge.Version)
				results <- err
			}()
		}
		close(start)
		first, second := <-results, <-results
		if first != nil {
			first, second = second, first
		}
		var conflict *RequestError
		if first != nil || !errors.As(second, &conflict) || conflict.Status != http.StatusConflict {
			t.Fatalf("expected one success and one version conflict, got %v and %v", first, second)
		}
	})
}

func TestMySQLConcurrencyNonForceDelete(t *testing.T) {
	st := openMySQLTestStore(t)
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if _, err := st.EnsureDefaultSiteConfig(ctx, "admin123"); err != nil {
		t.Fatalf("EnsureDefaultSiteConfig failed: %v", err)
	}

	sel := 1
	judges, _ := st.BatchCreateJudges(ctx, []string{"删评委目标", "常规评委"}, 0, "")

	for iter := 0; iter < 12; iter++ {
		// 1) Non-force DeleteParticipant vs SubmitJudgeVotesTx
		vCat, _ := st.CreateCategory(ctx, domain.Category{
			Name:            fmt.Sprintf("非强制删选手-%d", iter),
			SortOrder:       iter*2 + 1,
			ScoringMode:     domain.ScoringModeVote,
			VoteSelectCount: &sel,
		})
		pDel, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: vCat.ID, Name: "甲", SortOrder: 1})
		_, _ = st.CreateParticipant(ctx, domain.Participant{CategoryID: vCat.ID, Name: "乙", SortOrder: 2})

		vCatVer := catVersionForTest(t, st, vCat.ID)
		var voteErr, delPErr error
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, _, voteErr = st.SubmitJudgeVotesTx(ctx, judges[1].Token, vCat.ID, []int64{pDel.ID}, vCatVer)
		}()
		go func() {
			defer wg.Done()
			<-start
			_, _, delPErr = st.DeleteParticipant(ctx, pDel.ID, false)
		}()
		close(start)
		wg.Wait()

		if voteErr == nil && delPErr == nil {
			t.Fatalf("iter %d: non-force DeleteParticipant silently deleted a committed vote!", iter)
		}
		if delPErr == nil {
			// Delete won first -> vote must have failed, and 0 votes exist for vCat.
			if voteErr == nil {
				t.Fatalf("iter %d: vote should have failed after participant deletion", iter)
			}
		} else {
			var re *RequestError
			if !errors.As(delPErr, &re) || re.Status != http.StatusConflict {
				t.Fatalf("iter %d: expected 409 conflict on non-force DeleteParticipant, got %v", iter, delPErr)
			}
		}

		// 2) Non-force DeleteCategory vs CreateParticipantChecked
		eCat, _ := st.CreateCategory(ctx, domain.Category{
			Name:      fmt.Sprintf("非强制删空组-%d", iter),
			SortOrder: iter*2 + 2,
		})
		var addPErr, delCErr error
		start2 := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start2
			_, addPErr = st.CreateParticipantChecked(ctx, domain.Participant{CategoryID: eCat.ID, Name: "新选手", SortOrder: 1}, "")
		}()
		go func() {
			defer wg.Done()
			<-start2
			_, delCErr = st.DeleteCategory(ctx, eCat.ID, false)
		}()
		close(start2)
		wg.Wait()

		if addPErr == nil && delCErr == nil {
			t.Fatalf("iter %d: non-force DeleteCategory silently deleted a concurrently added participant!", iter)
		}
		if delCErr != nil {
			var re *RequestError
			if !errors.As(delCErr, &re) || re.Status != http.StatusConflict {
				t.Fatalf("iter %d: expected 409 conflict on non-force DeleteCategory, got %v", iter, delCErr)
			}
		}
	}

	// 3) Non-force DeleteJudge vs SubmitJudgeScoresTx
	sCat, _ := st.CreateCategory(ctx, domain.Category{Name: "删评委评分竞态", SortOrder: 99, ScoringMode: domain.ScoringModeScore})
	sp, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: sCat.ID, Name: "唯一选手", SortOrder: 1})
	sc := domain.CentiScore(8800)
	sCatVer := catVersionForTest(t, st, sCat.ID)
	var subErr, delJErr error
	start3 := make(chan struct{})
	var wg3 sync.WaitGroup
	wg3.Add(2)
	go func() {
		defer wg3.Done()
		<-start3
		_, _, subErr = st.SubmitJudgeScoresTx(ctx, judges[0].Token, sCat.ID, []ScoreSubmitEntry{{ParticipantID: sp.ID, Score: &sc}}, sCatVer)
	}()
	go func() {
		defer wg3.Done()
		<-start3
		_, delJErr = st.DeleteJudge(ctx, judges[0].ID, false)
	}()
	close(start3)
	wg3.Wait()
	if subErr == nil && delJErr == nil {
		t.Fatal("non-force DeleteJudge silently deleted a committed judge submission!")
	}
}

func TestMySQLConcurrencyBatchCreateJudgesOrder(t *testing.T) {
	st := openMySQLTestStore(t)
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if _, err := st.EnsureDefaultSiteConfig(ctx, "admin123"); err != nil {
		t.Fatalf("EnsureDefaultSiteConfig failed: %v", err)
	}

	const goroutines = 5
	const batchSize = 3
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, goroutines)
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := st.BatchCreateJudges(ctx, nil, batchSize, "评委")
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent BatchCreateJudges failed: %v", err)
		}
	}

	all, err := st.ListJudges(ctx, false)
	if err != nil {
		t.Fatalf("ListJudges failed: %v", err)
	}
	if len(all) != goroutines*batchSize {
		t.Fatalf("expected %d judges, got %d", goroutines*batchSize, len(all))
	}
	orders := make(map[int]bool, len(all))
	names := make(map[string]bool, len(all))
	for _, j := range all {
		if orders[j.SortOrder] {
			t.Fatalf("duplicate sort_order %d generated under concurrency", j.SortOrder)
		}
		orders[j.SortOrder] = true
		if names[j.Name] {
			t.Fatalf("duplicate default name %q generated under concurrency", j.Name)
		}
		names[j.Name] = true
	}

	// Verify toggling is_active on a created judge succeeds cleanly without ErrDuplicateOrder.
	f := false
	if _, err := st.UpdateJudge(ctx, all[0].ID, nil, nil, &f, nil, false, false, ""); err != nil {
		t.Fatalf("disabling judge after concurrent batch create failed: %v", err)
	}
}
