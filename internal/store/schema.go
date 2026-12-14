package store

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"time"
)

// Migrate creates all tables and indexes idempotently for SQLite or MySQL and upgrades legacy schemas.
func (s *Store) Migrate(ctx context.Context) error {
	stmts := sqliteSchemaStatements()
	if s.driver == "mysql" {
		stmts = mysqlSchemaStatements()
	}

	for _, stmt := range stmts {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("migrate failed on statement (%s): %w", stmt, err)
		}
	}

	if err := s.migrateLegacyColumnsAndBackfill(ctx); err != nil {
		return fmt.Errorf("migrate upgrade failed: %w", err)
	}
	return nil
}

func (s *Store) hasColumn(ctx context.Context, table, column string) (bool, error) {
	if s.driver == "mysql" {
		var count int
		err := s.db.QueryRowContext(ctx, `
			SELECT COUNT(*)
			FROM information_schema.COLUMNS
			WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?
		`, table, column).Scan(&count)
		return count > 0, err
	}

	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return false, err
	}
	defer rows.Close()

	for rows.Next() {
		var cid int
		var name, colType string
		var notNull int
		var dflt any
		var pk int
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (s *Store) hasTable(ctx context.Context, table string) (bool, error) {
	if s.driver == "mysql" {
		var count int
		err := s.db.QueryRowContext(ctx, `
			SELECT COUNT(*)
			FROM information_schema.TABLES
			WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?
		`, table).Scan(&count)
		return count > 0, err
	}
	var count int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM sqlite_master
		WHERE type = 'table' AND name = ?
	`, table).Scan(&count)
	return count > 0, err
}

func (s *Store) hasMySQLIndex(ctx context.Context, table, indexName string) (bool, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM information_schema.STATISTICS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND INDEX_NAME = ?
	`, table, indexName).Scan(&count)
	return count > 0, err
}

