package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Redstonexs/xgzx-score/internal/domain"
	"github.com/google/uuid"
)

func (s *Store) hydrateJudgePermissionsQ(ctx context.Context, q queryer, judges []domain.Judge) error {
	if len(judges) == 0 {
		return nil
	}
	rows, err := q.QueryContext(ctx, `
		SELECT jac.judge_id, jac.category_id, c.name
		FROM judge_allowed_categories jac
		JOIN categories c ON c.id = jac.category_id
		ORDER BY c.sort_order ASC, c.id ASC
	`)
	if err != nil {
		return err
	}
	defer rows.Close()

	idsMap := make(map[int64][]int64)
	namesMap := make(map[int64][]string)
	for rows.Next() {
		var jid, cid int64
		var cname string
		if err := rows.Scan(&jid, &cid, &cname); err != nil {
			return err
		}
		idsMap[jid] = append(idsMap[jid], cid)
		namesMap[jid] = append(namesMap[jid], cname)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for i := range judges {
		if judges[i].AllCategoriesAllowed {
			judges[i].AllowedCategoryIDs = []int64{}
			judges[i].AllowedCategoryNames = []string{}
		} else {
			ids := idsMap[judges[i].ID]
			names := namesMap[judges[i].ID]
			if ids == nil {
				ids = []int64{}
			}
			if names == nil {
				names = []string{}
			}
			judges[i].AllowedCategoryIDs = ids
			judges[i].AllowedCategoryNames = names
		}
		judges[i].Version = domain.JudgeVersion(judges[i])
	}
	return nil
}

func (s *Store) listJudgesQ(ctx context.Context, q queryer, onlyActive bool) ([]domain.Judge, error) {
	query := `SELECT id, sort_order, name, token, is_active, all_categories_allowed, created_at FROM judges`
	if onlyActive {
		query += ` WHERE is_active = 1`
	}
	query += ` ORDER BY sort_order ASC, id ASC`

	rows, err := q.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var judges []domain.Judge
	for rows.Next() {
		var j domain.Judge
		if err := rows.Scan(&j.ID, &j.SortOrder, &j.Name, &j.Token, &j.IsActive, &j.AllCategoriesAllowed, &j.CreatedAt); err != nil {
			return nil, err
		}
		judges = append(judges, j)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.hydrateJudgePermissionsQ(ctx, q, judges); err != nil {
		return nil, err
	}
	return judges, nil
}

func (s *Store) ListJudges(ctx context.Context, onlyActive bool) ([]domain.Judge, error) {
	return s.listJudgesQ(ctx, s.db, onlyActive)
}

func (s *Store) getJudgeByIDQ(ctx context.Context, q queryer, id int64) (domain.Judge, error) {
	var j domain.Judge
	err := q.QueryRowContext(ctx, `
		SELECT id, sort_order, name, token, is_active, all_categories_allowed, created_at
		FROM judges
		WHERE id = ?
	`, id).Scan(&j.ID, &j.SortOrder, &j.Name, &j.Token, &j.IsActive, &j.AllCategoriesAllowed, &j.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return j, ErrNotFound
	}
	if err != nil {
		return j, err
	}
	list := []domain.Judge{j}
	if err := s.hydrateJudgePermissionsQ(ctx, q, list); err != nil {
		return j, err
	}
	return list[0], nil
}

func (s *Store) GetJudgeByID(ctx context.Context, id int64) (domain.Judge, error) {
	return s.getJudgeByIDQ(ctx, s.db, id)
}

func (s *Store) getJudgeByTokenQ(ctx context.Context, q queryer, token string) (domain.Judge, error) {
	var j domain.Judge
	err := q.QueryRowContext(ctx, `
		SELECT id, sort_order, name, token, is_active, all_categories_allowed, created_at
		FROM judges
		WHERE token = ?
	`, strings.TrimSpace(token)).Scan(&j.ID, &j.SortOrder, &j.Name, &j.Token, &j.IsActive, &j.AllCategoriesAllowed, &j.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return j, ErrNotFound
	}
	if err != nil {
		return j, err
	}
	list := []domain.Judge{j}
	if err := s.hydrateJudgePermissionsQ(ctx, q, list); err != nil {
		return j, err
	}
	return list[0], nil
}

func (s *Store) GetJudgeByToken(ctx context.Context, token string) (domain.Judge, error) {
	return s.getJudgeByTokenQ(ctx, s.db, token)
}

func (s *Store) BatchCreateJudges(ctx context.Context, names []string, count int, prefix string) ([]domain.Judge, error) {
	if strings.TrimSpace(prefix) == "" {
		prefix = "评委"
	}
	var createdIDs []int64
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		// Serialize concurrent batch judge creation in MySQL so MAX(sort_order)+1 cannot collide.
		if err := s.lockSiteConfigUpdateTx(ctx, tx); err != nil {
			return err
		}
		var maxOrder sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT MAX(sort_order) FROM judges`).Scan(&maxOrder); err != nil {
			return err
		}
		nextOrder := 1
		if maxOrder.Valid {
			nextOrder = int(maxOrder.Int64) + 1
		}

		now := time.Now().UTC()
		if len(names) > 0 {
			for _, raw := range names {
				name := strings.TrimSpace(raw)
				if name == "" {
					continue
				}
				res, err := tx.ExecContext(ctx, `
					INSERT INTO judges (sort_order, name, token, is_active, all_categories_allowed, created_at)
					VALUES (?, ?, ?, 1, 1, ?)
				`, nextOrder, name, uuid.NewString(), now)
				if err != nil {
					return err
				}
				id, err := res.LastInsertId()
				if err != nil {
					return err
				}
				createdIDs = append(createdIDs, id)
				nextOrder++
			}
		} else if count > 0 {
			for i := 0; i < count; i++ {
				name := fmt.Sprintf("%s%d", prefix, nextOrder)
				res, err := tx.ExecContext(ctx, `
					INSERT INTO judges (sort_order, name, token, is_active, all_categories_allowed, created_at)
					VALUES (?, ?, ?, 1, 1, ?)
				`, nextOrder, name, uuid.NewString(), now)
				if err != nil {
					return err
				}
				id, err := res.LastInsertId()
				if err != nil {
					return err
				}
				createdIDs = append(createdIDs, id)
				nextOrder++
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	out := make([]domain.Judge, 0, len(createdIDs))
	for _, id := range createdIDs {
		j, err := s.GetJudgeByID(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, nil
}

func (s *Store) UpdateJudge(
	ctx context.Context,
	id int64,
	name *string,
	sortOrder *int,
	isActive *bool,
	allowedCategoryIDs []int64,
	allCategoriesAllowed bool,
	updatePermissions bool,
	expectedVersion string,
) (domain.Judge, error) {
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		// Lock all judges when sort_order changes (to serialize uniqueness check), otherwise lock just this judge row.
		if sortOrder != nil {
			if err := s.lockJudgesUpdateTx(ctx, tx); err != nil {
				return err
			}
		} else {
			if err := s.lockJudgesUpdateTx(ctx, tx, id); err != nil {
				return err
			}
		}

		existing, err := s.getJudgeByIDQ(ctx, tx, id)
		if err != nil {
			return err
		}
		if expectedVersion != "" && expectedVersion != existing.Version {
			return reqErr(http.StatusConflict, "该评委信息已被其他管理员修改，请刷新后重试")
		}

		setClauses := make([]string, 0, 4)
		args := make([]any, 0, 5)
		if name != nil {
			setClauses = append(setClauses, "name = ?")
			args = append(args, *name)
		}
		if sortOrder != nil {
			var dup int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM judges WHERE sort_order = ? AND id <> ?`, *sortOrder, id).Scan(&dup); err != nil {
				return err
			}
			if dup > 0 {
				return ErrDuplicateOrder
			}
			setClauses = append(setClauses, "sort_order = ?")
			args = append(args, *sortOrder)
		}
		if isActive != nil {
			setClauses = append(setClauses, "is_active = ?")
			args = append(args, *isActive)
		}
		if updatePermissions {
			setClauses = append(setClauses, "all_categories_allowed = ?")
			args = append(args, allCategoriesAllowed)
		}

		if len(setClauses) > 0 {
			args = append(args, id)
			if _, err := tx.ExecContext(ctx, `UPDATE judges SET `+strings.Join(setClauses, ", ")+` WHERE id = ?`, args...); err != nil {
				return err
			}
		}

		if updatePermissions {
			if _, err := tx.ExecContext(ctx, `DELETE FROM judge_allowed_categories WHERE judge_id = ?`, id); err != nil {
				return err
			}
			if !allCategoriesAllowed {
				for _, cid := range allowedCategoryIDs {
					if _, err := tx.ExecContext(ctx, `
						INSERT INTO judge_allowed_categories (judge_id, category_id) VALUES (?, ?)
					`, id, cid); err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return domain.Judge{}, err
	}
	return s.GetJudgeByID(ctx, id)
}

func (s *Store) BatchUpdateJudgePermissions(ctx context.Context, judgeIDs []int64, allowedCategoryIDs []int64, allCategoriesAllowed bool) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockJudgesUpdateTx(ctx, tx, judgeIDs...); err != nil {
			return err
		}
		for _, jid := range judgeIDs {
			var exists int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM judges WHERE id = ?`, jid).Scan(&exists); err != nil {
				return err
			}
			if exists == 0 {
				return ErrNotFound
			}
			if _, err := tx.ExecContext(ctx, `UPDATE judges SET all_categories_allowed = ? WHERE id = ?`, allCategoriesAllowed, jid); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM judge_allowed_categories WHERE judge_id = ?`, jid); err != nil {
				return err
			}
			if !allCategoriesAllowed {
				for _, cid := range allowedCategoryIDs {
					if _, err := tx.ExecContext(ctx, `
						INSERT INTO judge_allowed_categories (judge_id, category_id) VALUES (?, ?)
					`, jid, cid); err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
}

func (s *Store) BatchUpdateJudgeStatus(ctx context.Context, judgeIDs []int64, isActive bool) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockJudgesUpdateTx(ctx, tx, judgeIDs...); err != nil {
			return err
		}
		for _, jid := range judgeIDs {
			if _, err := tx.ExecContext(ctx, `UPDATE judges SET is_active = ? WHERE id = ?`, isActive, jid); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) JudgeSubmissionCounts(ctx context.Context, id int64) (scoreCount, voteCount int, err error) {
	err = s.db.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM scores WHERE judge_id = ?),
			(SELECT COUNT(*) FROM votes WHERE judge_id = ?)
	`, id, id).Scan(&scoreCount, &voteCount)
	return
}

// DeleteJudge checks for existing score/vote/submission records inside a locked transaction
// unless force is true, returning 409 requires_force when concurrent submissions exist.
func (s *Store) DeleteJudge(ctx context.Context, id int64, force bool) (string, error) {
	var judgeName string
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockJudgesUpdateTx(ctx, tx, id); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT name FROM judges WHERE id = ?`, id).Scan(&judgeName); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if !force {
			var sCount, vCount, subCount int
			if err := tx.QueryRowContext(ctx, `
				SELECT
					(SELECT COUNT(*) FROM scores WHERE judge_id = ?),
					(SELECT COUNT(*) FROM votes WHERE judge_id = ?),
					(SELECT COUNT(*) FROM submissions WHERE judge_id = ?)
			`, id, id, id).Scan(&sCount, &vCount, &subCount); err != nil {
				return err
			}
			if sCount > 0 || vCount > 0 || subCount > 0 {
				return reqErrExtra(http.StatusConflict, map[string]any{
					"requires_force": true,
					"counts": map[string]int{
						"scores": sCount,
						"votes":  vCount,
					},
				}, "评委「%s」有 %d 条评分和 %d 条投票记录，删除后数据将永久丢失", judgeName, sCount, vCount)
			}
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM judges WHERE id = ?`, id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n == 0 {
			return ErrNotFound
		}
		return err
	})
	return judgeName, err
}

func (s *Store) ClearJudges(ctx context.Context) (int64, error) {
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM judges`).Scan(&total); err != nil {
		return 0, err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM judges`); err != nil {
		return 0, err
	}
	return total, nil
}
