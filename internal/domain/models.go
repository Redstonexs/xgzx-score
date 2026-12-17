package domain

import (
	"slices"
	"time"
)

type ScoringMode string

const (
	ScoringModeDefault ScoringMode = "default"
	ScoringModeScore   ScoringMode = "score"
	ScoringModeVote    ScoringMode = "vote"
)

type ScoreValueType string

const (
	ScoreTypeInteger        ScoreValueType = "integer"
	ScoreTypeDecimal        ScoreValueType = "decimal"
	ScoreTypeIntegerDecimal ScoreValueType = "integer_decimal"
)

// AllowedAccentColors are the curated Radix UI Themes accent colors supported by the UI.
var AllowedAccentColors = []string{
	"indigo",
	"blue",
	"cyan",
	"teal",
	"jade",
	"green",
	"iris",
	"violet",
	"purple",
	"crimson",
	"ruby",
	"orange",
	"amber",
}

func IsValidAccentColor(c string) bool {
	return slices.Contains(AllowedAccentColors, c)
}

func IsValidScoringMode(m ScoringMode, allowDefault bool) bool {
	if allowDefault && m == ScoringModeDefault {
		return true
	}
	return m == ScoringModeScore || m == ScoringModeVote
}

func IsValidScoreValueType(t ScoreValueType) bool {
	return t == ScoreTypeInteger || t == ScoreTypeDecimal || t == ScoreTypeIntegerDecimal
}

type SiteConfig struct {
	ID                   int64          `json:"id"`
	SiteName             string         `json:"site_name"`
	SiteSubtitle         string         `json:"site_subtitle"`
	AccentColor          string         `json:"accent_color"`
	LogoPath             string         `json:"logo_url"`
	BaseURL              string         `json:"base_url"`
	AllowScoring         bool           `json:"allow_scoring"`
	ScoringMode          ScoringMode    `json:"scoring_mode"`
	ScoreMin             CentiScore     `json:"score_min"`
	ScoreMax             CentiScore     `json:"score_max"`
	ScoreValueType       ScoreValueType `json:"score_value_type"`
	AllowDuplicateScores bool           `json:"allow_duplicate_scores"`
	ExcludeExtremeScores bool           `json:"exclude_extreme_scores"`
	ExcludeLowestCount   int            `json:"exclude_lowest_count"`
	ExcludeHighestCount  int            `json:"exclude_highest_count"`
	VoteSelectCount      int            `json:"vote_select_count"`
	AdminPasswordHash    string         `json:"-"`
	PasswordVersion      int            `json:"-"`
	UpdatedAt            time.Time      `json:"updated_at"`
}

type Category struct {
	ID                   int64           `json:"id"`
	Name                 string          `json:"name"`
	SortOrder            int             `json:"order"`
	Description          string          `json:"description"`
	ScoringMode          ScoringMode     `json:"scoring_mode"`
	ScoreMin             *CentiScore     `json:"score_min"`
	ScoreMax             *CentiScore     `json:"score_max"`
	ScoreValueType       *ScoreValueType `json:"score_value_type"`
	AllowDuplicateScores *bool           `json:"allow_duplicate_scores"`
	ExcludeExtremeScores *bool           `json:"exclude_extreme_scores"`
	ExcludeLowestCount   *int            `json:"exclude_lowest_count"`
	ExcludeHighestCount  *int            `json:"exclude_highest_count"`
	VoteSelectCount      *int            `json:"vote_select_count"`
	ParticipantCount     int             `json:"participant_count"`
	HasSubmissions       bool            `json:"has_submissions"`
}

// EffectiveRule is the resolved scoring or voting configuration for a category.
type EffectiveRule struct {
	Mode                 ScoringMode    `json:"mode"`
	ScoreMin             CentiScore     `json:"score_min"`
	ScoreMax             CentiScore     `json:"score_max"`
	ScoreValueType       ScoreValueType `json:"score_value_type"`
	AllowDuplicateScores bool           `json:"allow_duplicate_scores"`
	ExcludeExtremeScores bool           `json:"exclude_extreme_scores"`
	ExcludeLowestCount   int            `json:"exclude_lowest_count"`
	ExcludeHighestCount  int            `json:"exclude_highest_count"`
	VoteTotalCount       int            `json:"vote_total_count"`
	VoteSelectCount      int            `json:"vote_select_count"`
}

type Participant struct {
	ID           int64  `json:"id"`
	CategoryID   int64  `json:"category_id"`
	CategoryName string `json:"category_name"`
	Name         string `json:"name"`
	SortOrder    int    `json:"order"`
	Unit         string `json:"unit"`
	Description  string `json:"description"`
	Remark       string `json:"remark"`
}

type Judge struct {
	ID                   int64     `json:"id"`
	SortOrder            int       `json:"order"`
	Name                 string    `json:"name"`
	Token                string    `json:"token"`
	IsActive             bool      `json:"is_active"`
	AllowedCategoryIDs   []int64   `json:"allowed_category_ids"`
	AllowedCategoryNames []string  `json:"allowed_category_names"`
	AllCategoriesAllowed bool      `json:"all_categories_allowed"`
	ScoringURL           string    `json:"scoring_url,omitempty"`
	QRCodeURL            string    `json:"qrcode_url,omitempty"`
	Version              string    `json:"version,omitempty"`
	CreatedAt            time.Time `json:"created_at"`
}

type Score struct {
	ID            int64      `json:"id"`
	JudgeID       int64      `json:"judge_id"`
	CategoryID    int64      `json:"category_id"`
	ParticipantID int64      `json:"participant_id"`
	Score         CentiScore `json:"score"`
	CreatedAt     time.Time  `json:"created_at"`
}

type Submission struct {
	ID              int64       `json:"id"`
	JudgeID         int64       `json:"judge_id"`
	CategoryID      int64       `json:"category_id"`
	Mode            ScoringMode `json:"mode"`
	VoteSelectCount int         `json:"vote_select_count"`
	CreatedAt       time.Time   `json:"created_at"`
}

type Vote struct {
	ID            int64     `json:"id"`
	JudgeID       int64     `json:"judge_id"`
	CategoryID    int64     `json:"category_id"`
	ParticipantID int64     `json:"participant_id"`
	VoteOrder     int       `json:"vote_order"`
	CreatedAt     time.Time `json:"created_at"`
}

type JudgeSubmissionState struct {
	SubmittedCategories []int64                        `json:"submitted_categories"`
	SubmittedScores     map[int64]map[int64]CentiScore `json:"submitted_scores"`
	SubmittedVotes      map[int64][]int64              `json:"submitted_votes"`
}

type ImportParticipantRow struct {
	CategoryName string `json:"category"`
	Name         string `json:"name"`
	SortOrder    int    `json:"order"`
	Unit         string `json:"unit"`
	Description  string `json:"description"`
	Remark       string `json:"remark"`
}

type UserRole string

const (
	UserRoleSuperAdmin UserRole = "super_admin"
	UserRoleAdmin      UserRole = "admin"
	UserRoleViewer     UserRole = "viewer"
)

func IsValidUserRole(r UserRole, allowSuperAdmin bool) bool {
	if allowSuperAdmin && r == UserRoleSuperAdmin {
		return true
	}
	return r == UserRoleAdmin || r == UserRoleViewer
}

type AdminUser struct {
	ID              int64     `json:"id"`
	Username        string    `json:"username"`
	DisplayName     string    `json:"display_name"`
	Role            UserRole  `json:"role"`
	PasswordHash    string    `json:"-"`
	PasswordVersion int       `json:"-"`
	IsActive        bool      `json:"is_active"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}
