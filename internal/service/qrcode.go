package service

import (
	"archive/zip"
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/Redstonexs/xgzx-score/internal/domain"
	qrcode "github.com/skip2/go-qrcode"
)

var invalidFilenameChars = regexp.MustCompile(`[\\/:*?"<>|\s]+`)

// RenderQRPNG encodes url as a PNG QR code image.
func RenderQRPNG(url string, size int) ([]byte, error) {
	if size <= 0 {
		size = 320
	}
	return qrcode.Encode(url, qrcode.Medium, size)
}

func sanitizeFilenameComponent(s string) string {
	cleaned := invalidFilenameChars.ReplaceAllString(strings.TrimSpace(s), "_")
	cleaned = strings.Trim(cleaned, "._")
	if cleaned == "" {
		return "judge"
	}
	return cleaned
}

// BuildJudgeQRCodesZip generates a ZIP archive containing PNG QR codes for all judges.
func BuildJudgeQRCodesZip(judges []domain.Judge, baseURL, siteName, pattern string) ([]byte, error) {
	if strings.TrimSpace(pattern) == "" {
		pattern = "{order}_{judge_name}"
	}
	baseURL = strings.TrimRight(baseURL, "/")

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	usedNames := make(map[string]struct{})

	for idx, j := range judges {
		replacer := strings.NewReplacer(
			"{index}", strconv.Itoa(idx+1),
			"{order}", strconv.Itoa(j.SortOrder),
			"{judge_id}", strconv.FormatInt(j.ID, 10),
			"{judge_name}", j.Name,
			"{judge_display_name}", j.Name,
			"{site_name}", siteName,
		)
		baseName := sanitizeFilenameComponent(replacer.Replace(pattern))
		filename := baseName + ".png"
		dup := 2
		for {
			if _, exists := usedNames[filename]; !exists {
				usedNames[filename] = struct{}{}
				break
			}
			filename = fmt.Sprintf("%s_%d.png", baseName, dup)
			dup++
		}

		scoringURL := fmt.Sprintf("%s/judge/%s", baseURL, j.Token)
		pngBytes, err := RenderQRPNG(scoringURL, 320)
		if err != nil {
			_ = zw.Close()
			return nil, err
		}

		entry, err := zw.Create(filename)
		if err != nil {
			_ = zw.Close()
			return nil, err
		}
		if _, err := entry.Write(pngBytes); err != nil {
			_ = zw.Close()
			return nil, err
		}
	}

	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
