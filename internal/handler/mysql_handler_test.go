package handler

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Redstonexs/xgzx-score/internal/config"
	"github.com/Redstonexs/xgzx-score/internal/service"
	"github.com/Redstonexs/xgzx-score/internal/store"
	"github.com/go-sql-driver/mysql"
	"github.com/xuri/excelize/v2"
)

var mysqlHandlerTestSeq atomic.Int64

func setupMySQLTestServer(t *testing.T) (*httptest.Server, *http.Client, *store.Store) {
	t.Helper()
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("TEST_MYSQL_DSN is not set; skipping real MySQL HTTP test")
	}

	parsed, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse TEST_MYSQL_DSN failed: %v", err)
	}
	baseDB := strings.TrimSpace(parsed.DBName)
	if baseDB == "" || !strings.Contains(strings.ToLower(baseDB), "test") {
		t.Fatalf("refusing to run destructive MySQL HTTP tests on non-test database %q (database name must contain 'test')", baseDB)
	}

	isoDB := fmt.Sprintf("%s_handler_%d_%d", baseDB, os.Getpid(), mysqlHandlerTestSeq.Add(1))
	adminCfg := *parsed
	adminCfg.DBName = ""
	adminDB, err := sql.Open("mysql", adminCfg.FormatDSN())
	if err != nil {
		t.Fatalf("open mysql admin connection failed: %v", err)
	}
	ctx := context.Background()
	if _, err := adminDB.ExecContext(ctx, fmt.Sprintf("CREATE DATABASE IF NOT EXISTS `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci", isoDB)); err != nil {
		_ = adminDB.Close()
		t.Fatalf("create isolated test database %s failed: %v", isoDB, err)
	}

	isoCfg := *parsed
	isoCfg.DBName = isoDB
	st, err := store.Open("mysql", isoCfg.FormatDSN())
	if err != nil {
		_, _ = adminDB.ExecContext(ctx, fmt.Sprintf("DROP DATABASE IF EXISTS `%s`", isoDB))
		_ = adminDB.Close()
		t.Fatalf("store.Open mysql failed: %v", err)
	}
	t.Cleanup(func() {
		_ = st.Close()
		_, _ = adminDB.ExecContext(context.Background(), fmt.Sprintf("DROP DATABASE IF EXISTS `%s`", isoDB))
		_ = adminDB.Close()
	})

	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate mysql failed: %v", err)
	}
	if _, err := st.EnsureDefaultSiteConfig(ctx, "admin123"); err != nil {
		t.Fatalf("EnsureDefaultSiteConfig failed: %v", err)
	}

	cfg := config.Config{
		UploadDir:            t.TempDir(),
		SessionSecret:        "mysql-test-secret-key-32bytes-min!",
		InitialAdminPassword: "admin123",
		TrustProxy:           true,
	}
	sessions := service.NewSessionManager(cfg.SessionSecret, time.Hour)
	hub := service.NewScoreHub()
	distFS := fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte("<!doctype html><html><body>SPA</body></html>")},
	}
	srv := NewServer(cfg, st, sessions, hub)
	ts := httptest.NewServer(srv.Router(distFS))
	t.Cleanup(ts.Close)

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	return ts, client, st
}

