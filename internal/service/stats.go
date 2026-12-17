package service

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/Redstonexs/xgzx-score/internal/domain"
	"github.com/Redstonexs/xgzx-score/internal/store"
)

type ScoreboardSummary struct {
	TotalJudges          int  `json:"total_judges"`
	ActiveJudges         int  `json:"active_judges"`
	TotalCategories      int  `json:"total_categories"`
	TotalParticipants    int  `json:"total_participants"`
	CompletedSubmissions int  `json:"completed_submissions"`
	ExpectedSubmissions  int  `json:"expected_submissions"`
	AllowScoring         bool `json:"allow_scoring"`
}

// ScoreboardJudge contains public-safe judge metadata for admin scoreboard and export views (never exposing Token).
type ScoreboardJudge struct {
	ID                   int64   `json:"id"`
	SortOrder            int     `json:"order"`
	Name                 string  `json:"name"`
	IsActive             bool    `json:"is_active"`
	AllowedCategoryIDs   []int64 `json:"allowed_category_ids"`
	AllCategoriesAllowed bool    `json:"all_categories_allowed"`
}

func (j ScoreboardJudge) CanAccessCategory(categoryID int64) bool {
	if j.AllCategoriesAllowed {
		return true
	}
	return slices.Contains(j.AllowedCategoryIDs, categoryID)
}

type ParticipantScoreStat struct {
	ParticipantID    int64                       `json:"participant_id"`
	ParticipantOrder int                         `json:"participant_order"`
	ParticipantName  string                      `json:"participant_name"`
	Unit             string                      `json:"unit"`
	Remark           string                      `json:"remark"`
	Rank             int                         `json:"rank"`
	RawScores        []domain.CentiScore         `json:"raw_scores"`
	JudgeScores      map[int64]domain.CentiScore `json:"judge_scores"`
	Total            domain.CentiScore           `json:"total"`
	Average          domain.CentiScore           `json:"average"`
	RawTotal         domain.CentiScore           `json:"raw_total"`
	RawAverage       domain.CentiScore           `json:"raw_average"`
	Count            int                         `json:"count"`
	EffectiveCount   int                         `json:"effective_count"`
	DroppedLows      []domain.CentiScore         `json:"dropped_lows"`
	DroppedHighs     []domain.CentiScore         `json:"dropped_highs"`
	RuleApplied      bool                        `json:"rule_applied"`
}

type ParticipantVoteStat struct {
	ParticipantID    int64   `json:"participant_id"`
	ParticipantOrder int     `json:"participant_order"`
	ParticipantName  string  `json:"participant_name"`
	Unit             string  `json:"unit"`
	Remark           string  `json:"remark"`
	Rank             int     `json:"rank"`
	VoteCount        int     `json:"vote_count"`
	VoteRate         string  `json:"vote_rate"`
	VoteRateNum      float64 `json:"vote_rate_num"`
	VotedJudgeIDs    []int64 `json:"voted_judge_ids"`
}

type JudgeProgress struct {
	JudgeID        int64  `json:"judge_id"`
	JudgeOrder     int    `json:"judge_order"`
	JudgeName      string `json:"judge_name"`
	JudgeActive    bool   `json:"judge_active"`
	Allowed        bool   `json:"allowed"`
	Submitted      bool   `json:"submitted"`
	HasRecords     bool   `json:"has_records"`
	CompletedCount int    `json:"completed_count"`
	TotalCount     int    `json:"total_count"`
	Percent        int    `json:"percent"`
}

type CategoryScoreboard struct {
	ID            int64                                `json:"id"`
	Name          string                               `json:"name"`
	Order         int                                  `json:"order"`
	Description   string                               `json:"description"`
	Mode          domain.ScoringMode                   `json:"mode"`
	EffectiveRule domain.EffectiveRule                 `json:"effective_rule"`
	RuleText      string                               `json:"rule_text"`
	Participants  []domain.Participant                 `json:"participants"`
	JudgeProgress []JudgeProgress                      `json:"judge_progress"`
	ScoreRankings []ParticipantScoreStat               `json:"score_rankings,omitempty"`
	VoteRankings  []ParticipantVoteStat                `json:"vote_rankings,omitempty"`
	ScoresByJudge map[int64]map[int64]domain.CentiScore `json:"scores_by_judge,omitempty"`
	VotesByJudge  map[int64][]int64                    `json:"votes_by_judge,omitempty"`
}

