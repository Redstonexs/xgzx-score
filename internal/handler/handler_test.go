package handler

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Redstonexs/xgzx-score/internal/config"
	"github.com/Redstonexs/xgzx-score/internal/service"
	"github.com/Redstonexs/xgzx-score/internal/store"
	"github.com/xuri/excelize/v2"
)

func setupTestServer(t *testing.T) (*httptest.Server, *http.Client, *store.Store) {
	t.Helper()
	st, err := store.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("migrate failed: %v", err)
	}
	if _, err := st.EnsureDefaultSiteConfig(ctx, "admin123"); err != nil {
		t.Fatalf("seed site config failed: %v", err)
	}

	cfg := config.Config{
		UploadDir:            t.TempDir(),
		SessionSecret:        "test-secret-key-32-bytes-minimum!!",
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

func doJSON(t *testing.T, client *http.Client, method, url string, body any) (*http.Response, map[string]any) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	var parsed map[string]any
	_ = json.Unmarshal(raw, &parsed)
	return resp, parsed
}

func TestEndToEndAdminAndJudgeFlows(t *testing.T) {
	ts, adminClient, _ := setupTestServer(t)
	anonClient := &http.Client{Timeout: 5 * time.Second}

	// Unauthenticated admin access must fail with 401.
	resp, _ := doJSON(t, adminClient, http.MethodGet, ts.URL+"/api/admin/config", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 before login, got %d", resp.StatusCode)
	}

	// Wrong password fails.
	resp, _ = doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{"password": "wrong"})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong password, got %d", resp.StatusCode)
	}

	// Correct login sets cookie.
	resp, loginData := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{"password": "admin123"})
	if resp.StatusCode != http.StatusOK || loginData["authenticated"] != true {
		t.Fatalf("expected login success, got %d %v", resp.StatusCode, loginData)
	}

	// Create score category & vote category.
	resp, cat1Resp := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/categories", map[string]any{
		"name":         "才艺组",
		"scoring_mode": "score",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create category 1 failed: %d %v", resp.StatusCode, cat1Resp)
	}
	cat1ID := int64(cat1Resp["category"].(map[string]any)["id"].(float64))

	resp, cat2Resp := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/categories", map[string]any{
		"name":              "人气投票",
		"scoring_mode":      "vote",
		"vote_select_count": 1,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create category 2 failed: %d %v", resp.StatusCode, cat2Resp)
	}
	cat2ID := int64(cat2Resp["category"].(map[string]any)["id"].(float64))

	// Import participants via JSON.
	resp, impResp := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants/import", map[string]any{
		"participants": []map[string]any{
			{"category": "才艺组", "name": "选手甲", "order": 1, "unit": "音乐学院"},
			{"category": "才艺组", "name": "选手乙", "order": 2, "unit": "文学院"},
			{"category": "人气投票", "name": "选手丙", "order": 1, "unit": "计算机学院"},
			{"category": "人气投票", "name": "选手丁", "order": 2, "unit": "美术学院"},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("import participants failed: %d %v", resp.StatusCode, impResp)
	}

	// Download and re-upload Excel template.
	tplResp, err := adminClient.Get(ts.URL + "/api/admin/participants/template")
	if err != nil || tplResp.StatusCode != http.StatusOK {
		t.Fatalf("download template failed: %v", err)
	}
	tplBytes, _ := io.ReadAll(tplResp.Body)
	_ = tplResp.Body.Close()

	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, _ := mw.CreateFormFile("file", "template.xlsx")
	_, _ = fw.Write(tplBytes)
	_ = mw.Close()
	mpReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/admin/participants/import", &mpBuf)
	mpReq.Header.Set("Content-Type", mw.FormDataContentType())
	mpResp, err := adminClient.Do(mpReq)
	if err != nil || mpResp.StatusCode != http.StatusOK {
		t.Fatalf("excel multipart import failed: status=%v err=%v", mpResp.StatusCode, err)
	}
	_ = mpResp.Body.Close()

	// Create 2 judges.
	resp, jResp := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/judges", map[string]any{
		"names": []string{"张评委", "李评委"},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create judges failed: %d %v", resp.StatusCode, jResp)
	}
	judgesList := jResp["judges"].([]any)
	j1 := judgesList[0].(map[string]any)
	j2 := judgesList[1].(map[string]any)
	j1ID := int64(j1["id"].(float64))
	j1Token := j1["token"].(string)
	j2ID := int64(j2["id"].(float64))
	j2Token := j2["token"].(string)

	// Restrict judge 2 to cat1 only, then disable and re-enable judge 2.
	resp, _ = doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/judges/batch-permissions", map[string]any{
		"judge_ids":            []int64{j2ID},
		"allowed_category_ids": []int64{cat1ID},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("batch permissions failed: %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/judges/batch-status", map[string]any{
		"judge_ids": []int64{j2ID},
		"is_active": false,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("batch status failed: %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, anonClient, http.MethodGet, fmt.Sprintf("%s/api/judge/%s", ts.URL, j2Token), nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("disabled judge should receive 403, got %d", resp.StatusCode)
	}
	_, _ = doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/judges/batch-status", map[string]any{
		"judge_ids": []int64{j2ID},
		"is_active": true,
	})

	// Judge 1 bootstraps and inspects categories & participants.
	resp, boot := doJSON(t, anonClient, http.MethodGet, fmt.Sprintf("%s/api/judge/%s", ts.URL, j1Token), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("judge bootstrap failed: %d %v", resp.StatusCode, boot)
	}
	cats := boot["categories"].([]any)
	var cat1Participants []map[string]any
	var cat2Participants []map[string]any
	var cat1Ver, cat2Ver string
	for _, rawCat := range cats {
		c := rawCat.(map[string]any)
		cid := int64(c["id"].(float64))
		if cid == cat1ID {
			cat1Ver = c["version"].(string)
		} else if cid == cat2ID {
			cat2Ver = c["version"].(string)
		}
		ps := c["participants"].([]any)
		for _, p := range ps {
			pm := p.(map[string]any)
			if cid == cat1ID {
				cat1Participants = append(cat1Participants, pm)
			} else if cid == cat2ID {
				cat2Participants = append(cat2Participants, pm)
			}
		}
	}

	// Pause scoring and verify BOTH score and vote submission are blocked with 403.
	resp, _ = doJSON(t, adminClient, http.MethodPut, ts.URL+"/api/admin/config", map[string]any{
		"allow_scoring": false,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pause scoring failed: %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, anonClient, http.MethodPost, fmt.Sprintf("%s/api/judge/%s/scores", ts.URL, j1Token), map[string]any{
		"category_id":      cat1ID,
		"expected_version": cat1Ver,
		"scores": []map[string]any{
			{"participant_id": int64(cat1Participants[0]["id"].(float64)), "score": 90},
			{"participant_id": int64(cat1Participants[1]["id"].(float64)), "score": 85},
		},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 when allow_scoring=false (scores), got %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, anonClient, http.MethodPost, fmt.Sprintf("%s/api/judge/%s/votes", ts.URL, j1Token), map[string]any{
		"category_id":      cat2ID,
		"expected_version": cat2Ver,
		"participant_ids":  []int64{int64(cat2Participants[0]["id"].(float64))},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 when allow_scoring=false (votes), got %d", resp.StatusCode)
	}

	// Re-open scoring and submit scores + votes for all participants in cat1.
	_, _ = doJSON(t, adminClient, http.MethodPut, ts.URL+"/api/admin/config", map[string]any{
		"allow_scoring": true,
	})
	scoresPayload := make([]map[string]any, 0, len(cat1Participants))
	for idx, p := range cat1Participants {
		scoresPayload = append(scoresPayload, map[string]any{
			"participant_id": int64(p["id"].(float64)),
			"score":          95 - idx*2,
		})
	}
	resp, subResp := doJSON(t, anonClient, http.MethodPost, fmt.Sprintf("%s/api/judge/%s/scores", ts.URL, j1Token), map[string]any{
		"category_id":      cat1ID,
		"expected_version": cat1Ver,
		"scores":           scoresPayload,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("score submit failed: %d %v", resp.StatusCode, subResp)
	}

	// Duplicate submission returns 409.
	resp, _ = doJSON(t, anonClient, http.MethodPost, fmt.Sprintf("%s/api/judge/%s/scores", ts.URL, j1Token), map[string]any{
		"category_id":      cat1ID,
		"expected_version": cat1Ver,
		"scores":           scoresPayload,
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate score submit, got %d", resp.StatusCode)
	}

	// Switching category mode after submission must be rejected with 409.
	resp, _ = doJSON(t, adminClient, http.MethodPut, fmt.Sprintf("%s/api/admin/categories/%d", ts.URL, cat1ID), map[string]any{
		"name":         "才艺组",
		"scoring_mode": "vote",
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 when switching mode after submissions, got %d", resp.StatusCode)
	}

	// Judge 2 cannot submit to unauthorized cat2.
	resp, _ = doJSON(t, anonClient, http.MethodPost, fmt.Sprintf("%s/api/judge/%s/votes", ts.URL, j2Token), map[string]any{
		"category_id":     cat2ID,
		"participant_ids": []int64{int64(cat2Participants[0]["id"].(float64))},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unauthorized category, got %d", resp.StatusCode)
	}

	// Judge 1 votes in cat2.
	resp, missingVer := doJSON(t, anonClient, http.MethodPost, fmt.Sprintf("%s/api/judge/%s/votes", ts.URL, j1Token), map[string]any{
		"category_id":     cat2ID,
		"participant_ids": []int64{int64(cat2Participants[0]["id"].(float64))},
	})
	if resp.StatusCode != http.StatusConflict || missingVer["code"] != "RULE_OR_ROSTER_CHANGED" {
		t.Fatalf("expected 409 on vote without expected_version, got %d %v", resp.StatusCode, missingVer)
	}
	resp, _ = doJSON(t, anonClient, http.MethodPost, fmt.Sprintf("%s/api/judge/%s/votes", ts.URL, j1Token), map[string]any{
		"category_id":      cat2ID,
		"expected_version": cat2Ver,
		"participant_ids":  []int64{int64(cat2Participants[0]["id"].(float64))},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("vote submit failed: %d", resp.StatusCode)
	}

	// Export Excel report and check valid xlsx.
	expResp, err := adminClient.Get(ts.URL + "/api/admin/export?scope=all")
	if err != nil || expResp.StatusCode != http.StatusOK {
		t.Fatalf("export failed: %v", err)
	}
	expBytes, _ := io.ReadAll(expResp.Body)
	_ = expResp.Body.Close()
	wb, err := excelize.OpenReader(bytes.NewReader(expBytes))
	if err != nil {
		t.Fatalf("invalid exported excel: %v", err)
	}
	_ = wb.Close()

	// QR PNG and ZIP export.
	qrResp, err := adminClient.Get(fmt.Sprintf("%s/api/admin/judges/%d/qrcode", ts.URL, j1ID))
	if err != nil || qrResp.StatusCode != http.StatusOK {
		t.Fatalf("judge qr png failed: %v", err)
	}
	_ = qrResp.Body.Close()

	zipResp, err := adminClient.Get(ts.URL + "/api/admin/judges/qrcodes.zip")
	if err != nil || zipResp.StatusCode != http.StatusOK {
		t.Fatalf("judge qr zip failed: %v", err)
	}
	zipBytes, _ := io.ReadAll(zipResp.Body)
	_ = zipResp.Body.Close()
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil || len(zr.File) != 2 {
		t.Fatalf("unexpected qr zip contents: len=%d err=%v", len(zr.File), err)
	}

	// Admin resets judge 1's submission in cat1, then judge 1 can resubmit.
	reqDel, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/admin/submissions?judge_id=%d&category_id=%d", ts.URL, j1ID, cat1ID), nil)
	delResp, err := adminClient.Do(reqDel)
	if err != nil || delResp.StatusCode != http.StatusOK {
		t.Fatalf("reset submission failed: %v", err)
	}
	_ = delResp.Body.Close()

	resp, _ = doJSON(t, anonClient, http.MethodPost, fmt.Sprintf("%s/api/judge/%s/scores", ts.URL, j1Token), map[string]any{
		"category_id":      cat1ID,
		"expected_version": cat1Ver,
		"scores":           scoresPayload,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("resubmit after admin reset failed: %d", resp.StatusCode)
	}

	// Test Danger Clear with wrong password vs right password.
	resp, _ = doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/clear", map[string]string{
		"target":   "submissions",
		"password": "wrong",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on clear with wrong password, got %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/clear", map[string]string{
		"target":   "submissions",
		"password": "admin123",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("clear submissions failed: %d", resp.StatusCode)
	}

	// Test password change invalidates old session cookie on another client.
	oldClientJar, _ := cookiejar.New(nil)
	oldClient := &http.Client{Jar: oldClientJar, Timeout: 5 * time.Second}
	_, _ = doJSON(t, oldClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{"password": "admin123"})

	resp, _ = doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/password", map[string]string{
		"current_password": "admin123",
		"new_password":     "newpass456",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("change password failed: %d", resp.StatusCode)
	}
	// Current client keeps refreshed cookie, old client is invalidated.
	resp, _ = doJSON(t, adminClient, http.MethodGet, ts.URL+"/api/admin/config", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("refreshed session should remain valid, got %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, oldClient, http.MethodGet, ts.URL+"/api/admin/config", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old session should be invalidated after password change, got %d", resp.StatusCode)
	}

	// Test SPA fallback.
	spaResp, err := anonClient.Get(ts.URL + "/manage/dashboard")
	if err != nil || spaResp.StatusCode != http.StatusOK {
		t.Fatalf("SPA fallback failed: %v", err)
	}
	_ = spaResp.Body.Close()
}

func TestSSEStreamReceivesInitAndUpdates(t *testing.T) {
	ts, adminClient, st := setupTestServer(t)
	resp, _ := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{"password": "admin123"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login failed: %d", resp.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/admin/scores/stream", nil)
	streamResp, err := adminClient.Do(req)
	if err != nil {
		t.Fatalf("connect SSE failed: %v", err)
	}
	defer streamResp.Body.Close()

	if ct := streamResp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("unexpected SSE content-type: %s", ct)
	}

	reader := bufio.NewReader(streamResp.Body)
	readEvent := func() string {
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatalf("read SSE failed: %v", err)
			}
			if strings.HasPrefix(line, "event: ") {
				return strings.TrimSpace(strings.TrimPrefix(line, "event: "))
			}
		}
	}

	if ev := readEvent(); ev != "init" {
		t.Fatalf("expected init event, got %s", ev)
	}

	// Trigger a mutation that notifies SSE hub.
	_, _ = doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/categories", map[string]any{"name": "SSE组"})
	_ = st

	if ev := readEvent(); ev != "update" {
		t.Fatalf("expected update event, got %s", ev)
	}
}

func TestAuditRegressionScenarios(t *testing.T) {
	t.Run("P1-1 global mode switch cannot bypass locked category", func(t *testing.T) {
		ts, adminClient, _ := setupTestServer(t)
		anon := &http.Client{Timeout: 5 * time.Second}
		doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{"password": "admin123"})

		resp, catRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/categories", map[string]any{
			"name":         "跟随全局类",
			"scoring_mode": "default",
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create cat failed: %d", resp.StatusCode)
		}
		catID := int64(catRes["category"].(map[string]any)["id"].(float64))

		_, p1Res := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{
			"category_id": catID,
			"name":        "甲",
		})
		p1ID := int64(p1Res["participant"].(map[string]any)["id"].(float64))
		_, p2Res := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{
			"category_id": catID,
			"name":        "乙",
		})
		p2ID := int64(p2Res["participant"].(map[string]any)["id"].(float64))

		_, jRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/judges", map[string]any{"names": []string{"评委1"}})
		jTok := jRes["judges"].([]any)[0].(map[string]any)["token"].(string)

		resp, _ = doJSON(t, anon, http.MethodPost, fmt.Sprintf("%s/api/judge/%s/scores", ts.URL, jTok), map[string]any{
			"category_id":      catID,
			"expected_version": fetchJudgeCatVersion(t, anon, ts.URL, jTok, catID),
			"scores": []map[string]any{
				{"participant_id": p1ID, "score": 90},
				{"participant_id": p2ID, "score": 85},
			},
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("submit failed: %d", resp.StatusCode)
		}

		// Now switch global scoring_mode to vote — succeeds because catID froze to 'score' on submit.
		resp, _ = doJSON(t, adminClient, http.MethodPut, ts.URL+"/api/admin/config", map[string]any{
			"scoring_mode": "vote",
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected global switch to succeed once submitted category froze, got %d", resp.StatusCode)
		}

		// Category scores remain visible in scoreboard and cannot switch back to 'default' or 'vote'.
		_, scoresSnap := doJSON(t, adminClient, http.MethodGet, ts.URL+"/api/admin/scores", nil)
		cats := scoresSnap["categories"].([]any)
		cat0 := cats[0].(map[string]any)
		if cat0["mode"] != "score" || len(cat0["score_rankings"].([]any)) != 2 {
			t.Fatalf("expected category scores preserved after global mode change, got %v", cat0)
		}

		resp, _ = doJSON(t, adminClient, http.MethodPut, fmt.Sprintf("%s/api/admin/categories/%d", ts.URL, catID), map[string]any{
			"name":         "跟随全局类",
			"scoring_mode": "default",
		})
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("expected 409 switching submitted category back to default, got %d", resp.StatusCode)
		}
	})

	t.Run("P1-2 & P1-3 block adding or moving participants in submitted categories", func(t *testing.T) {
		ts, adminClient, _ := setupTestServer(t)
		anon := &http.Client{Timeout: 5 * time.Second}
		doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{"password": "admin123"})

		_, c1Res := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/categories", map[string]any{"name": "A组", "scoring_mode": "score"})
		c1ID := int64(c1Res["category"].(map[string]any)["id"].(float64))
		_, c2Res := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/categories", map[string]any{"name": "B组", "scoring_mode": "score"})
		c2ID := int64(c2Res["category"].(map[string]any)["id"].(float64))

		_, p1Res := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{"category_id": c1ID, "name": "选手1"})
		p1ID := int64(p1Res["participant"].(map[string]any)["id"].(float64))
		_, p2Res := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{"category_id": c1ID, "name": "选手2"})
		p2ID := int64(p2Res["participant"].(map[string]any)["id"].(float64))

		_, jRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/judges", map[string]any{"names": []string{"评委A"}})
		j := jRes["judges"].([]any)[0].(map[string]any)
		jID := int64(j["id"].(float64))
		jTok := j["token"].(string)

		resp, _ := doJSON(t, anon, http.MethodPost, fmt.Sprintf("%s/api/judge/%s/scores", ts.URL, jTok), map[string]any{
			"category_id":      c1ID,
			"expected_version": fetchJudgeCatVersion(t, anon, ts.URL, jTok, c1ID),
			"scores": []map[string]any{
				{"participant_id": p1ID, "score": 93},
				{"participant_id": p2ID, "score": 88},
			},
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("submit failed: %d", resp.StatusCode)
		}

		// Adding a 3rd participant via create or import must fail with 409.
		resp, _ = doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{"category_id": c1ID, "name": "补录选手"})
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("expected 409 creating participant in submitted category, got %d", resp.StatusCode)
		}
		resp, _ = doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants/import", map[string]any{
			"participants": []map[string]any{{"category": "A组", "name": "导入补录", "order": 3}},
		})
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("expected 409 importing new participant into submitted category, got %d", resp.StatusCode)
		}

		// Moving p1 from A组 to B组 must fail with 409, while editing p1 within A组 succeeds.
		resp, _ = doJSON(t, adminClient, http.MethodPut, fmt.Sprintf("%s/api/admin/participants/%d", ts.URL, p1ID), map[string]any{
			"name":        "选手1",
			"category_id": c2ID,
		})
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("expected 409 moving scored participant across categories, got %d", resp.StatusCode)
		}
		resp, _ = doJSON(t, adminClient, http.MethodPut, fmt.Sprintf("%s/api/admin/participants/%d", ts.URL, p1ID), map[string]any{
			"name":        "选手1改名",
			"category_id": c1ID,
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 editing same-category participant info, got %d", resp.StatusCode)
		}

		// After admin resets submission, adding a 3rd participant succeeds.
		reqDel, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/admin/submissions?judge_id=%d&category_id=%d", ts.URL, jID, c1ID), nil)
		delResp, err := adminClient.Do(reqDel)
		if err != nil || delResp.StatusCode != http.StatusOK {
			t.Fatalf("reset failed: %v", err)
		}
		_ = delResp.Body.Close()

		resp, _ = doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{"category_id": c1ID, "name": "补录选手"})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("expected 201 adding participant after reset, got %d", resp.StatusCode)
		}
	})

	t.Run("P1-4 deleting restricted category does not escalate judge permissions", func(t *testing.T) {
		ts, adminClient, _ := setupTestServer(t)
		anon := &http.Client{Timeout: 5 * time.Second}
		doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{"password": "admin123"})

		_, c1Res := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/categories", map[string]any{"name": "A组"})
		c1ID := int64(c1Res["category"].(map[string]any)["id"].(float64))
		_, c2Res := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/categories", map[string]any{"name": "B组"})
		c2ID := int64(c2Res["category"].(map[string]any)["id"].(float64))
		_, pRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{"category_id": c1ID, "name": "甲"})
		p1ID := int64(pRes["participant"].(map[string]any)["id"].(float64))

		_, jRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/judges", map[string]any{"names": []string{"仅B组评委"}})
		j := jRes["judges"].([]any)[0].(map[string]any)
		jID := int64(j["id"].(float64))
		jTok := j["token"].(string)

		// Restrict judge solely to B组.
		resp, _ := doJSON(t, adminClient, http.MethodPut, fmt.Sprintf("%s/api/admin/judges/%d", ts.URL, jID), map[string]any{
			"all_categories_allowed": false,
			"allowed_category_ids":   []int64{c2ID},
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("restrict judge failed: %d", resp.StatusCode)
		}

		// Delete B组.
		reqDel, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/admin/categories/%d?force=true", ts.URL, c2ID), nil)
		delResp, err := adminClient.Do(reqDel)
		if err != nil || delResp.StatusCode != http.StatusOK {
			t.Fatalf("delete B组 failed: %v", err)
		}
		_ = delResp.Body.Close()

		// Judge must NOT gain access to A组!
		resp, boot := doJSON(t, anon, http.MethodGet, fmt.Sprintf("%s/api/judge/%s", ts.URL, jTok), nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("bootstrap failed: %d", resp.StatusCode)
		}
		if cats := boot["categories"].([]any); len(cats) != 0 {
			t.Fatalf("expected 0 allowed categories after restricted category deleted, got %v", cats)
		}
		resp, _ = doJSON(t, anon, http.MethodPost, fmt.Sprintf("%s/api/judge/%s/scores", ts.URL, jTok), map[string]any{
			"category_id": c1ID,
			"scores":      []map[string]any{{"participant_id": p1ID, "score": 90}},
		})
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 submitting to A组 after B组 deletion, got %d", resp.StatusCode)
		}
	})

	t.Run("P1-6 password change disconnects old SSE and scoreboard hides judge tokens", func(t *testing.T) {
		ts, adminClient, _ := setupTestServer(t)
		doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{"password": "admin123"})

		_, jRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/judges", map[string]any{"names": []string{"保密评委"}})
		jTok := jRes["judges"].([]any)[0].(map[string]any)["token"].(string)

		// Snapshot endpoint must never serialize judge tokens.
		resp, snapBody := doJSON(t, adminClient, http.MethodGet, ts.URL+"/api/admin/scores", nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("get scores failed: %d", resp.StatusCode)
		}
		rawBytes, _ := json.Marshal(snapBody)
		if strings.Contains(string(rawBytes), jTok) {
			t.Fatalf("judge token leaked in /api/admin/scores response: %s", string(rawBytes))
		}

		// Connect an SSE client using a separate session jar.
		oldJar, _ := cookiejar.New(nil)
		oldClient := &http.Client{Jar: oldJar, Timeout: 5 * time.Second}
		doJSON(t, oldClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{"password": "admin123"})

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/admin/scores/stream", nil)
		streamResp, err := oldClient.Do(req)
		if err != nil {
			t.Fatalf("connect old SSE failed: %v", err)
		}
		defer streamResp.Body.Close()

		reader := bufio.NewReader(streamResp.Body)
		var initPayload strings.Builder
		gotInit := false
		for !gotInit {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatalf("read initial SSE failed: %v", err)
			}
			initPayload.WriteString(line)
			if line == "\n" {
				gotInit = true
			}
		}
		if strings.Contains(initPayload.String(), jTok) {
			t.Fatalf("judge token leaked in SSE init event: %s", initPayload.String())
		}

		// Change password from another admin session; old SSE stream must receive unauthorized and close!
		resp, _ = doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/password", map[string]string{
			"current_password": "admin123",
			"new_password":     "rotated789",
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("password change failed: %d", resp.StatusCode)
		}

		var nextEvent strings.Builder
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				break
			}
			nextEvent.WriteString(line)
			if line == "\n" {
				break
			}
		}
		if !strings.Contains(nextEvent.String(), "event: unauthorized") {
			t.Fatalf("expected SSE to receive event: unauthorized on password change, got: %q", nextEvent.String())
		}
	})

	t.Run("P2-1 P2-2 P2-3 P2-4 rule feasibility, vote lock, and missing score field", func(t *testing.T) {
		ts, adminClient, _ := setupTestServer(t)
		anon := &http.Client{Timeout: 5 * time.Second}
		doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{"password": "admin123"})

		// Score category with 3 participants.
		_, cScoreRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/categories", map[string]any{
			"name":         "分数测试",
			"scoring_mode": "score",
		})
		cScoreID := int64(cScoreRes["category"].(map[string]any)["id"].(float64))
		var sPIDs []int64
		for i := 1; i <= 3; i++ {
			_, pr := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{
				"category_id": cScoreID,
				"name":        fmt.Sprintf("S%d", i),
			})
			sPIDs = append(sPIDs, int64(pr["participant"].(map[string]any)["id"].(float64)))
		}

		// P2-3: Setting integer 1..2 with allow_duplicate_scores=false for 3 participants must fail (400).
		resp, _ := doJSON(t, adminClient, http.MethodPut, fmt.Sprintf("%s/api/admin/categories/%d", ts.URL, cScoreID), map[string]any{
			"name":                   "分数测试",
			"scoring_mode":           "score",
			"score_min":              1,
			"score_max":              2,
			"score_value_type":       "integer",
			"allow_duplicate_scores": false,
		})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for infeasible integer score range, got %d", resp.StatusCode)
		}

		// Set score_min=0 to test P2-4 missing score field.
		resp, _ = doJSON(t, adminClient, http.MethodPut, fmt.Sprintf("%s/api/admin/categories/%d", ts.URL, cScoreID), map[string]any{
			"name":             "分数测试",
			"scoring_mode":     "score",
			"score_min":        0,
			"score_max":        10,
			"score_value_type": "integer",
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 setting 0..10 range, got %d", resp.StatusCode)
		}

		_, jRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/judges", map[string]any{"names": []string{"校验评委"}})
		jTok := jRes["judges"].([]any)[0].(map[string]any)["token"].(string)

		// P2-4: Omit "score" field in one item when score_min=0 -> must return 400!
		resp, _ = doJSON(t, anon, http.MethodPost, fmt.Sprintf("%s/api/judge/%s/scores", ts.URL, jTok), map[string]any{
			"category_id":      cScoreID,
			"expected_version": fetchJudgeCatVersion(t, anon, ts.URL, jTok, cScoreID),
			"scores": []map[string]any{
				{"participant_id": sPIDs[0], "score": 8},
				{"participant_id": sPIDs[1], "score": 7},
				{"participant_id": sPIDs[2]},
			},
		})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 when score field omitted even if score_min=0, got %d", resp.StatusCode)
		}

		// Vote category with 2 participants.
		_, cVoteRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/categories", map[string]any{
			"name":              "投票测试",
			"scoring_mode":      "vote",
			"vote_select_count": 2,
		})
		cVoteID := int64(cVoteRes["category"].(map[string]any)["id"].(float64))
		_, vp1 := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{"category_id": cVoteID, "name": "V1"})
		_, vp2 := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{"category_id": cVoteID, "name": "V2"})
		v1ID := int64(vp1["participant"].(map[string]any)["id"].(float64))
		v2ID := int64(vp2["participant"].(map[string]any)["id"].(float64))

		// P2-2: Changing vote_select_count to 3 for 2 participants must fail with 400.
		resp, _ = doJSON(t, adminClient, http.MethodPut, fmt.Sprintf("%s/api/admin/categories/%d", ts.URL, cVoteID), map[string]any{
			"name":              "投票测试",
			"scoring_mode":      "vote",
			"vote_select_count": 3,
		})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 when vote_select_count > participant count, got %d", resp.StatusCode)
		}

		// Submit a 2-vote ballot, then verify P2-1 blocks modifying vote_select_count with 409.
		resp, _ = doJSON(t, anon, http.MethodPost, fmt.Sprintf("%s/api/judge/%s/votes", ts.URL, jTok), map[string]any{
			"category_id":      cVoteID,
			"expected_version": fetchJudgeCatVersion(t, anon, ts.URL, jTok, cVoteID),
			"participant_ids":  []int64{v1ID, v2ID},
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("vote submit failed: %d", resp.StatusCode)
		}
		resp, _ = doJSON(t, adminClient, http.MethodPut, fmt.Sprintf("%s/api/admin/categories/%d", ts.URL, cVoteID), map[string]any{
			"name":              "投票测试",
			"scoring_mode":      "vote",
			"vote_select_count": 1,
		})
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("expected 409 modifying vote_select_count after vote submission, got %d", resp.StatusCode)
		}
	})

	t.Run("Round2 P2-1 atomic sync rollback, P2-2 disabled judge reset visibility, P2-4 per-judge rate limit", func(t *testing.T) {
		ts, adminClient, _ := setupTestServer(t)
		anon := &http.Client{Timeout: 5 * time.Second}
		doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{"password": "admin123"})

		// Create unlocked score category with 3 participants.
		_, cRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/categories", map[string]any{"name": "原子同步组"})
		cID := int64(cRes["category"].(map[string]any)["id"].(float64))
		var pIDs []int64
		for i := 1; i <= 3; i++ {
			_, pr := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{
				"category_id": cID,
				"name":        fmt.Sprintf("P%d", i),
			})
			pIDs = append(pIDs, int64(pr["participant"].(map[string]any)["id"].(float64)))
		}

		// P2-1: sync-rules with infeasible global rule (1..2 integer without duplicates for 3 participants)
		// must fail with 400 AND leave global config untouched.
		resp, _ := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/config/sync-rules", map[string]any{
			"scoring_mode":           "score",
			"score_min":              1,
			"score_max":              2,
			"score_value_type":       "integer",
			"allow_duplicate_scores": false,
		})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 on infeasible atomic sync, got %d", resp.StatusCode)
		}
		_, cfgAfterFail := doJSON(t, adminClient, http.MethodGet, ts.URL+"/api/admin/config", nil)
		if cfgAfterFail["score_max"].(float64) != 100 || cfgAfterFail["allow_duplicate_scores"] != true {
			t.Fatalf("global config mutated despite sync failure: %v", cfgAfterFail)
		}

		// P2-4: Create 35 judges behind the same NAT/client IP and verify all 35 succeed.
		_, jBatch := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/judges", map[string]any{
			"count":  35,
			"prefix": "评委",
		})
		judges := jBatch["judges"].([]any)
		cVer := fetchJudgeCatVersion(t, anon, ts.URL, judges[0].(map[string]any)["token"].(string), cID)
		for idx, rawJ := range judges {
			j := rawJ.(map[string]any)
			tok := j["token"].(string)
			resp, subErr := doJSON(t, anon, http.MethodPost, fmt.Sprintf("%s/api/judge/%s/scores", ts.URL, tok), map[string]any{
				"category_id":      cID,
				"expected_version": cVer,
				"scores": []map[string]any{
					{"participant_id": pIDs[0], "score": 90},
					{"participant_id": pIDs[1], "score": 85},
					{"participant_id": pIDs[2], "score": 80},
				},
			})
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("judge %d from shared IP failed: status=%d err=%v", idx+1, resp.StatusCode, subErr)
			}
		}

		// P2-2: Disable judge 0, verify score excluded from rankings BUT judge remains visible in judge_progress with has_records=true.
		j0 := judges[0].(map[string]any)
		j0ID := int64(j0["id"].(float64))
		resp, _ = doJSON(t, adminClient, http.MethodPut, fmt.Sprintf("%s/api/admin/judges/%d", ts.URL, j0ID), map[string]any{
			"is_active": false,
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("disable judge 0 failed: %d", resp.StatusCode)
		}
		_, scoresBody := doJSON(t, adminClient, http.MethodGet, ts.URL+"/api/admin/scores", nil)
		cat0 := scoresBody["categories"].([]any)[0].(map[string]any)
		foundDisabled := false
		for _, rawJP := range cat0["judge_progress"].([]any) {
			jp := rawJP.(map[string]any)
			if int64(jp["judge_id"].(float64)) == j0ID {
				foundDisabled = true
				if jp["judge_active"] != false || jp["has_records"] != true {
					t.Fatalf("unexpected disabled judge progress entry: %v", jp)
				}
			}
		}
		if !foundDisabled {
			t.Fatal("disabled judge with existing records should appear in judge_progress for admin reset")
		}
	})
}

