package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Redstonexs/xgzx-score/internal/domain"
	"github.com/Redstonexs/xgzx-score/internal/service"
	"github.com/Redstonexs/xgzx-score/internal/store"
	"github.com/google/uuid"
)

type authUserCtxKey struct{}

func withAuthUser(ctx context.Context, user *domain.AdminUser) context.Context {
	return context.WithValue(ctx, authUserCtxKey{}, user)
}

func authUserFromContext(ctx context.Context) (*domain.AdminUser, bool) {
	u, ok := ctx.Value(authUserCtxKey{}).(*domain.AdminUser)
	return u, ok && u != nil
}

func serializeAdminUser(u domain.AdminUser) map[string]any {
	return map[string]any{
		"id":           u.ID,
		"username":     u.Username,
		"display_name": u.DisplayName,
		"role":         u.Role,
		"is_active":    u.IsActive,
		"version":      domain.AdminUserVersion(u),
		"created_at":   u.CreatedAt,
		"updated_at":   u.UpdatedAt,
	}
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     service.AdminSessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.cfg.SecureCookie,
		MaxAge:   int(s.sessions.TTL().Seconds()),
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     service.AdminSessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.cfg.SecureCookie,
		MaxAge:   -1,
	})
}

func (s *Server) authenticateUser(r *http.Request) (*domain.AdminUser, bool) {
	cookie, err := r.Cookie(service.AdminSessionCookieName)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		return nil, false
	}
	uid, ver, err := s.sessions.ParseAndVerify(cookie.Value)
	if err != nil {
		return nil, false
	}

	var user domain.AdminUser
	if uid > 0 {
		user, err = s.store.GetAdminUserByID(r.Context(), uid)
	} else {
		user, err = s.store.GetSuperAdmin(r.Context())
	}
	if err != nil || !user.IsActive || user.PasswordVersion != ver {
		return nil, false
	}
	return &user, true
}

func (s *Server) isAuthenticated(r *http.Request) bool {
	_, ok := s.authenticateUser(r)
	return ok
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := s.authenticateUser(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "未登录或登录已过期，请重新登录")
			return
		}
		next.ServeHTTP(w, r.WithContext(withAuthUser(r.Context(), user)))
	})
}

func (s *Server) requireManager(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := authUserFromContext(r.Context())
		if !ok || (user.Role != domain.UserRoleSuperAdmin && user.Role != domain.UserRoleAdmin) {
			writeError(w, http.StatusForbidden, "权限不足，仅管理员可执行此操作")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleAdminLogin(w http.ResponseWriter, r *http.Request) {
	if !s.loginLimiter.Allow("login:" + clientIP(r, s.cfg.TrustProxy)) {
		writeError(w, http.StatusTooManyRequests, "登录尝试过于频繁，请稍后再试")
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求格式")
		return
	}
	if strings.TrimSpace(req.Password) == "" {
		writeError(w, http.StatusBadRequest, "请输入登录密码")
		return
	}

	uname := strings.ToLower(strings.TrimSpace(req.Username))
	var (
		user domain.AdminUser
		err  error
	)
	if uname == "" {
		user, err = s.store.GetSuperAdmin(r.Context())
	} else {
		user, err = s.store.GetAdminUserByUsername(r.Context(), uname)
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询账号信息失败")
		return
	}
	if !service.CheckPassword(user.PasswordHash, req.Password) {
		writeError(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}
	if !user.IsActive {
		writeError(w, http.StatusForbidden, "该账号已被禁用，请联系超级管理员")
		return
	}

	tok, err := s.sessions.IssueUser(user.ID, user.PasswordVersion)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "创建会话失败")
		return
	}
	s.setSessionCookie(w, tok)
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"user":          serializeAdminUser(user),
	})
}

func (s *Server) handleAdminLogout(w http.ResponseWriter, r *http.Request) {
	s.clearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) handleAdminMe(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticateUser(r)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated": false,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"user":          serializeAdminUser(*user),
	})
}

