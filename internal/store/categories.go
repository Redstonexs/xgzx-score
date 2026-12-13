package store

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/Redstonexs/xgzx-score/internal/domain"
)

func scanCategoryRow(scanner interface{ Scan(dest ...any) error }) (domain.Category, error) {
	var c domain.Category
	var mode string
	var scoreMin, scoreMax sql.NullInt64
	var scoreValType sql.NullString
	var allowDup, exclExt sql.NullBool
	var exclLow, exclHigh, voteSel sql.NullInt64
	var subCount int64

	err := scanner.Scan(
		&c.ID,
		&c.Name,
		&c.SortOrder,
		&c.Description,
		&mode,
		&scoreMin,
		&scoreMax,
		&scoreValType,
		&allowDup,
		&exclExt,
		&exclLow,
		&exclHigh,
		&voteSel,
		&c.ParticipantCount,
		&subCount,
	)
	if err != nil {
		return c, err
	}

	c.ScoringMode = domain.ScoringMode(mode)
	if scoreMin.Valid {
		v := domain.CentiScore(scoreMin.Int64)
		c.ScoreMin = &v
	}
	if scoreMax.Valid {
		v := domain.CentiScore(scoreMax.Int64)
		c.ScoreMax = &v
	}
	if scoreValType.Valid {
		v := domain.ScoreValueType(scoreValType.String)
		c.ScoreValueType = &v
	}
	if allowDup.Valid {
		v := allowDup.Bool
		c.AllowDuplicateScores = &v
	}
	if exclExt.Valid {
		v := exclExt.Bool
		c.ExcludeExtremeScores = &v
	}
	if exclLow.Valid {
		v := int(exclLow.Int64)
		c.ExcludeLowestCount = &v
	}
	if exclHigh.Valid {
		v := int(exclHigh.Int64)
		c.ExcludeHighestCount = &v
	}
	if voteSel.Valid {
		v := int(voteSel.Int64)
		c.VoteSelectCount = &v
	}
	c.HasSubmissions = subCount > 0
	return c, nil
}

const categorySelectSQL = `
	SELECT
		c.id, c.name, c.sort_order, c.description, c.scoring_mode,
		c.score_min, c.score_max, c.score_value_type,
		c.allow_duplicate_scores, c.exclude_extreme_scores,
		c.exclude_lowest_count, c.exclude_highest_count, c.vote_select_count,
		(SELECT COUNT(*) FROM participants p WHERE p.category_id = c.id) AS participant_count,
		(
			(SELECT COUNT(*) FROM submissions sb WHERE sb.category_id = c.id) +
			(SELECT COUNT(*) FROM scores sc WHERE sc.category_id = c.id) +
			(SELECT COUNT(*) FROM votes v WHERE v.category_id = c.id)
		) AS submission_count
	FROM categories c
`

func (s *Store) listCategoriesQ(ctx context.Context, q queryer) ([]domain.Category, error) {
	rows, err := q.QueryContext(ctx, categorySelectSQL+` ORDER BY c.sort_order ASC, c.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []domain.Category
	for rows.Next() {
		cat, err := scanCategoryRow(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, cat)
	}
	return result, rows.Err()
}

func (s *Store) ListCategories(ctx context.Context) ([]domain.Category, error) {
	return s.listCategoriesQ(ctx, s.db)
}

func (s *Store) getCategoryQ(ctx context.Context, q queryer, id int64) (domain.Category, error) {
	cat, err := scanCategoryRow(q.QueryRowContext(ctx, categorySelectSQL+` WHERE c.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return cat, ErrNotFound
	}
	return cat, err
}

func (s *Store) GetCategory(ctx context.Context, id int64) (domain.Category, error) {
	return s.getCategoryQ(ctx, s.db, id)
}

