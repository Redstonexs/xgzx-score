package service

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Redstonexs/xgzx-score/internal/domain"
	"github.com/xuri/excelize/v2"
)

// SanitizeSheetTitle cleans characters forbidden by Excel and truncates to 31 runes,
// re-trimming edge quotes/whitespace after truncation and deduplicating using Excel-matching Unicode case folding.
func SanitizeSheetTitle(raw string, used map[string]struct{}) string {
	replacer := strings.NewReplacer(
		"\\", "_",
		"/", "_",
		"?", "_",
		"*", "_",
		"[", "(",
		"]", ")",
		":", "_",
	)
	cleaned := replacer.Replace(raw)

	trimSheetEdges := func(s string) string {
		for {
			next := strings.Trim(strings.TrimSpace(s), "'")
			if next == s {
				return next
			}
			s = next
		}
	}

	cleanTruncate := func(s string, maxRunes int) string {
		cur := trimSheetEdges(s)
		if utf8.RuneCountInString(cur) > maxRunes {
			runes := []rune(cur)
			cur = trimSheetEdges(string(runes[:maxRunes]))
		}
		if cur == "" {
			return "Sheet"
		}
		return cur
	}

	isUsedCaseFold := func(candidate string) bool {
		for existing := range used {
			if strings.EqualFold(existing, candidate) {
				return true
			}
		}
		return false
	}

	candidate := cleanTruncate(cleaned, 31)
	if !isUsedCaseFold(candidate) {
		used[candidate] = struct{}{}
		return candidate
	}

	for i := 2; ; i++ {
		suffix := fmt.Sprintf("_%d", i)
		baseMax := 31 - utf8.RuneCountInString(suffix)
		base := trimSheetEdges(cleaned)
		if utf8.RuneCountInString(base) > baseMax {
			runes := []rune(base)
			base = trimSheetEdges(string(runes[:baseMax]))
		}
		if base == "" {
			base = "Sheet"
		}
		candidate = base + suffix
		if !isUsedCaseFold(candidate) {
			used[candidate] = struct{}{}
			return candidate
		}
	}
}

func GenerateImportTemplate() ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()

	const sheet = "选手数据"
	defaultSheet := f.GetSheetName(0)
	if err := f.SetSheetName(defaultSheet, sheet); err != nil {
		return nil, err
	}

	rows := [][]any{
		{"类别", "选手", "序号", "单位/学院", "简介", "后台备注"},
		{"才艺组", "张三", 1, "音乐学院", "独唱", "实名备注示例"},
		{"才艺组", "李四", 2, "舞蹈学院", "民族舞", "实名备注示例2"},
		{"演讲组", "王五", 1, "文学院", "", ""},
	}
	for i, row := range rows {
		cell, err := excelize.CoordinatesToCellName(1, i+1)
		if err != nil {
			return nil, err
		}
		if err := f.SetSheetRow(sheet, cell, &row); err != nil {
			return nil, err
		}
	}
	if err := f.SetColWidth(sheet, "A", "F", 16); err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func ExportParticipantsExcel(participants []domain.Participant) ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()

	const sheet = "选手数据"
	defaultSheet := f.GetSheetName(0)
	if err := f.SetSheetName(defaultSheet, sheet); err != nil {
		return nil, err
	}

	headers := []any{"类别", "选手", "序号", "单位/学院", "简介", "后台备注"}
	if err := f.SetSheetRow(sheet, "A1", &headers); err != nil {
		return nil, err
	}

	for i, p := range participants {
		row := []any{p.CategoryName, p.Name, p.SortOrder, p.Unit, p.Description, p.Remark}
		cell, err := excelize.CoordinatesToCellName(1, i+2)
		if err != nil {
			return nil, err
		}
		if err := f.SetSheetRow(sheet, cell, &row); err != nil {
			return nil, err
		}
	}
	if err := f.SetColWidth(sheet, "A", "F", 16); err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func normalizeHeaderToken(s string) string {
	replacer := strings.NewReplacer(" ", "", "\t", "", "\n", "", "_", "", "-", "", "/", "")
	return strings.ToLower(replacer.Replace(strings.TrimSpace(s)))
}

