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

func decorateJudges(judges []domain.Judge, baseURL string) []domain.Judge {
	baseURL = strings.TrimRight(baseURL, "/")
	out := make([]domain.Judge, len(judges))
	for i, j := range judges {
		j.ScoringURL = fmt.Sprintf("%s/judge/%s", baseURL, j.Token)
		j.QRCodeURL = fmt.Sprintf("/api/admin/judges/%d/qrcode", j.ID)
		out[i] = j
	}
	return out
}

func (s *Server) handleListJudges(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.store.GetSiteConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取配置失败")
		return
	}
	judges, err := s.store.ListJudges(r.Context(), false)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取评委列表失败")
		return
	}
	baseURL := effectiveBaseURL(r, cfg, s.cfg.TrustProxy)
	writeJSON(w, http.StatusOK, map[string]any{
		"judges": decorateJudges(judges, baseURL),
	})
}

func (s *Server) handleBatchCreateJudges(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Names  []string `json:"names"`
		Count  int      `json:"count"`
		Prefix string   `json:"prefix"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求格式")
		return
	}
	if len(req.Names) == 0 && (req.Count <= 0 || req.Count > 200) {
		writeError(w, http.StatusBadRequest, "请提供评委姓名列表，或输入 1–200 的生成数量")
		return
	}

	created, err := s.store.BatchCreateJudges(r.Context(), req.Names, req.Count, req.Prefix)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "创建评委失败")
		return
	}
	if len(created) == 0 {
		writeError(w, http.StatusBadRequest, "未创建任何有效评委")
		return
	}

	s.hub.Notify()
	cfg, _ := s.store.GetSiteConfig(r.Context())
	baseURL := effectiveBaseURL(r, cfg, s.cfg.TrustProxy)
	writeJSON(w, http.StatusCreated, map[string]any{
		"success": true,
		"count":   len(created),
		"judges":  decorateJudges(created, baseURL),
		"message": fmt.Sprintf("成功创建 %d 名评委", len(created)),
	})
}

func (s *Server) handleUpdateJudge(w http.ResponseWriter, r *http.Request) {
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	existing, err := s.store.GetJudgeByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "评委不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询评委失败")
		return
	}

	var req struct {
		Name                 *string  `json:"name"`
		Order                *int     `json:"order"`
		IsActive             *bool    `json:"is_active"`
		AllCategoriesAllowed *bool    `json:"all_categories_allowed"`
		AllowedCategoryIDs   *[]int64 `json:"allowed_category_ids"`
		ExpectedVersion      string   `json:"expected_version"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求格式")
		return
	}

	var namePtr *string
	if req.Name != nil {
		trimmed := strings.TrimSpace(*req.Name)
		if trimmed == "" {
			writeError(w, http.StatusBadRequest, "评委姓名不能为空")
			return
		}
		namePtr = &trimmed
	}
	var orderPtr *int
	if req.Order != nil {
		if *req.Order <= 0 {
			writeError(w, http.StatusBadRequest, "评委序号必须大于 0")
			return
		}
		v := *req.Order
		orderPtr = &v
	}

	var allowedIDs []int64
	allAllowed := existing.AllCategoriesAllowed
	updatePerms := false

	if req.AllCategoriesAllowed != nil {
		allAllowed = *req.AllCategoriesAllowed
		updatePerms = true
		if !allAllowed {
			if req.AllowedCategoryIDs != nil {
				deduped, err := dedupPositiveIDs(*req.AllowedCategoryIDs)
				if err != nil {
					writeError(w, http.StatusBadRequest, err.Error())
					return
				}
				if err := s.verifyCategoryIDsExist(r, deduped); err != nil {
					writeError(w, http.StatusBadRequest, err.Error())
					return
				}
				allowedIDs = deduped
			} else {
				allowedIDs = existing.AllowedCategoryIDs
			}
		}
	} else if req.AllowedCategoryIDs != nil {
		deduped, err := dedupPositiveIDs(*req.AllowedCategoryIDs)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.verifyCategoryIDsExist(r, deduped); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		allowedIDs = deduped
		allAllowed = len(deduped) == 0
		updatePerms = true
	}

	updated, err := s.store.UpdateJudge(r.Context(), id, namePtr, orderPtr, req.IsActive, allowedIDs, allAllowed, updatePerms, strings.TrimSpace(req.ExpectedVersion))
	if errors.Is(err, store.ErrDuplicateOrder) {
		writeError(w, http.StatusConflict, "该评委序号已被占用")
		return
	}
	if err != nil {
		writeStoreError(w, err, "更新评委失败")
		return
	}

	s.hub.Notify()
	cfg, _ := s.store.GetSiteConfig(r.Context())
	baseURL := effectiveBaseURL(r, cfg, s.cfg.TrustProxy)
	list := decorateJudges([]domain.Judge{updated}, baseURL)
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": "评委信息已更新",
		"judge":   list[0],
	})
}

