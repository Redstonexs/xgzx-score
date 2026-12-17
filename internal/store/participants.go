package store

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/Redstonexs/xgzx-score/internal/domain"
)

const maxParticipantRemarkRunes = 500

func validateParticipantRemark(remark string) error {
	if utf8.RuneCountInString(remark) > maxParticipantRemarkRunes {
		return reqErr(http.StatusBadRequest, "后台备注不能超过 %d 个字符", maxParticipantRemarkRunes)
	}
	return nil
}

func (s *Store) listParticipantsQ(ctx context.Context, q queryer, categoryID *int64) ([]domain.Participant, error) {
	query := `
		SELECT p.id, p.category_id, c.name, p.name, p.sort_order, p.unit, p.description, p.remark
		FROM participants p
		JOIN categories c ON c.id = p.category_id
	`
	var args []any
	if categoryID != nil && *categoryID > 0 {
		query += ` WHERE p.category_id = ?`
		args = append(args, *categoryID)
	}
	query += ` ORDER BY c.sort_order ASC, p.sort_order ASC, p.id ASC`

	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []domain.Participant
	for rows.Next() {
		var p domain.Participant
		if err := rows.Scan(&p.ID, &p.CategoryID, &p.CategoryName, &p.Name, &p.SortOrder, &p.Unit, &p.Description, &p.Remark); err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}

func (s *Store) ListParticipants(ctx context.Context, categoryID *int64) ([]domain.Participant, error) {
	return s.listParticipantsQ(ctx, s.db, categoryID)
}

func (s *Store) getParticipantQ(ctx context.Context, q queryer, id int64) (domain.Participant, error) {
	var p domain.Participant
	err := q.QueryRowContext(ctx, `
		SELECT p.id, p.category_id, c.name, p.name, p.sort_order, p.unit, p.description, p.remark
		FROM participants p
		JOIN categories c ON c.id = p.category_id
		WHERE p.id = ?
	`, id).Scan(&p.ID, &p.CategoryID, &p.CategoryName, &p.Name, &p.SortOrder, &p.Unit, &p.Description, &p.Remark)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

func (s *Store) GetParticipant(ctx context.Context, id int64) (domain.Participant, error) {
	return s.getParticipantQ(ctx, s.db, id)
}

func (s *Store) insertParticipantQ(ctx context.Context, q queryer, p domain.Participant) (domain.Participant, error) {
	if err := validateParticipantRemark(p.Remark); err != nil {
		return domain.Participant{}, err
	}
	if p.SortOrder <= 0 {
		var maxOrder sql.NullInt64
		if err := q.QueryRowContext(ctx, `SELECT MAX(sort_order) FROM participants WHERE category_id = ?`, p.CategoryID).Scan(&maxOrder); err != nil {
			return p, err
		}
		if maxOrder.Valid {
			p.SortOrder = int(maxOrder.Int64) + 1
		} else {
			p.SortOrder = 1
		}
	}

	res, err := q.ExecContext(ctx, `
		INSERT INTO participants (category_id, name, sort_order, unit, description, remark)
		VALUES (?, ?, ?, ?, ?, ?)
	`, p.CategoryID, p.Name, p.SortOrder, p.Unit, p.Description, p.Remark)
	if err != nil {
		return p, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return p, err
	}
	return s.getParticipantQ(ctx, q, id)
}

func (s *Store) CreateParticipant(ctx context.Context, p domain.Participant) (domain.Participant, error) {
	return s.insertParticipantQ(ctx, s.db, p)
}

// CreateParticipantChecked creates a participant or auto-creates a named category inside one transaction,
// rejecting additions to any category that already has judge submissions.
func (s *Store) CreateParticipantChecked(ctx context.Context, p domain.Participant, categoryName string) (domain.Participant, error) {
	var created domain.Participant
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var cat domain.Category
		if p.CategoryID > 0 {
			if err := s.lockCategoriesUpdateTx(ctx, tx, p.CategoryID); err != nil {
				return err
			}
			var err error
			cat, err = s.getCategoryQ(ctx, tx, p.CategoryID)
			if errors.Is(err, ErrNotFound) {
				return reqErr(http.StatusNotFound, "所属类别不存在")
			}
			if err != nil {
				return err
			}
		} else {
			cname := strings.TrimSpace(categoryName)
			if cname == "" {
				return reqErr(http.StatusBadRequest, "请指定所属类别")
			}
			// Lock all categories BEFORE any plain SELECT so MySQL REPEATABLE READ sees all committed rows.
			if err := s.lockCategoriesUpdateTx(ctx, tx); err != nil {
				return err
			}
			scanned, err := scanCategoryRow(tx.QueryRowContext(ctx, categorySelectSQL+` WHERE c.name = ?`, cname))
			if errors.Is(err, sql.ErrNoRows) {
				var maxCatOrder sql.NullInt64
				if err := tx.QueryRowContext(ctx, `SELECT MAX(sort_order) FROM categories`).Scan(&maxCatOrder); err != nil {
					return err
				}
				nextOrd := 1
				if maxCatOrder.Valid {
					nextOrd = int(maxCatOrder.Int64) + 1
				}
				res, err := tx.ExecContext(ctx, `
					INSERT INTO categories (name, sort_order, description, scoring_mode)
					VALUES (?, ?, '', 'default')
				`, cname, nextOrd)
				if err != nil {
					return err
				}
				newCID, err := res.LastInsertId()
				if err != nil {
					return err
				}
				cat, err = s.getCategoryQ(ctx, tx, newCID)
				if err != nil {
					return err
				}
			} else if err != nil {
				return err
			} else {
				cat = scanned
			}
		}

		if cat.HasSubmissions {
			return reqErr(http.StatusConflict, "类别「%s」已有评委提交记录，无法直接新增选手；请先在「实时成绩」中退回该类别的已提交记录后再补录", cat.Name)
		}

		p.CategoryID = cat.ID
		var err error
		created, err = s.insertParticipantQ(ctx, tx, p)
		return err
	})
	return created, err
}

