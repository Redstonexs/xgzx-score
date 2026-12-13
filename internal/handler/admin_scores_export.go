package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Redstonexs/xgzx-score/internal/service"
)

func (s *Server) handleAdminScores(w http.ResponseWriter, r *http.Request) {
	_, raw, _, err := s.hub.GetSnapshot(r.Context(), s.store)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "统计评分数据失败")
		return
	}
	writeRawJSON(w, http.StatusOK, raw)
}

func (s *Server) handleAdminScoresStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "当前响应不支持流式推送")
		return
	}

	// Disable per-request server WriteTimeout so long-lived SSE connections stay open.
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	sendRawEvent := func(event string, raw []byte) error {
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}

	sendEvent := func(event string, payload any) error {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		return sendRawEvent(event, b)
	}

	// Initial snapshot push.
	lastAuthVer := s.hub.AuthVersion()
	_, raw, lastVersion, err := s.hub.GetSnapshot(r.Context(), s.store)
	if err != nil {
		_ = sendEvent("error", map[string]string{"message": "加载评分数据失败"})
		return
	}
	if err := sendRawEvent("init", raw); err != nil {
		return
	}

	for {
		_, newAuthVer, dataChanged, authChanged := s.hub.Wait(r.Context(), lastVersion, lastAuthVer, 25*time.Second)
		if r.Context().Err() != nil {
			return
		}
		// Re-verify cookie against latest password_version on every wakeup or heartbeat.
		if !s.isAuthenticated(r) {
			_ = sendEvent("unauthorized", map[string]string{"error": "登录已失效，请重新登录"})
			return
		}
		lastAuthVer = newAuthVer

		if dataChanged {
			_, raw, builtVer, err := s.hub.GetSnapshot(r.Context(), s.store)
			if err != nil {
				_ = sendEvent("error", map[string]string{"message": "更新评分数据失败"})
				return
			}
			if err := sendRawEvent("update", raw); err != nil {
				return
			}
			lastVersion = builtVer
		} else if !authChanged {
			if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *Server) handleResetSubmission(w http.ResponseWriter, r *http.Request) {
	judgeID, err := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("judge_id")), 10, 64)
	categoryID, err2 := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("category_id")), 10, 64)
	if err != nil || err2 != nil || judgeID <= 0 || categoryID <= 0 {
		writeError(w, http.StatusBadRequest, "请提供有效的 judge_id 和 category_id")
		return
	}

	deleted, err := s.store.DeleteJudgeCategorySubmission(r.Context(), judgeID, categoryID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "退回提交失败")
		return
	}
	s.hub.Notify()
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"deleted": deleted,
		"message": "已重置该评委在本项目的提交，评委可重新打分或投票",
	})
}

func (s *Server) handleExportScoreboard(w http.ResponseWriter, r *http.Request) {
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	if scope == "" {
		scope = "all"
	}
	anonymous := r.URL.Query().Get("anonymous_judges") == "1" || r.URL.Query().Get("anonymous_judges") == "true"

	cfg, err := s.store.GetSiteConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取配置失败")
		return
	}
	snap, _, _, err := s.hub.GetSnapshot(r.Context(), s.store)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "构建导出数据失败")
		return
	}
	data, err := service.ExportScoreboardExcel(snap, cfg.SiteName, scope, anonymous)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "生成 Excel 报表失败")
		return
	}

	filename := "scores_report.xlsx"
	switch scope {
	case "rankings":
		filename = "scores_rankings.xlsx"
	case "details":
		filename = "scores_details.xlsx"
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	_, _ = w.Write(data)
}

func (s *Server) handleDangerClear(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Target   string `json:"target"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求格式")
		return
	}
	if strings.TrimSpace(req.Password) == "" {
		writeError(w, http.StatusBadRequest, "请输入管理员密码确认操作")
		return
	}

	cfg, err := s.store.GetSiteConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取配置失败")
		return
	}
	if !service.CheckPassword(cfg.AdminPasswordHash, req.Password) {
		writeError(w, http.StatusForbidden, "管理员密码错误")
		return
	}

	var msg string
	switch strings.TrimSpace(req.Target) {
	case "submissions":
		sc, vc, err := s.store.ClearAllSubmissions(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "清空评分记录失败")
			return
		}
		msg = fmt.Sprintf("已清空 %d 条评分和 %d 条投票记录", sc, vc)
	case "participants":
		n, err := s.store.ClearParticipants(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "清空选手失败")
			return
		}
		msg = fmt.Sprintf("已清空 %d 名选手及其关联评分记录", n)
	case "judges":
		n, err := s.store.ClearJudges(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "清空评委失败")
			return
		}
		msg = fmt.Sprintf("已清空 %d 名评委及其关联评分记录", n)
	case "categories":
		n, err := s.store.ClearCategories(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "清空类别失败")
			return
		}
		msg = fmt.Sprintf("已清空 %d 个类别及全部关联选手和评分记录", n)
	default:
		writeError(w, http.StatusBadRequest, "不支持的清空目标")
		return
	}

	s.hub.Notify()
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": msg,
	})
}
