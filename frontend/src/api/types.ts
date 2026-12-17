export type RadixAccentColor =
  | "indigo"
  | "blue"
  | "cyan"
  | "teal"
  | "jade"
  | "green"
  | "iris"
  | "violet"
  | "purple"
  | "crimson"
  | "ruby"
  | "orange"
  | "amber";

export type ScoringMode = "default" | "score" | "vote";
export type EffectiveScoringMode = "score" | "vote";
export type ScoreValueType = "integer" | "decimal" | "integer_decimal";
export type UserRole = "super_admin" | "admin" | "viewer";

export interface AdminUser {
  id: number;
  username: string;
  display_name: string;
  role: UserRole;
  is_active: boolean;
  version: string;
  created_at: string;
  updated_at: string;
}

export interface PublicSiteConfig {
  site_name: string;
  site_subtitle: string;
  accent_color: RadixAccentColor;
  logo_url: string;
  allow_scoring: boolean;
}

export interface AdminSiteConfig extends PublicSiteConfig {
  base_url: string;
  effective_base_url: string;
  detected_base_url: string;
  scoring_mode: EffectiveScoringMode;
  score_min: number;
  score_max: number;
  score_value_type: ScoreValueType;
  allow_duplicate_scores: boolean;
  exclude_extreme_scores: boolean;
  exclude_lowest_count: number;
  exclude_highest_count: number;
  vote_select_count: number;
  updated_at: string;
}

export interface EffectiveRule {
  mode: EffectiveScoringMode;
  score_min: number;
  score_max: number;
  score_value_type: ScoreValueType;
  allow_duplicate_scores: boolean;
  exclude_extreme_scores: boolean;
  exclude_lowest_count: number;
  exclude_highest_count: number;
  vote_total_count: number;
  vote_select_count: number;
}

export interface Category {
  id: number;
  name: string;
  order: number;
  description: string;
  scoring_mode: ScoringMode;
  score_min: number | null;
  score_max: number | null;
  score_value_type: ScoreValueType | null;
  allow_duplicate_scores: boolean | null;
  exclude_extreme_scores: boolean | null;
  exclude_lowest_count: number | null;
  exclude_highest_count: number | null;
  vote_select_count: number | null;
  participant_count: number;
  has_submissions: boolean;
  effective_rule: EffectiveRule;
  rule_text: string;
}

export interface Participant {
  id: number;
  category_id: number;
  category_name: string;
  name: string;
  order: number;
  unit: string;
  description: string;
  remark: string;
}

export type JudgeParticipant = Omit<Participant, "remark">;

export interface Judge {
  id: number;
  order: number;
  name: string;
  token: string;
  is_active: boolean;
  allowed_category_ids: number[];
  allowed_category_names: string[];
  all_categories_allowed: boolean;
  scoring_url?: string;
  qrcode_url?: string;
  version: string;
  created_at: string;
}

export interface JudgeCategoryView {
  id: number;
  name: string;
  order: number;
  description: string;
  participant_count: number;
  effective_rule: EffectiveRule;
  rule_text: string;
  version: string;
  participants: JudgeParticipant[];
}

export interface JudgeBootstrap {
  judge: {
    id: number;
    order: number;
    name: string;
    all_categories_allowed: boolean;
    allowed_category_ids: number[];
  };
  allow_scoring: boolean;
  categories: JudgeCategoryView[];
  submitted_categories: number[];
  submitted_scores: Record<string, Record<string, number>>;
  submitted_votes: Record<string, number[]>;
}

export interface JudgeProgress {
  judge_id: number;
  judge_order: number;
  judge_name: string;
  judge_active: boolean;
  allowed: boolean;
  submitted: boolean;
  has_records: boolean;
  completed_count: number;
  total_count: number;
  percent: number;
}

export interface ParticipantScoreStat {
  participant_id: number;
  participant_order: number;
  participant_name: string;
  unit: string;
  remark: string;
  rank: number;
  raw_scores: number[];
  judge_scores: Record<string, number>;
  total: number;
  average: number;
  raw_total: number;
  raw_average: number;
  count: number;
  effective_count: number;
  dropped_lows: number[];
  dropped_highs: number[];
  rule_applied: boolean;
}

export interface ParticipantVoteStat {
  participant_id: number;
  participant_order: number;
  participant_name: string;
  unit: string;
  remark: string;
  rank: number;
  vote_count: number;
  vote_rate: string;
  vote_rate_num: number;
  voted_judge_ids: number[];
}

export interface CategoryScoreboard {
  id: number;
  name: string;
  order: number;
  description: string;
  mode: EffectiveScoringMode;
  effective_rule: EffectiveRule;
  rule_text: string;
  participants: Participant[];
  judge_progress: JudgeProgress[];
  score_rankings?: ParticipantScoreStat[];
  vote_rankings?: ParticipantVoteStat[];
  scores_by_judge?: Record<string, Record<string, number>>;
  votes_by_judge?: Record<string, number[]>;
}

export interface ScoreboardSummary {
  total_judges: number;
  active_judges: number;
  total_categories: number;
  total_participants: number;
  completed_submissions: number;
  expected_submissions: number;
  allow_scoring: boolean;
}

export interface ScoreboardJudge {
  id: number;
  order: number;
  name: string;
  is_active: boolean;
  allowed_category_ids: number[];
  all_categories_allowed: boolean;
}

export interface ScoreboardSnapshot {
  epoch: string;
  version: number;
  summary: ScoreboardSummary;
  judges: ScoreboardJudge[];
  categories: CategoryScoreboard[];
}

export const ACCENT_SWATCHES: Array<{
  value: RadixAccentColor;
  label: string;
  hex: string;
}> = [
  { value: "indigo", label: "靛蓝", hex: "#3e63dd" },
  { value: "blue", label: "海蓝", hex: "#0090ff" },
  { value: "cyan", label: "青色", hex: "#00a2c7" },
  { value: "teal", label: "水鸭绿", hex: "#12a594" },
  { value: "jade", label: "翡翠绿", hex: "#29a383" },
  { value: "green", label: "翠绿", hex: "#30a46c" },
  { value: "iris", label: "鸢尾紫", hex: "#5b5bd6" },
  { value: "violet", label: "紫罗兰", hex: "#6e56cf" },
  { value: "purple", label: "雅紫", hex: "#8e4ec6" },
  { value: "crimson", label: "绯红", hex: "#e93d82" },
  { value: "ruby", label: "宝石红", hex: "#e54666" },
  { value: "orange", label: "橙色", hex: "#f76b15" },
  { value: "amber", label: "琥珀", hex: "#ffb224" },
];
