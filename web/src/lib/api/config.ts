// SPDX-License-Identifier: AGPL-3.0-only
import { api, ApiProblemError, unwrap } from "./client";
import type { components } from "./schema";

export type AppConfig = components["schemas"]["AppConfig"];

export const appConfigQueryKey = ["app-config"] as const;

/**
 * MOCK fallback (plan 6.2): deployments without GET /api/v1/config
 * yet get conservative flags — ChatGPT "coming soon", the rest on —
 * and `mocked: true` so the UI/code can tell. The endpoint exists in
 * this repo's backend; this only covers older servers.
 */
export const MOCK_APP_CONFIG: AppConfig & { mocked: true } = {
  chatgpt_sign_in: "coming_soon",
  openrouter_sign_in: true,
  meta: "preview",
  on_device: true,
  advanced_endpoints: true,
  voice_capture: false,
  camera_capture: false,
  study_generation: false,
  mocked: true,
};

export type AppConfigResult = AppConfig & { mocked?: boolean };

export async function fetchAppConfig(): Promise<AppConfigResult> {
  try {
    return unwrap(await api.GET("/api/v1/config"));
  } catch (err) {
    if (err instanceof ApiProblemError && err.status === 404) {
      return MOCK_APP_CONFIG;
    }
    throw err;
  }
}
