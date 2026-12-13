package service

import (
	"testing"
	"time"
)

func TestSessionIssueVerifyAndVersionInvalidation(t *testing.T) {
	mgr := NewSessionManager("super-secret-key-for-testing", time.Hour)

	tok, err := mgr.Issue(1)
	if err != nil {
		t.Fatalf("Issue failed: %v", err)
	}
	if err := mgr.Verify(tok, 1); err != nil {
		t.Fatalf("Verify v1 failed: %v", err)
	}
	if err := mgr.Verify(tok, 2); err == nil {
		t.Fatal("expected Verify v2 to fail when password version bumped")
	}
	if err := mgr.Verify(tok+"tamper", 1); err == nil {
		t.Fatal("expected tampered token to fail")
	}

	expiredMgr := NewSessionManager("super-secret-key-for-testing", -time.Second)
	expTok, err := expiredMgr.Issue(1)
	if err != nil {
		t.Fatalf("Issue expired failed: %v", err)
	}
	if err := mgr.Verify(expTok, 1); err == nil {
		t.Fatal("expected expired token to fail")
	}
}

func TestRateLimiter(t *testing.T) {
	rl := NewRateLimiter(2, time.Minute)
	if !rl.Allow("1.2.3.4") || !rl.Allow("1.2.3.4") {
		t.Fatal("first 2 calls should pass")
	}
	if rl.Allow("1.2.3.4") {
		t.Fatal("3rd call should be rate-limited")
	}
	if !rl.Allow("5.6.7.8") {
		t.Fatal("different IP should pass")
	}
}

func TestUserSessionIssueAndParse(t *testing.T) {
	mgr := NewSessionManager("super-secret-key-for-testing", time.Hour)

	tok, err := mgr.IssueUser(42, 3)
	if err != nil {
		t.Fatalf("IssueUser failed: %v", err)
	}
	uid, ver, err := mgr.ParseAndVerify(tok)
	if err != nil {
		t.Fatalf("ParseAndVerify failed: %v", err)
	}
	if uid != 42 || ver != 3 {
		t.Fatalf("expected uid=42 ver=3, got uid=%d ver=%d", uid, ver)
	}

	legacyTok, err := mgr.Issue(5)
	if err != nil {
		t.Fatalf("Issue failed: %v", err)
	}
	uid, ver, err = mgr.ParseAndVerify(legacyTok)
	if err != nil {
		t.Fatalf("ParseAndVerify legacy failed: %v", err)
	}
	if uid != 0 || ver != 5 {
		t.Fatalf("expected uid=0 ver=5 for legacy token, got uid=%d ver=%d", uid, ver)
	}
}
