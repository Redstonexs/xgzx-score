package handler

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/Redstonexs/xgzx-score/internal/domain"
	"github.com/Redstonexs/xgzx-score/internal/service"
	"github.com/Redstonexs/xgzx-score/internal/store"
)

func (s *Server) handleListParticipants(w http.ResponseWriter, r *http.Request) {
	var catID *int64
	if raw := strings.TrimSpace(r.URL.Query().Get("category_id")); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed <= 0 {
			writeError(w, http.StatusBadRequest, "无效的类别 ID")
			return
		}
		catID = &parsed
	}

	list, err := s.store.ListParticipants(r.Context(), catID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取选手列表失败")
		return
	}
	if list == nil {
		list = []domain.Participant{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"participants": list})
}

func (s *Server) handleCreateParticipant(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name         string `json:"name"`
		CategoryID   int64  `json:"category_id"`
		CategoryName string `json:"category_name"`
		Order        int    `json:"order"`
		Unit         string `json:"unit"`
		Description  string `json:"description"`
		Remark       string `json:"remark"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求格式")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "选手姓名不能为空")
		return
	}

	if req.CategoryID <= 0 && strings.TrimSpace(req.CategoryName) == "" {
		writeError(w, http.StatusBadRequest, "请指定所属类别")
		return
	}

	p, err := s.store.CreateParticipantChecked(r.Context(), domain.Participant{
		CategoryID:  req.CategoryID,
		Name:        name,
		SortOrder:   req.Order,
		Unit:        strings.TrimSpace(req.Unit),
		Description: strings.TrimSpace(req.Description),
		Remark:      strings.TrimSpace(req.Remark),
	}, req.CategoryName)
	if err != nil {
		writeStoreError(w, err, "创建选手失败")
		return
	}

	s.hub.Notify()
	writeJSON(w, http.StatusCreated, map[string]any{
		"success":     true,
		"message":     "选手已创建",
		"participant": p,
	})
}

func (s *Server) handleUpdateParticipant(w http.ResponseWriter, r *http.Request) {
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var req struct {
		Name        string `json:"name"`
		CategoryID  int64  `json:"category_id"`
		Order       int    `json:"order"`
		Unit        string `json:"unit"`
		Description string `json:"description"`
		Remark      string `json:"remark"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求格式")
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "选手姓名不能为空")
		return
	}

	updated, err := s.store.UpdateParticipantChecked(r.Context(), domain.Participant{
		ID:          id,
		CategoryID:  req.CategoryID,
		Name:        name,
		SortOrder:   req.Order,
		Unit:        strings.TrimSpace(req.Unit),
		Description: strings.TrimSpace(req.Description),
		Remark:      strings.TrimSpace(req.Remark),
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "选手不存在")
			return
		}
		writeStoreError(w, err, "更新选手失败")
		return
	}

	s.hub.Notify()
	writeJSON(w, http.StatusOK, map[string]any{
		"success":     true,
		"message":     "选手信息已更新",
		"participant": updated,
	})
}

func (s *Server) handleDeleteParticipant(w http.ResponseWriter, r *http.Request) {
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	force := r.URL.Query().Get("force") == "true" || r.URL.Query().Get("force") == "1"
	pName, rolledBack, err := s.store.DeleteParticipant(r.Context(), id, force)
	if err != nil {
		writeStoreError(w, err, "删除选手失败")
		return
	}
	s.hub.Notify()
	msg := fmt.Sprintf("选手「%s」已删除", pName)
	if rolledBack > 0 {
		msg = fmt.Sprintf("选手「%s」已删除，并已退回 %d 位受影响评委的整份投票记录", pName, rolledBack)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success":                 true,
		"rolled_back_vote_judges": rolledBack,
		"message":                 msg,
	})
}

func (s *Server) handleImportParticipants(w http.ResponseWriter, r *http.Request) {
	ct := r.Header.Get("Content-Type")
	var rows []domain.ImportParticipantRow

	if strings.Contains(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, 20<<20)
		if err := r.ParseMultipartForm(20 << 20); err != nil {
			writeError(w, http.StatusBadRequest, "文件过大或表单格式无效")
			return
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, "请上传 Excel (.xlsx) 文件")
			return
		}
		defer file.Close()

		parsed, err := service.ParseImportExcel(file)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		rows = parsed
	} else {
		var req struct {
			Participants []domain.ImportParticipantRow `json:"participants"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "无效的 JSON 数据")
			return
		}
		rows = req.Participants
	}

	if len(rows) == 0 {
		writeError(w, http.StatusBadRequest, "未解析到有效选手数据")
		return
	}

	summary, err := s.store.BatchImportParticipants(r.Context(), rows)
	if err != nil {
		writeStoreError(w, err, "导入选手失败")
		return
	}
	s.hub.Notify()
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"summary": summary,
		"message": fmt.Sprintf("导入成功：新增 %d 个类别，新增 %d 名选手，更新 %d 名选手", summary.CreatedCategories, summary.CreatedParticipants, summary.UpdatedParticipants),
	})
}

func (s *Server) handleDownloadTemplate(w http.ResponseWriter, r *http.Request) {
	data, err := service.GenerateImportTemplate()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "生成模板失败")
		return
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="participants_template.xlsx"`)
	_, _ = w.Write(data)
}

func (s *Server) handleExportParticipants(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListParticipants(r.Context(), nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取选手失败")
		return
	}
	data, err := service.ExportParticipantsExcel(list)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "导出选手失败")
		return
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="participants_export.xlsx"`)
	_, _ = w.Write(data)
}