func matchHeaderCol(headers []string, aliases []string) int {
	aliasSet := make(map[string]struct{}, len(aliases))
	for _, a := range aliases {
		aliasSet[normalizeHeaderToken(a)] = struct{}{}
	}
	for idx, h := range headers {
		if _, ok := aliasSet[normalizeHeaderToken(h)]; ok {
			return idx
		}
	}
	return -1
}

// ParseImportExcel parses an uploaded xlsx stream using smart Chinese/English header aliases.
func ParseImportExcel(r io.Reader) ([]domain.ImportParticipantRow, error) {
	f, err := excelize.OpenReader(r)
	if err != nil {
		return nil, fmt.Errorf("无法读取 Excel 文件: %w", err)
	}
	defer f.Close()

	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return nil, errors.New("Excel 文件不包含任何工作表")
	}

	targetSheet := sheets[0]
	for _, s := range sheets {
		if strings.TrimSpace(s) == "选手数据" {
			targetSheet = s
			break
		}
	}

	rows, err := f.GetRows(targetSheet)
	if err != nil {
		return nil, err
	}
	if len(rows) < 2 {
		return nil, errors.New("Excel 工作表缺少数据行")
	}

	headers := rows[0]
	catIdx := matchHeaderCol(headers, []string{"类别", "组别", "项目", "分组", "category", "group"})
	nameIdx := matchHeaderCol(headers, []string{"选手", "姓名", "选手姓名", "名称", "参赛者", "name", "participant"})
	orderIdx := matchHeaderCol(headers, []string{"序号", "编号", "排序", "出场顺序", "order", "no", "index"})
	unitIdx := matchHeaderCol(headers, []string{"单位/学院", "学院", "单位", "班级", "院系", "部门", "学校", "college", "unit", "department"})
	descIdx := matchHeaderCol(headers, []string{"简介", "选手简介", "描述", "说明", "作品", "节目", "description"})
	remarkIdx := matchHeaderCol(headers, []string{"后台备注", "内部备注", "备注", "remark", "note", "admin_remark"})

	if catIdx < 0 || nameIdx < 0 {
		return nil, errors.New("Excel 缺少必要列：请确保包含「类别」和「选手」列")
	}

	cellVal := func(row []string, idx int) string {
		if idx < 0 || idx >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[idx])
	}

	seqByCat := make(map[string]int)
	var out []domain.ImportParticipantRow
	for _, row := range rows[1:] {
		catName := cellVal(row, catIdx)
		pName := cellVal(row, nameIdx)
		if catName == "" || pName == "" {
			continue
		}
		seqByCat[catName]++
		order := seqByCat[catName]
		if rawOrd := cellVal(row, orderIdx); rawOrd != "" {
			if parsed, err := strconv.Atoi(rawOrd); err == nil && parsed > 0 {
				order = parsed
			}
		}
		out = append(out, domain.ImportParticipantRow{
			CategoryName: catName,
			Name:         pName,
			SortOrder:    order,
			Unit:         cellVal(row, unitIdx),
			Description:  cellVal(row, descIdx),
			Remark:       cellVal(row, remarkIdx),
		})
	}
	return out, nil
}