func (s *Store) GetCategoryByName(ctx context.Context, name string) (domain.Category, error) {
	cat, err := scanCategoryRow(s.db.QueryRowContext(ctx, categorySelectSQL+` WHERE c.name = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return cat, ErrNotFound
	}
	return cat, err
}

func (s *Store) NextCategoryOrder(ctx context.Context) (int, error) {
	var maxOrder sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT MAX(sort_order) FROM categories`).Scan(&maxOrder); err != nil {
		return 1, err
	}
	if !maxOrder.Valid {
		return 1, nil
	}
	return int(maxOrder.Int64) + 1, nil
}

func normalizeCategoryOverrides(cat *domain.Category) {
	switch cat.ScoringMode {
	case "", domain.ScoringModeDefault:
		cat.ScoringMode = domain.ScoringModeDefault
		cat.ScoreMin = nil
		cat.ScoreMax = nil
		cat.ScoreValueType = nil
		cat.AllowDuplicateScores = nil
		cat.ExcludeExtremeScores = nil
		cat.ExcludeLowestCount = nil
		cat.ExcludeHighestCount = nil
		cat.VoteSelectCount = nil
	case domain.ScoringModeScore:
		cat.VoteSelectCount = nil
	case domain.ScoringModeVote:
		cat.ScoreMin = nil
		cat.ScoreMax = nil
		cat.ScoreValueType = nil
		cat.AllowDuplicateScores = nil
		cat.ExcludeExtremeScores = nil
		cat.ExcludeLowestCount = nil
		cat.ExcludeHighestCount = nil
	}
}

func (s *Store) CreateCategory(ctx context.Context, cat domain.Category) (domain.Category, error) {
	if cat.SortOrder <= 0 {
		next, err := s.NextCategoryOrder(ctx)
		if err != nil {
			return cat, err
		}
		cat.SortOrder = next
	}
	normalizeCategoryOverrides(&cat)

	res, err := s.db.ExecContext(ctx, `
		INSERT INTO categories (
			name, sort_order, description, scoring_mode,
			score_min, score_max, score_value_type,
			allow_duplicate_scores, exclude_extreme_scores,
			exclude_lowest_count, exclude_highest_count, vote_select_count
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		cat.Name,
		cat.SortOrder,
		cat.Description,
		string(cat.ScoringMode),
		nullableCenti(cat.ScoreMin),
		nullableCenti(cat.ScoreMax),
		nullableScoreType(cat.ScoreValueType),
		nullableBool(cat.AllowDuplicateScores),
		nullableBool(cat.ExcludeExtremeScores),
		nullableInt(cat.ExcludeLowestCount),
		nullableInt(cat.ExcludeHighestCount),
		nullableInt(cat.VoteSelectCount),
	)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return cat, ErrDuplicateName
		}
		return cat, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return cat, err
	}
	return s.GetCategory(ctx, id)
}

func (s *Store) updateCategoryQ(ctx context.Context, q queryer, cat domain.Category) (domain.Category, error) {
	res, err := q.ExecContext(ctx, `
		UPDATE categories SET
			name = ?,
			sort_order = ?,
			description = ?,
			scoring_mode = ?,
			score_min = ?,
			score_max = ?,
			score_value_type = ?,
			allow_duplicate_scores = ?,
			exclude_extreme_scores = ?,
			exclude_lowest_count = ?,
			exclude_highest_count = ?,
			vote_select_count = ?
		WHERE id = ?
	`,
		cat.Name,
		cat.SortOrder,
		cat.Description,
		string(cat.ScoringMode),
		nullableCenti(cat.ScoreMin),
		nullableCenti(cat.ScoreMax),
		nullableScoreType(cat.ScoreValueType),
		nullableBool(cat.AllowDuplicateScores),
		nullableBool(cat.ExcludeExtremeScores),
		nullableInt(cat.ExcludeLowestCount),
		nullableInt(cat.ExcludeHighestCount),
		nullableInt(cat.VoteSelectCount),
		cat.ID,
	)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return cat, ErrDuplicateName
		}
		return cat, err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		// Verify existence because MySQL returns 0 rows affected if values are unchanged.
		if _, gerr := s.getCategoryQ(ctx, q, cat.ID); gerr != nil {
			return cat, gerr
		}
	}
	return s.getCategoryQ(ctx, q, cat.ID)
}

func (s *Store) UpdateCategory(ctx context.Context, cat domain.Category) (domain.Category, error) {
	return s.updateCategoryQ(ctx, s.db, cat)
}

// UpdateCategoryChecked updates a category inside a transaction while enforcing mode/quota locks
// and scoring/voting feasibility checks against the category's current submissions and participants.
func (s *Store) UpdateCategoryChecked(
	ctx context.Context,
	id int64,
	buildCandidate func(existing domain.Category, cfg domain.SiteConfig) (domain.Category, error),
) (domain.Category, domain.SiteConfig, error) {
	var updated domain.Category
	var cfg domain.SiteConfig
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockSiteConfigShareTx(ctx, tx); err != nil {
			return err
		}
		if err := s.lockCategoriesUpdateTx(ctx, tx, id); err != nil {
			return err
		}
		var err error
		cfg, err = s.getSiteConfigQ(ctx, tx)
		if err != nil {
			return err
		}
		existing, err := s.getCategoryQ(ctx, tx, id)
		if err != nil {
			return err
		}
		candidate, err := buildCandidate(existing, cfg)
		if err != nil {
			return err
		}
		candidate.ID = existing.ID
		normalizeCategoryOverrides(&candidate)

		oldRule := domain.ResolveEffectiveRule(cfg, existing, existing.ParticipantCount)
		newRule := domain.ResolveEffectiveRule(cfg, candidate, existing.ParticipantCount)

		if existing.HasSubmissions {
			if candidate.ScoringMode == domain.ScoringModeDefault {
				return reqErr(http.StatusConflict, "该类别已有评委提交记录，无法设为「跟随全局默认」")
			}
			if oldRule.Mode != newRule.Mode {
				return reqErr(http.StatusConflict, "该类别已有评委提交记录，无法切换打分/投票模式")
			}
			if oldRule.Mode == domain.ScoringModeVote && oldRule.VoteSelectCount != newRule.VoteSelectCount {
				return reqErr(http.StatusConflict, "该类别已有评委投票记录，无法修改投票选择人数")
			}
			if oldRule.Mode == domain.ScoringModeScore &&
				(oldRule.ScoreMin != newRule.ScoreMin ||
					oldRule.ScoreMax != newRule.ScoreMax ||
					oldRule.ScoreValueType != newRule.ScoreValueType ||
					oldRule.AllowDuplicateScores != newRule.AllowDuplicateScores) {
				return reqErr(http.StatusConflict, "该类别已有评委评分记录，无法修改分数范围、数值类型或重复打分限制")
			}
		}

		if err := domain.ValidateScoreRuleFeasibility(newRule, existing.ParticipantCount); err != nil {
			return reqErr(http.StatusBadRequest, "%s", err.Error())
		}

		updated, err = s.updateCategoryQ(ctx, tx, candidate)
		return err
	})
	return updated, cfg, err
}

func (s *Store) CategorySubmissionCounts(ctx context.Context, categoryID int64) (participantCount, scoreCount, voteCount int, err error) {
	err = s.db.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM participants WHERE category_id = ?),
			(SELECT COUNT(*) FROM scores WHERE category_id = ?),
			(SELECT COUNT(*) FROM votes WHERE category_id = ?)
	`, categoryID, categoryID, categoryID).Scan(&participantCount, &scoreCount, &voteCount)
	return
}

// DeleteCategory checks for existing participants, scores, votes, or submissions inside a locked
// transaction unless force is true, preventing silent deletion of concurrently created data.
func (s *Store) DeleteCategory(ctx context.Context, id int64, force bool) (string, error) {
	var catName string
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockCategoriesUpdateTx(ctx, tx, id); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT name FROM categories WHERE id = ?`, id).Scan(&catName); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if !force {
			var pCount, sCount, vCount, subCount int
			if err := tx.QueryRowContext(ctx, `
				SELECT
					(SELECT COUNT(*) FROM participants WHERE category_id = ?),
					(SELECT COUNT(*) FROM scores WHERE category_id = ?),
					(SELECT COUNT(*) FROM votes WHERE category_id = ?),
					(SELECT COUNT(*) FROM submissions WHERE category_id = ?)
			`, id, id, id, id).Scan(&pCount, &sCount, &vCount, &subCount); err != nil {
				return err
			}
			if pCount > 0 || sCount > 0 || vCount > 0 || subCount > 0 {
				return reqErrExtra(http.StatusConflict, map[string]any{
					"requires_force": true,
					"counts": map[string]int{
						"participants": pCount,
						"scores":       sCount,
						"votes":        vCount,
					},
				}, "类别「%s」包含 %d 名选手、%d 条评分和 %d 条投票记录，删除后将一并清除", catName, pCount, sCount, vCount)
			}
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM categories WHERE id = ?`, id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n == 0 {
			return ErrNotFound
		}
		return err
	})
	return catName, err
}

