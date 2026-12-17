package handler

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/Redstonexs/xgzx-score/internal/domain"
	"github.com/Redstonexs/xgzx-score/internal/service"
)

var validUsernamePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]{2,64}$`)

func (s *Server) handleListAdminUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListAdminUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取用户列表失败")
		return
	}
	out := make([]map[string]any, 0, len(users))
	for _, u := range users {
		out = append(out, serializeAdminUser(u))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"users": out,
	})
}

func (s *Server) handleCreateAdminUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username    string          `json:"username"`
		DisplayName string          `json:"display_name"`
		Role        domain.UserRole `json:"role"`
		Password    string          `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求格式")
		return
	}

	username := strings.ToLower(strings.TrimSpace(req.Username))
	if !validUsernamePattern.MatchString(username) {
		writeError(w, http.StatusBadRequest, "用户名需为 2–64 位字母、数字、点、下划线或连字符")
		return
	}
	if !domain.IsValidUserRole(req.Role, false) {
		writeError(w, http.StatusBadRequest, "请选择有效角色（管理员或仅查看）")
		return
	}
	if len(strings.TrimSpace(req.Password)) < 4 {
		writeError(w, http.StatusBadRequest, "密码长度至少为 4 位")
		return
	}

	hash, err := service.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "密码加密失败")
		return
	}

	created, err := s.store.CreateAdminUser(r.Context(), username, req.DisplayName, req.Role, hash)
	if err != nil {
		writeStoreError(w, err, "创建用户失败")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"success": true,
		"message": fmt.Sprintf("用户「%s」已创建", created.Username),
		"user":    serializeAdminUser(created),
	})
}

func (s *Server) handleUpdateAdminUser(w http.ResponseWriter, r *http.Request) {
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	currentUser, _ := authUserFromContext(r.Context())

	var req struct {
		DisplayName     *string          `json:"display_name"`
		Role            *domain.UserRole `json:"role"`
		IsActive        *bool            `json:"is_active"`
		Password        *string          `json:"password"`
		ExpectedVersion string           `json:"expected_version"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求格式")
		return
	}

	if currentUser != nil && currentUser.ID == id {
		if req.IsActive != nil && !*req.IsActive {
			writeError(w, http.StatusBadRequest, "不能禁用当前登录账号")
			return
		}
		if req.Role != nil && *req.Role != currentUser.Role {
			writeError(w, http.StatusBadRequest, "不能修改当前登录账号的角色")
			return
		}
	}

	if req.Role != nil && !domain.IsValidUserRole(*req.Role, currentUser != nil && currentUser.ID == id && currentUser.Role == domain.UserRoleSuperAdmin) {
		writeError(w, http.StatusBadRequest, "请选择有效角色（管理员或仅查看）")
		return
	}

	var passwordHash *string
	if req.Password != nil && strings.TrimSpace(*req.Password) != "" {
		if len(strings.TrimSpace(*req.Password)) < 4 {
			writeError(w, http.StatusBadRequest, "新密码长度至少为 4 位")
			return
		}
		h, err := service.HashPassword(*req.Password)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "密码加密失败")
			return
		}
		passwordHash = &h
	}

	updated, authChanged, err := s.store.UpdateAdminUser(r.Context(), id, req.DisplayName, req.Role, req.IsActive, passwordHash, strings.TrimSpace(req.ExpectedVersion))
	if err != nil {
		writeStoreError(w, err, "更新用户失败")
		return
	}
	if authChanged {
		s.hub.NotifyAuth()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": fmt.Sprintf("用户「%s」已更新", updated.Username),
		"user":    serializeAdminUser(updated),
	})
}

func (s *Server) handleDeleteAdminUser(w http.ResponseWriter, r *http.Request) {
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	currentUser, _ := authUserFromContext(r.Context())
	if currentUser != nil && currentUser.ID == id {
		writeError(w, http.StatusBadRequest, "不能删除当前登录账号")
		return
	}

	username, err := s.store.DeleteAdminUser(r.Context(), id)
	if err != nil {
		writeStoreError(w, err, "删除用户失败")
		return
	}
	s.hub.NotifyAuth()
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": fmt.Sprintf("用户「%s」已删除", username),
	})
}
