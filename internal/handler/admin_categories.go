package handler

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Redstonexs/xgzx-score/internal/domain"
	"github.com/Redstonexs/xgzx-score/internal/service"
	"github.com/Redstonexs/xgzx-score/internal/store"
)

func (s *Server) serializeCategory(cat domain.Category, cfg domain.SiteConfig) map[string]any {
	rule := service.ResolveEffectiveRule(cfg, cat, cat.ParticipantCount)
	return map[string]any{
		"id":                     cat.ID,
		"name":                   cat.Name,
		"order":                  cat.SortOrder,
		"description":            cat.Description,
		"scoring_mode":           cat.ScoringMode,
		"score_min":              cat.ScoreMin,
		"score_max":              cat.ScoreMax,
		"score_value_type":       cat.ScoreValueType,
		"allow_duplicate_scores": cat.AllowDuplicateScores,
		"exclude_extreme_scores": cat.ExcludeExtremeScores,
		"exclude_lowest_count":   cat.ExcludeLowestCount,
		"exclude_highest_count":  cat.ExcludeHighestCount,
		"vote_select_count":      cat.VoteSelectCount,
		"participant_count":      cat.ParticipantCount,
		"has_submissions":        cat.HasSubmissions,
		"effective_rule":         rule,
		"rule_text":              service.FormatRuleText(rule, cat.ParticipantCount),
	}
}

func (s *Server) handleListCategories(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.store.GetSiteConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取配置失败")
		return
	}
	cats, err := s.store.ListCategories(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取类别失败")
		return
	}
	out := make([]map[string]any, 0, len(cats))
	for _, c := range cats {
		out = append(out, s.serializeCategory(c, cfg))
	}
	writeJSON(w, http.StatusOK, map[string]any{"categories": out})
}

type categoryPayload struct {
	Name                 string                 `json:"name"`
	Order                int                    `json:"order"`
	Description          string                 `json:"description"`
	ScoringMode          domain.ScoringMode     `json:"scoring_mode"`
	ScoreMin             *domain.CentiScore     `json:"score_min"`
	ScoreMax             *domain.CentiScore     `json:"score_max"`
	ScoreValueType       *domain.ScoreValueType `json:"score_value_type"`
	AllowDuplicateScores *bool                  `json:"allow_duplicate_scores"`
	ExcludeExtremeScores *bool                  `json:"exclude_extreme_scores"`
	ExcludeLowestCount   *int                   `json:"exclude_lowest_count"`
	ExcludeHighestCount  *int                   `json:"exclude_highest_count"`
	VoteSelectCount      *int                   `json:"vote_select_count"`
}

func (s *Server) handleCreateCategory(w http.ResponseWriter, r *http.Request) {
	var req categoryPayload
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求格式")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "类别名称不能为空")
		return
	}
	mode := req.ScoringMode
	if mode == "" {
		mode = domain.ScoringModeDefault
	}
	if !domain.IsValidScoringMode(mode, true) {
		writeError(w, http.StatusBadRequest, "无效的打分模式")
		return
	}
	if req.ScoreMin != nil && req.ScoreMax != nil && *req.ScoreMin >= *req.ScoreMax {
		writeError(w, http.StatusBadRequest, "最高分必须大于最低分")
		return
	}
	if req.ScoreValueType != nil && !domain.IsValidScoreValueType(*req.ScoreValueType) {
		writeError(w, http.StatusBadRequest, "无效的打分类型")
		return
	}
	if req.VoteSelectCount != nil && *req.VoteSelectCount < 1 {
		writeError(w, http.StatusBadRequest, "投票选择人数至少为 1")
		return
	}

	cfg, err := s.store.GetSiteConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取配置失败")
		return
	}
	candidate := domain.Category{
		Name:                 name,
		SortOrder:            req.Order,
		Description:          strings.TrimSpace(req.Description),
		ScoringMode:          mode,
		ScoreMin:             req.ScoreMin,
		ScoreMax:             req.ScoreMax,
		ScoreValueType:       req.ScoreValueType,
		AllowDuplicateScores: req.AllowDuplicateScores,
		ExcludeExtremeScores: req.ExcludeExtremeScores,
		ExcludeLowestCount:   req.ExcludeLowestCount,
		ExcludeHighestCount:  req.ExcludeHighestCount,
		VoteSelectCount:      req.VoteSelectCount,
	}
	effectiveRule := domain.ResolveEffectiveRule(cfg, candidate, 0)
	if err := domain.ValidateScoreRuleFeasibility(effectiveRule, 0); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	cat, err := s.store.CreateCategory(r.Context(), candidate)
	if errors.Is(err, store.ErrDuplicateName) {
		writeError(w, http.StatusConflict, "该类别名称已存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "创建类别失败")
		return
	}

	s.hub.Notify()
	writeJSON(w, http.StatusCreated, map[string]any{
		"success":  true,
		"message":  "类别已创建",
		"category": s.serializeCategory(cat, cfg),
	})
}