func (s *Store) syncGlobalRulesTx(ctx context.Context, tx *sql.Tx, cfg domain.SiteConfig, cats []domain.Category) (updated int, skipped int, err error) {
	for _, cat := range cats {
		if cat.HasSubmissions {
			skipped++
			continue
		}
		synced := domain.Category{
			ID:               cat.ID,
			Name:             cat.Name,
			ScoringMode:      domain.ScoringModeDefault,
			ParticipantCount: cat.ParticipantCount,
		}
		rule := domain.ResolveEffectiveRule(cfg, synced, cat.ParticipantCount)
		if err := domain.ValidateScoreRuleFeasibility(rule, cat.ParticipantCount); err != nil {
			return 0, 0, reqErr(http.StatusBadRequest, "无法同步至类别「%s」：%s", cat.Name, err.Error())
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE categories SET
				scoring_mode = 'default',
				score_min = NULL,
				score_max = NULL,
				score_value_type = NULL,
				allow_duplicate_scores = NULL,
				exclude_extreme_scores = NULL,
				exclude_lowest_count = NULL,
				exclude_highest_count = NULL,
				vote_select_count = NULL
			WHERE id = ?
		`, cat.ID); err != nil {
			return 0, 0, err
		}
		updated++
	}
	return updated, skipped, nil
}

// SyncGlobalRulesToUnlockedCategories resets categories without any submissions back to 'default' mode so they inherit global settings.
func (s *Store) SyncGlobalRulesToUnlockedCategories(ctx context.Context) (updated int, skipped int, err error) {
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockSiteConfigShareTx(ctx, tx); err != nil {
			return err
		}
		if err := s.lockCategoriesUpdateTx(ctx, tx); err != nil {
			return err
		}
		cfg, err := s.getSiteConfigQ(ctx, tx)
		if err != nil {
			return err
		}
		cats, err := s.listCategoriesQ(ctx, tx)
		if err != nil {
			return err
		}
		updated, skipped, err = s.syncGlobalRulesTx(ctx, tx, cfg, cats)
		return err
	})
	return updated, skipped, err
}

func (s *Store) ClearCategories(ctx context.Context) (int64, error) {
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM categories`).Scan(&total); err != nil {
		return 0, err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM categories`); err != nil {
		return 0, err
	}
	return total, nil
}

func nullableCenti(v *domain.CentiScore) any {
	if v == nil {
		return nil
	}
	return int64(*v)
}

func nullableScoreType(v *domain.ScoreValueType) any {
	if v == nil || *v == "" {
		return nil
	}
	return string(*v)
}

func nullableBool(v *bool) any {
	if v == nil {
		return nil
	}
	return *v
}

func nullableInt(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}

func isUniqueConstraintErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate entry")
}