type ScoreboardSnapshot struct {
	Epoch      string               `json:"epoch"`
	Version    uint64               `json:"version"`
	Summary    ScoreboardSummary    `json:"summary"`
	Judges     []ScoreboardJudge    `json:"judges"`
	Categories []CategoryScoreboard `json:"categories"`
}

// ResolveEffectiveRule computes the active rule for a category by merging overrides onto global config.
func ResolveEffectiveRule(cfg domain.SiteConfig, cat domain.Category, participantCount int) domain.EffectiveRule {
	return domain.ResolveEffectiveRule(cfg, cat, participantCount)
}

func FormatRuleText(rule domain.EffectiveRule, participantCount int) string {
	if rule.Mode == domain.ScoringModeVote {
		return fmt.Sprintf("投票模式：从 %d 名选手中选择 %d 名", participantCount, rule.VoteSelectCount)
	}

	var typeText string
	switch rule.ScoreValueType {
	case domain.ScoreTypeDecimal:
		typeText = "仅小数（最多两位）"
	case domain.ScoreTypeIntegerDecimal:
		typeText = "整数或小数（最多两位）"
	default:
		typeText = "仅整数"
	}

	dupText := "不允许重复打分"
	if rule.AllowDuplicateScores {
		dupText = "允许重复打分"
	}

	extremeText := "统计时保留全部分数"
	totalDrop := rule.ExcludeLowestCount + rule.ExcludeHighestCount
	if rule.ExcludeExtremeScores && totalDrop > 0 {
		var parts []string
		if rule.ExcludeLowestCount > 0 {
			parts = append(parts, fmt.Sprintf("%d 个最低分", rule.ExcludeLowestCount))
		}
		if rule.ExcludeHighestCount > 0 {
			parts = append(parts, fmt.Sprintf("%d 个最高分", rule.ExcludeHighestCount))
		}
		extremeText = fmt.Sprintf("统计时去掉%s（评分数需大于 %d 时生效）", strings.Join(parts, "、"), totalDrop)
	}

	return fmt.Sprintf("合法打分：%s；%s；范围：%s–%s；%s", typeText, dupText, rule.ScoreMin.String(), rule.ScoreMax.String(), extremeText)
}

// ApplyExtremeRule sorts a copy of raw scores and drops low/high extremes when len(raw) > lowCount+highCount.
func ApplyExtremeRule(raw []domain.CentiScore, exclude bool, lowCount, highCount int) (effective, droppedLows, droppedHighs []domain.CentiScore) {
	low := max(0, lowCount)
	high := max(0, highCount)
	totalDrop := low + high
	if !exclude || totalDrop <= 0 || len(raw) <= totalDrop {
		cp := slices.Clone(raw)
		return cp, []domain.CentiScore{}, []domain.CentiScore{}
	}

	ordered := slices.Clone(raw)
	slices.Sort(ordered)
	highStart := len(ordered) - high
	return slices.Clone(ordered[low:highStart]), slices.Clone(ordered[:low]), slices.Clone(ordered[highStart:])
}

func CalculateParticipantStat(p domain.Participant, rawScores []domain.CentiScore, judgeScores map[int64]domain.CentiScore, rule domain.EffectiveRule) *ParticipantScoreStat {
	if len(rawScores) == 0 {
		return nil
	}

	effective, droppedLows, droppedHighs := ApplyExtremeRule(
		rawScores,
		rule.ExcludeExtremeScores,
		rule.ExcludeLowestCount,
		rule.ExcludeHighestCount,
	)

	var rawTotal, total domain.CentiScore
	for _, s := range rawScores {
		rawTotal += s
	}
	for _, s := range effective {
		total += s
	}

	rawAvg := domain.AverageCenti(rawTotal, len(rawScores))
	avg := domain.AverageCenti(total, len(effective))

	js := judgeScores
	if js == nil {
		js = map[int64]domain.CentiScore{}
	}

	return &ParticipantScoreStat{
		ParticipantID:    p.ID,
		ParticipantOrder: p.SortOrder,
		ParticipantName:  p.Name,
		Unit:             p.Unit,
		Remark:           p.Remark,
		RawScores:        slices.Clone(rawScores),
		JudgeScores:      js,
		Total:            total,
		Average:          avg,
		RawTotal:         rawTotal,
		RawAverage:       rawAvg,
		Count:            len(rawScores),
		EffectiveCount:   len(effective),
		DroppedLows:      droppedLows,
		DroppedHighs:     droppedHighs,
		RuleApplied:      len(droppedLows) > 0 || len(droppedHighs) > 0,
	}
}