func (s *Server) handleChangeAdminPassword(w http.ResponseWriter, r *http.Request) {
	user, ok := authUserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "未登录或登录已过期")
		return
	}
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求格式")
		return
	}
	if strings.TrimSpace(req.CurrentPassword) == "" || len(strings.TrimSpace(req.NewPassword)) < 4 {
		writeError(w, http.StatusBadRequest, "请填写当前密码，且新密码长度不少于 4 位")
		return
	}

	if !service.CheckPassword(user.PasswordHash, req.CurrentPassword) {
		writeError(w, http.StatusForbidden, "当前密码不正确")
		return
	}

	hash, err := service.HashPassword(req.NewPassword)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "密码加密失败")
		return
	}
	newVer, err := s.store.UpdateOwnPassword(r.Context(), user.ID, hash)
	if err != nil {
		writeStoreError(w, err, "更新密码失败")
		return
	}

	tok, err := s.sessions.IssueUser(user.ID, newVer)
	if err == nil {
		s.setSessionCookie(w, tok)
	}
	s.hub.NotifyAuth()
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": "登录密码已更新",
	})
}

func (s *Server) serializeAdminConfig(r *http.Request, cfg domain.SiteConfig) map[string]any {
	detectedBase := effectiveBaseURL(r, domain.SiteConfig{}, s.cfg.TrustProxy)
	return map[string]any{
		"site_name":              cfg.SiteName,
		"site_subtitle":          cfg.SiteSubtitle,
		"accent_color":           cfg.AccentColor,
		"logo_url":               logoPublicURL(cfg.LogoPath),
		"base_url":               cfg.BaseURL,
		"effective_base_url":     effectiveBaseURL(r, cfg, s.cfg.TrustProxy),
		"detected_base_url":      detectedBase,
		"allow_scoring":          cfg.AllowScoring,
		"scoring_mode":           cfg.ScoringMode,
		"score_min":              cfg.ScoreMin,
		"score_max":              cfg.ScoreMax,
		"score_value_type":       cfg.ScoreValueType,
		"allow_duplicate_scores": cfg.AllowDuplicateScores,
		"exclude_extreme_scores": cfg.ExcludeExtremeScores,
		"exclude_lowest_count":   cfg.ExcludeLowestCount,
		"exclude_highest_count":  cfg.ExcludeHighestCount,
		"vote_select_count":      cfg.VoteSelectCount,
		"updated_at":             cfg.UpdatedAt,
	}
}

func (s *Server) handleGetAdminConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.store.GetSiteConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取配置失败")
		return
	}
	writeJSON(w, http.StatusOK, s.serializeAdminConfig(r, cfg))
}

