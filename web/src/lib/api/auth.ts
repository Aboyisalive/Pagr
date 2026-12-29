// SPDX-License-Identifier: AGPL-3.0-only
import { api, CSRF_HEADER, CSRF_VALUE, unwrap, type User } from "./client";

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

export const meQueryKey = ["me"] as const;
