package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Redstonexs/xgzx-score/internal/domain"
	"golang.org/x/crypto/bcrypt"
)

func generateInitialAdminPassword() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// EnsureDefaultSiteConfig creates the singleton site_config row if missing.
// When initialAdminPassword is empty on first boot, a random password is generated and returned.
func (s *Store) EnsureDefaultSiteConfig(ctx context.Context, initialAdminPassword string) (string, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM site_config WHERE id = 1`).Scan(&count); err != nil {
		return "", err
	}
	if count > 0 {
		if err := s.EnsureSuperAdminFromSiteConfig(ctx); err != nil {
			return "", err
		}
		return "", nil
	}

	generatedPassword := ""
	pwd := strings.TrimSpace(initialAdminPassword)
	if pwd == "" {
		gen, err := generateInitialAdminPassword()
		if err != nil {
			return "", err
		}
		pwd = gen
		generatedPassword = gen
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(pwd), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO site_config (
			id, site_name, site_subtitle, accent_color, logo_path, base_url,
			allow_scoring, scoring_mode, score_min, score_max, score_value_type,
			allow_duplicate_scores, exclude_extreme_scores, exclude_lowest_count, exclude_highest_count,
			vote_select_count, admin_password_hash, password_version, updated_at
		) VALUES (1, '评分系统', '公平 · 公正 · 公开', 'indigo', '', '', 1, 'score', 100, 10000, 'integer', 1, 0, 1, 1, 3, ?, 1, ?)
	`, string(hash), time.Now().UTC())
	if err != nil {
		return "", err
	}
	if err := s.EnsureSuperAdminFromSiteConfig(ctx); err != nil {
		return "", err
	}
	return generatedPassword, nil
}

func (s *Store) getSiteConfigQ(ctx context.Context, q queryer) (domain.SiteConfig, error) {
	var cfg domain.SiteConfig
	var scoringMode, scoreValueType string
	var scoreMin, scoreMax int64

	err := q.QueryRowContext(ctx, `
		SELECT
			id, site_name, site_subtitle, accent_color, logo_path, base_url,
			allow_scoring, scoring_mode, score_min, score_max, score_value_type,
			allow_duplicate_scores, exclude_extreme_scores, exclude_lowest_count, exclude_highest_count,
			vote_select_count, admin_password_hash, password_version, updated_at
		FROM site_config
		WHERE id = 1
	`).Scan(
		&cfg.ID,
		&cfg.SiteName,
		&cfg.SiteSubtitle,
		&cfg.AccentColor,
		&cfg.LogoPath,
		&cfg.BaseURL,
		&cfg.AllowScoring,
		&scoringMode,
		&scoreMin,
		&scoreMax,
		&scoreValueType,
		&cfg.AllowDuplicateScores,
		&cfg.ExcludeExtremeScores,
		&cfg.ExcludeLowestCount,
		&cfg.ExcludeHighestCount,
		&cfg.VoteSelectCount,
		&cfg.AdminPasswordHash,
		&cfg.PasswordVersion,
		&cfg.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return cfg, ErrNotFound
	}
	if err != nil {
		return cfg, err
	}
	cfg.ScoringMode = domain.ScoringMode(scoringMode)
	cfg.ScoreValueType = domain.ScoreValueType(scoreValueType)
	cfg.ScoreMin = domain.CentiScore(scoreMin)
	cfg.ScoreMax = domain.CentiScore(scoreMax)
	return cfg, nil
}

func (s *Store) GetSiteConfig(ctx context.Context) (domain.SiteConfig, error) {
	return s.getSiteConfigQ(ctx, s.db)
}

func (s *Store) updateSiteConfigQ(ctx context.Context, q queryer, cfg domain.SiteConfig) error {
	res, err := q.ExecContext(ctx, `
		UPDATE site_config SET
			site_name = ?,
			site_subtitle = ?,
			accent_color = ?,
			base_url = ?,
			allow_scoring = ?,
			scoring_mode = ?,
			score_min = ?,
			score_max = ?,
			score_value_type = ?,
			allow_duplicate_scores = ?,
			exclude_extreme_scores = ?,
			exclude_lowest_count = ?,
			exclude_highest_count = ?,
			vote_select_count = ?,
			updated_at = ?
		WHERE id = 1
	`,
		cfg.SiteName,
		cfg.SiteSubtitle,
		cfg.AccentColor,
		cfg.BaseURL,
		cfg.AllowScoring,
		string(cfg.ScoringMode),
		int64(cfg.ScoreMin),
		int64(cfg.ScoreMax),
		string(cfg.ScoreValueType),
		cfg.AllowDuplicateScores,
		cfg.ExcludeExtremeScores,
		cfg.ExcludeLowestCount,
		cfg.ExcludeHighestCount,
		cfg.VoteSelectCount,
		time.Now().UTC(),
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		if _, gerr := s.getSiteConfigQ(ctx, q); gerr != nil {
			return gerr
		}
	}
	return err
}