func (s *Store) UpdateParticipant(ctx context.Context, p domain.Participant) (domain.Participant, error) {
	if err := validateParticipantRemark(p.Remark); err != nil {
		return domain.Participant{}, err
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE participants SET
			category_id = ?,
			name = ?,
			sort_order = ?,
			unit = ?,
			description = ?,
			remark = ?
		WHERE id = ?
	`, p.CategoryID, p.Name, p.SortOrder, p.Unit, p.Description, p.Remark, p.ID)
	if err != nil {
		return p, err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		if _, gerr := s.GetParticipant(ctx, p.ID); gerr != nil {
			return p, gerr
		}
	}
	return s.GetParticipant(ctx, p.ID)
}

var errRetryCategoryLock = errors.New("retry category lock")

// UpdateParticipantChecked updates a participant inside a transaction while preventing cross-category moves
// whenever the participant or either category already has submissions.
// When remark is nil, the participant's existing remark is preserved.
func (s *Store) UpdateParticipantChecked(ctx context.Context, p domain.Participant, remark *string) (domain.Participant, error) {
	var preCatID int64
	if err := s.db.QueryRowContext(ctx, `SELECT category_id FROM participants WHERE id = ?`, p.ID).Scan(&preCatID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.Participant{}, ErrNotFound
		}
		return domain.Participant{}, err
	}

	var updated domain.Participant
	for attempt := 0; attempt < 3; attempt++ {
		err := s.withTx(ctx, func(tx *sql.Tx) error {
			targetCatID := p.CategoryID
			if targetCatID <= 0 {
				targetCatID = preCatID
			}
			// Lock categories BEFORE establishing tx's InnoDB consistent-read snapshot.
			if err := s.lockCategoriesUpdateTx(ctx, tx, preCatID, targetCatID); err != nil {
				return err
			}
			existing, err := s.getParticipantQ(ctx, tx, p.ID)
			if err != nil {
				return err
			}
			if existing.CategoryID != preCatID {
				preCatID = existing.CategoryID
				return errRetryCategoryLock
			}

			sortOrder := p.SortOrder
			if sortOrder <= 0 {
				sortOrder = existing.SortOrder
			}

			if targetCatID != existing.CategoryID {
				dstCat, err := s.getCategoryQ(ctx, tx, targetCatID)
				if errors.Is(err, ErrNotFound) {
					return reqErr(http.StatusNotFound, "目标类别不存在")
				}
				if err != nil {
					return err
				}

				var scCount, vCount int
				if err := tx.QueryRowContext(ctx, `
					SELECT
						(SELECT COUNT(*) FROM scores WHERE participant_id = ?),
						(SELECT COUNT(*) FROM votes WHERE participant_id = ?)
				`, existing.ID, existing.ID).Scan(&scCount, &vCount); err != nil {
					return err
				}
				if scCount > 0 || vCount > 0 {
					return reqErr(http.StatusConflict, "选手「%s」已有评分或投票记录，无法移动到其他类别", existing.Name)
				}

				srcCat, err := s.getCategoryQ(ctx, tx, existing.CategoryID)
				if err != nil {
					return err
				}
				if srcCat.HasSubmissions {
					return reqErr(http.StatusConflict, "原类别「%s」已有评委提交记录，无法移出选手", srcCat.Name)
				}
				if dstCat.HasSubmissions {
					return reqErr(http.StatusConflict, "目标类别「%s」已有评委提交记录，无法移入新选手", dstCat.Name)
				}
			}

			remarkVal := existing.Remark
			if remark != nil {
				remarkVal = strings.TrimSpace(*remark)
				if err := validateParticipantRemark(remarkVal); err != nil {
					return err
				}
			}

			if _, err := tx.ExecContext(ctx, `
				UPDATE participants SET
					category_id = ?,
					name = ?,
					sort_order = ?,
					unit = ?,
					description = ?,
					remark = ?
				WHERE id = ?
			`, targetCatID, p.Name, sortOrder, p.Unit, p.Description, remarkVal, p.ID); err != nil {
				return err
			}
			updated, err = s.getParticipantQ(ctx, tx, p.ID)
			return err
		})
		if errors.Is(err, errRetryCategoryLock) {
			continue
		}
		return updated, err
	}
	return updated, errRetryCategoryLock
}

func (s *Store) ParticipantSubmissionCounts(ctx context.Context, id int64) (scoreCount, voteCount int, err error) {
	err = s.db.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM scores WHERE participant_id = ?),
			(SELECT COUNT(*) FROM votes WHERE participant_id = ?)
	`, id, id).Scan(&scoreCount, &voteCount)
	return
}

