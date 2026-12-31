// SPDX-License-Identifier: AGPL-3.0-only
import {
  ApiProblemError,
  CSRF_HEADER,
  CSRF_VALUE,
  type Problem,
} from "./client";
import type { Note } from "./notes";
import type { Source } from "./sources";

/**
 * Voice capture API (Phase 1C, flag-gated server-side). Multipart
 * like addSource: never set Content-Type by hand, the browser adds
 * the boundary. A network failure rejects with a TypeError from
 * fetch (the offline queue keys off that); a server rejection is an
 * ApiProblemError and must be shown, never queued.
 */

export interface VoiceCaptureInput {
  audio: Blob;
  mimeType: string;
  durationMs: number;
  title: string;
  transcript: string;
}

const EXTENSIONS: Record<string, string> = {
  "audio/webm": "webm",
  "audio/ogg": "ogg",
  "audio/mp4": "m4a",
  "audio/x-m4a": "m4a",
  "audio/mpeg": "mp3",
  "audio/wav": "wav",
  "audio/x-wav": "wav",
};

function voiceForm(input: VoiceCaptureInput): FormData {
  const form = new FormData();
  const ext = EXTENSIONS[input.mimeType] ?? "webm";
  form.set(
    "file",
    new File([input.audio], `voice-note.${ext}`, { type: input.mimeType }),
  );
  form.set("duration_ms", String(Math.round(input.durationMs)));
  if (input.title.trim()) form.set("title", input.title.trim());
  if (input.transcript) form.set("text", input.transcript);
  return form;
}

async function postVoice<T>(url: string, form: FormData): Promise<T> {
  const response = await fetch(url, {
    method: "POST",
    credentials: "include",
    headers: { [CSRF_HEADER]: CSRF_VALUE },
    body: form,
  });
  if (!response.ok) {
    const problem = (await response.json().catch(() => undefined)) as
      | Problem
      | undefined;
    throw new ApiProblemError(response.status, problem);
  }
  return (await response.json()) as T;
}

export async function createVoiceNote(
  notebookId: string,
  input: VoiceCaptureInput,
): Promise<Note> {
  return postVoice<Note>(
    `/api/v1/notebooks/${encodeURIComponent(notebookId)}/voice-notes`,
    voiceForm(input),
  );
}

export async function createVoiceSource(
  notebookId: string,
  input: VoiceCaptureInput,
): Promise<Source> {
  const form = voiceForm(input);
  form.set("type", "voice");
  return postVoice<Source>(
    `/api/v1/notebooks/${encodeURIComponent(notebookId)}/sources`,
    form,
  );
}

/** True when the save never reached the server (offline, DNS, …). */
export function isNetworkFailure(error: unknown): boolean {
  return error instanceof TypeError;
}