func (s *Store) UpdateSiteConfig(ctx context.Context, cfg domain.SiteConfig) error {
	return s.updateSiteConfigQ(ctx, s.db, cfg)
}

func validateSiteConfigChange(oldCfg, newCfg domain.SiteConfig, cats []domain.Category) error {
	modeChanged := oldCfg.ScoringMode != newCfg.ScoringMode
	scoreRuleChanged := oldCfg.ScoreMin != newCfg.ScoreMin ||
		oldCfg.ScoreMax != newCfg.ScoreMax ||
		oldCfg.ScoreValueType != newCfg.ScoreValueType ||
		oldCfg.AllowDuplicateScores != newCfg.AllowDuplicateScores
	voteRuleChanged := oldCfg.VoteSelectCount != newCfg.VoteSelectCount
	openingScoring := !oldCfg.AllowScoring && newCfg.AllowScoring

	// Always allow pausing scoring or updating branding/extreme rules without failing on unrelated categories.
	if scoreRuleChanged || (modeChanged && newCfg.ScoringMode == domain.ScoringModeScore) {
		globalScoreRule := domain.EffectiveRule{
			Mode:                 domain.ScoringModeScore,
			ScoreMin:             newCfg.ScoreMin,
			ScoreMax:             newCfg.ScoreMax,
			ScoreValueType:       newCfg.ScoreValueType,
			AllowDuplicateScores: newCfg.AllowDuplicateScores,
		}
		if err := domain.ValidateScoreRuleFeasibility(globalScoreRule, 0); err != nil {
			return reqErr(http.StatusBadRequest, "%s", err.Error())
		}
	}
	if voteRuleChanged || (modeChanged && newCfg.ScoringMode == domain.ScoringModeVote) {
		if newCfg.VoteSelectCount < 1 {
			return reqErr(http.StatusBadRequest, "投票选择人数至少为 1")
		}
	}

	if !modeChanged && !scoreRuleChanged && !voteRuleChanged && !openingScoring {
		return nil
	}

	for _, cat := range cats {
		oldRule := domain.ResolveEffectiveRule(oldCfg, cat, cat.ParticipantCount)
		newRule := domain.ResolveEffectiveRule(newCfg, cat, cat.ParticipantCount)

		if cat.HasSubmissions {
			if oldRule.Mode != newRule.Mode {
				return reqErr(http.StatusConflict, "类别「%s」跟随全局默认且已有提交记录，无法切换全局评审模式", cat.Name)
			}
			if oldRule.Mode == domain.ScoringModeVote && oldRule.VoteSelectCount != newRule.VoteSelectCount {
				return reqErr(http.StatusConflict, "类别「%s」使用全局投票名额且已有提交记录，无法修改全局投票选择人数", cat.Name)
			}
			if oldRule.Mode == domain.ScoringModeScore &&
				(oldRule.ScoreMin != newRule.ScoreMin ||
					oldRule.ScoreMax != newRule.ScoreMax ||
					oldRule.ScoreValueType != newRule.ScoreValueType ||
					oldRule.AllowDuplicateScores != newRule.AllowDuplicateScores) {
				return reqErr(http.StatusConflict, "类别「%s」继承全局评分尺度且已有提交记录，无法修改全局评分范围、数值类型或重复打分限制", cat.Name)
			}
		}

		inheritsScoreRule := (cat.ScoringMode == domain.ScoringModeDefault && newRule.Mode == domain.ScoringModeScore) ||
			(cat.ScoringMode == domain.ScoringModeScore && (cat.ScoreMin == nil || cat.ScoreMax == nil || cat.ScoreValueType == nil || cat.AllowDuplicateScores == nil))
		inheritsVoteQuota := (cat.ScoringMode == domain.ScoringModeDefault && newRule.Mode == domain.ScoringModeVote) ||
			(cat.ScoringMode == domain.ScoringModeVote && cat.VoteSelectCount == nil)

		ruleChangedForCat := (modeChanged && cat.ScoringMode == domain.ScoringModeDefault) ||
			(scoreRuleChanged && inheritsScoreRule) ||
			(voteRuleChanged && inheritsVoteQuota)

		if cat.ParticipantCount > 0 && (ruleChangedForCat || openingScoring) {
			if err := domain.ValidateScoreRuleFeasibility(newRule, cat.ParticipantCount); err != nil {
				if !ruleChangedForCat && openingScoring {
					return reqErr(http.StatusBadRequest, "无法开放评分通道：类别「%s」规则冲突（%s）", cat.Name, err.Error())
				}
				return reqErr(http.StatusBadRequest, "全局规则与类别「%s」冲突：%s", cat.Name, err.Error())
			}
		}
	}
	return nil
}