// DeleteParticipant checks for associated score/vote records inside a category-locked transaction
// unless force is true, then deletes the participant and rolls back any affected vote ballots.
func (s *Store) DeleteParticipant(ctx context.Context, id int64, force bool) (string, int, error) {
	var catID int64
	if err := s.db.QueryRowContext(ctx, `SELECT category_id FROM participants WHERE id = ?`, id).Scan(&catID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", 0, ErrNotFound
		}
		return "", 0, err
	}

	for attempt := 0; attempt < 3; attempt++ {
		var pName string
		rolledBackVotes := 0
		err := s.withTx(ctx, func(tx *sql.Tx) error {
			// Lock the category BEFORE any plain SELECT so MySQL REPEATABLE READ sees all committed votes.
			if err := s.lockCategoriesUpdateTx(ctx, tx, catID); err != nil {
				return err
			}

			var actualCatID int64
			if err := tx.QueryRowContext(ctx, `SELECT category_id, name FROM participants WHERE id = ?`, id).Scan(&actualCatID, &pName); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return ErrNotFound
				}
				return err
			}
			if actualCatID != catID {
				catID = actualCatID
				return errRetryCategoryLock
			}

			cfg, err := s.getSiteConfigQ(ctx, tx)
			if err != nil {
				return err
			}
			if cfg.AllowScoring {
				cat, err := s.getCategoryQ(ctx, tx, catID)
				if err != nil {
					return err
				}
				remaining := cat.ParticipantCount - 1
				rule := domain.ResolveEffectiveRule(cfg, cat, remaining)
				if rule.Mode == domain.ScoringModeVote && remaining > 0 && remaining < rule.VoteSelectCount {
					return reqErr(http.StatusBadRequest, "删除后仅剩 %d 名选手，不足投票名额 %d 人，请先暂停评分或调整投票名额", remaining, rule.VoteSelectCount)
				}
			}

			if !force {
				var sCount, vCount int
				if err := tx.QueryRowContext(ctx, `
					SELECT
						(SELECT COUNT(*) FROM scores WHERE participant_id = ?),
						(SELECT COUNT(*) FROM votes WHERE participant_id = ?)
				`, id, id).Scan(&sCount, &vCount); err != nil {
					return err
				}
				if sCount > 0 || vCount > 0 {
					return reqErrExtra(http.StatusConflict, map[string]any{
						"requires_force": true,
						"counts": map[string]int{
							"scores": sCount,
							"votes":  vCount,
						},
					}, "选手「%s」已有 %d 条评分和 %d 条投票记录；强制删除将清除该选手评分，并退回已投给该选手评委的整份投票以便其重新投票", pName, sCount, vCount)
				}
			}

			// Find every judge whose vote ballot in this category included the participant being deleted.
			vRows, err := tx.QueryContext(ctx, `
				SELECT DISTINCT judge_id
				FROM votes
				WHERE category_id = ? AND participant_id = ?
			`, catID, id)
			if err != nil {
				return err
			}
			var affectedJudgeIDs []int64
			for vRows.Next() {
				var jid int64
				if err := vRows.Scan(&jid); err != nil {
					_ = vRows.Close()
					return err
				}
				affectedJudgeIDs = append(affectedJudgeIDs, jid)
			}
			if err := vRows.Err(); err != nil {
				_ = vRows.Close()
				return err
			}
			_ = vRows.Close()

			// Roll back the entire ballot & vote submission lock for each affected judge so they can re-vote cleanly.
			for _, jid := range affectedJudgeIDs {
				if _, err := tx.ExecContext(ctx, `DELETE FROM votes WHERE judge_id = ? AND category_id = ?`, jid, catID); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `DELETE FROM submissions WHERE judge_id = ? AND category_id = ? AND mode = 'vote'`, jid, catID); err != nil {
					return err
				}
			}
			rolledBackVotes = len(affectedJudgeIDs)

			res, err := tx.ExecContext(ctx, `DELETE FROM participants WHERE id = ?`, id)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err == nil && n == 0 {
				return ErrNotFound
			}
			// Clean up score submissions rows if this was the last participant in the category.
			if _, err := tx.ExecContext(ctx, `
				DELETE FROM submissions
				WHERE category_id = ?
				  AND NOT EXISTS (SELECT 1 FROM scores sc WHERE sc.judge_id = submissions.judge_id AND sc.category_id = submissions.category_id)
				  AND NOT EXISTS (SELECT 1 FROM votes v WHERE v.judge_id = submissions.judge_id AND v.category_id = submissions.category_id)
			`, catID); err != nil {
				return err
			}
			return nil
		})
		if errors.Is(err, errRetryCategoryLock) {
			continue
		}
		return pName, rolledBackVotes, err
	}
	return "", 0, errRetryCategoryLock
}

