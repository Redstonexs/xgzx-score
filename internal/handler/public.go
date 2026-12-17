package handler

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Redstonexs/xgzx-score/internal/config"
	"github.com/Redstonexs/xgzx-score/internal/domain"
	"github.com/Redstonexs/xgzx-score/internal/service"
	"github.com/Redstonexs/xgzx-score/internal/store"
	"github.com/go-chi/chi/v5"
)

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"version": config.Version,
	})
}

func (s *Server) handlePublicConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.store.GetSiteConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取站点配置失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"site_name":     cfg.SiteName,
		"site_subtitle": cfg.SiteSubtitle,
		"accent_color":  cfg.AccentColor,
		"logo_url":      logoPublicURL(cfg.LogoPath),
		"allow_scoring": cfg.AllowScoring,
	})
}

// judgeParticipantView exposes only judge-facing participant fields and omits admin-only remarks.
type judgeParticipantView struct {
	ID           int64  `json:"id"`
	CategoryID   int64  `json:"category_id"`
	CategoryName string `json:"category_name"`
	Name         string `json:"name"`
	SortOrder    int    `json:"order"`
	Unit         string `json:"unit"`
	Description  string `json:"description"`
}

func toJudgeParticipantViews(ps []domain.Participant) []judgeParticipantView {
	out := make([]judgeParticipantView, 0, len(ps))
	for _, p := range ps {
		out = append(out, judgeParticipantView{
			ID:           p.ID,
			CategoryID:   p.CategoryID,
			CategoryName: p.CategoryName,
			Name:         p.Name,
			SortOrder:    p.SortOrder,
			Unit:         p.Unit,
			Description:  p.Description,
		})
	}
	return out
}

type judgeCategoryView struct {
	ID               int64                  `json:"id"`
	Name             string                 `json:"name"`
	Order            int                    `json:"order"`
	Description      string                 `json:"description"`
	ParticipantCount int                    `json:"participant_count"`
	EffectiveRule    domain.EffectiveRule   `json:"effective_rule"`
	RuleText         string                 `json:"rule_text"`
	Version          string                 `json:"version"`
	Participants     []judgeParticipantView `json:"participants"`
}

func (s *Server) handleJudgeBootstrap(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	judge, err := s.store.GetJudgeByToken(r.Context(), token)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "无效的评委链接")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询评委信息失败")
		return
	}
	if !judge.IsActive {
		writeError(w, http.StatusForbidden, "您的评委账号已被禁用，请联系管理员")
		return
	}

	cfg, err := s.store.GetSiteConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取配置失败")
		return
	}
	allCats, err := s.store.ListCategories(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取类别失败")
		return
	}
	allParticipants, err := s.store.ListParticipants(r.Context(), nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取选手失败")
		return
	}
	state, err := s.store.GetJudgeSubmittedState(r.Context(), judge.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取提交状态失败")
		return
	}

	pByCat := make(map[int64][]domain.Participant)
	for _, p := range allParticipants {
		pByCat[p.CategoryID] = append(pByCat[p.CategoryID], p)
	}

	allowedCats := make([]judgeCategoryView, 0, len(allCats))
	for _, cat := range allCats {
		if !service.JudgeCanAccessCategory(judge, cat.ID) {
			continue
		}
		ps := pByCat[cat.ID]
		if ps == nil {
			ps = []domain.Participant{}
		}
		rule := service.ResolveEffectiveRule(cfg, cat, len(ps))
		allowedCats = append(allowedCats, judgeCategoryView{
			ID:               cat.ID,
			Name:             cat.Name,
			Order:            cat.SortOrder,
			Description:      cat.Description,
			ParticipantCount: len(ps),
			EffectiveRule:    rule,
			RuleText:         service.FormatRuleText(rule, len(ps)),
			Version:          domain.CategoryVersion(rule, ps),
			Participants:     toJudgeParticipantViews(ps),
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"judge": map[string]any{
			"id":                     judge.ID,
			"order":                  judge.SortOrder,
			"name":                   judge.Name,
			"all_categories_allowed": judge.AllCategoriesAllowed,
			"allowed_category_ids":   judge.AllowedCategoryIDs,
		},
		"allow_scoring":        cfg.AllowScoring,
		"categories":           allowedCats,
		"submitted_categories": state.SubmittedCategories,
		"submitted_scores":     state.SubmittedScores,
		"submitted_votes":      state.SubmittedVotes,
	})
}

