package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/Redstonexs/xgzx-score/internal/config"
	"github.com/Redstonexs/xgzx-score/internal/domain"
	"github.com/Redstonexs/xgzx-score/internal/service"
	"github.com/Redstonexs/xgzx-score/internal/store"
)

type Server struct {
	cfg                config.Config
	store              *store.Store
	sessions           *service.SessionManager
	hub                *service.ScoreHub
	judgeSubmitLimiter *service.RateLimiter
	ipSubmitLimiter    *service.RateLimiter
	loginLimiter       *service.RateLimiter
}

func NewServer(cfg config.Config, st *store.Store, sessions *service.SessionManager, hub *service.ScoreHub) *Server {
	return &Server{
		cfg:                cfg,
		store:              st,
		sessions:           sessions,
		hub:                hub,
		judgeSubmitLimiter: service.NewRateLimiter(20, time.Minute),
		ipSubmitLimiter:    service.NewRateLimiter(300, time.Minute),
		loginLimiter:       service.NewRateLimiter(15, time.Minute),
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeRawJSON(w http.ResponseWriter, status int, raw []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func writeStoreError(w http.ResponseWriter, err error, fallbackMsg string) {
	var re *store.RequestError
	if errors.As(err, &re) {
		if len(re.Extra) > 0 {
			payload := make(map[string]any, len(re.Extra)+1)
			for k, v := range re.Extra {
				payload[k] = v
			}
			payload["error"] = re.Message
			writeJSON(w, re.Status, payload)
			return
		}
		writeError(w, re.Status, re.Message)
		return
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, store.ErrAlreadySubmitted),
		errors.Is(err, store.ErrDuplicateName),
		errors.Is(err, store.ErrDuplicateOrder),
		errors.Is(err, store.ErrCategoryHasSubmissions),
		errors.Is(err, store.ErrParticipantHasSubmissions):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, fallbackMsg)
	}
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<20))
	dec.UseNumber()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return nil
}

func effectiveBaseURL(r *http.Request, cfg domain.SiteConfig, trustProxy bool) string {
	if trimmed := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"); trimmed != "" {
		return trimmed
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	host := r.Host
	if trustProxy {
		if proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); proto == "http" || proto == "https" {
			scheme = proto
		}
		if fh := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0]); fh != "" {
			host = fh
		}
	}
	if host == "" {
		host = "localhost:8080"
	}
	return scheme + "://" + host
}

func clientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if xff := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-For"), ",")[0]); xff != "" {
			return xff
		}
		if xrip := strings.TrimSpace(r.Header.Get("X-Real-IP")); xrip != "" {
			return xrip
		}
	}
	if host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr)); err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

func logoPublicURL(logoPath string) string {
	if strings.TrimSpace(logoPath) == "" {
		return ""
	}
	return "/uploads/" + strings.TrimLeft(logoPath, "/")
}
