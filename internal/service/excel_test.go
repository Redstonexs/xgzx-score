package service

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/Redstonexs/xgzx-score/internal/domain"
	"github.com/xuri/excelize/v2"
)

func TestExcelTemplateAndAliasImport(t *testing.T) {
	tpl, err := GenerateImportTemplate()
	if err != nil {
		t.Fatalf("GenerateImportTemplate failed: %v", err)
	}
	rows, err := ParseImportExcel(bytes.NewReader(tpl))
	if err != nil {
		t.Fatalf("ParseImportExcel(template) failed: %v", err)
	}
	if len(rows) != 3 || rows[0].CategoryName != "才艺组" || rows[0].Name != "张三" || rows[0].Unit != "音乐学院" {
		t.Fatalf("unexpected template rows: %+v", rows)
	}

	// Build custom workbook with alias headers ("组别", "姓名", "单位", "编号", "简介").
	f := excelize.NewFile()
	defer f.Close()
	sh := f.GetSheetName(0)
	_ = f.SetSheetRow(sh, "A1", &[]any{"组别", "姓名", "编号", "单位", "简介"})
	_ = f.SetSheetRow(sh, "A2", &[]any{"舞蹈组", "赵六", 5, "艺术学院", "现代舞"})
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}

	aliasRows, err := ParseImportExcel(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("ParseImportExcel(alias) failed: %v", err)
	}
	if len(aliasRows) != 1 || aliasRows[0].CategoryName != "舞蹈组" || aliasRows[0].SortOrder != 5 || aliasRows[0].Unit != "艺术学院" {
		t.Fatalf("unexpected alias rows: %+v", aliasRows)
	}
}

func TestExportScoreboardExcelNoUUIDLeakAndSafeSheetNames(t *testing.T) {
	st := openServiceTestStore(t)
	ctx := context.Background()

	catName := "组别:A/B*?[超长类别名称测试1234567890]"
	cat, _ := st.CreateCategory(ctx, domain.Category{Name: catName, SortOrder: 1})
	p1, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: "选手1", SortOrder: 1, Unit: "计算机学院"})
	judges, _ := st.BatchCreateJudges(ctx, []string{"张教授"}, 0, "")
	_ = st.SaveJudgeScores(ctx, judges[0].ID, cat.ID, []domain.Score{
		{JudgeID: judges[0].ID, ParticipantID: p1.ID, Score: 9250},
	})

	snap, err := BuildScoreboardSnapshot(ctx, st)
	if err != nil {
		t.Fatal(err)
	}

	xlsxBytes, err := ExportScoreboardExcel(snap, "测试活动", "all", false)
	if err != nil {
		t.Fatalf("ExportScoreboardExcel failed: %v", err)
	}

	wb, err := excelize.OpenReader(bytes.NewReader(xlsxBytes))
	if err != nil {
		t.Fatalf("open exported workbook failed: %v", err)
	}
	defer wb.Close()

	sheets := wb.GetSheetList()
	if len(sheets) < 3 {
		t.Fatalf("expected summary + rankings + details sheets, got %v", sheets)
	}

	// Verify judge token UUID never appears in details sheet.
	detailSheet := sheets[2]
	rows, err := wb.GetRows(detailSheet)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(rows[3], ",")
	if strings.Contains(joined, judges[0].Token) || !strings.Contains(joined, "张教授") {
		t.Fatalf("expected judge name and no UUID in details header, got: %s", joined)
	}
}

