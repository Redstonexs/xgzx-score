package store

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Redstonexs/xgzx-score/internal/domain"
)

func (s *Store) lockAdminUserUpdateTx(ctx context.Context, tx *sql.Tx, id int64) error {
	if s.driver != "mysql" {
		return nil
	}
	var uid int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM admin_users WHERE id = ? FOR UPDATE`, id).Scan(&uid)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

func scanAdminUserRow(scanner interface{ Scan(dest ...any) error }) (domain.AdminUser, error) {
	var u domain.AdminUser
	var role string
	err := scanner.Scan(
		&u.ID,
		&u.Username,
		&u.DisplayName,
		&role,
		&u.PasswordHash,
		&u.PasswordVersion,
		&u.IsActive,
		&u.CreatedAt,
		&u.UpdatedAt,
	)
	if err != nil {
		return u, err
	}
	u.Role = domain.UserRole(role)
	return u, nil
}

const adminUserSelectSQL = `
	SELECT id, username, display_name, role, password_hash, password_version, is_active, created_at, updated_at
	FROM admin_users
`

// EnsureSuperAdminFromSiteConfig migrates the legacy singleton site_config admin password
// into an undeletable super_admin row inside admin_users when absent.
func (s *Store) EnsureSuperAdminFromSiteConfig(ctx context.Context) error {
	exists, err := s.hasTable(ctx, "admin_users")
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		var cfgCount int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM site_config WHERE id = 1`).Scan(&cfgCount); err != nil {
			return err
		}
		if cfgCount == 0 {
			return nil
		}
		if err := s.lockSiteConfigUpdateTx(ctx, tx); err != nil {
			return err
		}

		var superCount int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM admin_users WHERE role = 'super_admin'`).Scan(&superCount); err != nil {
			return err
		}
		if superCount > 0 {
			return nil
		}

		var hash string
		var ver int
		if err := tx.QueryRowContext(ctx, `SELECT admin_password_hash, password_version FROM site_config WHERE id = 1`).Scan(&hash, &ver); err != nil {
			return err
		}

		username := "admin"
		var nameTaken int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM admin_users WHERE username = ?`, username).Scan(&nameTaken); err != nil {
			return err
		}
		if nameTaken > 0 {
			username = "superadmin"
		}

		now := time.Now().UTC()
		_, err := tx.ExecContext(ctx, `
			INSERT INTO admin_users (username, display_name, role, password_hash, password_version, is_active, created_at, updated_at)
			VALUES (?, '超级管理员', 'super_admin', ?, ?, 1, ?, ?)
		`, username, hash, max(1, ver), now, now)
		return err
	})
}

func (s *Store) ListAdminUsers(ctx context.Context) ([]domain.AdminUser, error) {
	rows, err := s.db.QueryContext(ctx, adminUserSelectSQL+`
		ORDER BY CASE WHEN role = 'super_admin' THEN 0 ELSE 1 END, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []domain.AdminUser
	for rows.Next() {
		u, err := scanAdminUserRow(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, u)
	}
	return result, rows.Err()
}

func (s *Store) getAdminUserByIDQ(ctx context.Context, q queryer, id int64) (domain.AdminUser, error) {
	u, err := scanAdminUserRow(q.QueryRowContext(ctx, adminUserSelectSQL+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

func (s *Store) GetAdminUserByID(ctx context.Context, id int64) (domain.AdminUser, error) {
	return s.getAdminUserByIDQ(ctx, s.db, id)
}

func (s *Store) GetAdminUserByUsername(ctx context.Context, username string) (domain.AdminUser, error) {
	norm := strings.ToLower(strings.TrimSpace(username))
	u, err := scanAdminUserRow(s.db.QueryRowContext(ctx, adminUserSelectSQL+` WHERE username = ?`, norm))
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

func (s *Store) GetSuperAdmin(ctx context.Context) (domain.AdminUser, error) {
	u, err := scanAdminUserRow(s.db.QueryRowContext(ctx, adminUserSelectSQL+` WHERE role = 'super_admin' ORDER BY id ASC LIMIT 1`))
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

func (s *Store) CreateAdminUser(ctx context.Context, username, displayName string, role domain.UserRole, passwordHash string) (domain.AdminUser, error) {
	norm := strings.ToLower(strings.TrimSpace(username))
	if norm == "" {
		return domain.AdminUser{}, reqErr(http.StatusBadRequest, "用户名不能为空")
	}
	if !domain.IsValidUserRole(role, false) {
		return domain.AdminUser{}, reqErr(http.StatusBadRequest, "无效的用户角色")
	}
	disp := strings.TrimSpace(displayName)
	if disp == "" {
		disp = norm
	}

	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO admin_users (username, display_name, role, password_hash, password_version, is_active, created_at, updated_at)
		VALUES (?, ?, ?, ?, 1, 1, ?, ?)
	`, norm, disp, string(role), passwordHash, now, now)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return domain.AdminUser{}, reqErr(http.StatusConflict, "用户名「%s」已存在", norm)
		}
		return domain.AdminUser{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return domain.AdminUser{}, err
	}
	return s.GetAdminUserByID(ctx, id)
}