func (s *Store) ClearParticipants(ctx context.Context) (int64, error) {
	var total int64
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockCategoriesUpdateTx(ctx, tx); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM participants`).Scan(&total); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM participants`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM submissions`); err != nil {
			return err
		}
		return nil
	})
	return total, err
}

type ImportSummary struct {
	CreatedCategories   int `json:"created_categories"`
	CreatedParticipants int `json:"created_participants"`
	UpdatedParticipants int `json:"updated_participants"`
}

// BatchImportParticipants creates missing categories and upserts participants by (category_id, name, sort_order).
// Inserting new participants into a category that already has submissions is rejected atomically.
func (s *Store) BatchImportParticipants(ctx context.Context, rows []domain.ImportParticipantRow) (ImportSummary, error) {
	var summary ImportSummary
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockCategoriesUpdateTx(ctx, tx); err != nil {
			return err
		}
		cats, err := s.listCategoriesQ(ctx, tx)
		if err != nil {
			return err
		}
		catIDByName := make(map[string]int64, len(cats))
		catHasSub := make(map[int64]bool, len(cats))
		maxCatOrder := 0
		for _, c := range cats {
			catIDByName[c.Name] = c.ID
			catHasSub[c.ID] = c.HasSubmissions
			if c.SortOrder > maxCatOrder {
				maxCatOrder = c.SortOrder
			}
		}

		maxOrderByCat := make(map[int64]int)
		pOrderRows, err := tx.QueryContext(ctx, `SELECT category_id, COALESCE(MAX(sort_order), 0) FROM participants GROUP BY category_id`)
		if err != nil {
			return err
		}
		for pOrderRows.Next() {
			var cid int64
			var maxOrd int
			if err := pOrderRows.Scan(&cid, &maxOrd); err != nil {
				pOrderRows.Close()
				return err
			}
			maxOrderByCat[cid] = maxOrd
		}
		if err := pOrderRows.Close(); err != nil {
			return err
		}

		for _, r := range rows {
			catName := strings.TrimSpace(r.CategoryName)
			pName := strings.TrimSpace(r.Name)
			if catName == "" || pName == "" {
				continue
			}

			catID, ok := catIDByName[catName]
			if !ok {
				maxCatOrder++
				res, err := tx.ExecContext(ctx, `
					INSERT INTO categories (name, sort_order, description, scoring_mode)
					VALUES (?, ?, '', 'default')
				`, catName, maxCatOrder)
				if err != nil {
					return err
				}
				newID, err := res.LastInsertId()
				if err != nil {
					return err
				}
				catID = newID
				catIDByName[catName] = catID
				catHasSub[catID] = false
				summary.CreatedCategories++
			}

			sortOrder := r.SortOrder
			if sortOrder <= 0 {
				maxOrderByCat[catID]++
				sortOrder = maxOrderByCat[catID]
			} else if sortOrder > maxOrderByCat[catID] {
				maxOrderByCat[catID] = sortOrder
			}

			unit := strings.TrimSpace(r.Unit)
			desc := strings.TrimSpace(r.Description)
			remark := strings.TrimSpace(r.Remark)
			if err := validateParticipantRemark(remark); err != nil {
				return err
			}

			var existingID int64
			err := tx.QueryRowContext(ctx, `
				SELECT id FROM participants
				WHERE category_id = ? AND name = ? AND sort_order = ?
				LIMIT 1
			`, catID, pName, sortOrder).Scan(&existingID)
			if err == nil {
				if unit != "" || desc != "" || remark != "" {
					if _, err := tx.ExecContext(ctx, `
						UPDATE participants
						SET unit = CASE WHEN ? <> '' THEN ? ELSE unit END,
						    description = CASE WHEN ? <> '' THEN ? ELSE description END,
						    remark = CASE WHEN ? <> '' THEN ? ELSE remark END
						WHERE id = ?
					`, unit, unit, desc, desc, remark, remark, existingID); err != nil {
						return err
					}
					summary.UpdatedParticipants++
				}
				continue
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}

			if catHasSub[catID] {
				return reqErr(http.StatusConflict, "类别「%s」已有评委提交记录，无法导入新选手；请先在「实时成绩」中退回该类别的已提交记录", catName)
			}

			if _, err := tx.ExecContext(ctx, `
				INSERT INTO participants (category_id, name, sort_order, unit, description, remark)
				VALUES (?, ?, ?, ?, ?, ?)
			`, catID, pName, sortOrder, unit, desc, remark); err != nil {
				return err
			}
			summary.CreatedParticipants++
		}
		return nil
	})
	return summary, err
}
