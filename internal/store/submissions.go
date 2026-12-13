package store

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/Redstonexs/xgzx-score/internal/domain"
)

type ScoreSubmitEntry struct {
	ParticipantID int64
	Score         *domain.CentiScore
}

// ScoreboardData holds a consistent point-in-time snapshot of all database tables needed for scoreboard computation.
type ScoreboardData struct {
	Config       domain.SiteConfig
	Categories   []domain.Category
	Participants []domain.Participant
	Judges       []domain.Judge
	Scores       []ScoreRecord
	Votes        []domain.Vote
	Submissions  []domain.Submission
}

// LoadScoreboardData loads all scoreboard inputs inside a single read transaction so submissions,
// scores, votes, judges, participants, and rules are mutually consistent.
func (s *Store) LoadScoreboardData(ctx context.Context) (ScoreboardData, error) {
	var data ScoreboardData
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return data, err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	if data.Config, err = s.getSiteConfigQ(ctx, tx); err != nil {
		return data, err
	}
	if data.Categories, err = s.listCategoriesQ(ctx, tx); err != nil {
		return data, err
	}
	if data.Participants, err = s.listParticipantsQ(ctx, tx, nil); err != nil {
		return data, err
	}
	if data.Judges, err = s.listJudgesQ(ctx, tx, false); err != nil {
		return data, err
	}
	if data.Scores, err = s.listAllScoresQ(ctx, tx); err != nil {
		return data, err
	}
	if data.Votes, err = s.listAllVotesQ(ctx, tx); err != nil {
		return data, err
	}
	if data.Submissions, err = s.listAllSubmissionsQ(ctx, tx); err != nil {
		return data, err
	}
	if err := tx.Commit(); err != nil {
		return data, err
	}
	return data, nil
}

