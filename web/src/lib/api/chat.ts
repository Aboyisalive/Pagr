// SPDX-License-Identifier: AGPL-3.0-only
import type { TextAnchor } from "@/lib/highlight/match";
import {
  api,
  ApiProblemError,
  CSRF_HEADER,
  CSRF_VALUE,
  listPageQuery,
  unwrap,
  type ListPageParams,
  type Problem,
} from "./client";
import type { components } from "./schema";

export type Chat = components["schemas"]["Chat"];
export type Message = components["schemas"]["Message"];
export type Citation = components["schemas"]["Citation"];
export type WebCitation = components["schemas"]["WebCitation"];
export type AnswerBasis = components["schemas"]["AnswerBasis"];

const csrf = { header: { [CSRF_HEADER]: CSRF_VALUE } };

export const chatsQueryKey = (notebookId: string) =>
  ["notebooks", notebookId, "chats"] as const;
export const messagesQueryKey = (chatId: string) =>
  ["chats", chatId, "messages"] as const;

export async function listChats(
  notebookId: string,
  page?: ListPageParams,
): Promise<Chat[]> {
  const data = unwrap(
    await api.GET("/api/v1/notebooks/{id}/chats", {
      params: { path: { id: notebookId }, query: listPageQuery(page) },
    }),
  );
  return data.items;
}

export async function createChat(
  notebookId: string,
  title?: string,
): Promise<Chat> {
  return unwrap(
    await api.POST("/api/v1/notebooks/{id}/chats", {
      params: { ...csrf, path: { id: notebookId } },
      body: title ? { title } : {},
    }),
  );
}

export async function deleteChat(id: string): Promise<void> {
  unwrap(
    await api.DELETE("/api/v1/chats/{id}", {
      params: { ...csrf, path: { id } },
    }),
  );
}

/** A passage selected in the source viewer (specific replying). */
export interface ChatSelection {
  text: string;
  source_id?: string;
  anchor?: TextAnchor;
}

export async function listMessages(
  chatId: string,
  page?: ListPageParams,
): Promise<Message[]> {
  const data = unwrap(
    await api.GET("/api/v1/chats/{id}/messages", {
      params: { path: { id: chatId }, query: listPageQuery(page) },
    }),
  );
  return data.items;
}

export interface ChatDone {
  message_id: string;
  user_message_id: string;
  model?: string;
  connection_id?: string;
  tokens_in?: number;
  tokens_out?: number;
  grounded?: boolean;
  not_from_sources?: boolean;
  answer_basis?: AnswerBasis;
  web_checked?: boolean;
  from_web?: boolean;
  web_unavailable?: boolean;
}

export interface ChatStreamHandlers {
  onToken: (text: string) => void;
  onCitations: (citations: Citation[], webCitations: WebCitation[]) => void;
  onDone: (done: ChatDone) => void;
}

export class ChatStreamError extends Error {
  readonly code: string;
  constructor(code: string, message: string) {
    super(message);
    this.name = "ChatStreamError";
    this.code = code;
  }
}

export interface SseEvent {
  event: string;
  data: string;
}

/**
 * Incremental SSE parser: feed decoded chunks, get complete events
 * back plus the unconsumed remainder. Handles \n and \r\n framing
 * and multi-line data fields.
 */
export function parseSseChunk(
  buffer: string,
  chunk: string,
): { events: SseEvent[]; rest: string } {
  const text = buffer + chunk;
  const events: SseEvent[] = [];
  let rest = text;
  for (;;) {
    const match = /\r?\n\r?\n/.exec(rest);
    if (!match) break;
    const block = rest.slice(0, match.index);
    rest = rest.slice(match.index + match[0].length);
    let event = "message";
    const dataLines: string[] = [];
    for (const line of block.split(/\r?\n/)) {
      if (line.startsWith("event:")) event = line.slice(6).trim();
      else if (line.startsWith("data:")) dataLines.push(line.slice(5).trim());
    }
    if (dataLines.length > 0) {
      events.push({ event, data: dataLines.join("\n") });
    }
  }
  return { events, rest };
}

function dispatch(event: SseEvent, handlers: ChatStreamHandlers): void {
  let payload: unknown;
  try {
    payload = JSON.parse(event.data);
  } catch {
    return;
  }
  const record = payload as Record<string, unknown>;
  switch (event.event) {
    case "token":
      if (typeof record.text === "string") handlers.onToken(record.text);
      break;
    case "citations": {
      const items = Array.isArray(record.items)
        ? record.items
        : Array.isArray(payload)
          ? payload
          : [];
      const webItems = Array.isArray(record.web_items) ? record.web_items : [];
      handlers.onCitations(items as Citation[], webItems as WebCitation[]);
      break;
    }
    case "done":
      handlers.onDone(record as unknown as ChatDone);
      break;
    case "error":
      throw new ChatStreamError(
        typeof record.code === "string" ? record.code : "upstream_error",
        typeof record.message === "string"
          ? record.message
          : "The model could not answer.",
      );
    default:
      break;
  }
}

/**
 * Ask a question and stream the cited answer. fetch (not
 * EventSource) because this is a POST with a JSON body, the session
 * cookie, and the CSRF header. Abort via `signal` for Stop.
 */
export async function streamChatMessage(
  chatId: string,
  input: {
    content: string;
    sourceIds?: string[];
    connectionId?: string;
    model?: string;
    language?: string;
    selection?: ChatSelection;
  },
  handlers: ChatStreamHandlers,
  signal: AbortSignal,
): Promise<void> {
  const response = await fetch(
    `/api/v1/chats/${encodeURIComponent(chatId)}/messages`,
    {
      method: "POST",
      credentials: "include",
      headers: {
        "content-type": "application/json",
        [CSRF_HEADER]: CSRF_VALUE,
      },
      body: JSON.stringify({
        content: input.content,
        ...(input.sourceIds && input.sourceIds.length > 0
          ? { source_ids: input.sourceIds }
          : {}),
        ...(input.connectionId ? { connection_id: input.connectionId } : {}),
        ...(input.model ? { model: input.model } : {}),
        ...(input.language ? { language: input.language } : {}),
        ...(input.selection ? { selection: input.selection } : {}),
      }),
      signal,
    },
  );

  if (!response.ok || !response.body) {
    const problem = (await response.json().catch(() => undefined)) as
      | Problem
      | undefined;
    throw new ApiProblemError(response.status, problem);
  }

  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    const parsed = parseSseChunk(
      buffer,
      decoder.decode(value, { stream: true }),
    );
    buffer = parsed.rest;
    for (const event of parsed.events) dispatch(event, handlers);
  }
  const tail = parseSseChunk(buffer, decoder.decode());
  for (const event of tail.events) dispatch(event, handlers);
}
