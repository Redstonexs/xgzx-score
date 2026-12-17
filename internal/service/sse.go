package service

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/Redstonexs/xgzx-score/internal/store"
)

// ScoreHub broadcasts scoreboard data and auth-version updates to SSE subscribers
// and caches the built scoreboard snapshot per data version so N subscribers share one DB build.
type ScoreHub struct {
	epoch       string
	mu          sync.Mutex
	version     uint64
	authVersion uint64
	ch          chan struct{}

	buildMu       sync.Mutex
	cacheMu       sync.RWMutex
	cachedVersion uint64
	cachedSnap    *ScoreboardSnapshot
	cachedJSON    []byte
}

func NewScoreHub() *ScoreHub {
	return &ScoreHub{
		// Fixed-width UTC timestamps let clients order responses across restarts.
		epoch: time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z"),
		ch:    make(chan struct{}),
	}
}

func (h *ScoreHub) Version() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.version
}

func (h *ScoreHub) AuthVersion() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.authVersion
}

// Notify increments the data version, invalidates any cached snapshot, and wakes SSE subscribers.
func (h *ScoreHub) Notify() {
	h.cacheMu.Lock()
	h.cachedSnap = nil
	h.cachedJSON = nil
	h.cacheMu.Unlock()

	h.mu.Lock()
	h.version++
	close(h.ch)
	h.ch = make(chan struct{})
	h.mu.Unlock()
}

// NotifyAuth wakes SSE subscribers immediately when admin session credentials change.
func (h *ScoreHub) NotifyAuth() {
	h.mu.Lock()
	h.authVersion++
	close(h.ch)
	h.ch = make(chan struct{})
	h.mu.Unlock()
}

// Wait blocks until dataVersion > lastDataVer, authVersion > lastAuthVer, timeout elapses, or ctx is cancelled.
func (h *ScoreHub) Wait(ctx context.Context, lastDataVer, lastAuthVer uint64, timeout time.Duration) (newDataVer, newAuthVer uint64, dataChanged, authChanged bool) {
	h.mu.Lock()
	if h.version > lastDataVer || h.authVersion > lastAuthVer {
		dv, av := h.version, h.authVersion
		h.mu.Unlock()
		return dv, av, dv > lastDataVer, av > lastAuthVer
	}
	ch := h.ch
	h.mu.Unlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case <-ctx.Done():
	case <-ch:
	case <-timer.C:
	}

	h.mu.Lock()
	dv, av := h.version, h.authVersion
	h.mu.Unlock()
	return dv, av, dv > lastDataVer, av > lastAuthVer
}

// GetSnapshot returns a version-matched ScoreboardSnapshot and its pre-marshaled JSON payload,
// sharing a single database query pass across concurrent SSE/HTTP readers.
func (h *ScoreHub) GetSnapshot(ctx context.Context, st *store.Store) (*ScoreboardSnapshot, []byte, uint64, error) {
	ver := h.Version()

	h.cacheMu.RLock()
	if h.cachedSnap != nil && h.cachedVersion == ver && h.cachedJSON != nil {
		snap, raw := h.cachedSnap, h.cachedJSON
		h.cacheMu.RUnlock()
		return snap, raw, ver, nil
	}
	h.cacheMu.RUnlock()

	h.buildMu.Lock()
	defer h.buildMu.Unlock()

	for attempt := 0; attempt < 5; attempt++ {
		ver = h.Version()

		h.cacheMu.RLock()
		if h.cachedSnap != nil && h.cachedVersion == ver && h.cachedJSON != nil {
			snap, raw := h.cachedSnap, h.cachedJSON
			h.cacheMu.RUnlock()
			return snap, raw, ver, nil
		}
		h.cacheMu.RUnlock()

		snap, err := BuildScoreboardSnapshot(ctx, st)
		if err != nil {
			return nil, nil, 0, err
		}
		snap.Epoch = h.epoch
		snap.Version = ver
		raw, err := json.Marshal(snap)
		if err != nil {
			return nil, nil, 0, err
		}

		// Only publish to the cache if no mutation invalidated ver while building.
		curVer := h.Version()
		if curVer == ver {
			h.cacheMu.Lock()
			if h.Version() == ver {
				h.cachedVersion = ver
				h.cachedSnap = snap
				h.cachedJSON = raw
			}
			h.cacheMu.Unlock()
			return snap, raw, ver, nil
		}
		// Never label a stale snapshot with curVer; returning ver forces SSE Wait()
		// to wake up immediately on the newer version.
		if attempt == 4 {
			return snap, raw, ver, nil
		}
	}

	return nil, nil, 0, nil
}
