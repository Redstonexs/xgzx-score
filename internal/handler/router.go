package handler

import (
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func (s *Server) Router(distFS fs.FS) http.Handler {
	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	if s.cfg.TrustProxy {
		r.Use(middleware.RealIP)
	}
	r.Use(middleware.Recoverer)
	r.Use(s.securityHeaders)
	if len(s.cfg.CORSAllowedOrigins) > 0 {
		r.Use(s.corsMiddleware)
	}

	r.Route("/api", func(api chi.Router) {
		api.Get("/health", s.handleHealth)
		api.Get("/config", s.handlePublicConfig)

		api.Get("/judge/{token}", s.handleJudgeBootstrap)
		api.Post("/judge/{token}/scores", s.handleJudgeSubmitScores)
		api.Post("/judge/{token}/votes", s.handleJudgeSubmitVotes)

		api.Post("/admin/login", s.handleAdminLogin)
		api.Post("/admin/logout", s.handleAdminLogout)
		api.Get("/admin/me", s.handleAdminMe)

		api.Route("/admin", func(adm chi.Router) {
			adm.Use(s.requireAuth)

			adm.Post("/password", s.handleChangeAdminPassword)
			adm.Get("/scores", s.handleAdminScores)
			adm.Get("/scores/stream", s.handleAdminScoresStream)
			adm.Get("/export", s.handleExportScoreboard)

			adm.Group(func(mgr chi.Router) {
				mgr.Use(s.requireManager)

				mgr.Get("/config", s.handleGetAdminConfig)
				mgr.Put("/config", s.handleUpdateAdminConfig)
				mgr.Post("/config/logo", s.handleUploadLogo)
				mgr.Delete("/config/logo", s.handleDeleteLogo)
				mgr.Post("/config/sync-rules", s.handleSyncGlobalRules)

				mgr.Get("/categories", s.handleListCategories)
				mgr.Post("/categories", s.handleCreateCategory)
				mgr.Put("/categories/{id}", s.handleUpdateCategory)
				mgr.Delete("/categories/{id}", s.handleDeleteCategory)

				mgr.Get("/participants", s.handleListParticipants)
				mgr.Post("/participants", s.handleCreateParticipant)
				mgr.Put("/participants/{id}", s.handleUpdateParticipant)
				mgr.Delete("/participants/{id}", s.handleDeleteParticipant)
				mgr.Post("/participants/import", s.handleImportParticipants)
				mgr.Get("/participants/template", s.handleDownloadTemplate)
				mgr.Get("/participants/export", s.handleExportParticipants)

				mgr.Get("/judges", s.handleListJudges)
				mgr.Post("/judges", s.handleBatchCreateJudges)
				mgr.Put("/judges/{id}", s.handleUpdateJudge)
				mgr.Delete("/judges/{id}", s.handleDeleteJudge)
				mgr.Post("/judges/batch-permissions", s.handleBatchUpdateJudgePermissions)
				mgr.Post("/judges/batch-status", s.handleBatchUpdateJudgeStatus)
				mgr.Get("/judges/{id}/qrcode", s.handleJudgeQRCodePNG)
				mgr.Get("/judges/qrcodes.zip", s.handleExportJudgeQRCodesZip)

				mgr.Delete("/submissions", s.handleResetSubmission)
				mgr.Post("/clear", s.handleDangerClear)

				mgr.Get("/users", s.handleListAdminUsers)
				mgr.Post("/users", s.handleCreateAdminUser)
				mgr.Put("/users/{id}", s.handleUpdateAdminUser)
				mgr.Delete("/users/{id}", s.handleDeleteAdminUser)
			})
		})

		api.NotFound(func(w http.ResponseWriter, r *http.Request) {
			writeError(w, http.StatusNotFound, "接口不存在")
		})
	})

	r.Get("/uploads/*", s.handleUploads)
	r.NotFound(s.handleSPA(distFS))

	return r
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && (slices.Contains(s.cfg.CORSAllowedOrigins, "*") || slices.Contains(s.cfg.CORSAllowedOrigins, origin)) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleUploads(w http.ResponseWriter, r *http.Request) {
	reqPath := strings.TrimPrefix(r.URL.Path, "/uploads/")
	clean := path.Clean("/" + reqPath)
	rel := strings.TrimPrefix(clean, "/")
	if rel == "" || strings.Contains(rel, "..") {
		http.NotFound(w, r)
		return
	}
	fullPath := filepath.Join(s.cfg.UploadDir, filepath.FromSlash(rel))
	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, fullPath)
}

func (s *Server) handleSPA(distFS fs.FS) http.HandlerFunc {
	fileServer := http.FileServer(http.FS(distFS))
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "接口不存在")
			return
		}
		if distFS == nil {
			http.NotFound(w, r)
			return
		}

		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean != "" {
			if f, err := distFS.Open(clean); err == nil {
				info, statErr := f.Stat()
				_ = f.Close()
				if statErr == nil && !info.IsDir() {
					fileServer.ServeHTTP(w, r)
					return
				}
			}
		}

		indexBytes, err := fs.ReadFile(distFS, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(indexBytes)
	}
}