// SubmitJudgeScoresTx validates scoring rules, channel status, permissions, and uniqueness
// inside a single transaction, then persists scores and locks the category's effective mode and score scale.
func (s *Store) SubmitJudgeScoresTx(
	ctx context.Context,
	token string,
	categoryID int64,
	entries []ScoreSubmitEntry,
	expectedVersion string,
) (string, domain.JudgeSubmissionState, error) {
	var catName string
	var state domain.JudgeSubmissionState

	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockSiteConfigShareTx(ctx, tx); err != nil {
			return err
		}
		if err := s.lockCategoriesUpdateTx(ctx, tx, categoryID); err != nil {
			return err
		}
		if err := s.lockJudgeByTokenShareTx(ctx, tx, token); err != nil {
			return err
		}

		cfg, err := s.getSiteConfigQ(ctx, tx)
		if err != nil {
			return err
		}
		if !cfg.AllowScoring {
			return reqErr(http.StatusForbidden, "评分通道已关闭，请联系管理员")
		}

		judge, err := s.getJudgeByTokenQ(ctx, tx, token)
		if errors.Is(err, ErrNotFound) {
			return reqErr(http.StatusNotFound, "无效的评委令牌")
		}
		if err != nil {
			return err
		}
		if !judge.IsActive {
			return reqErr(http.StatusForbidden, "您的评委账号已被禁用")
		}

		cat, err := s.getCategoryQ(ctx, tx, categoryID)
		if errors.Is(err, ErrNotFound) {
			return reqErr(http.StatusNotFound, "比赛类别不存在")
		}
		if err != nil {
			return err
		}
		catName = cat.Name

		if !domain.JudgeCanAccessCategory(judge, cat.ID) {
			return reqErr(http.StatusForbidden, "您没有权限提交「%s」的评分", cat.Name)
		}

		participants, err := s.listParticipantsQ(ctx, tx, &cat.ID)
		if err != nil {
			return err
		}
		rule := domain.ResolveEffectiveRule(cfg, cat, len(participants))
		if expectedVersion != "" && expectedVersion != domain.CategoryVersion(rule, participants) {
			return reqErrExtra(http.StatusConflict, map[string]any{
				"code": "RULE_OR_ROSTER_CHANGED",
			}, "评分规则或选手名单已更新，请重新核对后再提交")
		}
		if rule.Mode != domain.ScoringModeScore {
			return reqErr(http.StatusBadRequest, "该类别当前为投票模式，请使用投票提交")
		}
		if len(participants) == 0 {
			return reqErr(http.StatusBadRequest, "该类别暂无参赛选手")
		}
		if err := domain.ValidateScoreRuleFeasibility(rule, len(participants)); err != nil {
			return reqErr(http.StatusBadRequest, "当前类别评分规则不可满足：%s，请联系管理员调整", err.Error())
		}

		validPIDs := make(map[int64]struct{}, len(participants))
		for _, p := range participants {
			validPIDs[p.ID] = struct{}{}
		}

		seenPIDs := make(map[int64]struct{}, len(entries))
		seenValues := make(map[domain.CentiScore]struct{}, len(entries))
		items := make([]domain.Score, 0, len(entries))

		for _, entry := range entries {
			if _, ok := validPIDs[entry.ParticipantID]; !ok {
				return reqErr(http.StatusBadRequest, "选手 ID %d 不属于「%s」", entry.ParticipantID, cat.Name)
			}
			if _, dup := seenPIDs[entry.ParticipantID]; dup {
				return reqErr(http.StatusBadRequest, "同一选手不能重复提交分数")
			}
			seenPIDs[entry.ParticipantID] = struct{}{}

			if entry.Score == nil {
				return reqErr(http.StatusBadRequest, "缺少选手分数，请为每位选手填写有效分数")
			}
			val := *entry.Score

			switch rule.ScoreValueType {
			case domain.ScoreTypeInteger:
				if !val.IsIntegral() {
					return reqErr(http.StatusBadRequest, "当前规则仅允许输入整数分")
				}
			case domain.ScoreTypeDecimal:
				if val.IsIntegral() {
					return reqErr(http.StatusBadRequest, "当前规则要求输入小数分（不能为纯整数）")
				}
			}

			if val < rule.ScoreMin || val > rule.ScoreMax {
				return reqErr(http.StatusBadRequest, "分数必须在 %s 至 %s 之间", rule.ScoreMin.String(), rule.ScoreMax.String())
			}

			if !rule.AllowDuplicateScores {
				if _, dupVal := seenValues[val]; dupVal {
					return reqErr(http.StatusBadRequest, "当前规则不允许重复打分，重复分数：%s", val.String())
				}
				seenValues[val] = struct{}{}
			}

			items = append(items, domain.Score{
				JudgeID:       judge.ID,
				CategoryID:    cat.ID,
				ParticipantID: entry.ParticipantID,
				Score:         val,
			})
		}

		if len(items) != len(participants) {
			return reqErr(http.StatusBadRequest, "需要为该类别的全部 %d 名选手打分", len(participants))
		}

		if err := insertScoreSubmissionTx(ctx, tx, judge.ID, cat.ID, rule, items); err != nil {
			return err
		}

		state, err = s.getJudgeSubmittedStateQ(ctx, tx, judge.ID)
		return err
	})

	return catName, state, err
}