func TestRound3HandlerScenarios(t *testing.T) {
	t.Run("P1-4 stale expected_version rejected on pre-submission rule change and P2-2 opening infeasible blocked", func(t *testing.T) {
		ts, adminClient, _ := setupTestServer(t)
		anon := &http.Client{Timeout: 5 * time.Second}
		doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{"password": "admin123"})

		// Configure 1..10 score scale first.
		_, _ = doJSON(t, adminClient, http.MethodPut, ts.URL+"/api/admin/config", map[string]any{
			"score_min": 1,
			"score_max": 10,
		})
		_, catRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/categories", map[string]any{
			"name":         "尺度变更测试",
			"scoring_mode": "default",
		})
		catID := int64(catRes["category"].(map[string]any)["id"].(float64))
		_, p1Res := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{
			"category_id": catID,
			"name":        "选手甲",
		})
		p1ID := int64(p1Res["participant"].(map[string]any)["id"].(float64))
		_, p2Res := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{
			"category_id": catID,
			"name":        "选手乙",
		})
		p2ID := int64(p2Res["participant"].(map[string]any)["id"].(float64))

		_, jRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/judges", map[string]any{
			"names": []string{"评委A"},
		})
		tok := jRes["judges"].([]any)[0].(map[string]any)["token"].(string)

		// Judge loads bootstrap on 1..10 scale -> receives initial version.
		resp, boot := doJSON(t, anon, http.MethodGet, fmt.Sprintf("%s/api/judge/%s", ts.URL, tok), nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("bootstrap failed: %d", resp.StatusCode)
		}
		staleVer := boot["categories"].([]any)[0].(map[string]any)["version"].(string)
		if staleVer == "" {
			t.Fatal("expected non-empty category version in judge bootstrap")
		}

		// Admin changes global scale to 1..100 before any submission.
		resp, _ = doJSON(t, adminClient, http.MethodPut, ts.URL+"/api/admin/config", map[string]any{
			"score_min": 1,
			"score_max": 100,
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("update score scale failed: %d", resp.StatusCode)
		}

		// Judge submits 9 and 6 using staleVer -> MUST return 409 RULE_OR_ROSTER_CHANGED!
		resp, errBody := doJSON(t, anon, http.MethodPost, fmt.Sprintf("%s/api/judge/%s/scores", ts.URL, tok), map[string]any{
			"category_id":      catID,
			"expected_version": staleVer,
			"scores": []map[string]any{
				{"participant_id": p1ID, "score": 9},
				{"participant_id": p2ID, "score": 6},
			},
		})
		if resp.StatusCode != http.StatusConflict || errBody["code"] != "RULE_OR_ROSTER_CHANGED" {
			t.Fatalf("expected 409 RULE_OR_ROSTER_CHANGED, got status=%d body=%v", resp.StatusCode, errBody)
		}

		// P2-2: Pause scoring, set infeasible category (integer 1..2 no duplicates for 2? Wait: 2 valid values for 2 is feasible, add 3rd participant!), then fail to re-open.
		_, _ = doJSON(t, adminClient, http.MethodPut, ts.URL+"/api/admin/config", map[string]any{"allow_scoring": false})
		_, _ = doJSON(t, adminClient, http.MethodPut, ts.URL+fmt.Sprintf("/api/admin/categories/%d", catID), map[string]any{
			"name":                   "尺度变更测试",
			"scoring_mode":           "score",
			"score_min":              1,
			"score_max":              2,
			"score_value_type":       "integer",
			"allow_duplicate_scores": false,
		})
		_, _ = doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{
			"category_id": catID,
			"name":        "选手丙",
		})
		resp, openErr := doJSON(t, adminClient, http.MethodPut, ts.URL+"/api/admin/config", map[string]any{"allow_scoring": true})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 when opening infeasible channel, got %d (%v)", resp.StatusCode, openErr)
		}
	})
}

