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

export async function signUp(input: SignUpInput): Promise<User> {
  return unwrap(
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
}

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
  unwrap(
    await api.DELETE("/api/v1/me", { ...csrfParams, body: { password } }),
  );
}

export const meQueryKey = ["me"] as const;