// SubmitJudgeVotesTx validates voting rules, channel status, permissions, and uniqueness
// inside a single transaction, then persists votes and locks the category's mode and vote quota.
func (s *Store) SubmitJudgeVotesTx(
	ctx context.Context,
	token string,
	categoryID int64,
	participantIDs []int64,
	expectedVersion string,
) (string, domain.JudgeSubmissionState, error) {
	var catName string
	var state domain.JudgeSubmissionState

	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockSiteConfigShareTx(ctx, tx); err != nil {
			return err
		}
		if err := s.lockCategoriesUpdateTx(ctx, tx, categoryID); err != nil {
			return err
		}
		if err := s.lockJudgeByTokenShareTx(ctx, tx, token); err != nil {
			return err
		}

		cfg, err := s.getSiteConfigQ(ctx, tx)
		if err != nil {
			return err
		}
		if !cfg.AllowScoring {
			return reqErr(http.StatusForbidden, "评分/投票通道已关闭，请联系管理员")
		}

		judge, err := s.getJudgeByTokenQ(ctx, tx, token)
		if errors.Is(err, ErrNotFound) {
			return reqErr(http.StatusNotFound, "无效的评委令牌")
		}
		if err != nil {
			return err
		}
		if !judge.IsActive {
			return reqErr(http.StatusForbidden, "您的评委账号已被禁用")
		}

		cat, err := s.getCategoryQ(ctx, tx, categoryID)
		if errors.Is(err, ErrNotFound) {
			return reqErr(http.StatusNotFound, "比赛类别不存在")
		}
		if err != nil {
			return err
		}
		catName = cat.Name

		if !domain.JudgeCanAccessCategory(judge, cat.ID) {
			return reqErr(http.StatusForbidden, "您没有权限提交「%s」的投票", cat.Name)
		}

		participants, err := s.listParticipantsQ(ctx, tx, &cat.ID)
		if err != nil {
			return err
		}
		rule := domain.ResolveEffectiveRule(cfg, cat, len(participants))
		if expectedVersion != "" && expectedVersion != domain.CategoryVersion(rule, participants) {
			return reqErrExtra(http.StatusConflict, map[string]any{
				"code": "RULE_OR_ROSTER_CHANGED",
			}, "投票规则或选手名单已更新，请重新核对后再提交")
		}
		if rule.Mode != domain.ScoringModeVote {
			return reqErr(http.StatusBadRequest, "该类别当前不是投票模式")
		}
		if len(participants) == 0 {
			return reqErr(http.StatusBadRequest, "该类别暂无参赛选手")
		}
		if rule.VoteSelectCount > len(participants) {
			return reqErr(http.StatusBadRequest, "当前投票规则要求选择 %d 名选手，但该类别仅有 %d 名选手，请联系管理员调整规则", rule.VoteSelectCount, len(participants))
		}
		if len(participantIDs) != rule.VoteSelectCount {
			return reqErr(http.StatusBadRequest, "请选择 %d 名选手", rule.VoteSelectCount)
		}

		validPIDs := make(map[int64]struct{}, len(participants))
		for _, p := range participants {
			validPIDs[p.ID] = struct{}{}
		}

		seen := make(map[int64]struct{}, len(participantIDs))
		for _, pid := range participantIDs {
			if _, ok := validPIDs[pid]; !ok {
				return reqErr(http.StatusBadRequest, "选手 ID %d 不属于「%s」", pid, cat.Name)
			}
			if _, dup := seen[pid]; dup {
				return reqErr(http.StatusBadRequest, "不能重复选择同一选手")
			}
			seen[pid] = struct{}{}
		}

		if err := insertVoteSubmissionTx(ctx, tx, judge.ID, cat.ID, rule.VoteSelectCount, participantIDs); err != nil {
			return err
		}

		state, err = s.getJudgeSubmittedStateQ(ctx, tx, judge.ID)
		return err
	})

	return catName, state, err
}