func (s *Store) migrateLegacyColumnsAndBackfill(ctx context.Context) error {
	// 1. Ensure judges.all_categories_allowed exists and backfill restricted judges.
	hasAllAllowed, err := s.hasColumn(ctx, "judges", "all_categories_allowed")
	if err != nil {
		return err
	}
	if !hasAllAllowed {
		ddl := `ALTER TABLE judges ADD COLUMN all_categories_allowed INTEGER NOT NULL DEFAULT 1`
		if s.driver == "mysql" {
			ddl = `ALTER TABLE judges ADD COLUMN all_categories_allowed TINYINT(1) NOT NULL DEFAULT 1`
		}
		if _, err := s.db.ExecContext(ctx, ddl); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `
			UPDATE judges
			SET all_categories_allowed = 0
			WHERE id IN (SELECT DISTINCT judge_id FROM judge_allowed_categories)
		`); err != nil {
			return err
		}
	}

	// 2. Ensure scores.category_id exists and backfill from participants.
	hasScoreCatID, err := s.hasColumn(ctx, "scores", "category_id")
	if err != nil {
		return err
	}
	if !hasScoreCatID {
		ddl := `ALTER TABLE scores ADD COLUMN category_id INTEGER NOT NULL DEFAULT 0`
		if s.driver == "mysql" {
			ddl = `ALTER TABLE scores ADD COLUMN category_id BIGINT NOT NULL DEFAULT 0`
		}
		if _, err := s.db.ExecContext(ctx, ddl); err != nil {
			return err
		}
	}

	if _, err := s.db.ExecContext(ctx, `
		UPDATE scores
		SET category_id = (SELECT p.category_id FROM participants p WHERE p.id = scores.participant_id)
		WHERE category_id = 0
	`); err != nil {
		return err
	}

	if s.driver == "mysql" {
		hasIdx, err := s.hasMySQLIndex(ctx, "scores", "idx_scores_category")
		if err != nil {
			return err
		}
		if !hasIdx {
			if _, err := s.db.ExecContext(ctx, `CREATE INDEX idx_scores_category ON scores(category_id)`); err != nil {
				return err
			}
		}
	} else {
		if _, err := s.db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_scores_category ON scores(category_id)`); err != nil {
			return err
		}
	}

	// 3. Backfill submissions table safely from historical scores and votes.
	// Mixed-mode categories, incomplete score sets, and partial vote ballots are NOT promoted
	// to complete submissions — their raw records remain visible for admin review/reset.
	insertIgnore := "INSERT OR IGNORE"
	if s.driver == "mysql" {
		insertIgnore = "INSERT IGNORE"
	}

	mixedCats := make(map[int64]bool)
	mixRows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT sc.category_id
		FROM scores sc
		JOIN votes v ON v.category_id = sc.category_id
		WHERE sc.category_id > 0
	`)
	if err != nil {
		return err
	}
	for mixRows.Next() {
		var cid int64
		if err := mixRows.Scan(&cid); err != nil {
			_ = mixRows.Close()
			return err
		}
		mixedCats[cid] = true
		log.Printf("legacy migration warning: category %d has mixed score and vote records; skipping automatic submission lock/mode freeze", cid)
	}
	if err := mixRows.Err(); err != nil {
		_ = mixRows.Close()
		return err
	}
	_ = mixRows.Close()

	pCountByCat := make(map[int64]int)
	pRows, err := s.db.QueryContext(ctx, `SELECT category_id, COUNT(*) FROM participants GROUP BY category_id`)
	if err != nil {
		return err
	}
	for pRows.Next() {
		var cid int64
		var cnt int
		if err := pRows.Scan(&cid, &cnt); err != nil {
			_ = pRows.Close()
			return err
		}
		pCountByCat[cid] = cnt
	}
	if err := pRows.Err(); err != nil {
		_ = pRows.Close()
		return err
	}
	_ = pRows.Close()

	type catMeta struct {
		mode            string
		voteSelectCount sql.NullInt64
		scoreMin        sql.NullInt64
		scoreMax        sql.NullInt64
		scoreValueType  sql.NullString
		allowDup        sql.NullBool
	}
	catMetaByID := make(map[int64]catMeta)
	cmRows, err := s.db.QueryContext(ctx, `
		SELECT id, scoring_mode, vote_select_count, score_min, score_max, score_value_type, allow_duplicate_scores
		FROM categories
	`)
	if err != nil {
		return err
	}
	for cmRows.Next() {
		var cid int64
		var m catMeta
		if err := cmRows.Scan(&cid, &m.mode, &m.voteSelectCount, &m.scoreMin, &m.scoreMax, &m.scoreValueType, &m.allowDup); err != nil {
			_ = cmRows.Close()
			return err
		}
		catMetaByID[cid] = m
	}
	if err := cmRows.Err(); err != nil {
		_ = cmRows.Close()
		return err
	}
	_ = cmRows.Close()

	hasCfg := false
	var cfgScoreMin, cfgScoreMax int64
	var cfgScoreType string
	var cfgAllowDup bool
	var cfgVoteSelect int
	cfgRow := s.db.QueryRowContext(ctx, `
		SELECT score_min, score_max, score_value_type, allow_duplicate_scores, vote_select_count
		FROM site_config WHERE id = 1
	`)
	if err := cfgRow.Scan(&cfgScoreMin, &cfgScoreMax, &cfgScoreType, &cfgAllowDup, &cfgVoteSelect); err == nil {
		hasCfg = true
	} else if err != sql.ErrNoRows {
		return err
	}

	type backfillSub struct {
		judgeID   int64
		catID     int64
		count     int
		createdAt time.Time
	}

	parseAggTime := func(raw any) time.Time {
		switch v := raw.(type) {
		case time.Time:
			return v
		case []byte:
			raw = string(v)
		}
		if s, ok := raw.(string); ok {
			for _, layout := range []string{
				time.RFC3339Nano,
				time.RFC3339,
				"2006-01-02 15:04:05.999999999-07:00",
				"2006-01-02 15:04:05.999999999",
				"2006-01-02 15:04:05",
			} {
				if parsed, perr := time.Parse(layout, s); perr == nil {
					return parsed
				}
			}
		}
		return time.Now().UTC()
	}

	// Scan legacy score groups and backfill only complete submissions.
	var scoreSubs []backfillSub
	frozenScoreCats := make(map[int64]bool)
	scRows, err := s.db.QueryContext(ctx, `
		SELECT judge_id, category_id, COUNT(DISTINCT participant_id), MIN(created_at)
		FROM scores
		WHERE category_id > 0
		GROUP BY judge_id, category_id
	`)
	if err != nil {
		return err
	}
	for scRows.Next() {
		var b backfillSub
		var rawTime any
		if err := scRows.Scan(&b.judgeID, &b.catID, &b.count, &rawTime); err != nil {
			_ = scRows.Close()
			return err
		}
		b.createdAt = parseAggTime(rawTime)
		if mixedCats[b.catID] {
			continue
		}
		expectedP := pCountByCat[b.catID]
		if expectedP <= 0 || b.count < expectedP {
			log.Printf("legacy migration warning: skipping incomplete score submission (judge=%d, category=%d, scored=%d/%d)", b.judgeID, b.catID, b.count, expectedP)
			continue
		}
		scoreSubs = append(scoreSubs, b)
		frozenScoreCats[b.catID] = true
	}
	if err := scRows.Err(); err != nil {
		_ = scRows.Close()
		return err
	}
	_ = scRows.Close()

	for _, b := range scoreSubs {
		if _, err := s.db.ExecContext(ctx, fmt.Sprintf(`
			%s INTO submissions (judge_id, category_id, mode, vote_select_count, created_at)
			VALUES (?, ?, 'score', 0, ?)
		`, insertIgnore), b.judgeID, b.catID, b.createdAt); err != nil {
			return err
		}
	}

	// Scan legacy vote groups and backfill only complete ballots matching expected vote_select_count.
	var voteSubs []backfillSub
	frozenVoteCats := make(map[int64]int)
	vRows, err := s.db.QueryContext(ctx, `
		SELECT judge_id, category_id, COUNT(*), MIN(created_at)
		FROM votes
		GROUP BY judge_id, category_id
	`)
	if err != nil {
		return err
	}
	for vRows.Next() {
		var b backfillSub
		var rawTime any
		if err := vRows.Scan(&b.judgeID, &b.catID, &b.count, &rawTime); err != nil {
			_ = vRows.Close()
			return err
		}
		b.createdAt = parseAggTime(rawTime)
		if mixedCats[b.catID] {
			continue
		}
		meta := catMetaByID[b.catID]
		expectedVotes := 0
		if meta.mode == "vote" && meta.voteSelectCount.Valid && meta.voteSelectCount.Int64 > 0 {
			expectedVotes = int(meta.voteSelectCount.Int64)
		} else if hasCfg && cfgVoteSelect > 0 {
			expectedVotes = cfgVoteSelect
		} else if meta.voteSelectCount.Valid && meta.voteSelectCount.Int64 > 0 {
			expectedVotes = int(meta.voteSelectCount.Int64)
		}
		if expectedVotes <= 0 || b.count != expectedVotes {
			log.Printf("legacy migration warning: skipping incomplete/mismatched vote submission (judge=%d, category=%d, votes=%d, expected=%d)", b.judgeID, b.catID, b.count, expectedVotes)
			continue
		}
		voteSubs = append(voteSubs, b)
		if b.count > frozenVoteCats[b.catID] {
			frozenVoteCats[b.catID] = b.count
		}
	}
	if err := vRows.Err(); err != nil {
		_ = vRows.Close()
		return err
	}
	_ = vRows.Close()

	for _, b := range voteSubs {
		if _, err := s.db.ExecContext(ctx, fmt.Sprintf(`
			%s INTO submissions (judge_id, category_id, mode, vote_select_count, created_at)
			VALUES (?, ?, 'vote', ?, ?)
		`, insertIgnore), b.judgeID, b.catID, b.count, b.createdAt); err != nil {
			return err
		}
	}

	// 4. Freeze complete non-mixed legacy categories' effective mode and scale/quota.
	for cid := range frozenScoreCats {
		meta := catMetaByID[cid]
		if meta.mode == "default" || !meta.scoreMin.Valid || !meta.scoreMax.Valid || !meta.scoreValueType.Valid || !meta.allowDup.Valid {
			if hasCfg {
				if _, err := s.db.ExecContext(ctx, `
					UPDATE categories
					SET scoring_mode = 'score',
					    score_min = COALESCE(score_min, ?),
					    score_max = COALESCE(score_max, ?),
					    score_value_type = COALESCE(score_value_type, ?),
					    allow_duplicate_scores = COALESCE(allow_duplicate_scores, ?),
					    vote_select_count = NULL
					WHERE id = ?
				`, cfgScoreMin, cfgScoreMax, cfgScoreType, cfgAllowDup, cid); err != nil {
					return err
				}
			} else {
				if _, err := s.db.ExecContext(ctx, `
					UPDATE categories SET scoring_mode = 'score', vote_select_count = NULL WHERE id = ?
				`, cid); err != nil {
					return err
				}
			}
		}
	}
	for cid, sel := range frozenVoteCats {
		meta := catMetaByID[cid]
		if meta.mode == "default" || !meta.voteSelectCount.Valid {
			if _, err := s.db.ExecContext(ctx, `
				UPDATE categories
				SET scoring_mode = 'vote',
				    vote_select_count = ?,
				    score_min = NULL,
				    score_max = NULL,
				    score_value_type = NULL,
				    allow_duplicate_scores = NULL
				WHERE id = ?
			`, sel, cid); err != nil {
				return err
			}
		}
	}

	// 5. Migrate legacy singleton site_config admin credentials into admin_users (super_admin).
	if err := s.EnsureSuperAdminFromSiteConfig(ctx); err != nil {
		return err
	}

	// 6. Ensure participants.remark exists on upgraded databases.
	hasRemark, err := s.hasColumn(ctx, "participants", "remark")
	if err != nil {
		return err
	}
	if !hasRemark {
		ddl := `ALTER TABLE participants ADD COLUMN remark TEXT NOT NULL DEFAULT ''`
		if s.driver == "mysql" {
			ddl = `ALTER TABLE participants ADD COLUMN remark VARCHAR(500) NOT NULL DEFAULT ''`
		}
		if _, err := s.db.ExecContext(ctx, ddl); err != nil {
			return err
		}
	}
	return nil
}