func TestMySQLFullHTTPAndSSEWorkflow(t *testing.T) {
	ts, adminClient, _ := setupMySQLTestServer(t)
	anon := &http.Client{Timeout: 10 * time.Second}

	resp, _ := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{
		"password": "admin123",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin login failed: %d", resp.StatusCode)
	}

	// Idempotent config save must succeed under MySQL (RowsAffected() == 0 case).
	resp, cfgBody := doJSON(t, adminClient, http.MethodGet, ts.URL+"/api/admin/config", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get config failed: %d", resp.StatusCode)
	}
	resp, putBody := doJSON(t, adminClient, http.MethodPut, ts.URL+"/api/admin/config", map[string]any{
		"site_name":     cfgBody["site_name"],
		"site_subtitle": cfgBody["site_subtitle"],
		"accent_color":  cfgBody["accent_color"],
		"base_url":      cfgBody["base_url"],
		"allow_scoring": cfgBody["allow_scoring"],
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("identical config PUT failed on MySQL: %d (%v)", resp.StatusCode, putBody)
	}

	// Create score category & vote category.
	resp, scoreCatRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/categories", map[string]any{
		"name":         "声乐组",
		"scoring_mode": "score",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create score cat failed: %d", resp.StatusCode)
	}
	scoreCatID := int64(scoreCatRes["category"].(map[string]any)["id"].(float64))

	resp, voteCatRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/categories", map[string]any{
		"name":              "人气奖",
		"scoring_mode":      "vote",
		"vote_select_count": 2,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create vote cat failed: %d", resp.StatusCode)
	}
	voteCatID := int64(voteCatRes["category"].(map[string]any)["id"].(float64))

	// Add participants.
	var scorePIDs, votePIDs []int64
	for _, name := range []string{"张三", "李四"} {
		r, body := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{
			"category_id": scoreCatID,
			"name":        name,
		})
		if r.StatusCode != http.StatusCreated {
			t.Fatalf("create score participant failed: %d", r.StatusCode)
		}
		scorePIDs = append(scorePIDs, int64(body["participant"].(map[string]any)["id"].(float64)))
	}
	for _, name := range []string{"选手A", "选手B", "选手C"} {
		r, body := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{
			"category_id": voteCatID,
			"name":        name,
		})
		if r.StatusCode != http.StatusCreated {
			t.Fatalf("create vote participant failed: %d", r.StatusCode)
		}
		votePIDs = append(votePIDs, int64(body["participant"].(map[string]any)["id"].(float64)))
	}

	// Batch create 6 judges.
	resp, judgesRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/judges", map[string]any{
		"count":  6,
		"prefix": "评委",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("batch create judges failed: %d", resp.StatusCode)
	}
	rawJudges := judgesRes["judges"].([]any)
	tokens := make([]string, 0, len(rawJudges))
	var firstJudgeID int64
	for i, item := range rawJudges {
		m := item.(map[string]any)
		tokens = append(tokens, m["token"].(string))
		if i == 0 {
			firstJudgeID = int64(m["id"].(float64))
		}
	}

	// Open an SSE stream on a second admin session to verify live updates + password rotation disconnect.
	sseJar, _ := cookiejar.New(nil)
	sseClient := &http.Client{Jar: sseJar, Timeout: 10 * time.Second}
	doJSON(t, sseClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{"password": "admin123"})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/admin/scores/stream", nil)
	streamResp, err := sseClient.Do(sseReq)
	if err != nil {
		t.Fatalf("connect SSE failed: %v", err)
	}
	defer streamResp.Body.Close()
	reader := bufio.NewReader(streamResp.Body)

	readSSEEvent := func() (string, string) {
		var eventName string
		var dataLines strings.Builder
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatalf("read SSE failed: %v", err)
			}
			if line == "\n" || line == "\r\n" {
				return eventName, dataLines.String()
			}
			if strings.HasPrefix(line, "event: ") {
				eventName = strings.TrimSpace(strings.TrimPrefix(line, "event: "))
			} else if strings.HasPrefix(line, "data: ") {
				dataLines.WriteString(strings.TrimPrefix(line, "data: "))
			}
		}
	}

	ev, initData := readSSEEvent()
	if ev != "init" {
		t.Fatalf("expected init event, got %s", ev)
	}
	for _, tok := range tokens {
		if strings.Contains(initData, tok) {
			t.Fatalf("judge token leaked in MySQL SSE init payload")
		}
	}

	// Submit scores concurrently from all 6 judges (testing MySQL multi-conn + rate limit isolation).
	scoreVer := fetchJudgeCatVersion(t, anon, ts.URL, tokens[0], scoreCatID)
	voteVer := fetchJudgeCatVersion(t, anon, ts.URL, tokens[0], voteCatID)
	var wg sync.WaitGroup
	errCh := make(chan error, len(tokens)*2)
	for idx, tok := range tokens {
		idx, tok := idx, tok
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, b := doJSON(t, anon, http.MethodPost, fmt.Sprintf("%s/api/judge/%s/scores", ts.URL, tok), map[string]any{
				"category_id":      scoreCatID,
				"expected_version": scoreVer,
				"scores": []map[string]any{
					{"participant_id": scorePIDs[0], "score": 90 + idx},
					{"participant_id": scorePIDs[1], "score": 80 + idx},
				},
			})
			if r.StatusCode != http.StatusOK {
				errCh <- fmt.Errorf("judge %d score submit HTTP %d: %v", idx, r.StatusCode, b)
				return
			}
			r2, b2 := doJSON(t, anon, http.MethodPost, fmt.Sprintf("%s/api/judge/%s/votes", ts.URL, tok), map[string]any{
				"category_id":      voteCatID,
				"expected_version": voteVer,
				"participant_ids":  []int64{votePIDs[0], votePIDs[1]},
			})
			if r2.StatusCode != http.StatusOK {
				errCh <- fmt.Errorf("judge %d vote submit HTTP %d: %v", idx, r2.StatusCode, b2)
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatal(e)
	}

	// Drain SSE updates until latest snapshot reflects 6/6 submitted in both categories.
	var lastUpdate map[string]any
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		evName, payload := readSSEEvent()
		if evName != "update" {
			continue
		}
		var parsed map[string]any
		if err := json.Unmarshal([]byte(payload), &parsed); err != nil {
			t.Fatalf("unmarshal SSE update failed: %v", err)
		}
		lastUpdate = parsed
		summary := parsed["summary"].(map[string]any)
		if int(summary["completed_submissions"].(float64)) == 12 {
			break
		}
	}
	if lastUpdate == nil {
		t.Fatalf("did not receive SSE update after submissions")
	}

	// Verify /api/admin/scores and Excel export match MySQL state.
	expResp, err := adminClient.Get(ts.URL + "/api/admin/export?scope=all")
	if err != nil || expResp.StatusCode != http.StatusOK {
		t.Fatalf("MySQL Excel export failed: %v", err)
	}
	expBytes, _ := io.ReadAll(expResp.Body)
	_ = expResp.Body.Close()
	wb, err := excelize.OpenReader(bytes.NewReader(expBytes))
	if err != nil {
		t.Fatalf("invalid exported excel on MySQL: %v", err)
	}
	sheets := wb.GetSheetList()
	_ = wb.Close()
	if len(sheets) < 4 {
		t.Fatalf("expected >=4 sheets in Excel workbook, got %v", sheets)
	}

	// Verify QR PNG works and admin force delete participant rolls back affected votes on MySQL.
	qrResp, err := adminClient.Get(fmt.Sprintf("%s/api/admin/judges/%d/qrcode", ts.URL, firstJudgeID))
	if err != nil || qrResp.StatusCode != http.StatusOK {
		t.Fatalf("judge qrcode png failed: %v", err)
	}
	_ = qrResp.Body.Close()

	resp, delBody := doJSON(t, adminClient, http.MethodDelete, fmt.Sprintf("%s/api/admin/participants/%d?force=true", ts.URL, votePIDs[0]), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("force delete vote participant failed: %d (%v)", resp.StatusCode, delBody)
	}
	if rolledBack := int(delBody["rolled_back_vote_judges"].(float64)); rolledBack != 6 {
		t.Fatalf("expected 6 rolled back vote submissions, got %d", rolledBack)
	}

	// Change password -> SSE session on sseClient must receive unauthorized and terminate.
	resp, _ = doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/password", map[string]string{
		"current_password": "admin123",
		"new_password":     "mysql-rotated-1",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("password rotation failed: %d", resp.StatusCode)
	}

	evAfter, _ := readSSEEvent()
	if evAfter != "unauthorized" {
		// Might have buffered a queued update from DeleteParticipant first; read until unauthorized.
		foundUnauth := false
		for i := 0; i < 5; i++ {
			nextEv, _ := readSSEEvent()
			if nextEv == "unauthorized" {
				foundUnauth = true
				break
			}
		}
		if !foundUnauth {
			t.Fatalf("expected unauthorized SSE event after password rotation, got %s", evAfter)
		}
	}
}