func (s *Store) UpdateAdminUser(
	ctx context.Context,
	id int64,
	displayName *string,
	role *domain.UserRole,
	isActive *bool,
	newPasswordHash *string,
	expectedVersion string,
) (domain.AdminUser, bool, error) {
	var updated domain.AdminUser
	authChanged := false

	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockAdminUserUpdateTx(ctx, tx, id); err != nil {
			return err
		}
		existing, err := s.getAdminUserByIDQ(ctx, tx, id)
		if err != nil {
			return err
		}
		if expectedVersion != "" && expectedVersion != domain.AdminUserVersion(existing) {
			return reqErr(http.StatusConflict, "该账号已被其他管理员修改，请刷新后重试")
		}

		if existing.Role == domain.UserRoleSuperAdmin {
			return reqErr(http.StatusForbidden, "超级管理员账号不可被修改或删除")
		} else if role != nil && !domain.IsValidUserRole(*role, false) {
			return reqErr(http.StatusBadRequest, "无效的用户角色")
		}

		setClauses := make([]string, 0, 6)
		args := make([]any, 0, 7)

		if displayName != nil {
			disp := strings.TrimSpace(*displayName)
			if disp == "" {
				disp = existing.Username
			}
			setClauses = append(setClauses, "display_name = ?")
			args = append(args, disp)
		}
		if role != nil && *role != existing.Role {
			setClauses = append(setClauses, "role = ?")
			args = append(args, string(*role))
			authChanged = true
		}
		if isActive != nil && *isActive != existing.IsActive {
			setClauses = append(setClauses, "is_active = ?")
			args = append(args, *isActive)
			if !*isActive {
				authChanged = true
			}
		}
		if newPasswordHash != nil {
			setClauses = append(setClauses, "password_hash = ?")
			args = append(args, *newPasswordHash)
			authChanged = true
		}
		if authChanged {
			setClauses = append(setClauses, "password_version = password_version + 1")
		}
		setClauses = append(setClauses, "updated_at = ?")
		args = append(args, time.Now().UTC(), id)

		if _, err := tx.ExecContext(ctx, `UPDATE admin_users SET `+strings.Join(setClauses, ", ")+` WHERE id = ?`, args...); err != nil {
			return err
		}
		updated, err = s.getAdminUserByIDQ(ctx, tx, id)
		return err
	})
	return updated, authChanged, err
}

func (s *Store) UpdateOwnPassword(ctx context.Context, userID int64, newHash string) (int, error) {
	pre, err := s.GetAdminUserByID(ctx, userID)
	if err != nil {
		return 0, err
	}

	var newVersion int
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		if pre.Role == domain.UserRoleSuperAdmin {
			if err := s.lockSiteConfigUpdateTx(ctx, tx); err != nil {
				return err
			}
		}
		if err := s.lockAdminUserUpdateTx(ctx, tx, userID); err != nil {
			return err
		}

		existing, err := s.getAdminUserByIDQ(ctx, tx, userID)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		if _, err := tx.ExecContext(ctx, `
			UPDATE admin_users
			SET password_hash = ?, password_version = password_version + 1, updated_at = ?
			WHERE id = ?
		`, newHash, now, userID); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT password_version FROM admin_users WHERE id = ?`, userID).Scan(&newVersion); err != nil {
			return err
		}
		if existing.Role == domain.UserRoleSuperAdmin {
			if _, err := tx.ExecContext(ctx, `
				UPDATE site_config
				SET admin_password_hash = ?, password_version = ?, updated_at = ?
				WHERE id = 1
			`, newHash, newVersion, now); err != nil {
				return err
			}
		}
		return nil
	})
	return newVersion, err
}

func (s *Store) DeleteAdminUser(ctx context.Context, id int64) (string, error) {
	var username string
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockAdminUserUpdateTx(ctx, tx, id); err != nil {
			return err
		}
		existing, err := s.getAdminUserByIDQ(ctx, tx, id)
		if err != nil {
			return err
		}
		if existing.Role == domain.UserRoleSuperAdmin {
			return reqErr(http.StatusForbidden, "超级管理员账号无法被删除")
		}
		username = existing.Username
		res, err := tx.ExecContext(ctx, `DELETE FROM admin_users WHERE id = ?`, id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n == 0 {
			return ErrNotFound
		}
		return err
	})
	return username, err
}