// ExportScoreboardExcel renders scoreboard rankings and/or judge-level details into an .xlsx workbook.
func ExportScoreboardExcel(snapshot *ScoreboardSnapshot, siteName, scope string, anonymousJudges bool) ([]byte, error) {
	if scope != "rankings" && scope != "details" {
		scope = "all"
	}

	f := excelize.NewFile()
	defer f.Close()

	usedTitlesLower := make(map[string]struct{})
	defaultSheet := f.GetSheetName(0)
	firstSheetUsed := false

	createSheet := func(desired string) (string, error) {
		title := SanitizeSheetTitle(desired, usedTitlesLower)
		if !firstSheetUsed {
			if err := f.SetSheetName(defaultSheet, title); err != nil {
				return "", err
			}
			firstSheetUsed = true
			return title, nil
		}
		if idx, err := f.GetSheetIndex(title); err == nil && idx >= 0 {
			return "", fmt.Errorf("excel sheet name collision: %s", title)
		}
		if _, err := f.NewSheet(title); err != nil {
			return "", err
		}
		return title, nil
	}

	if len(snapshot.Categories) == 0 {
		ws, err := createSheet("无数据")
		if err != nil {
			return nil, err
		}
		if err := f.SetCellValue(ws, "A1", "暂无评分数据"); err != nil {
			return nil, err
		}
		var buf bytes.Buffer
		if err := f.Write(&buf); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}

	if scope == "all" {
		ws, err := createSheet("汇总概览")
		if err != nil {
			return nil, err
		}
		summaryRows := [][]any{
			{"活动标题", siteName},
			{"比赛项目数", snapshot.Summary.TotalCategories},
			{"参赛选手数", snapshot.Summary.TotalParticipants},
			{"启用评委数", snapshot.Summary.ActiveJudges},
			{"已完成提交", fmt.Sprintf("%d / %d", snapshot.Summary.CompletedSubmissions, snapshot.Summary.ExpectedSubmissions)},
		}
		for i, r := range summaryRows {
			cell, err := excelize.CoordinatesToCellName(1, i+1)
			if err != nil {
				return nil, err
			}
			if err := f.SetSheetRow(ws, cell, &r); err != nil {
				return nil, err
			}
		}
		if err := f.SetColWidth(ws, "A", "B", 22); err != nil {
			return nil, err
		}
	}

	judgeLabel := func(j ScoreboardJudge, catID int64, idx int) string {
		if anonymousJudges {
			return fmt.Sprintf("评委%d", idx+1)
		}
		if !j.CanAccessCategory(catID) {
			return fmt.Sprintf("%s（已收回授权）", j.Name)
		}
		return j.Name
	}

	for _, cat := range snapshot.Categories {
		if scope == "all" || scope == "rankings" {
			title := cat.Name
			if scope == "all" {
				title = cat.Name + "-排名"
			}
			ws, err := createSheet(title)
			if err != nil {
				return nil, err
			}
			if err := f.SetSheetRow(ws, "A1", &[]any{"活动标题", siteName}); err != nil {
				return nil, err
			}
			if err := f.SetSheetRow(ws, "A2", &[]any{"统计规则", cat.RuleText}); err != nil {
				return nil, err
			}

			if cat.Mode == domain.ScoringModeVote {
				if err := f.SetSheetRow(ws, "A4", &[]any{"排名", "选手序号", "选手", "后台备注", "单位/学院", "票数", "得票率"}); err != nil {
					return nil, err
				}
				for i, st := range cat.VoteRankings {
					row := []any{st.Rank, st.ParticipantOrder, st.ParticipantName, st.Remark, st.Unit, st.VoteCount, st.VoteRate}
					cell, err := excelize.CoordinatesToCellName(1, i+5)
					if err != nil {
						return nil, err
					}
					if err := f.SetSheetRow(ws, cell, &row); err != nil {
						return nil, err
					}
				}
				if err := f.SetColWidth(ws, "A", "G", 15); err != nil {
					return nil, err
				}
			} else {
				if err := f.SetSheetRow(ws, "A4", &[]any{
					"排名", "选手序号", "选手", "后台备注", "单位/学院",
					"统计总分", "统计平均分", "原始总分", "原始平均分",
					"评委数", "统计计分数", "去掉最低分", "去掉最高分", "是否去掉极值",
				}); err != nil {
					return nil, err
				}
				for i, st := range cat.ScoreRankings {
					applied := "否"
					if st.RuleApplied {
						applied = "是"
					}
					row := []any{
						st.Rank,
						st.ParticipantOrder,
						st.ParticipantName,
						st.Remark,
						st.Unit,
						st.Total.Float64(),
						st.Average.Float64(),
						st.RawTotal.Float64(),
						st.RawAverage.Float64(),
						st.Count,
						st.EffectiveCount,
						formatCentiList(st.DroppedLows),
						formatCentiList(st.DroppedHighs),
						applied,
					}
					cell, err := excelize.CoordinatesToCellName(1, i+5)
					if err != nil {
						return nil, err
					}
					if err := f.SetSheetRow(ws, cell, &row); err != nil {
						return nil, err
					}
				}
				if err := f.SetColWidth(ws, "A", "N", 14); err != nil {
					return nil, err
				}
			}
		}

		if scope == "all" || scope == "details" {
			title := cat.Name
			if scope == "all" {
				title = cat.Name + "-明细"
			}
			ws, err := createSheet(title)
			if err != nil {
				return nil, err
			}
			if err := f.SetSheetRow(ws, "A1", &[]any{"活动标题", siteName}); err != nil {
				return nil, err
			}
			if err := f.SetSheetRow(ws, "A2", &[]any{"统计规则", cat.RuleText}); err != nil {
				return nil, err
			}

			// Include both currently authorized judges AND any judge with historical submissions
			// in this category so Excel details always reconcile with scoreboard rankings.
			includedJudges := make([]ScoreboardJudge, 0, len(snapshot.Judges))
			for _, j := range snapshot.Judges {
				hasScores := len(cat.ScoresByJudge[j.ID]) > 0
				hasVotes := len(cat.VotesByJudge[j.ID]) > 0
				if j.CanAccessCategory(cat.ID) || hasScores || hasVotes {
					includedJudges = append(includedJudges, j)
				}
			}

			if cat.Mode == domain.ScoringModeVote {
				selectCount := max(1, cat.EffectiveRule.VoteSelectCount)
				for _, pids := range cat.VotesByJudge {
					if len(pids) > selectCount {
						selectCount = len(pids)
					}
				}

				headers := []any{"评委"}
				for i := 1; i <= selectCount; i++ {
					headers = append(headers, fmt.Sprintf("第%d选择", i))
				}
				if err := f.SetSheetRow(ws, "A4", &headers); err != nil {
					return nil, err
				}

				nameByPID := make(map[int64]string, len(cat.Participants))
				for _, p := range cat.Participants {
					if p.Remark != "" {
						nameByPID[p.ID] = fmt.Sprintf("%s（%s）", p.Name, p.Remark)
					} else {
						nameByPID[p.ID] = p.Name
					}
				}

				for jIdx, j := range includedJudges {
					row := []any{judgeLabel(j, cat.ID, jIdx)}
					pids := cat.VotesByJudge[j.ID]
					for i := 0; i < selectCount; i++ {
						if i < len(pids) {
							row = append(row, nameByPID[pids[i]])
						} else {
							row = append(row, "")
						}
					}
					cell, err := excelize.CoordinatesToCellName(1, jIdx+5)
					if err != nil {
						return nil, err
					}
					if err := f.SetSheetRow(ws, cell, &row); err != nil {
						return nil, err
					}
				}
				lastCol, err := excelize.ColumnNumberToName(selectCount + 1)
				if err != nil {
					return nil, err
				}
				if err := f.SetColWidth(ws, "A", lastCol, 16); err != nil {
					return nil, err
				}
			} else {
				headers := []any{"选手序号", "选手", "后台备注", "单位/学院"}
				for jIdx, j := range includedJudges {
					headers = append(headers, judgeLabel(j, cat.ID, jIdx))
				}
				if err := f.SetSheetRow(ws, "A4", &headers); err != nil {
					return nil, err
				}

				for pIdx, p := range cat.Participants {
					row := []any{p.SortOrder, p.Name, p.Remark, p.Unit}
					for _, j := range includedJudges {
						if jScores, ok := cat.ScoresByJudge[j.ID]; ok {
							if val, ok2 := jScores[p.ID]; ok2 {
								row = append(row, val.Float64())
								continue
							}
						}
						row = append(row, "")
					}
					cell, err := excelize.CoordinatesToCellName(1, pIdx+5)
					if err != nil {
						return nil, err
					}
					if err := f.SetSheetRow(ws, cell, &row); err != nil {
						return nil, err
					}
				}
				lastCol, err := excelize.ColumnNumberToName(max(4, 4+len(includedJudges)))
				if err != nil {
					return nil, err
				}
				if err := f.SetColWidth(ws, "A", lastCol, 14); err != nil {
					return nil, err
				}
			}
		}
	}

	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func formatCentiList(vals []domain.CentiScore) string {
	if len(vals) == 0 {
		return ""
	}
	parts := make([]string, len(vals))
	for i, v := range vals {
		parts[i] = v.String()
	}
	return strings.Join(parts, "、")
}
