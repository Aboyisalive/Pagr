// SPDX-License-Identifier: AGPL-3.0-only
import { api, CSRF_HEADER, CSRF_VALUE, unwrap, type User } from "./client";
import type { components } from "./schema";

export type AccountExport = components["schemas"]["AccountExport"];

/*
 * The CSRF header is a required parameter in the OpenAPI contract, so it
 * is passed explicitly here; the client middleware also adds it to any
 * mutating request as a safety net.
 */
const csrfParams = { params: { header: { [CSRF_HEADER]: CSRF_VALUE } } };

export interface SignUpInput {
  email: string;
  password: string;
  displayName?: string;
}

/** Signup result (Stage 0.4): the user plus the plain recovery codes,
 * which the server returns exactly once and never stores. */
export interface SignUpResult {
  user: User;
  recoveryCodes: string[];
}

export async function signUp(input: SignUpInput): Promise<SignUpResult> {
  const data = unwrap(
    await api.POST("/api/v1/auth/signup", {
      ...csrfParams,
      body: {
        email: input.email,
        password: input.password,
        ui_language: "en",
        ...(input.displayName ? { display_name: input.displayName } : {}),
      },
    }),
  );
  return { user: data.user, recoveryCodes: data.recovery_codes };
}

/** Unused-recovery-code count for the signed-in user (Stage 0.4). */
export async function fetchRecoveryCodeStatus(): Promise<{
  remaining: number;
}> {
  return unwrap(await api.GET("/api/v1/me/recovery-codes"));
}

/**
 * Generate a fresh recovery-code set (Stage 0.4). The current password
 * must verify (401 keeps the existing codes valid). The plain codes
 * are returned exactly once.
 */
export async function generateRecoveryCodes(password: string): Promise<{
  recoveryCodes: string[];
  remaining: number;
}> {
  const data = unwrap(
    await api.POST("/api/v1/me/recovery-codes", {
      ...csrfParams,
      body: { password },
    }),
  );
  return { recoveryCodes: data.recovery_codes, remaining: data.remaining };
}

/**
 * Reset a forgotten password with a single-use recovery code
 * (Stage 0.4). No session is needed; failures are uniform 401s from
 * the API. Success revokes every session server-side (204).
 */
export async function resetPassword(
  email: string,
  code: string,
  newPassword: string,
): Promise<void> {
  unwrap(
    await api.POST("/api/v1/auth/reset-password", {
      ...csrfParams,
      body: { email, recovery_code: code, new_password: newPassword },
    }),
  );
}

export const recoveryCodeStatusQueryKey = ["recovery-codes"] as const;

export async function signIn(email: string, password: string): Promise<User> {
  return unwrap(
    await api.POST("/api/v1/auth/login", {
      ...csrfParams,
      body: { email, password },
    }),
  );
}

export async function signOut(): Promise<void> {
  unwrap(await api.POST("/api/v1/auth/logout", { ...csrfParams }));
}

export async function fetchMe(): Promise<User> {
  return unwrap(await api.GET("/api/v1/me"));
}

/** Update profile settings, e.g. auto_summarize (Phase 11). */
export async function updateMe(input: {
  auto_summarize?: boolean;
  display_name?: string;
}): Promise<User> {
  return unwrap(await api.PATCH("/api/v1/me", { ...csrfParams, body: input }));
}

/**
 * JSON export of the signed-in user's data (Phase 12): owned
 * notebooks with sources, notes, highlights, outputs and chats.
 * Connections and credentials are never included.
 */
export async function exportAccountData(): Promise<AccountExport> {
  return unwrap(await api.GET("/api/v1/me/export"));
}

/**
 * Delete the signed-in user's account (Phase 12). The current
 * password must verify server-side; a wrong password is a 401 and
 * deletes nothing. Success is 204 and clears the session cookie.
 */
export async function deleteAccount(password: string): Promise<void> {
  unwrap(await api.DELETE("/api/v1/me", { ...csrfParams, body: { password } }));
}

export const meQueryKey = ["me"] as const;
