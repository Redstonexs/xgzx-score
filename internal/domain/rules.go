package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
)

// ResolveEffectiveRule computes the active rule for a category by merging overrides onto global config.
func ResolveEffectiveRule(cfg SiteConfig, cat Category, participantCount int) EffectiveRule {
	mode := cat.ScoringMode
	if mode == "" || mode == ScoringModeDefault {
		mode = cfg.ScoringMode
	}
	if mode != ScoringModeVote {
		mode = ScoringModeScore
	}

	rule := EffectiveRule{
		Mode:                 mode,
		ScoreMin:             cfg.ScoreMin,
		ScoreMax:             cfg.ScoreMax,
		ScoreValueType:       cfg.ScoreValueType,
		AllowDuplicateScores: cfg.AllowDuplicateScores,
		ExcludeExtremeScores: cfg.ExcludeExtremeScores,
		ExcludeLowestCount:   max(0, cfg.ExcludeLowestCount),
		ExcludeHighestCount:  max(0, cfg.ExcludeHighestCount),
		VoteTotalCount:       participantCount,
		VoteSelectCount:      max(1, cfg.VoteSelectCount),
	}

	if cat.ScoringMode == ScoringModeScore {
		if cat.ScoreMin != nil {
			rule.ScoreMin = *cat.ScoreMin
		}
		if cat.ScoreMax != nil {
			rule.ScoreMax = *cat.ScoreMax
		}
		if cat.ScoreValueType != nil {
			rule.ScoreValueType = *cat.ScoreValueType
		}
		if cat.AllowDuplicateScores != nil {
			rule.AllowDuplicateScores = *cat.AllowDuplicateScores
		}
		if cat.ExcludeExtremeScores != nil {
			rule.ExcludeExtremeScores = *cat.ExcludeExtremeScores
		}
		if cat.ExcludeLowestCount != nil {
			rule.ExcludeLowestCount = max(0, *cat.ExcludeLowestCount)
		}
		if cat.ExcludeHighestCount != nil {
			rule.ExcludeHighestCount = max(0, *cat.ExcludeHighestCount)
		}
	} else if cat.ScoringMode == ScoringModeVote {
		if cat.VoteSelectCount != nil && *cat.VoteSelectCount > 0 {
			rule.VoteSelectCount = *cat.VoteSelectCount
		}
	}

	return rule
}

// CategoryVersion fingerprints the active mode's input rules and the ordered judge-visible roster.
func CategoryVersion(rule EffectiveRule, participants []Participant) string {
	h := sha256.New()
	if rule.Mode == ScoringModeVote {
		_, _ = fmt.Fprintf(h, "mode=vote|vote=%d;", rule.VoteSelectCount)
	} else {
		_, _ = fmt.Fprintf(
			h,
			"mode=score|min=%d|max=%d|type=%s|dup=%t;",
			int64(rule.ScoreMin),
			int64(rule.ScoreMax),
			rule.ScoreValueType,
			rule.AllowDuplicateScores,
		)
	}
	for _, p := range participants {
		_, _ = fmt.Fprintf(h, "%d:%d:%q:%q:%q;", p.ID, p.SortOrder, p.Name, p.Unit, p.Description)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// AdminUserVersion identifies the account state seen by the editor.
func AdminUserVersion(u AdminUser) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(
		h,
		"uid=%d|uname=%s|disp=%s|role=%s|active=%t|pver=%d|upd=%d",
		u.ID,
		u.Username,
		u.DisplayName,
		u.Role,
		u.IsActive,
		u.PasswordVersion,
		u.UpdatedAt.UTC().UnixNano(),
	)
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// JudgeVersion includes the permissions regardless of category display order.
func JudgeVersion(j Judge) string {
	ids := slices.Clone(j.AllowedCategoryIDs)
	slices.Sort(ids)
	h := sha256.New()
	_, _ = fmt.Fprintf(
		h,
		"jid=%d|name=%s|ord=%d|active=%t|all=%t|",
		j.ID,
		j.Name,
		j.SortOrder,
		j.IsActive,
		j.AllCategoriesAllowed,
	)
	for _, id := range ids {
		_, _ = fmt.Fprintf(h, "%d,", id)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// JudgeCanAccessCategory checks whether a judge is authorized for the given category ID.
// An empty AllowedCategoryIDs slice with AllCategoriesAllowed=false means zero authorized categories.
func JudgeCanAccessCategory(j Judge, categoryID int64) bool {
	if j.AllCategoriesAllowed {
		return true
	}
	return slices.Contains(j.AllowedCategoryIDs, categoryID)
}

func floorDiv100(v int64) int64 {
	if v >= 0 {
		return v / 100
	}
	return -((-v + 99) / 100)
}

func ceilDiv100(v int64) int64 {
	if v >= 0 {
		return (v + 99) / 100
	}
	return -((-v) / 100)
}

// CountValidScoreValues returns the number of distinct legal scores within [minScore, maxScore] for valueType.
func CountValidScoreValues(minScore, maxScore CentiScore, valueType ScoreValueType) int64 {
	if maxScore < minScore {
		return 0
	}
	totalSlots := int64(maxScore-minScore) + 1
	firstInt := ceilDiv100(int64(minScore))
	lastInt := floorDiv100(int64(maxScore))
	intCount := max(int64(0), lastInt-firstInt+1)

	switch valueType {
	case ScoreTypeInteger:
		return intCount
	case ScoreTypeDecimal:
		return totalSlots - intCount
	default:
		return totalSlots
	}
}

// ValidateScoreRuleFeasibility checks whether a scoring or voting rule is satisfiable for participantCount.
func ValidateScoreRuleFeasibility(rule EffectiveRule, participantCount int) error {
	if rule.Mode == ScoringModeVote {
		if rule.VoteSelectCount < 1 {
			return fmt.Errorf("投票选择人数至少为 1")
		}
		if participantCount > 0 && rule.VoteSelectCount > participantCount {
			return fmt.Errorf("投票选择人数（%d）不能超过当前类别的选手数量（%d）", rule.VoteSelectCount, participantCount)
		}
		return nil
	}

	if rule.ScoreMin >= rule.ScoreMax {
		return fmt.Errorf("最高分必须大于最低分")
	}
	validCount := CountValidScoreValues(rule.ScoreMin, rule.ScoreMax, rule.ScoreValueType)
	if validCount < 1 {
		return fmt.Errorf("当前分数范围（%s–%s）与数值类型下没有可用的有效分值", rule.ScoreMin.String(), rule.ScoreMax.String())
	}
	if participantCount > 0 && !rule.AllowDuplicateScores && validCount < int64(participantCount) {
		return fmt.Errorf("当前评分规则仅提供 %d 个有效分值，无法满足 %d 名选手的不重复打分要求", validCount, participantCount)
	}
	return nil
}