func TestMultiUserRBACAndSSE(t *testing.T) {
	ts, superClient, _ := setupTestServer(t)

	newClient := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		return &http.Client{Jar: jar, Timeout: 10 * time.Second}
	}

	// Default admin login with empty username returns super_admin.
	resp, loginRes := doJSON(t, superClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{
		"password": "admin123",
	})
	if resp.StatusCode != http.StatusOK || loginRes["authenticated"] != true {
		t.Fatalf("super_admin login failed: %d %v", resp.StatusCode, loginRes)
	}
	userMap := loginRes["user"].(map[string]any)
	if userMap["username"] != "admin" || userMap["role"] != "super_admin" {
		t.Fatalf("unexpected super_admin user payload: %v", userMap)
	}
	superID := int64(userMap["id"].(float64))

	// Creating another super_admin via API is forbidden/rejected.
	resp, _ = doJSON(t, superClient, http.MethodPost, ts.URL+"/api/admin/users", map[string]any{
		"username":     "another_super",
		"display_name": "Bad",
		"role":         "super_admin",
		"password":     "pass1234",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 creating super_admin via API, got %d", resp.StatusCode)
	}

	// Create viewer (teach) and admin (co_admin).
	resp, teachRes := doJSON(t, superClient, http.MethodPost, ts.URL+"/api/admin/users", map[string]any{
		"username":     "teach",
		"display_name": "教师查看",
		"role":         "viewer",
		"password":     "teach123",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create teach failed: %d %v", resp.StatusCode, teachRes)
	}
	teachID := int64(teachRes["user"].(map[string]any)["id"].(float64))

	resp, coRes := doJSON(t, superClient, http.MethodPost, ts.URL+"/api/admin/users", map[string]any{
		"username":     "co_admin",
		"display_name": "协同管理员",
		"role":         "admin",
		"password":     "coadmin123",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create co_admin failed: %d %v", resp.StatusCode, coRes)
	}

	// Teach logs in.
	teachClient := newClient()
	resp, teachLogin := doJSON(t, teachClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{
		"username": "teach",
		"password": "teach123",
	})
	if resp.StatusCode != http.StatusOK || teachLogin["user"].(map[string]any)["role"] != "viewer" {
		t.Fatalf("teach login failed: %d %v", resp.StatusCode, teachLogin)
	}

	// Viewer CAN view scores, check /me, export Excel, and change own password.
	resp, meRes := doJSON(t, teachClient, http.MethodGet, ts.URL+"/api/admin/me", nil)
	if resp.StatusCode != http.StatusOK || meRes["user"].(map[string]any)["username"] != "teach" {
		t.Fatalf("teach /me failed: %d %v", resp.StatusCode, meRes)
	}
	resp, _ = doJSON(t, teachClient, http.MethodGet, ts.URL+"/api/admin/scores", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("viewer /scores expected 200, got %d", resp.StatusCode)
	}
	exportResp, err := teachClient.Get(ts.URL + "/api/admin/export")
	if err != nil {
		t.Fatalf("viewer export error: %v", err)
	}
	_ = exportResp.Body.Close()
	if exportResp.StatusCode != http.StatusOK {
		t.Fatalf("viewer /export expected 200, got %d", exportResp.StatusCode)
	}

	// Viewer CANNOT access any management endpoints (403).
	forbiddenCalls := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/admin/config", nil},
		{http.MethodPut, "/api/admin/config", map[string]any{"allow_scoring": false}},
		{http.MethodGet, "/api/admin/categories", nil},
		{http.MethodPost, "/api/admin/categories", map[string]any{"name": "x"}},
		{http.MethodGet, "/api/admin/participants", nil},
		{http.MethodGet, "/api/admin/judges", nil},
		{http.MethodPost, "/api/admin/judges", map[string]any{"count": 1}},
		{http.MethodGet, "/api/admin/users", nil},
		{http.MethodPost, "/api/admin/users", map[string]any{"username": "u2", "role": "viewer", "password": "pass123"}},
		{http.MethodDelete, "/api/admin/submissions?judge_id=1&category_id=1", nil},
		{http.MethodPost, "/api/admin/clear", map[string]any{"target": "submissions", "password": "teach123"}},
	}
	for _, tc := range forbiddenCalls {
		resp, _ = doJSON(t, teachClient, tc.method, ts.URL+tc.path, tc.body)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("viewer %s %s expected 403, got %d", tc.method, tc.path, resp.StatusCode)
		}
	}

	// co_admin has full manager permissions EXCEPT deleting/modifying super_admin.
	coClient := newClient()
	resp, _ = doJSON(t, coClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{
		"username": "co_admin",
		"password": "coadmin123",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("co_admin login failed: %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, coClient, http.MethodPost, ts.URL+"/api/admin/categories", map[string]any{
		"name":         "副管新增组",
		"scoring_mode": "score",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("co_admin create category expected 201, got %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, coClient, http.MethodDelete, fmt.Sprintf("%s/api/admin/users/%d", ts.URL, superID), nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("deleting super_admin must return 403, got %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, superClient, http.MethodDelete, fmt.Sprintf("%s/api/admin/users/%d", ts.URL, superID), nil)
	if resp.StatusCode != http.StatusBadRequest && resp.StatusCode != http.StatusForbidden {
		t.Fatalf("super_admin self-delete must be rejected, got %d", resp.StatusCode)
	}

	// Teach connects to SSE stream; disabling teach pushes event: unauthorized.
	sseClient := &http.Client{Jar: teachClient.Jar}
	sseReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/admin/scores/stream", nil)
	sseResp, err := sseClient.Do(sseReq)
	if err != nil {
		t.Fatalf("teach SSE connect failed: %v", err)
	}
	defer func() { _ = sseResp.Body.Close() }()
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("teach SSE status expected 200, got %d", sseResp.StatusCode)
	}

	eventCh := make(chan string, 10)
	go func() {
		sc := bufio.NewScanner(sseResp.Body)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "event:") {
				eventCh <- strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			}
		}
		close(eventCh)
	}()

	// Wait for initial init SSE event.
	select {
	case ev := <-eventCh:
		if ev != "init" {
			t.Fatalf("expected initial init event, got %q", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for initial SSE init event for viewer")
	}

	// Disable teach account -> SSE stream receives unauthorized and closes.
	resp, _ = doJSON(t, superClient, http.MethodPut, fmt.Sprintf("%s/api/admin/users/%d", ts.URL, teachID), map[string]any{
		"is_active": false,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("disable teach failed: %d", resp.StatusCode)
	}

	gotUnauth := false
	deadline := time.After(3 * time.Second)
	for !gotUnauth {
		select {
		case ev, ok := <-eventCh:
			if !ok {
				t.Fatal("SSE closed without emitting unauthorized")
			}
			if ev == "unauthorized" {
				gotUnauth = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for SSE unauthorized after disabling user")
		}
	}

	// Disabled teach gets 401 on subsequent /scores and cannot log in.
	resp, _ = doJSON(t, teachClient, http.MethodGet, ts.URL+"/api/admin/scores", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("disabled viewer /scores expected 401, got %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, newClient(), http.MethodPost, ts.URL+"/api/admin/login", map[string]string{
		"username": "teach",
		"password": "teach123",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("disabled user login expected 403, got %d", resp.StatusCode)
	}

	// Re-enable teach, teach changes own password, old session invalid, new password works.
	resp, _ = doJSON(t, superClient, http.MethodPut, fmt.Sprintf("%s/api/admin/users/%d", ts.URL, teachID), map[string]any{
		"is_active": true,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("re-enable teach failed: %d", resp.StatusCode)
	}
	teachOldClient := newClient()
	resp, _ = doJSON(t, teachOldClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{
		"username": "teach",
		"password": "teach123",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("teach re-login failed: %d", resp.StatusCode)
	}
	teachChanger := newClient()
	_, _ = doJSON(t, teachChanger, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{
		"username": "teach",
		"password": "teach123",
	})
	resp, _ = doJSON(t, teachChanger, http.MethodPost, ts.URL+"/api/admin/password", map[string]string{
		"current_password": "teach123",
		"new_password":     "teach456",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("teach own password change failed: %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, teachOldClient, http.MethodGet, ts.URL+"/api/admin/scores", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected teach old session invalidated (401), got %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, newClient(), http.MethodPost, ts.URL+"/api/admin/login", map[string]string{
		"username": "teach",
		"password": "teach456",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("teach login with new password failed: %d", resp.StatusCode)
	}
}

func TestParticipantRemarkAdminOnlyAndJudgeIsolation(t *testing.T) {
	ts, adminClient, _ := setupTestServer(t)
	anonClient := &http.Client{Timeout: 5 * time.Second}

	// Admin logs in and creates category + participant with a secret remark + viewer user.
	resp, _ := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{"password": "admin123"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin login failed: %d", resp.StatusCode)
	}
	_, catRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/categories", map[string]any{
		"name":         "求真之星",
		"scoring_mode": "score",
	})
	catID := int64(catRes["category"].(map[string]any)["id"].(float64))

	const secretRemark = "机密实名_闫子烨"
	resp, pRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{
		"category_id": catID,
		"name":        "求真1号选手",
		"order":       1,
		"unit":        "物理学院",
		"description": "学术答辩",
		"remark":      secretRemark,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create participant failed: %d %v", resp.StatusCode, pRes)
	}
	pMap := pRes["participant"].(map[string]any)
	if pMap["remark"] != secretRemark {
		t.Fatalf("expected created participant remark %q, got %v", secretRemark, pMap["remark"])
	}
	pID := int64(pMap["id"].(float64))

	// Update remark and verify admin list + scores return it.
	const updatedRemark = "机密实名_闫子烨_更新"
	resp, upRes := doJSON(t, adminClient, http.MethodPut, fmt.Sprintf("%s/api/admin/participants/%d", ts.URL, pID), map[string]any{
		"category_id": catID,
		"name":        "求真1号选手",
		"order":       1,
		"unit":        "物理学院",
		"description": "学术答辩",
		"remark":      updatedRemark,
	})
	if resp.StatusCode != http.StatusOK || upRes["participant"].(map[string]any)["remark"] != updatedRemark {
		t.Fatalf("update participant remark failed: status=%d body=%v", resp.StatusCode, upRes)
	}

	resp, listRes := doJSON(t, adminClient, http.MethodGet, ts.URL+"/api/admin/participants", nil)
	if resp.StatusCode != http.StatusOK || listRes["participants"].([]any)[0].(map[string]any)["remark"] != updatedRemark {
		t.Fatalf("admin participant list missing updated remark: %v", listRes)
	}
	resp, scoresRes := doJSON(t, adminClient, http.MethodGet, ts.URL+"/api/admin/scores", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin scores failed: %d", resp.StatusCode)
	}
	catSnap := scoresRes["categories"].([]any)[0].(map[string]any)
	if catSnap["participants"].([]any)[0].(map[string]any)["remark"] != updatedRemark {
		t.Fatalf("admin scoreboard category participant missing updated remark: %v", catSnap)
	}

	// Create judge and check raw JSON response of GET /api/judge/{token}: MUST contain neither "remark" nor updatedRemark.
	_, jRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/judges", map[string]any{
		"names": []string{"评委1"},
	})
	tok := jRes["judges"].([]any)[0].(map[string]any)["token"].(string)

	jResp, err := anonClient.Get(fmt.Sprintf("%s/api/judge/%s", ts.URL, tok))
	if err != nil {
		t.Fatalf("judge bootstrap request failed: %v", err)
	}
	rawBodyBytes, _ := io.ReadAll(jResp.Body)
	_ = jResp.Body.Close()
	if jResp.StatusCode != http.StatusOK {
		t.Fatalf("judge bootstrap status=%d", jResp.StatusCode)
	}
	rawBody := string(rawBodyBytes)
	if strings.Contains(rawBody, `"remark"`) || strings.Contains(rawBody, updatedRemark) {
		t.Fatalf("judge bootstrap leaked admin-only remark in response body: %s", rawBody)
	}
}

func fetchJudgeCatVersion(t *testing.T, client *http.Client, baseURL, tok string, catID int64) string {
	t.Helper()
	resp, boot := doJSON(t, client, http.MethodGet, fmt.Sprintf("%s/api/judge/%s", baseURL, tok), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fetchJudgeCatVersion bootstrap failed: %d %v", resp.StatusCode, boot)
	}
	for _, rawCat := range boot["categories"].([]any) {
		c := rawCat.(map[string]any)
		if int64(c["id"].(float64)) == catID {
			return c["version"].(string)
		}
	}
	t.Fatalf("category %d not found in judge bootstrap", catID)
	return ""
}

func TestRound4HandlerInvariants(t *testing.T) {
	t.Run("P1-1 optimistic locking 409 and partial updates via HTTP", func(t *testing.T) {
		ts, adminClient, _ := setupTestServer(t)
		doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{"password": "admin123"})

		_, uRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/users", map[string]any{
			"username":     "alice",
			"display_name": "Alice",
			"role":         "admin",
			"password":     "pass1234",
		})
		uMap := uRes["user"].(map[string]any)
		uID := int64(uMap["id"].(float64))
		staleUserVer := uMap["version"].(string)

		// Admin A changes role to viewer with staleUserVer -> succeeds.
		resp, _ := doJSON(t, adminClient, http.MethodPut, fmt.Sprintf("%s/api/admin/users/%d", ts.URL, uID), map[string]any{
			"role":             "viewer",
			"expected_version": staleUserVer,
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("admin A user role update failed: %d", resp.StatusCode)
		}

		// Admin B tries editing display_name with staleUserVer -> must fail 409!
		resp, _ = doJSON(t, adminClient, http.MethodPut, fmt.Sprintf("%s/api/admin/users/%d", ts.URL, uID), map[string]any{
			"display_name":     "Alice Updated",
			"expected_version": staleUserVer,
		})
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("expected 409 on stale user expected_version, got %d", resp.StatusCode)
		}

		// Same for judges.
		_, cRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/categories", map[string]any{"name": "指定项目"})
		cID := int64(cRes["category"].(map[string]any)["id"].(float64))
		_, jRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/judges", map[string]any{"names": []string{"评委甲"}})
		jMap := jRes["judges"].([]any)[0].(map[string]any)
		jID := int64(jMap["id"].(float64))
		staleJudgeVer := jMap["version"].(string)

		resp, _ = doJSON(t, adminClient, http.MethodPut, fmt.Sprintf("%s/api/admin/judges/%d", ts.URL, jID), map[string]any{
			"all_categories_allowed": false,
			"allowed_category_ids":   []int64{cID},
			"expected_version":       staleJudgeVer,
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("admin A judge permission update failed: %d", resp.StatusCode)
		}
		resp, _ = doJSON(t, adminClient, http.MethodPut, fmt.Sprintf("%s/api/admin/judges/%d", ts.URL, jID), map[string]any{
			"name":             "评委甲改名",
			"expected_version": staleJudgeVer,
		})
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("expected 409 on stale judge expected_version, got %d", resp.StatusCode)
		}
	})

	t.Run("P1-2 missing expected_version rejected 409 & P1-3 scoreboard includes epoch and monotonic version", func(t *testing.T) {
		ts, adminClient, _ := setupTestServer(t)
		anon := &http.Client{Timeout: 5 * time.Second}
		doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{"password": "admin123"})

		_, cRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/categories", map[string]any{"name": "分数组", "scoring_mode": "score"})
		cID := int64(cRes["category"].(map[string]any)["id"].(float64))
		_, pRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{"category_id": cID, "name": "选手1"})
		pID := int64(pRes["participant"].(map[string]any)["id"].(float64))
		_, jRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/judges", map[string]any{"names": []string{"J1"}})
		tok := jRes["judges"].([]any)[0].(map[string]any)["token"].(string)

		resp, sc0 := doJSON(t, adminClient, http.MethodGet, ts.URL+"/api/admin/scores", nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("get scores failed: %d", resp.StatusCode)
		}
		v0 := uint64(sc0["version"].(float64))
		epoch0 := sc0["epoch"].(string)
		if epoch0 == "" {
			t.Fatal("expected non-empty scoreboard epoch")
		}

		// Submit without expected_version -> 409 RULE_OR_ROSTER_CHANGED
		resp, errBody := doJSON(t, anon, http.MethodPost, fmt.Sprintf("%s/api/judge/%s/scores", ts.URL, tok), map[string]any{
			"category_id": cID,
			"scores":      []map[string]any{{"participant_id": pID, "score": 90}},
		})
		if resp.StatusCode != http.StatusConflict || errBody["code"] != "RULE_OR_ROSTER_CHANGED" {
			t.Fatalf("expected 409 RULE_OR_ROSTER_CHANGED without expected_version, got %d %v", resp.StatusCode, errBody)
		}

		// Valid submit increments scoreboard version.
		ver := fetchJudgeCatVersion(t, anon, ts.URL, tok, cID)
		resp, _ = doJSON(t, anon, http.MethodPost, fmt.Sprintf("%s/api/judge/%s/scores", ts.URL, tok), map[string]any{
			"category_id":      cID,
			"expected_version": ver,
			"scores":           []map[string]any{{"participant_id": pID, "score": 90}},
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("valid submit failed: %d", resp.StatusCode)
		}
		_, sc1 := doJSON(t, adminClient, http.MethodGet, ts.URL+"/api/admin/scores", nil)
		v1 := uint64(sc1["version"].(float64))
		if sc1["epoch"].(string) != epoch0 || v1 <= v0 {
			t.Fatalf("expected monotonic version increase on same epoch, got epoch0=%s v0=%d epoch1=%v v1=%d", epoch0, v0, sc1["epoch"], v1)
		}
	})

	t.Run("P1-4 clientIP honors TrustProxy", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/admin/login", nil)
		req.RemoteAddr = "198.51.100.9:54321"
		req.Header.Set("X-Forwarded-For", "203.0.113.10, 10.0.0.1")
		req.Header.Set("X-Real-IP", "203.0.113.20")

		if got := clientIP(req, false); got != "198.51.100.9" {
			t.Fatalf("TrustProxy=false must ignore forwarded headers and strip port, got %q", got)
		}
		if got := clientIP(req, true); got != "203.0.113.10" {
			t.Fatalf("TrustProxy=true must honor X-Forwarded-For first IP, got %q", got)
		}

		// Exercise the router too: RealIP must not rewrite RemoteAddr before rate limiting.
		srv := NewServer(config.Config{TrustProxy: false}, nil, nil, nil)
		srv.loginLimiter = service.NewRateLimiter(1, time.Minute)
		router := srv.Router(nil)
		for i, want := range []int{http.StatusBadRequest, http.StatusTooManyRequests} {
			req := httptest.NewRequest(http.MethodPost, "/api/admin/login", nil)
			req.RemoteAddr = fmt.Sprintf("198.51.100.9:%d", 54321+i)
			req.Header.Set("X-Forwarded-For", fmt.Sprintf("203.0.113.%d", 10+i))
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != want {
				t.Fatalf("login attempt %d: got %d, want %d", i+1, w.Code, want)
			}
		}
	})

	t.Run("P2-3 omitting remark preserves existing remark on PUT & P2-4 enforces 500-rune limit", func(t *testing.T) {
		ts, adminClient, _ := setupTestServer(t)
		doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/login", map[string]string{"password": "admin123"})

		_, cRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/categories", map[string]any{"name": "备注保留组"})
		cID := int64(cRes["category"].(map[string]any)["id"].(float64))
		_, pRes := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{
			"category_id": cID,
			"name":        "1号",
			"remark":      "保留实名",
		})
		pID := int64(pRes["participant"].(map[string]any)["id"].(float64))

		// Update without remark key -> keeps "保留实名"
		resp, upRes := doJSON(t, adminClient, http.MethodPut, fmt.Sprintf("%s/api/admin/participants/%d", ts.URL, pID), map[string]any{
			"category_id": cID,
			"name":        "1号改名",
		})
		if resp.StatusCode != http.StatusOK || upRes["participant"].(map[string]any)["remark"] != "保留实名" {
			t.Fatalf("omitting remark must preserve existing remark, got %d %v", resp.StatusCode, upRes)
		}

		// Explicit empty remark clears it
		resp, upRes2 := doJSON(t, adminClient, http.MethodPut, fmt.Sprintf("%s/api/admin/participants/%d", ts.URL, pID), map[string]any{
			"category_id": cID,
			"name":        "1号改名",
			"remark":      "",
		})
		if resp.StatusCode != http.StatusOK || upRes2["participant"].(map[string]any)["remark"] != "" {
			t.Fatalf("explicit empty remark must clear remark, got %d %v", resp.StatusCode, upRes2)
		}

		tooLong := strings.Repeat("a", 501)
		resp, _ = doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/admin/participants", map[string]any{
			"category_id": cID,
			"name":        "超长",
			"remark":      tooLong,
		})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 on >500 rune remark, got %d", resp.StatusCode)
		}
	})
}
