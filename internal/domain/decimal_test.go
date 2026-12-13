package domain

import (
	"encoding/json"
	"testing"
)

func TestParseScore(t *testing.T) {
	cases := []struct {
		input   string
		want    CentiScore
		wantErr bool
	}{
		{"88", 8800, false},
		{"88.5", 8850, false},
		{"88.05", 8805, false},
		{"0", 0, false},
		{"0.00", 0, false},
		{"-12.34", -1234, false},
		{" 95.50 ", 9550, false},
		{"", 0, true},
		{"88.", 0, true},
		{".5", 0, true},
		{"88.123", 0, true},
		{"abc", 0, true},
	}

	for _, tc := range cases {
		got, err := ParseScore(tc.input)
		if (err != nil) != tc.wantErr {
			t.Fatalf("ParseScore(%q) err=%v wantErr=%v", tc.input, err, tc.wantErr)
		}
		if !tc.wantErr && got != tc.want {
			t.Fatalf("ParseScore(%q) = %d, want %d", tc.input, got, tc.want)
		}
	}
}

func TestCentiScoreFormattingAndAverage(t *testing.T) {
	if got := CentiScore(8800).String(); got != "88" {
		t.Fatalf("expected 88, got %s", got)
	}
	if got := CentiScore(8850).String(); got != "88.5" {
		t.Fatalf("expected 88.5, got %s", got)
	}
	if got := CentiScore(8805).String(); got != "88.05" {
		t.Fatalf("expected 88.05, got %s", got)
	}
	if got := CentiScore(-50).String(); got != "-0.5" {
		t.Fatalf("expected -0.5, got %s", got)
	}

	// 1000 / 3 = 333.33... -> 333
	if avg := AverageCenti(1000, 3); avg != 333 {
		t.Fatalf("expected 333, got %d", avg)
	}
	// 5 / 2 = 2.5 -> 3 (ROUND_HALF_UP)
	if avg := AverageCenti(5, 2); avg != 3 {
		t.Fatalf("expected 3, got %d", avg)
	}
	// -5 / 2 = -2.5 -> -3 (ROUND_HALF_UP away from zero)
	if avg := AverageCenti(-5, 2); avg != -3 {
		t.Fatalf("expected -3, got %d", avg)
	}
}

func TestCentiScoreJSON(t *testing.T) {
	type payload struct {
		A CentiScore  `json:"a"`
		B *CentiScore `json:"b"`
	}
	var p payload
	if err := json.Unmarshal([]byte(`{"a": 92.5, "b": "88.25"}`), &p); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if p.A != 9250 || p.B == nil || *p.B != 8825 {
		t.Fatalf("unexpected parsed values: %+v", p)
	}
	out, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	if string(out) != `{"a":92.5,"b":88.25}` {
		t.Fatalf("unexpected json: %s", string(out))
	}
}
