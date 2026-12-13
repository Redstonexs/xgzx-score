package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// CentiScore represents a fixed-point score in hundredths (e.g., 88.50 -> 8850).
type CentiScore int64

var ErrInvalidScore = errors.New("分数格式无效，最多支持两位小数")

// ParseScore parses a numeric string with at most 2 decimal places into CentiScore.
func ParseScore(raw string) (CentiScore, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, ErrInvalidScore
	}

	neg := false
	switch s[0] {
	case '-':
		neg = true
		s = s[1:]
	case '+':
		s = s[1:]
	}
	if s == "" {
		return 0, ErrInvalidScore
	}

	parts := strings.Split(s, ".")
	if len(parts) > 2 {
		return 0, ErrInvalidScore
	}

	intPartStr := parts[0]
	fracPartStr := ""
	if len(parts) == 2 {
		fracPartStr = parts[1]
		if fracPartStr == "" || len(fracPartStr) > 2 {
			return 0, ErrInvalidScore
		}
	}

	if intPartStr == "" {
		return 0, ErrInvalidScore
	}
	for i := 0; i < len(intPartStr); i++ {
		if intPartStr[i] < '0' || intPartStr[i] > '9' {
			return 0, ErrInvalidScore
		}
	}
	for i := 0; i < len(fracPartStr); i++ {
		if fracPartStr[i] < '0' || fracPartStr[i] > '9' {
			return 0, ErrInvalidScore
		}
	}

	intVal, err := strconv.ParseInt(intPartStr, 10, 64)
	if err != nil {
		return 0, ErrInvalidScore
	}

	var fracVal int64
	if len(fracPartStr) == 1 {
		fracVal = int64(fracPartStr[0]-'0') * 10
	} else if len(fracPartStr) == 2 {
		fracVal = int64(fracPartStr[0]-'0')*10 + int64(fracPartStr[1]-'0')
	}

	if intVal > (1<<62)/100 {
		return 0, ErrInvalidScore
	}

	total := intVal*100 + fracVal
	if neg {
		total = -total
	}
	return CentiScore(total), nil
}

// IsIntegral returns true when the score has zero fractional part.
func (c CentiScore) IsIntegral() bool {
	return c%100 == 0
}

// Float64 converts CentiScore to float64 (for Excel numeric cells).
func (c CentiScore) Float64() float64 {
	return float64(c) / 100.0
}

// String formats CentiScore cleanly without trailing zeroes (e.g. 88, 88.5, 88.25).
func (c CentiScore) String() string {
	v := int64(c)
	sign := ""
	if v < 0 {
		sign = "-"
		v = -v
	}
	whole := v / 100
	frac := v % 100
	if frac == 0 {
		return fmt.Sprintf("%s%d", sign, whole)
	}
	if frac%10 == 0 {
		return fmt.Sprintf("%s%d.%d", sign, whole, frac/10)
	}
	return fmt.Sprintf("%s%d.%02d", sign, whole, frac)
}

// AverageCenti computes sum/count rounded half-up to the nearest hundredth.
func AverageCenti(sum CentiScore, count int) CentiScore {
	if count <= 0 {
		return 0
	}
	c := int64(count)
	s := int64(sum)
	if s >= 0 {
		return CentiScore((s + c/2) / c)
	}
	return CentiScore(-((-s + c/2) / c))
}

// MarshalJSON encodes CentiScore as a JSON number with minimal decimals.
func (c CentiScore) MarshalJSON() ([]byte, error) {
	return []byte(c.String()), nil
}

// UnmarshalJSON parses either a JSON number or JSON string into CentiScore.
func (c *CentiScore) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ErrInvalidScore
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return ErrInvalidScore
		}
		parsed, err := ParseScore(s)
		if err != nil {
			return err
		}
		*c = parsed
		return nil
	}
	parsed, err := ParseScore(string(trimmed))
	if err != nil {
		return err
	}
	*c = parsed
	return nil
}