func TestExportExcelCaseInsensitiveSheetDedupAndRevokedJudgeConsistency(t *testing.T) {
	st := openServiceTestStore(t)
	ctx := context.Background()

	// P1-7: "A组" vs "a组" differ only by ASCII case.
	catUpper, err := st.CreateCategory(ctx, domain.Category{Name: "A组", SortOrder: 1})
	if err != nil {
		t.Fatal(err)
	}
	catLower, err := st.CreateCategory(ctx, domain.Category{Name: "a组", SortOrder: 2})
	if err != nil {
		t.Fatal(err)
	}
	catVote, err := st.CreateCategory(ctx, domain.Category{Name: "B组投票", SortOrder: 3, ScoringMode: domain.ScoringModeVote, VoteSelectCount: ptrInt(2)})
	if err != nil {
		t.Fatal(err)
	}

	p1, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: catUpper.ID, Name: "甲", SortOrder: 1})
	p2, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: catUpper.ID, Name: "乙", SortOrder: 2})
	p3, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: catLower.ID, Name: "丙", SortOrder: 1})
	pv1, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: catVote.ID, Name: "丁", SortOrder: 1})
	pv2, _ := st.CreateParticipant(ctx, domain.Participant{CategoryID: catVote.ID, Name: "戊", SortOrder: 2})

	judges, _ := st.BatchCreateJudges(ctx, []string{"张评委"}, 0, "")
	j := judges[0]
	if err := st.SaveJudgeScores(ctx, j.ID, catUpper.ID, []domain.Score{
		{JudgeID: j.ID, ParticipantID: p1.ID, Score: 9000},
		{JudgeID: j.ID, ParticipantID: p2.ID, Score: 8800},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveJudgeScores(ctx, j.ID, catLower.ID, []domain.Score{
		{JudgeID: j.ID, ParticipantID: p3.ID, Score: 9500},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveJudgeVotes(ctx, j.ID, catVote.ID, []int64{pv1.ID, pv2.ID}); err != nil {
		t.Fatal(err)
	}

	// P1-5: Revoke judge permission for catUpper and catVote after submission.
	if err := st.BatchUpdateJudgePermissions(ctx, []int64{j.ID}, []int64{catLower.ID}, false); err != nil {
		t.Fatal(err)
	}

	snap, err := BuildScoreboardSnapshot(ctx, st)
	if err != nil {
		t.Fatal(err)
	}

	// Rankings and details must both preserve submitted scores even after permission revocation.
	if len(snap.Categories[0].ScoreRankings) != 2 || snap.Categories[0].ScoresByJudge[j.ID][p2.ID] != 8800 {
		t.Fatalf("expected submitted scores preserved in snapshot after revocation: %+v", snap.Categories[0])
	}

	xlsxBytes, err := ExportScoreboardExcel(snap, "复核测试", "all", false)
	if err != nil {
		t.Fatalf("ExportScoreboardExcel failed: %v", err)
	}
	wb, err := excelize.OpenReader(bytes.NewReader(xlsxBytes))
	if err != nil {
		t.Fatal(err)
	}
	defer wb.Close()

	sheets := wb.GetSheetList()
	// Summary + 2*3 category sheets = 7 sheets (no silent sheet collision!).
	if len(sheets) != 7 {
		t.Fatalf("expected 7 distinct sheets for 3 categories (including case-variant names), got %d: %v", len(sheets), sheets)
	}

	// Sheet 1 is A组-排名 (should contain 甲 and 乙, NOT overwritten by 丙).
	rowsA, err := wb.GetRows(sheets[1])
	if err != nil {
		t.Fatal(err)
	}
	joinedA := ""
	for _, r := range rowsA {
		joinedA += strings.Join(r, ",") + "\n"
	}
	if !strings.Contains(joinedA, "甲") || !strings.Contains(joinedA, "乙") || strings.Contains(joinedA, "丙") {
		t.Fatalf("A组 sheet mixed or overwritten by a组: %s", joinedA)
	}

	// Sheet 2 is A组-明细 (should include revoked judge column + 88分).
	rowsDet, err := wb.GetRows(sheets[2])
	if err != nil {
		t.Fatal(err)
	}
	joinedDet := ""
	for _, r := range rowsDet {
		joinedDet += strings.Join(r, ",") + "\n"
	}
	if !strings.Contains(joinedDet, "张评委（已收回授权）") || !strings.Contains(joinedDet, "88") {
		t.Fatalf("expected revoked judge column & 88 in details sheet, got:\n%s", joinedDet)
	}
}

func TestExportExcelUnicodeCaseFoldingAndTruncatedTrailingQuotes(t *testing.T) {
	st := openServiceTestStore(t)
	ctx := context.Background()

	names := []string{
		"Σ组",
		"ς组",
		"S组",
		"ſ组",
		// Length > 31 runes with single quote right at boundary after trimming/truncation:
		"工作表超长名称测试刚好在第三十一位以前结束''''''多余文本",
	}
	for i, n := range names {
		cat, err := st.CreateCategory(ctx, domain.Category{Name: n, SortOrder: i + 1})
		if err != nil {
			t.Fatalf("create category %q failed: %v", n, err)
		}
		if _, err := st.CreateParticipant(ctx, domain.Participant{CategoryID: cat.ID, Name: n + "_选手", SortOrder: 1}); err != nil {
			t.Fatal(err)
		}
	}

	snap, err := BuildScoreboardSnapshot(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	xlsxBytes, err := ExportScoreboardExcel(snap, "Unicode测试", "rankings", false)
	if err != nil {
		t.Fatalf("ExportScoreboardExcel failed on Unicode case-fold / quotes: %v", err)
	}

	wb, err := excelize.OpenReader(bytes.NewReader(xlsxBytes))
	if err != nil {
		t.Fatal(err)
	}
	defer wb.Close()

	sheets := wb.GetSheetList()
	if len(sheets) != len(names) {
		t.Fatalf("expected %d distinct sheets, got %d: %v", len(names), len(sheets), sheets)
	}
	for _, s := range sheets {
		if strings.HasPrefix(s, "'") || strings.HasSuffix(s, "'") {
			t.Fatalf("sheet title %q must not begin or end with single quote", s)
		}
	}
}

func TestRemarkExcelTemplateImportAndScoreboardExport(t *testing.T) {
	tpl, err := GenerateImportTemplate()
	if err != nil {
		t.Fatalf("GenerateImportTemplate failed: %v", err)
	}
	rows, err := ParseImportExcel(bytes.NewReader(tpl))
	if err != nil {
		t.Fatalf("ParseImportExcel(template) failed: %v", err)
	}
	if len(rows) != 3 || rows[0].Description != "独唱" || rows[0].Remark != "实名备注示例" || rows[1].Remark != "实名备注示例2" || rows[2].Remark != "" {
		t.Fatalf("expected template round-trip of description & remark, got %+v", rows)
	}

	st := openServiceTestStore(t)
	ctx := context.Background()
	catScore, _ := st.CreateCategory(ctx, domain.Category{Name: "评分备注组", SortOrder: 1, ScoringMode: domain.ScoringModeScore})
	ps, _ := st.CreateParticipant(ctx, domain.Participant{
		CategoryID:  catScore.ID,
		Name:        "评分1号选手",
		SortOrder:   1,
		Unit:        "商学院",
		Description: "公开简介",
		Remark:      "保密实名甲",
	})
	catVote, _ := st.CreateCategory(ctx, domain.Category{Name: "投票备注组", SortOrder: 2, ScoringMode: domain.ScoringModeVote, VoteSelectCount: ptrInt(1)})
	pv, _ := st.CreateParticipant(ctx, domain.Participant{
		CategoryID:  catVote.ID,
		Name:        "投票1号选手",
		SortOrder:   1,
		Unit:        "文学院",
		Description: "演讲简介",
		Remark:      "保密实名乙",
	})

	judges, _ := st.BatchCreateJudges(ctx, []string{"评委一"}, 0, "")
	j := judges[0]
	_ = st.SaveJudgeScores(ctx, j.ID, catScore.ID, []domain.Score{{JudgeID: j.ID, ParticipantID: ps.ID, Score: 9500}})
	_ = st.SaveJudgeVotes(ctx, j.ID, catVote.ID, []int64{pv.ID})

	exportedParticipants, err := ExportParticipantsExcel([]domain.Participant{ps, pv})
	if err != nil {
		t.Fatal(err)
	}
	pRows, err := ParseImportExcel(bytes.NewReader(exportedParticipants))
	if err != nil || len(pRows) != 2 || pRows[0].Remark != "保密实名甲" || pRows[1].Remark != "保密实名乙" {
		t.Fatalf("ExportParticipantsExcel -> ParseImportExcel failed: err=%v rows=%+v", err, pRows)
	}

	snap, err := BuildScoreboardSnapshot(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	xlsxBytes, err := ExportScoreboardExcel(snap, "备注导出测试", "all", false)
	if err != nil {
		t.Fatal(err)
	}
	wb, err := excelize.OpenReader(bytes.NewReader(xlsxBytes))
	if err != nil {
		t.Fatal(err)
	}
	defer wb.Close()

	// Check Score Rankings, Score Details, Vote Rankings, Vote Details all include remarks.
	for _, sheet := range wb.GetSheetList()[1:] {
		sRows, err := wb.GetRows(sheet)
		if err != nil {
			t.Fatal(err)
		}
		var sb strings.Builder
		for _, r := range sRows {
			sb.WriteString(strings.Join(r, ","))
			sb.WriteByte('\n')
		}
		content := sb.String()
		if strings.HasPrefix(sheet, "评分备注组") && !strings.Contains(content, "保密实名甲") {
			t.Fatalf("expected sheet %q to contain 保密实名甲, got:\n%s", sheet, content)
		}
		if strings.HasPrefix(sheet, "投票备注组") && !strings.Contains(content, "保密实名乙") {
			t.Fatalf("expected sheet %q to contain 保密实名乙, got:\n%s", sheet, content)
		}
	}
}