func (s *Server) allowJudgeSubmit(r *http.Request, token string) bool {
	if !s.ipSubmitLimiter.Allow("submit:ip:" + clientIP(r, s.cfg.TrustProxy)) {
		return false
	}
	return s.judgeSubmitLimiter.Allow("submit:tok:" + strings.TrimSpace(token))
}

func (s *Server) handleJudgeSubmitScores(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	if !s.allowJudgeSubmit(r, token) {
		writeError(w, http.StatusTooManyRequests, "请求过于频繁，请稍后再试")
		return
	}
	var req struct {
		CategoryID      int64  `json:"category_id"`
		ExpectedVersion string `json:"expected_version"`
		Scores          []struct {
			ParticipantID int64              `json:"participant_id"`
			Score         *domain.CentiScore `json:"score"`
		} `json:"scores"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "提交数据格式有误，请检查分数格式（最多两位小数）")
		return
	}
	if req.CategoryID <= 0 || len(req.Scores) == 0 {
		writeError(w, http.StatusBadRequest, "缺少必要的评分数据")
		return
	}

	entries := make([]store.ScoreSubmitEntry, len(req.Scores))
	for i, entry := range req.Scores {
		entries[i] = store.ScoreSubmitEntry{
			ParticipantID: entry.ParticipantID,
			Score:         entry.Score,
		}
	}

	catName, state, err := s.store.SubmitJudgeScoresTx(r.Context(), token, req.CategoryID, entries, strings.TrimSpace(req.ExpectedVersion))
	if err != nil {
		if errors.Is(err, store.ErrAlreadySubmitted) {
			writeError(w, http.StatusConflict, "您已经提交过该类别的评分，不可重复提交")
			return
		}
		writeStoreError(w, err, "保存评分失败")
		return
	}

	s.hub.Notify()
	writeJSON(w, http.StatusOK, map[string]any{
		"success":              true,
		"message":              fmt.Sprintf("成功提交「%s」的评分", catName),
		"submitted_categories": state.SubmittedCategories,
		"submitted_scores":     state.SubmittedScores,
		"submitted_votes":      state.SubmittedVotes,
	})
}

func (s *Server) handleJudgeSubmitVotes(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	if !s.allowJudgeSubmit(r, token) {
		writeError(w, http.StatusTooManyRequests, "请求过于频繁，请稍后再试")
		return
	}
	var req struct {
		CategoryID      int64   `json:"category_id"`
		ExpectedVersion string  `json:"expected_version"`
		ParticipantIDs  []int64 `json:"participant_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求数据")
		return
	}
	if req.CategoryID <= 0 || len(req.ParticipantIDs) == 0 {
		writeError(w, http.StatusBadRequest, "缺少必要的投票数据")
		return
	}

	catName, state, err := s.store.SubmitJudgeVotesTx(r.Context(), token, req.CategoryID, req.ParticipantIDs, strings.TrimSpace(req.ExpectedVersion))
	if err != nil {
		if errors.Is(err, store.ErrAlreadySubmitted) {
			writeError(w, http.StatusConflict, "您已经提交过该类别的投票，不可重复提交")
			return
		}
		writeStoreError(w, err, "保存投票失败")
		return
	}

	s.hub.Notify()
	writeJSON(w, http.StatusOK, map[string]any{
		"success":              true,
		"message":              fmt.Sprintf("成功提交「%s」的投票", catName),
		"submitted_categories": state.SubmittedCategories,
		"submitted_scores":     state.SubmittedScores,
		"submitted_votes":      state.SubmittedVotes,
	})
}

func parseIDParam(r *http.Request, name string) (int64, error) {
	raw := strings.TrimSpace(chi.URLParam(r, name))
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("无效的 ID")
	}
	return id, nil
}

func dedupPositiveIDs(ids []int64) ([]int64, error) {
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return nil, errors.New("包含无效的 ID")
		}
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out, nil
}
