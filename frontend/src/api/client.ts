import type {
  AdminSiteConfig,
  AdminUser,
  Category,
  Judge,
  JudgeBootstrap,
  Participant,
  PublicSiteConfig,
  ScoreboardSnapshot,
  UserRole,
} from "./types";

export class ApiError extends Error {
  status: number;
  data: Record<string, unknown>;

  constructor(status: number, message: string, data: Record<string, unknown> = {}) {
    super(message);
    this.status = status;
    this.data = data;
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    credentials: "same-origin",
    ...init,
  });
  const text = await res.text();
  let data: Record<string, unknown> = {};
  if (text) {
    try {
      data = JSON.parse(text) as Record<string, unknown>;
    } catch {
      data = {};
    }
  }
  if (!res.ok) {
    const msg =
      typeof data.error === "string" && data.error
        ? data.error
        : `请求失败 (${res.status})`;
    throw new ApiError(res.status, msg, data);
  }
  return data as T;
}

function jsonInit(method: string, body?: unknown): RequestInit {
  return {
    method,
    headers: { "Content-Type": "application/json" },
    body: body !== undefined ? JSON.stringify(body) : undefined,
  };
}

export const api = {
  getPublicConfig: () => request<PublicSiteConfig>("/api/config"),

  // Judge endpoints
  getJudgeBootstrap: (token: string) =>
    request<JudgeBootstrap>(`/api/judge/${encodeURIComponent(token)}`),

  submitJudgeScores: (
    token: string,
    categoryId: number,
    scores: Array<{ participant_id: number; score: number }>,
    expectedVersion?: string,
  ) =>
    request<{
      success: boolean;
      message: string;
      submitted_categories: number[];
      submitted_scores: Record<string, Record<string, number>>;
      submitted_votes: Record<string, number[]>;
    }>(
      `/api/judge/${encodeURIComponent(token)}/scores`,
      jsonInit("POST", {
        category_id: categoryId,
        scores,
        ...(expectedVersion ? { expected_version: expectedVersion } : {}),
      }),
    ),

  submitJudgeVotes: (
    token: string,
    categoryId: number,
    participantIds: number[],
    expectedVersion?: string,
  ) =>
    request<{
      success: boolean;
      message: string;
      submitted_categories: number[];
      submitted_scores: Record<string, Record<string, number>>;
      submitted_votes: Record<string, number[]>;
    }>(
      `/api/judge/${encodeURIComponent(token)}/votes`,
      jsonInit("POST", {
        category_id: categoryId,
        participant_ids: participantIds,
        ...(expectedVersion ? { expected_version: expectedVersion } : {}),
      }),
    ),

  // Admin auth
  adminLogin: (username: string, password: string) =>
    request<{ authenticated: boolean; user?: AdminUser }>(
      "/api/admin/login",
      jsonInit("POST", { username, password }),
    ),
  adminLogout: () => request<{ success: boolean }>("/api/admin/logout", { method: "POST" }),
  adminMe: () => request<{ authenticated: boolean; user?: AdminUser }>("/api/admin/me"),
  changeAdminPassword: (currentPassword: string, newPassword: string) =>
    request<{ success: boolean; message: string }>(
      "/api/admin/password",
      jsonInit("POST", { current_password: currentPassword, new_password: newPassword }),
    ),

  // Admin users
  listAdminUsers: () => request<{ users: AdminUser[] }>("/api/admin/users"),
  createAdminUser: (payload: {
    username: string;
    display_name: string;
    role: Exclude<UserRole, "super_admin">;
    password: string;
  }) =>
    request<{ success: boolean; message: string; user: AdminUser }>(
      "/api/admin/users",
      jsonInit("POST", payload),
    ),
  updateAdminUser: (
    id: number,
    payload: {
      display_name?: string;
      role?: Exclude<UserRole, "super_admin">;
      is_active?: boolean;
      password?: string;
    },
  ) =>
    request<{ success: boolean; message: string; user: AdminUser }>(
      `/api/admin/users/${id}`,
      jsonInit("PUT", payload),
    ),
  deleteAdminUser: (id: number) =>
    request<{ success: boolean; message: string }>(`/api/admin/users/${id}`, {
      method: "DELETE",
    }),

  // Admin config
  getAdminConfig: () => request<AdminSiteConfig>("/api/admin/config"),
  updateAdminConfig: (payload: Partial<AdminSiteConfig>) =>
    request<{ success: boolean; message: string; config: AdminSiteConfig }>(
      "/api/admin/config",
      jsonInit("PUT", payload),
    ),
  uploadLogo: (file: File) => {
    const fd = new FormData();
    fd.append("file", file);
    return request<{ success: boolean; logo_url: string }>("/api/admin/config/logo", {
      method: "POST",
      body: fd,
    });
  },
  deleteLogo: () => request<{ success: boolean }>("/api/admin/config/logo", { method: "DELETE" }),
  syncGlobalRules: (payload?: Partial<AdminSiteConfig>) =>
    request<{
      success: boolean;
      updated: number;
      skipped: number;
      message: string;
      config: AdminSiteConfig;
    }>("/api/admin/config/sync-rules", payload ? jsonInit("POST", payload) : { method: "POST" }),

  // Categories
  listCategories: () => request<{ categories: Category[] }>("/api/admin/categories"),
  createCategory: (payload: Record<string, unknown>) =>
    request<{ success: boolean; message: string; category: Category }>(
      "/api/admin/categories",
      jsonInit("POST", payload),
    ),
  updateCategory: (id: number, payload: Record<string, unknown>) =>
    request<{ success: boolean; message: string; category: Category }>(
      `/api/admin/categories/${id}`,
      jsonInit("PUT", payload),
    ),
  deleteCategory: (id: number, force = false) =>
    request<{ success: boolean; message: string }>(
      `/api/admin/categories/${id}${force ? "?force=true" : ""}`,
      { method: "DELETE" },
    ),

  // Participants
  listParticipants: (categoryId?: number) =>
    request<{ participants: Participant[] }>(
      categoryId ? `/api/admin/participants?category_id=${categoryId}` : "/api/admin/participants",
    ),
  createParticipant: (payload: Record<string, unknown>) =>
    request<{ success: boolean; message: string; participant: Participant }>(
      "/api/admin/participants",
      jsonInit("POST", payload),
    ),
  updateParticipant: (id: number, payload: Record<string, unknown>) =>
    request<{ success: boolean; message: string; participant: Participant }>(
      `/api/admin/participants/${id}`,
      jsonInit("PUT", payload),
    ),
  deleteParticipant: (id: number, force = false) =>
    request<{ success: boolean; message: string }>(
      `/api/admin/participants/${id}${force ? "?force=true" : ""}`,
      { method: "DELETE" },
    ),
  importParticipantsExcel: (file: File) => {
    const fd = new FormData();
    fd.append("file", file);
    return request<{ success: boolean; message: string }>("/api/admin/participants/import", {
      method: "POST",
      body: fd,
    });
  },
  importParticipantsJSON: (
    participants: Array<{
      category: string;
      name: string;
      order?: number;
      unit?: string;
      description?: string;
      remark?: string;
    }>,
  ) =>
    request<{ success: boolean; message: string }>(
      "/api/admin/participants/import",
      jsonInit("POST", { participants }),
    ),

  // Judges
  listJudges: () => request<{ judges: Judge[] }>("/api/admin/judges"),
  createJudges: (payload: { names?: string[]; count?: number; prefix?: string }) =>
    request<{ success: boolean; count: number; judges: Judge[]; message: string }>(
      "/api/admin/judges",
      jsonInit("POST", payload),
    ),
  updateJudge: (id: number, payload: Record<string, unknown>) =>
    request<{ success: boolean; message: string; judge: Judge }>(
      `/api/admin/judges/${id}`,
      jsonInit("PUT", payload),
    ),
  deleteJudge: (id: number, force = false) =>
    request<{ success: boolean; message: string }>(
      `/api/admin/judges/${id}${force ? "?force=true" : ""}`,
      { method: "DELETE" },
    ),
  batchJudgePermissions: (
    judgeIds: number[],
    allowedCategoryIds: number[],
    allCategoriesAllowed?: boolean,
  ) =>
    request<{ success: boolean; count: number; message: string }>(
      "/api/admin/judges/batch-permissions",
      jsonInit("POST", {
        judge_ids: judgeIds,
        allowed_category_ids: allowedCategoryIds,
        ...(allCategoriesAllowed !== undefined
          ? { all_categories_allowed: allCategoriesAllowed }
          : {}),
      }),
    ),
  batchJudgeStatus: (judgeIds: number[], isActive: boolean) =>
    request<{ success: boolean; message: string }>(
      "/api/admin/judges/batch-status",
      jsonInit("POST", { judge_ids: judgeIds, is_active: isActive }),
    ),

  // Scores, submissions & clear
  getScores: () => request<ScoreboardSnapshot>("/api/admin/scores"),
  resetSubmission: (judgeId: number, categoryId: number) =>
    request<{ success: boolean; message: string }>(
      `/api/admin/submissions?judge_id=${judgeId}&category_id=${categoryId}`,
      { method: "DELETE" },
    ),
  dangerClear: (target: "submissions" | "participants" | "judges" | "categories", password: string) =>
    request<{ success: boolean; message: string }>(
      "/api/admin/clear",
      jsonInit("POST", { target, password }),
    ),
};