// UpdateSiteConfigChecked mutates global site configuration inside a transaction while enforcing
// targeted mode/scale/quota locks and feasibility checks only when relevant rule fields change.
func (s *Store) UpdateSiteConfigChecked(ctx context.Context, apply func(cfg *domain.SiteConfig) error) (domain.SiteConfig, error) {
	var updated domain.SiteConfig
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockSiteConfigUpdateTx(ctx, tx); err != nil {
			return err
		}
		if err := s.lockCategoriesUpdateTx(ctx, tx); err != nil {
			return err
		}

		oldCfg, err := s.getSiteConfigQ(ctx, tx)
		if err != nil {
			return err
		}
		newCfg := oldCfg
		if err := apply(&newCfg); err != nil {
			return err
		}

		cats, err := s.listCategoriesQ(ctx, tx)
		if err != nil {
			return err
		}
		if err := validateSiteConfigChange(oldCfg, newCfg, cats); err != nil {
			return err
		}

		if err := s.updateSiteConfigQ(ctx, tx, newCfg); err != nil {
			return err
		}
		updated, err = s.getSiteConfigQ(ctx, tx)
		return err
	})
	return updated, err
}

// UpdateSiteConfigAndSyncRules atomically saves global rules (if apply != nil) and resets all
// unlocked categories back to 'default' inside one transaction; any failure rolls back completely.
func (s *Store) UpdateSiteConfigAndSyncRules(
	ctx context.Context,
	apply func(cfg *domain.SiteConfig) error,
) (updatedCfg domain.SiteConfig, updatedCount int, skippedCount int, err error) {
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockSiteConfigUpdateTx(ctx, tx); err != nil {
			return err
		}
		if err := s.lockCategoriesUpdateTx(ctx, tx); err != nil {
			return err
		}

		oldCfg, err := s.getSiteConfigQ(ctx, tx)
		if err != nil {
			return err
		}
		newCfg := oldCfg
		if apply != nil {
			if err := apply(&newCfg); err != nil {
				return err
			}
		}

		cats, err := s.listCategoriesQ(ctx, tx)
		if err != nil {
			return err
		}
		if err := validateSiteConfigChange(oldCfg, newCfg, cats); err != nil {
			return err
		}

		if apply != nil {
			if err := s.updateSiteConfigQ(ctx, tx, newCfg); err != nil {
				return err
			}
		}
		updatedCount, skippedCount, err = s.syncGlobalRulesTx(ctx, tx, newCfg, cats)
		if err != nil {
			return err
		}
		updatedCfg, err = s.getSiteConfigQ(ctx, tx)
		return err
	})
	return updatedCfg, updatedCount, skippedCount, err
}

func (s *Store) UpdateLogoPath(ctx context.Context, logoPath string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE site_config SET logo_path = ?, updated_at = ? WHERE id = 1`, logoPath, time.Now().UTC())
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		if _, gerr := s.GetSiteConfig(ctx); gerr != nil {
			return gerr
		}
	}
	return err
}

func (s *Store) UpdateAdminPassword(ctx context.Context, newHash string) (int, error) {
	var newVersion int
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockSiteConfigUpdateTx(ctx, tx); err != nil {
			return err
		}
		now := time.Now().UTC()
		if _, err := tx.ExecContext(ctx, `
			UPDATE site_config
			SET admin_password_hash = ?, password_version = password_version + 1, updated_at = ?
			WHERE id = 1
		`, newHash, now); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT password_version FROM site_config WHERE id = 1`).Scan(&newVersion); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE admin_users
			SET password_hash = ?, password_version = ?, updated_at = ?
			WHERE role = 'super_admin'
		`, newHash, newVersion, now); err != nil {
			return err
		}
		return nil
	})
	return newVersion, err
}