func insertScoreSubmissionTx(ctx context.Context, tx *sql.Tx, judgeID, categoryID int64, rule domain.EffectiveRule, items []domain.Score) error {
	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO submissions (judge_id, category_id, mode, vote_select_count, created_at)
		VALUES (?, ?, 'score', 0, ?)
	`, judgeID, categoryID, now); err != nil {
		if isUniqueConstraintErr(err) {
			return ErrAlreadySubmitted
		}
		return err
	}

	var existing int
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM scores WHERE judge_id = ? AND category_id = ?
	`, judgeID, categoryID).Scan(&existing); err != nil {
		return err
	}
	if existing > 0 {
		return ErrAlreadySubmitted
	}

	// Freeze effective mode and scoring scale when a category receives a score submission.
	if _, err := tx.ExecContext(ctx, `
		UPDATE categories
		SET scoring_mode = 'score',
		    score_min = ?,
		    score_max = ?,
		    score_value_type = ?,
		    allow_duplicate_scores = ?,
		    vote_select_count = NULL
		WHERE id = ?
		  AND (
		    scoring_mode = 'default'
		    OR score_min IS NULL
		    OR score_max IS NULL
		    OR score_value_type IS NULL
		    OR allow_duplicate_scores IS NULL
		  )
	`, int64(rule.ScoreMin), int64(rule.ScoreMax), string(rule.ScoreValueType), rule.AllowDuplicateScores, categoryID); err != nil {
		return err
	}

	for _, item := range items {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO scores (judge_id, category_id, participant_id, score, created_at)
			VALUES (?, ?, ?, ?, ?)
		`, judgeID, categoryID, item.ParticipantID, int64(item.Score), now); err != nil {
			if isUniqueConstraintErr(err) {
				return ErrAlreadySubmitted
			}
			return err
		}
	}
	return nil
}

func insertVoteSubmissionTx(ctx context.Context, tx *sql.Tx, judgeID, categoryID int64, voteSelectCount int, participantIDs []int64) error {
	now := time.Now().UTC()
	sel := max(1, voteSelectCount)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO submissions (judge_id, category_id, mode, vote_select_count, created_at)
		VALUES (?, ?, 'vote', ?, ?)
	`, judgeID, categoryID, sel, now); err != nil {
		if isUniqueConstraintErr(err) {
			return ErrAlreadySubmitted
		}
		return err
	}

	var existing int
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM votes WHERE judge_id = ? AND category_id = ?
	`, judgeID, categoryID).Scan(&existing); err != nil {
		return err
	}
	if existing > 0 {
		return ErrAlreadySubmitted
	}

	// Freeze effective mode and exact vote quota used for this submission (clearing stale score-mode fields).
	if _, err := tx.ExecContext(ctx, `
		UPDATE categories
		SET scoring_mode = 'vote',
		    vote_select_count = ?,
		    score_min = NULL,
		    score_max = NULL,
		    score_value_type = NULL,
		    allow_duplicate_scores = NULL
		WHERE id = ? AND (scoring_mode = 'default' OR vote_select_count IS NULL)
	`, sel, categoryID); err != nil {
		return err
	}

	for idx, pid := range participantIDs {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO votes (judge_id, category_id, participant_id, vote_order, created_at)
			VALUES (?, ?, ?, ?, ?)
		`, judgeID, categoryID, pid, idx, now); err != nil {
			if isUniqueConstraintErr(err) {
				return ErrAlreadySubmitted
			}
			return err
		}
	}
	return nil
}

func (s *Store) SaveJudgeScores(ctx context.Context, judgeID, categoryID int64, items []domain.Score) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockSiteConfigShareTx(ctx, tx); err != nil {
			return err
		}
		if err := s.lockCategoriesUpdateTx(ctx, tx, categoryID); err != nil {
			return err
		}
		rule := domain.EffectiveRule{
			Mode:                 domain.ScoringModeScore,
			ScoreMin:             0,
			ScoreMax:             10000,
			ScoreValueType:       domain.ScoreTypeIntegerDecimal,
			AllowDuplicateScores: true,
		}
		cfg, err := s.getSiteConfigQ(ctx, tx)
		if err == nil {
			if cat, cerr := s.getCategoryQ(ctx, tx, categoryID); cerr == nil {
				rule = domain.ResolveEffectiveRule(cfg, cat, cat.ParticipantCount)
			}
		}
		return insertScoreSubmissionTx(ctx, tx, judgeID, categoryID, rule, items)
	})
}