func (s *Server) handleUpdateCategory(w http.ResponseWriter, r *http.Request) {
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var req categoryPayload
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求格式")
		return
	}
	if req.ScoringMode != "" && !domain.IsValidScoringMode(req.ScoringMode, true) {
		writeError(w, http.StatusBadRequest, "无效的打分模式")
		return
	}
	if req.ScoreValueType != nil && !domain.IsValidScoreValueType(*req.ScoreValueType) {
		writeError(w, http.StatusBadRequest, "无效的打分类型")
		return
	}
	if req.VoteSelectCount != nil && *req.VoteSelectCount < 1 {
		writeError(w, http.StatusBadRequest, "投票选择人数至少为 1")
		return
	}

	updated, cfg, err := s.store.UpdateCategoryChecked(r.Context(), id, func(existing domain.Category, _ domain.SiteConfig) (domain.Category, error) {
		name := strings.TrimSpace(req.Name)
		if name == "" {
			name = existing.Name
		}
		mode := req.ScoringMode
		if mode == "" {
			mode = existing.ScoringMode
		}
		order := req.Order
		if order <= 0 {
			order = existing.SortOrder
		}
		return domain.Category{
			ID:                   existing.ID,
			Name:                 name,
			SortOrder:            order,
			Description:          strings.TrimSpace(req.Description),
			ScoringMode:          mode,
			ScoreMin:             req.ScoreMin,
			ScoreMax:             req.ScoreMax,
			ScoreValueType:       req.ScoreValueType,
			AllowDuplicateScores: req.AllowDuplicateScores,
			ExcludeExtremeScores: req.ExcludeExtremeScores,
			ExcludeLowestCount:   req.ExcludeLowestCount,
			ExcludeHighestCount:  req.ExcludeHighestCount,
			VoteSelectCount:      req.VoteSelectCount,
		}, nil
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "类别不存在")
			return
		}
		if errors.Is(err, store.ErrDuplicateName) {
			writeError(w, http.StatusConflict, "该类别名称已被使用")
			return
		}
		writeStoreError(w, err, "更新类别失败")
		return
	}

	s.hub.Notify()
	writeJSON(w, http.StatusOK, map[string]any{
		"success":  true,
		"message":  "类别已更新",
		"category": s.serializeCategory(updated, cfg),
	})
}

func (s *Server) handleDeleteCategory(w http.ResponseWriter, r *http.Request) {
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	force := r.URL.Query().Get("force") == "true" || r.URL.Query().Get("force") == "1"
	catName, err := s.store.DeleteCategory(r.Context(), id, force)
	if err != nil {
		writeStoreError(w, err, "删除类别失败")
		return
	}
	s.hub.Notify()
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": fmt.Sprintf("类别「%s」已删除", catName),
	})
}