// JudgeCanAccessCategory checks whether a judge is authorized for the given category ID.
func JudgeCanAccessCategory(j domain.Judge, categoryID int64) bool {
	return domain.JudgeCanAccessCategory(j, categoryID)
}

func BuildScoreboardSnapshot(ctx context.Context, st *store.Store) (*ScoreboardSnapshot, error) {
	data, err := st.LoadScoreboardData(ctx)
	if err != nil {
		return nil, err
	}
	cfg := data.Config
	categories := data.Categories
	participants := data.Participants
	allJudges := data.Judges
	allScores := data.Scores
	allVotes := data.Votes
	allSubmissions := data.Submissions

	activeJudges := make([]domain.Judge, 0, len(allJudges))
	publicJudges := make([]ScoreboardJudge, 0, len(allJudges))
	for _, j := range allJudges {
		if j.IsActive {
			activeJudges = append(activeJudges, j)
			publicJudges = append(publicJudges, ScoreboardJudge{
				ID:                   j.ID,
				SortOrder:            j.SortOrder,
				Name:                 j.Name,
				IsActive:             j.IsActive,
				AllowedCategoryIDs:   slices.Clone(j.AllowedCategoryIDs),
				AllCategoriesAllowed: j.AllCategoriesAllowed,
			})
		}
	}

	participantsByCat := make(map[int64][]domain.Participant)
	for _, p := range participants {
		participantsByCat[p.CategoryID] = append(participantsByCat[p.CategoryID], p)
	}
	catModeByID := make(map[int64]domain.ScoringMode, len(categories))
	for _, cat := range categories {
		catModeByID[cat.ID] = ResolveEffectiveRule(cfg, cat, len(participantsByCat[cat.ID])).Mode
	}

	type jcKey struct {
		judgeID    int64
		categoryID int64
	}
	type cpKey struct {
		categoryID    int64
		participantID int64
	}

	activeJudgeSet := make(map[int64]struct{}, len(activeJudges))
	for _, j := range activeJudges {
		activeJudgeSet[j.ID] = struct{}{}
	}

	allSubsByJudgeCat := make(map[jcKey]domain.Submission, len(allSubmissions))
	for _, sub := range allSubmissions {
		allSubsByJudgeCat[jcKey{judgeID: sub.JudgeID, categoryID: sub.CategoryID}] = sub
	}

	allScoresByJudgeCat := make(map[jcKey]map[int64]domain.CentiScore)
	scoresByCatParticipant := make(map[cpKey][]domain.CentiScore)
	judgeScoresByCatParticipant := make(map[cpKey]map[int64]domain.CentiScore)

	for _, sc := range allScores {
		jKey := jcKey{judgeID: sc.JudgeID, categoryID: sc.CategoryID}
		if allScoresByJudgeCat[jKey] == nil {
			allScoresByJudgeCat[jKey] = make(map[int64]domain.CentiScore)
		}
		allScoresByJudgeCat[jKey][sc.ParticipantID] = sc.Score

		sub, hasSub := allSubsByJudgeCat[jKey]
		if _, ok := activeJudgeSet[sc.JudgeID]; !ok || !hasSub || sub.Mode != domain.ScoringModeScore || catModeByID[sc.CategoryID] != domain.ScoringModeScore {
			continue
		}
		cKey := cpKey{categoryID: sc.CategoryID, participantID: sc.ParticipantID}
		scoresByCatParticipant[cKey] = append(scoresByCatParticipant[cKey], sc.Score)
		if judgeScoresByCatParticipant[cKey] == nil {
			judgeScoresByCatParticipant[cKey] = make(map[int64]domain.CentiScore)
		}
		judgeScoresByCatParticipant[cKey][sc.JudgeID] = sc.Score
	}

	allVotesByJudgeCat := make(map[jcKey][]int64)
	votesByCatParticipant := make(map[cpKey][]int64)
	for _, v := range allVotes {
		jKey := jcKey{judgeID: v.JudgeID, categoryID: v.CategoryID}
		allVotesByJudgeCat[jKey] = append(allVotesByJudgeCat[jKey], v.ParticipantID)

		sub, hasSub := allSubsByJudgeCat[jKey]
		if _, ok := activeJudgeSet[v.JudgeID]; !ok || !hasSub || sub.Mode != domain.ScoringModeVote || catModeByID[v.CategoryID] != domain.ScoringModeVote {
			continue
		}
		cKey := cpKey{categoryID: v.CategoryID, participantID: v.ParticipantID}
		votesByCatParticipant[cKey] = append(votesByCatParticipant[cKey], v.JudgeID)
	}

	snapshot := &ScoreboardSnapshot{
		Summary: ScoreboardSummary{
			TotalJudges:       len(allJudges),
			ActiveJudges:      len(activeJudges),
			TotalCategories:   len(categories),
			TotalParticipants: len(participants),
			AllowScoring:      cfg.AllowScoring,
		},
		Judges:     publicJudges,
		Categories: make([]CategoryScoreboard, 0, len(categories)),
	}

	for _, cat := range categories {
		catParticipants := participantsByCat[cat.ID]
		if catParticipants == nil {
			catParticipants = []domain.Participant{}
		}
		rule := ResolveEffectiveRule(cfg, cat, len(catParticipants))

		cs := CategoryScoreboard{
			ID:            cat.ID,
			Name:          cat.Name,
			Order:         cat.SortOrder,
			Description:   cat.Description,
			Mode:          rule.Mode,
			EffectiveRule: rule,
			RuleText:      FormatRuleText(rule, len(catParticipants)),
			Participants:  catParticipants,
			JudgeProgress: make([]JudgeProgress, 0, len(allJudges)),
		}

		if rule.Mode == domain.ScoringModeVote {
			cs.VotesByJudge = make(map[int64][]int64)
			totalVotesInCat := 0
			for _, p := range catParticipants {
				totalVotesInCat += len(votesByCatParticipant[cpKey{categoryID: cat.ID, participantID: p.ID}])
			}

			hasParticipants := len(catParticipants) > 0
			for _, j := range allJudges {
				key := jcKey{judgeID: j.ID, categoryID: cat.ID}
				jVotes := allVotesByJudgeCat[key]
				jScores := allScoresByJudgeCat[key]
				sub, hasSub := allSubsByJudgeCat[key]
				submitted := hasSub && sub.Mode == domain.ScoringModeVote
				hasRecords := hasSub || len(jVotes) > 0 || len(jScores) > 0

				if !j.IsActive {
					if hasRecords {
						cs.JudgeProgress = append(cs.JudgeProgress, JudgeProgress{
							JudgeID:        j.ID,
							JudgeOrder:     j.SortOrder,
							JudgeName:      j.Name,
							JudgeActive:    false,
							Allowed:        false,
							Submitted:      false,
							HasRecords:     true,
							CompletedCount: len(jVotes) + len(jScores),
							TotalCount:     max(1, rule.VoteSelectCount),
							Percent:        0,
						})
					}
					continue
				}

				allowed := domain.JudgeCanAccessCategory(j, cat.ID)
				if submitted && len(jVotes) > 0 {
					cs.VotesByJudge[j.ID] = jVotes
				}
				if (allowed && hasParticipants) || submitted {
					snapshot.Summary.ExpectedSubmissions++
					if submitted {
						snapshot.Summary.CompletedSubmissions++
					}
				}
				totalCount := 0
				if hasParticipants || submitted || hasRecords {
					totalCount = 1
				}
				pct := 0
				comp := 0
				if submitted {
					pct = 100
					comp = 1
				} else if len(jVotes) > 0 {
					totalCount = max(1, rule.VoteSelectCount)
					comp = len(jVotes)
					pct = min(99, (comp*100)/totalCount)
				}
				cs.JudgeProgress = append(cs.JudgeProgress, JudgeProgress{
					JudgeID:        j.ID,
					JudgeOrder:     j.SortOrder,
					JudgeName:      j.Name,
					JudgeActive:    true,
					Allowed:        allowed,
					Submitted:      submitted,
					HasRecords:     hasRecords,
					CompletedCount: comp,
					TotalCount:     totalCount,
					Percent:        pct,
				})
			}

			rankings := make([]ParticipantVoteStat, 0, len(catParticipants))
			for _, p := range catParticipants {
				voters := votesByCatParticipant[cpKey{categoryID: cat.ID, participantID: p.ID}]
				if voters == nil {
					voters = []int64{}
				}
				vc := len(voters)
				rate := 0.0
				if totalVotesInCat > 0 {
					rate = float64(vc) / float64(totalVotesInCat) * 100.0
				}
				rankings = append(rankings, ParticipantVoteStat{
					ParticipantID:    p.ID,
					ParticipantOrder: p.SortOrder,
					ParticipantName:  p.Name,
					Unit:             p.Unit,
					Remark:           p.Remark,
					VoteCount:        vc,
					VoteRate:         fmt.Sprintf("%.2f%%", rate),
					VoteRateNum:      rate,
					VotedJudgeIDs:    voters,
				})
			}
			sort.SliceStable(rankings, func(i, j int) bool {
				if rankings[i].VoteCount != rankings[j].VoteCount {
					return rankings[i].VoteCount > rankings[j].VoteCount
				}
				if rankings[i].ParticipantOrder != rankings[j].ParticipantOrder {
					return rankings[i].ParticipantOrder < rankings[j].ParticipantOrder
				}
				return rankings[i].ParticipantName < rankings[j].ParticipantName
			})
			for idx := range rankings {
				rankings[idx].Rank = idx + 1
			}
			cs.VoteRankings = rankings
		} else {
			cs.ScoresByJudge = make(map[int64]map[int64]domain.CentiScore)
			totalP := len(catParticipants)
			for _, j := range allJudges {
				key := jcKey{judgeID: j.ID, categoryID: cat.ID}
				jScores := allScoresByJudgeCat[key]
				jVotes := allVotesByJudgeCat[key]
				sub, hasSub := allSubsByJudgeCat[key]
				submitted := hasSub && sub.Mode == domain.ScoringModeScore
				hasRecords := hasSub || len(jScores) > 0 || len(jVotes) > 0

				comp := 0
				for _, p := range catParticipants {
					if _, ok := jScores[p.ID]; ok {
						comp++
					}
				}

				if !j.IsActive {
					if hasRecords {
						cs.JudgeProgress = append(cs.JudgeProgress, JudgeProgress{
							JudgeID:        j.ID,
							JudgeOrder:     j.SortOrder,
							JudgeName:      j.Name,
							JudgeActive:    false,
							Allowed:        false,
							Submitted:      false,
							HasRecords:     true,
							CompletedCount: comp,
							TotalCount:     totalP,
							Percent:        0,
						})
					}
					continue
				}

				allowed := domain.JudgeCanAccessCategory(j, cat.ID)
				if submitted && len(jScores) > 0 {
					cs.ScoresByJudge[j.ID] = jScores
				}
				if (allowed && totalP > 0) || submitted {
					snapshot.Summary.ExpectedSubmissions++
					if submitted {
						snapshot.Summary.CompletedSubmissions++
					}
				}
				pct := 0
				if totalP > 0 {
					pct = (comp * 100) / totalP
				}
				cs.JudgeProgress = append(cs.JudgeProgress, JudgeProgress{
					JudgeID:        j.ID,
					JudgeOrder:     j.SortOrder,
					JudgeName:      j.Name,
					JudgeActive:    true,
					Allowed:        allowed,
					Submitted:      submitted,
					HasRecords:     hasRecords,
					CompletedCount: comp,
					TotalCount:     totalP,
					Percent:        pct,
				})
			}

			rankings := make([]ParticipantScoreStat, 0, len(catParticipants))
			for _, p := range catParticipants {
				cKey := cpKey{categoryID: cat.ID, participantID: p.ID}
				stat := CalculateParticipantStat(
					p,
					scoresByCatParticipant[cKey],
					judgeScoresByCatParticipant[cKey],
					rule,
				)
				if stat != nil {
					rankings = append(rankings, *stat)
				}
			}
			sort.SliceStable(rankings, func(i, j int) bool {
				if rankings[i].Total != rankings[j].Total {
					return rankings[i].Total > rankings[j].Total
				}
				if rankings[i].Average != rankings[j].Average {
					return rankings[i].Average > rankings[j].Average
				}
				if rankings[i].ParticipantOrder != rankings[j].ParticipantOrder {
					return rankings[i].ParticipantOrder < rankings[j].ParticipantOrder
				}
				return rankings[i].ParticipantName < rankings[j].ParticipantName
			})
			for idx := range rankings {
				rankings[idx].Rank = idx + 1
			}
			cs.ScoreRankings = rankings
		}

		snapshot.Categories = append(snapshot.Categories, cs)
	}

	return snapshot, nil
}