func (s *Store) SaveJudgeVotes(ctx context.Context, judgeID, categoryID int64, participantIDs []int64) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockSiteConfigShareTx(ctx, tx); err != nil {
			return err
		}
		if err := s.lockCategoriesUpdateTx(ctx, tx, categoryID); err != nil {
			return err
		}
		selectCount := len(participantIDs)
		cfg, err := s.getSiteConfigQ(ctx, tx)
		if err == nil {
			if cat, cerr := s.getCategoryQ(ctx, tx, categoryID); cerr == nil {
				selectCount = domain.ResolveEffectiveRule(cfg, cat, cat.ParticipantCount).VoteSelectCount
			}
		}
		return insertVoteSubmissionTx(ctx, tx, judgeID, categoryID, selectCount, participantIDs)
	})
}

func (s *Store) getJudgeSubmittedStateQ(ctx context.Context, q queryer, judgeID int64) (domain.JudgeSubmissionState, error) {
	state := domain.JudgeSubmissionState{
		SubmittedCategories: []int64{},
		SubmittedScores:     make(map[int64]map[int64]domain.CentiScore),
		SubmittedVotes:      make(map[int64][]int64),
	}

	catSet := make(map[int64]struct{})

	subRows, err := q.QueryContext(ctx, `SELECT category_id FROM submissions WHERE judge_id = ?`, judgeID)
	if err != nil {
		return state, err
	}
	for subRows.Next() {
		var cid int64
		if err := subRows.Scan(&cid); err != nil {
			subRows.Close()
			return state, err
		}
		catSet[cid] = struct{}{}
	}
	if err := subRows.Err(); err != nil {
		subRows.Close()
		return state, err
	}
	_ = subRows.Close()

	scoreRows, err := q.QueryContext(ctx, `
		SELECT sc.category_id, sc.participant_id, sc.score
		FROM scores sc
		JOIN participants p ON p.id = sc.participant_id
		JOIN categories c ON c.id = sc.category_id
		WHERE sc.judge_id = ?
		ORDER BY c.sort_order ASC, p.sort_order ASC, p.id ASC
	`, judgeID)
	if err != nil {
		return state, err
	}
	for scoreRows.Next() {
		var cid, pid int64
		var raw int64
		if err := scoreRows.Scan(&cid, &pid, &raw); err != nil {
			scoreRows.Close()
			return state, err
		}
		if state.SubmittedScores[cid] == nil {
			state.SubmittedScores[cid] = make(map[int64]domain.CentiScore)
		}
		state.SubmittedScores[cid][pid] = domain.CentiScore(raw)
	}
	if err := scoreRows.Err(); err != nil {
		scoreRows.Close()
		return state, err
	}
	_ = scoreRows.Close()

	voteRows, err := q.QueryContext(ctx, `
		SELECT v.category_id, v.participant_id
		FROM votes v
		JOIN categories c ON c.id = v.category_id
		JOIN participants p ON p.id = v.participant_id
		WHERE v.judge_id = ?
		ORDER BY c.sort_order ASC, v.vote_order ASC, p.sort_order ASC, p.id ASC
	`, judgeID)
	if err != nil {
		return state, err
	}
	for voteRows.Next() {
		var cid, pid int64
		if err := voteRows.Scan(&cid, &pid); err != nil {
			voteRows.Close()
			return state, err
		}
		state.SubmittedVotes[cid] = append(state.SubmittedVotes[cid], pid)
	}
	if err := voteRows.Err(); err != nil {
		voteRows.Close()
		return state, err
	}
	_ = voteRows.Close()

	for cid := range catSet {
		state.SubmittedCategories = append(state.SubmittedCategories, cid)
	}
	slices.Sort(state.SubmittedCategories)
	return state, nil
}

func (s *Store) GetJudgeSubmittedState(ctx context.Context, judgeID int64) (domain.JudgeSubmissionState, error) {
	return s.getJudgeSubmittedStateQ(ctx, s.db, judgeID)
}

type ScoreRecord struct {
	JudgeID       int64
	CategoryID    int64
	ParticipantID int64
	Score         domain.CentiScore
}