func sqliteSchemaStatements() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS site_config (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			site_name TEXT NOT NULL DEFAULT '评分系统',
			site_subtitle TEXT NOT NULL DEFAULT '公平 · 公正 · 公开',
			accent_color TEXT NOT NULL DEFAULT 'indigo',
			logo_path TEXT NOT NULL DEFAULT '',
			base_url TEXT NOT NULL DEFAULT '',
			allow_scoring INTEGER NOT NULL DEFAULT 1,
			scoring_mode TEXT NOT NULL DEFAULT 'score',
			score_min INTEGER NOT NULL DEFAULT 0,
			score_max INTEGER NOT NULL DEFAULT 10000,
			score_value_type TEXT NOT NULL DEFAULT 'integer',
			allow_duplicate_scores INTEGER NOT NULL DEFAULT 1,
			exclude_extreme_scores INTEGER NOT NULL DEFAULT 0,
			exclude_lowest_count INTEGER NOT NULL DEFAULT 1,
			exclude_highest_count INTEGER NOT NULL DEFAULT 1,
			vote_select_count INTEGER NOT NULL DEFAULT 3,
			admin_password_hash TEXT NOT NULL,
			password_version INTEGER NOT NULL DEFAULT 1,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE TABLE IF NOT EXISTS categories (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL UNIQUE,
			sort_order INTEGER NOT NULL DEFAULT 0,
			description TEXT NOT NULL DEFAULT '',
			scoring_mode TEXT NOT NULL DEFAULT 'default',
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
		`CREATE TABLE IF NOT EXISTS participants (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			category_id INTEGER NOT NULL,
			name TEXT NOT NULL,
			sort_order INTEGER NOT NULL DEFAULT 0,
			unit TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			remark TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY (category_id) REFERENCES categories(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_participants_cat_order ON participants(category_id, sort_order, id)`,
		`CREATE TABLE IF NOT EXISTS judges (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			sort_order INTEGER NOT NULL DEFAULT 1,
			name TEXT NOT NULL,
			token TEXT NOT NULL UNIQUE,
			is_active INTEGER NOT NULL DEFAULT 1,
			all_categories_allowed INTEGER NOT NULL DEFAULT 1,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE TABLE IF NOT EXISTS judge_allowed_categories (
			judge_id INTEGER NOT NULL,
			category_id INTEGER NOT NULL,
			PRIMARY KEY (judge_id, category_id),
			FOREIGN KEY (judge_id) REFERENCES judges(id) ON DELETE CASCADE,
			FOREIGN KEY (category_id) REFERENCES categories(id) ON DELETE CASCADE
		)`,
		`CREATE TABLE IF NOT EXISTS submissions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			judge_id INTEGER NOT NULL,
			category_id INTEGER NOT NULL,
			mode TEXT NOT NULL,
			vote_select_count INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE (judge_id, category_id),
			FOREIGN KEY (judge_id) REFERENCES judges(id) ON DELETE CASCADE,
			FOREIGN KEY (category_id) REFERENCES categories(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_submissions_category ON submissions(category_id)`,
		`CREATE TABLE IF NOT EXISTS scores (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			judge_id INTEGER NOT NULL,
			category_id INTEGER NOT NULL,
			participant_id INTEGER NOT NULL,
			score INTEGER NOT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE (judge_id, participant_id),
			FOREIGN KEY (judge_id) REFERENCES judges(id) ON DELETE CASCADE,
			FOREIGN KEY (category_id) REFERENCES categories(id) ON DELETE CASCADE,
			FOREIGN KEY (participant_id) REFERENCES participants(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_scores_participant ON scores(participant_id)`,
		`CREATE TABLE IF NOT EXISTS votes (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			judge_id INTEGER NOT NULL,
			category_id INTEGER NOT NULL,
			participant_id INTEGER NOT NULL,
			vote_order INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE (judge_id, category_id, participant_id),
			FOREIGN KEY (judge_id) REFERENCES judges(id) ON DELETE CASCADE,
			FOREIGN KEY (category_id) REFERENCES categories(id) ON DELETE CASCADE,
			FOREIGN KEY (participant_id) REFERENCES participants(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_votes_cat ON votes(category_id)`,
		`CREATE TABLE IF NOT EXISTS admin_users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			username TEXT NOT NULL UNIQUE,
			display_name TEXT NOT NULL DEFAULT '',
			role TEXT NOT NULL,
			password_hash TEXT NOT NULL,
			password_version INTEGER NOT NULL DEFAULT 1,
			is_active INTEGER NOT NULL DEFAULT 1,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
	}
}

func mysqlSchemaStatements() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS site_config (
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
			vote_select_count INT NOT NULL DEFAULT 3,
			admin_password_hash VARCHAR(255) NOT NULL,
			password_version INT NOT NULL DEFAULT 1,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS categories (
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
		`CREATE TABLE IF NOT EXISTS participants (
			id BIGINT PRIMARY KEY AUTO_INCREMENT,
			category_id BIGINT NOT NULL,
			name VARCHAR(120) NOT NULL,
			sort_order INT NOT NULL DEFAULT 0,
			unit VARCHAR(200) NOT NULL DEFAULT '',
			description TEXT NOT NULL,
			remark VARCHAR(500) NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			INDEX idx_participants_cat_order (category_id, sort_order, id),
			CONSTRAINT fk_participants_category FOREIGN KEY (category_id) REFERENCES categories(id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS judges (
			id BIGINT PRIMARY KEY AUTO_INCREMENT,
			sort_order INT NOT NULL DEFAULT 1,
			name VARCHAR(120) NOT NULL,
			token VARCHAR(64) NOT NULL UNIQUE,
			is_active TINYINT(1) NOT NULL DEFAULT 1,
			all_categories_allowed TINYINT(1) NOT NULL DEFAULT 1,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS judge_allowed_categories (
			judge_id BIGINT NOT NULL,
			category_id BIGINT NOT NULL,
			PRIMARY KEY (judge_id, category_id),
			CONSTRAINT fk_jac_judge FOREIGN KEY (judge_id) REFERENCES judges(id) ON DELETE CASCADE,
			CONSTRAINT fk_jac_category FOREIGN KEY (category_id) REFERENCES categories(id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS submissions (
			id BIGINT PRIMARY KEY AUTO_INCREMENT,
			judge_id BIGINT NOT NULL,
			category_id BIGINT NOT NULL,
			mode VARCHAR(16) NOT NULL,
			vote_select_count INT NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE KEY uq_submissions_judge_category (judge_id, category_id),
			INDEX idx_submissions_category (category_id),
			CONSTRAINT fk_submissions_judge FOREIGN KEY (judge_id) REFERENCES judges(id) ON DELETE CASCADE,
			CONSTRAINT fk_submissions_category FOREIGN KEY (category_id) REFERENCES categories(id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS scores (
			id BIGINT PRIMARY KEY AUTO_INCREMENT,
			judge_id BIGINT NOT NULL,
			category_id BIGINT NOT NULL,
			participant_id BIGINT NOT NULL,
			score BIGINT NOT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE KEY uq_scores_judge_participant (judge_id, participant_id),
			INDEX idx_scores_participant (participant_id),
			INDEX idx_scores_category (category_id),
			CONSTRAINT fk_scores_judge FOREIGN KEY (judge_id) REFERENCES judges(id) ON DELETE CASCADE,
			CONSTRAINT fk_scores_category FOREIGN KEY (category_id) REFERENCES categories(id) ON DELETE CASCADE,
			CONSTRAINT fk_scores_participant FOREIGN KEY (participant_id) REFERENCES participants(id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS votes (
			id BIGINT PRIMARY KEY AUTO_INCREMENT,
			judge_id BIGINT NOT NULL,
			category_id BIGINT NOT NULL,
			participant_id BIGINT NOT NULL,
			vote_order INT NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE KEY uq_votes_judge_cat_participant (judge_id, category_id, participant_id),
			INDEX idx_votes_cat (category_id),
			CONSTRAINT fk_votes_judge FOREIGN KEY (judge_id) REFERENCES judges(id) ON DELETE CASCADE,
			CONSTRAINT fk_votes_category FOREIGN KEY (category_id) REFERENCES categories(id) ON DELETE CASCADE,
			CONSTRAINT fk_votes_participant FOREIGN KEY (participant_id) REFERENCES participants(id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS admin_users (
			id BIGINT PRIMARY KEY AUTO_INCREMENT,
			username VARCHAR(64) NOT NULL UNIQUE,
			display_name VARCHAR(120) NOT NULL DEFAULT '',
			role VARCHAR(24) NOT NULL,
			password_hash VARCHAR(255) NOT NULL,
			password_version INT NOT NULL DEFAULT 1,
			is_active TINYINT(1) NOT NULL DEFAULT 1,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	}
}