func (s *Server) handleUpdateAdminConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SiteName             *string                `json:"site_name"`
		SiteSubtitle         *string                `json:"site_subtitle"`
		AccentColor          *string                `json:"accent_color"`
		BaseURL              *string                `json:"base_url"`
		AllowScoring         *bool                  `json:"allow_scoring"`
		ScoringMode          *domain.ScoringMode    `json:"scoring_mode"`
		ScoreMin             *domain.CentiScore     `json:"score_min"`
		ScoreMax             *domain.CentiScore     `json:"score_max"`
		ScoreValueType       *domain.ScoreValueType `json:"score_value_type"`
		AllowDuplicateScores *bool                  `json:"allow_duplicate_scores"`
		ExcludeExtremeScores *bool                  `json:"exclude_extreme_scores"`
		ExcludeLowestCount   *int                   `json:"exclude_lowest_count"`
		ExcludeHighestCount  *int                   `json:"exclude_highest_count"`
		VoteSelectCount      *int                   `json:"vote_select_count"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "配置格式无效")
		return
	}

	if req.SiteName != nil && strings.TrimSpace(*req.SiteName) == "" {
		writeError(w, http.StatusBadRequest, "活动标题不能为空")
		return
	}
	if req.AccentColor != nil && !domain.IsValidAccentColor(strings.TrimSpace(*req.AccentColor)) {
		writeError(w, http.StatusBadRequest, "不支持的主题色")
		return
	}
	if req.ScoringMode != nil && !domain.IsValidScoringMode(*req.ScoringMode, false) {
		writeError(w, http.StatusBadRequest, "无效的打分模式")
		return
	}
	if req.ScoreValueType != nil && !domain.IsValidScoreValueType(*req.ScoreValueType) {
		writeError(w, http.StatusBadRequest, "无效的打分数值类型")
		return
	}
	if req.VoteSelectCount != nil && *req.VoteSelectCount < 1 {
		writeError(w, http.StatusBadRequest, "投票选择人数至少为 1")
		return
	}

	updated, err := s.store.UpdateSiteConfigChecked(r.Context(), func(cfg *domain.SiteConfig) error {
		if req.SiteName != nil {
			cfg.SiteName = strings.TrimSpace(*req.SiteName)
		}
		if req.SiteSubtitle != nil {
			cfg.SiteSubtitle = strings.TrimSpace(*req.SiteSubtitle)
		}
		if req.AccentColor != nil {
			cfg.AccentColor = strings.TrimSpace(*req.AccentColor)
		}
		if req.BaseURL != nil {
			cfg.BaseURL = strings.TrimRight(strings.TrimSpace(*req.BaseURL), "/")
		}
		if req.AllowScoring != nil {
			cfg.AllowScoring = *req.AllowScoring
		}
		if req.ScoringMode != nil {
			cfg.ScoringMode = *req.ScoringMode
		}
		if req.ScoreMin != nil {
			cfg.ScoreMin = *req.ScoreMin
		}
		if req.ScoreMax != nil {
			cfg.ScoreMax = *req.ScoreMax
		}
		if req.ScoreValueType != nil {
			cfg.ScoreValueType = *req.ScoreValueType
		}
		if req.AllowDuplicateScores != nil {
			cfg.AllowDuplicateScores = *req.AllowDuplicateScores
		}
		if req.ExcludeExtremeScores != nil {
			cfg.ExcludeExtremeScores = *req.ExcludeExtremeScores
		}
		if req.ExcludeLowestCount != nil {
			cfg.ExcludeLowestCount = max(0, *req.ExcludeLowestCount)
		}
		if req.ExcludeHighestCount != nil {
			cfg.ExcludeHighestCount = max(0, *req.ExcludeHighestCount)
		}
		if req.VoteSelectCount != nil {
			cfg.VoteSelectCount = *req.VoteSelectCount
		}
		return nil
	})
	if err != nil {
		writeStoreError(w, err, "保存配置失败")
		return
	}
	s.hub.Notify()

	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": "配置已保存",
		"config":  s.serializeAdminConfig(r, updated),
	})
}

func (s *Server) handleUploadLogo(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 5<<20)
	if err := r.ParseMultipartForm(5 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "Logo 文件过大（最大 5MB）或格式无效")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "请选择要上传的 Logo 图片")
		return
	}
	defer file.Close()

	ext := strings.ToLower(filepath.Ext(header.Filename))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".svg":
	default:
		writeError(w, http.StatusBadRequest, "仅支持 PNG、JPG、WebP 或 SVG 图片")
		return
	}

	logoDir := filepath.Join(s.cfg.UploadDir, "logos")
	if err := os.MkdirAll(logoDir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, "创建上传目录失败")
		return
	}

	filename := fmt.Sprintf("logo_%d_%s%s", time.Now().Unix(), uuid.NewString()[:8], ext)
	destPath := filepath.Join(logoDir, filename)
	out, err := os.Create(destPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "保存文件失败")
		return
	}
	if _, err := io.Copy(out, file); err != nil {
		_ = out.Close()
		_ = os.Remove(destPath)
		writeError(w, http.StatusInternalServerError, "写入文件失败")
		return
	}
	_ = out.Close()

	cfg, _ := s.store.GetSiteConfig(r.Context())
	if cfg.LogoPath != "" {
		_ = os.Remove(filepath.Join(s.cfg.UploadDir, filepath.FromSlash(cfg.LogoPath)))
	}

	relPath := "logos/" + filename
	if err := s.store.UpdateLogoPath(r.Context(), relPath); err != nil {
		writeError(w, http.StatusInternalServerError, "更新 Logo 路径失败")
		return
	}
	s.hub.Notify()
	writeJSON(w, http.StatusOK, map[string]any{
		"success":  true,
		"logo_url": logoPublicURL(relPath),
	})
}

func (s *Server) handleDeleteLogo(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.store.GetSiteConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取配置失败")
		return
	}
	if cfg.LogoPath != "" {
		_ = os.Remove(filepath.Join(s.cfg.UploadDir, filepath.FromSlash(cfg.LogoPath)))
	}
	if err := s.store.UpdateLogoPath(r.Context(), ""); err != nil {
		writeError(w, http.StatusInternalServerError, "移除 Logo 失败")
		return
	}
	s.hub.Notify()
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) handleSyncGlobalRules(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ScoringMode          *domain.ScoringMode    `json:"scoring_mode"`
		ScoreMin             *domain.CentiScore     `json:"score_min"`
		ScoreMax             *domain.CentiScore     `json:"score_max"`
		ScoreValueType       *domain.ScoreValueType `json:"score_value_type"`
		AllowDuplicateScores *bool                  `json:"allow_duplicate_scores"`
		ExcludeExtremeScores *bool                  `json:"exclude_extreme_scores"`
		ExcludeLowestCount   *int                   `json:"exclude_lowest_count"`
		ExcludeHighestCount  *int                   `json:"exclude_highest_count"`
		VoteSelectCount      *int                   `json:"vote_select_count"`
	}
	hasBody := false
	if r.Body != nil {
		err := decodeJSON(r, &req)
		if err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "规则配置格式无效")
			return
		}
		hasBody = err == nil
	}

	var apply func(cfg *domain.SiteConfig) error
	if hasBody {
		if req.ScoringMode != nil && !domain.IsValidScoringMode(*req.ScoringMode, false) {
			writeError(w, http.StatusBadRequest, "无效的打分模式")
			return
		}
		if req.ScoreValueType != nil && !domain.IsValidScoreValueType(*req.ScoreValueType) {
			writeError(w, http.StatusBadRequest, "无效的打分数值类型")
			return
		}
		if req.VoteSelectCount != nil && *req.VoteSelectCount < 1 {
			writeError(w, http.StatusBadRequest, "投票选择人数至少为 1")
			return
		}
		apply = func(cfg *domain.SiteConfig) error {
			if req.ScoringMode != nil {
				cfg.ScoringMode = *req.ScoringMode
			}
			if req.ScoreMin != nil {
				cfg.ScoreMin = *req.ScoreMin
			}
			if req.ScoreMax != nil {
				cfg.ScoreMax = *req.ScoreMax
			}
			if req.ScoreValueType != nil {
				cfg.ScoreValueType = *req.ScoreValueType
			}
			if req.AllowDuplicateScores != nil {
				cfg.AllowDuplicateScores = *req.AllowDuplicateScores
			}
			if req.ExcludeExtremeScores != nil {
				cfg.ExcludeExtremeScores = *req.ExcludeExtremeScores
			}
			if req.ExcludeLowestCount != nil {
				cfg.ExcludeLowestCount = max(0, *req.ExcludeLowestCount)
			}
			if req.ExcludeHighestCount != nil {
				cfg.ExcludeHighestCount = max(0, *req.ExcludeHighestCount)
			}
			if req.VoteSelectCount != nil {
				cfg.VoteSelectCount = *req.VoteSelectCount
			}
			return nil
		}
	}

	cfg, updated, skipped, err := s.store.UpdateSiteConfigAndSyncRules(r.Context(), apply)
	if err != nil {
		writeStoreError(w, err, "同步规则失败")
		return
	}
	s.hub.Notify()
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"updated": updated,
		"skipped": skipped,
		"config":  s.serializeAdminConfig(r, cfg),
		"message": fmt.Sprintf("已将默认规则同步到 %d 个未打分类别（跳过 %d 个已有提交记录的类别）", updated, skipped),
	})
}