func (s *Store) listAllScoresQ(ctx context.Context, q queryer) ([]ScoreRecord, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT sc.judge_id, sc.category_id, sc.participant_id, sc.score
		FROM scores sc
		JOIN participants p ON p.id = sc.participant_id
		ORDER BY sc.judge_id ASC, sc.category_id ASC, p.sort_order ASC, p.id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ScoreRecord
	for rows.Next() {
		var r ScoreRecord
		var raw int64
		if err := rows.Scan(&r.JudgeID, &r.CategoryID, &r.ParticipantID, &raw); err != nil {
			return nil, err
		}
		r.Score = domain.CentiScore(raw)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) ListAllScores(ctx context.Context) ([]ScoreRecord, error) {
	return s.listAllScoresQ(ctx, s.db)
}

func (s *Store) listAllVotesQ(ctx context.Context, q queryer) ([]domain.Vote, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, judge_id, category_id, participant_id, vote_order, created_at
		FROM votes
		ORDER BY judge_id ASC, category_id ASC, vote_order ASC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.Vote
	for rows.Next() {
		var v domain.Vote
		if err := rows.Scan(&v.ID, &v.JudgeID, &v.CategoryID, &v.ParticipantID, &v.VoteOrder, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) ListAllVotes(ctx context.Context) ([]domain.Vote, error) {
	return s.listAllVotesQ(ctx, s.db)
}

func (s *Store) listAllSubmissionsQ(ctx context.Context, q queryer) ([]domain.Submission, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, judge_id, category_id, mode, vote_select_count, created_at
		FROM submissions
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.Submission
	for rows.Next() {
		var sub domain.Submission
		var mode string
		if err := rows.Scan(&sub.ID, &sub.JudgeID, &sub.CategoryID, &mode, &sub.VoteSelectCount, &sub.CreatedAt); err != nil {
			return nil, err
		}
		sub.Mode = domain.ScoringMode(mode)
		out = append(out, sub)
	}
	return out, rows.Err()
}

func (s *Store) ListAllSubmissions(ctx context.Context) ([]domain.Submission, error) {
	return s.listAllSubmissionsQ(ctx, s.db)
}

// DeleteJudgeCategorySubmission removes all scores, votes, and submission locks for a judge in a specific category.
func (s *Store) DeleteJudgeCategorySubmission(ctx context.Context, judgeID, categoryID int64) (int64, error) {
	var totalDeleted int64
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockCategoriesUpdateTx(ctx, tx, categoryID); err != nil {
			return err
		}
		res1, err := tx.ExecContext(ctx, `
			DELETE FROM scores
			WHERE judge_id = ? AND category_id = ?
		`, judgeID, categoryID)
		if err != nil {
			return err
		}
		n1, _ := res1.RowsAffected()

		res2, err := tx.ExecContext(ctx, `
			DELETE FROM votes
			WHERE judge_id = ? AND category_id = ?
		`, judgeID, categoryID)
		if err != nil {
			return err
		}
		n2, _ := res2.RowsAffected()

		res3, err := tx.ExecContext(ctx, `
			DELETE FROM submissions
			WHERE judge_id = ? AND category_id = ?
		`, judgeID, categoryID)
		if err != nil {
			return err
		}
		n3, _ := res3.RowsAffected()

		totalDeleted = n1 + n2
		if totalDeleted == 0 && n3 > 0 {
			totalDeleted = n3
		}
		return nil
	})
	return totalDeleted, err
}

func (s *Store) ClearAllSubmissions(ctx context.Context) (scoreCount int64, voteCount int64, err error) {
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockCategoriesUpdateTx(ctx, tx); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM scores`).Scan(&scoreCount); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM votes`).Scan(&voteCount); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM scores`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM votes`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM submissions`); err != nil {
			return err
		}
		return nil
	})
	return scoreCount, voteCount, err
}
