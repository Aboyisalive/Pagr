// SPDX-License-Identifier: AGPL-3.0-only
import {
  ApiProblemError,
  CSRF_HEADER,
  CSRF_VALUE,
  type Problem,
} from "./client";
import type { components } from "./schema";

export type CaptureOCRResult = components["schemas"]["CaptureOCRResponse"];
export type CaptureOCRWord = components["schemas"]["CaptureOCRWord"];
export type CaptureResult = components["schemas"]["CaptureResponse"];

/**
 * Camera capture API (Phase 1B, docs/CAPTURE.md; flag-gated
 * server-side by PAGR_FEATURE_CAPTURE_ENABLED + OCR). Multipart
 * like voice: never set Content-Type by hand. A network failure
 * rejects with a TypeError from fetch (the offline queue keys off
 * that); a server rejection is an ApiProblemError, shown not queued.
 */

export interface CapturePageInput {
  image: Blob;
  mimeType: string;
  text: string;
  confidence?: number;
}

export interface CaptureInput {
  clientId: string;
  saveAs: "note" | "source";
  title: string;
  pages: CapturePageInput[];
}

const EXTENSIONS: Record<string, string> = {
  "image/jpeg": "jpg",
  "image/png": "png",
  "image/webp": "webp",
};

function pageFile(page: CapturePageInput, index: number): File {
  const ext = EXTENSIONS[page.mimeType] ?? "jpg";
  return new File([page.image], `page-${index + 1}.${ext}`, {
    type: page.mimeType,
  });
}

async function postCapture<T>(url: string, form: FormData): Promise<T> {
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

/** OCR one page image; nothing is stored server-side. */
export async function ocrCapturePage(
  notebookId: string,
  image: Blob,
  mimeType: string,
): Promise<CaptureOCRResult> {
  const form = new FormData();
  form.set("file", pageFile({ image, mimeType, text: "" }, 0));
  return postCapture<CaptureOCRResult>(
    `/api/v1/notebooks/${encodeURIComponent(notebookId)}/captures/ocr`,
    form,
  );
}

/**
 * Save a reviewed multi-page capture as a note or citable source.
 * Idempotent on clientId: replaying the same payload after a lost
 * response returns the existing capture (200) without duplicating.
 */
export async function createCapture(
  notebookId: string,
  input: CaptureInput,
): Promise<CaptureResult> {
  const form = new FormData();
  form.set("client_id", input.clientId);
  form.set("save_as", input.saveAs);
  if (input.title.trim()) form.set("title", input.title.trim());
  input.pages.forEach((page, index) => {
    form.append("files[]", pageFile(page, index));
    form.append("texts[]", page.text);
    form.append(
      "confidences[]",
      page.confidence === undefined ? "" : String(page.confidence),
    );
  });
  return postCapture<CaptureResult>(
    `/api/v1/notebooks/${encodeURIComponent(notebookId)}/captures`,
    form,
  );
}

/** Original page image URL for a saved capture (view role). */
export function capturePageFileUrl(captureId: string, page: number): string {
  return `/api/v1/captures/${encodeURIComponent(captureId)}/pages/${page}/file`;
}