func (s *Server) verifyCategoryIDsExist(r *http.Request, categoryIDs []int64) error {
	if len(categoryIDs) == 0 {
		return nil
	}
	cats, err := s.store.ListCategories(r.Context())
	if err != nil {
		return errors.New("检查项目授权失败")
	}
	valid := make(map[int64]struct{}, len(cats))
	for _, c := range cats {
		valid[c.ID] = struct{}{}
	}
	for _, id := range categoryIDs {
		if _, ok := valid[id]; !ok {
			return errors.New("项目授权包含不存在的类别")
		}
	}
	return nil
}

func (s *Server) handleBatchUpdateJudgePermissions(w http.ResponseWriter, r *http.Request) {
	var req struct {
		JudgeIDs             []int64 `json:"judge_ids"`
		AllowedCategoryIDs   []int64 `json:"allowed_category_ids"`
		AllCategoriesAllowed *bool   `json:"all_categories_allowed"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求格式")
		return
	}

	jids, err := dedupPositiveIDs(req.JudgeIDs)
	if err != nil || len(jids) == 0 {
		writeError(w, http.StatusBadRequest, "请至少选择一名有效评委")
		return
	}
	cids, err := dedupPositiveIDs(req.AllowedCategoryIDs)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	allAllowed := len(cids) == 0
	if req.AllCategoriesAllowed != nil {
		allAllowed = *req.AllCategoriesAllowed
		if allAllowed {
			cids = nil
		}
	}
	if err := s.verifyCategoryIDsExist(r, cids); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := s.store.BatchUpdateJudgePermissions(r.Context(), jids, cids, allAllowed); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "包含不存在的评委")
			return
		}
		writeError(w, http.StatusInternalServerError, "批量更新权限失败")
		return
	}

	s.hub.Notify()
	permText := "全部项目"
	if !allAllowed {
		if len(cids) == 0 {
			permText = "无授权项目"
		} else {
			permText = fmt.Sprintf("%d 个项目", len(cids))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"count":   len(jids),
		"message": fmt.Sprintf("已为 %d 名评委授权：%s", len(jids), permText),
	})
}

func (s *Server) handleBatchUpdateJudgeStatus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		JudgeIDs []int64 `json:"judge_ids"`
		IsActive bool    `json:"is_active"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求格式")
		return
	}
	jids, err := dedupPositiveIDs(req.JudgeIDs)
	if err != nil || len(jids) == 0 {
		writeError(w, http.StatusBadRequest, "请至少选择一名评委")
		return
	}

	if err := s.store.BatchUpdateJudgeStatus(r.Context(), jids, req.IsActive); err != nil {
		writeError(w, http.StatusInternalServerError, "批量更新状态失败")
		return
	}
	s.hub.Notify()
	action := "禁用"
	if req.IsActive {
		action = "启用"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": fmt.Sprintf("已%s %d 名评委", action, len(jids)),
	})
}

func (s *Server) handleDeleteJudge(w http.ResponseWriter, r *http.Request) {
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	force := r.URL.Query().Get("force") == "true" || r.URL.Query().Get("force") == "1"
	judgeName, err := s.store.DeleteJudge(r.Context(), id, force)
	if err != nil {
		writeStoreError(w, err, "删除评委失败")
		return
	}
	s.hub.Notify()
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": fmt.Sprintf("评委「%s」已删除", judgeName),
	})
}

func (s *Server) handleJudgeQRCodePNG(w http.ResponseWriter, r *http.Request) {
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	judge, err := s.store.GetJudgeByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "评委不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询评委失败")
		return
	}
	cfg, err := s.store.GetSiteConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取配置失败")
		return
	}
	baseURL := effectiveBaseURL(r, cfg, s.cfg.TrustProxy)
	targetURL := fmt.Sprintf("%s/judge/%s", baseURL, judge.Token)
	pngBytes, err := service.RenderQRPNG(targetURL, 320)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "生成二维码失败")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="judge_%d_qr.png"`, judge.SortOrder))
	_, _ = w.Write(pngBytes)
}

func (s *Server) handleExportJudgeQRCodesZip(w http.ResponseWriter, r *http.Request) {
	judges, err := s.store.ListJudges(r.Context(), false)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取评委失败")
		return
	}
	if len(judges) == 0 {
		writeError(w, http.StatusNotFound, "暂无评委可导出")
		return
	}
	cfg, err := s.store.GetSiteConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取配置失败")
		return
	}
	baseURL := effectiveBaseURL(r, cfg, s.cfg.TrustProxy)
	pattern := r.URL.Query().Get("pattern")
	zipBytes, err := service.BuildJudgeQRCodesZip(judges, baseURL, cfg.SiteName, pattern)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "打包二维码失败")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="judge_qrcodes.zip"`)
	_, _ = w.Write(zipBytes)
}
