// SPDX-License-Identifier: AGPL-3.0-only
import type { Citation } from "@/lib/api/chat";
import {
  fetchGenerationContext,
  retrieveForDevice,
  saveClientMessage,
  saveClientOutput,
  saveClientSummary,
} from "@/lib/api/clientGeneration";
import type { MarkdownOutputKind, NotebookOutput } from "@/lib/api/outputs";
import type { TextAnchor } from "@/lib/highlight/match";
import type { LocalEndpointConfig } from "@/store/ui";

import { streamOnDevice, type LoadProgress } from "./engine";
import {
  buildCitedMessages,
  buildGenerationMessages,
  citedOnly,
  stripThink,
  type BrowserChatMessage,
  type ChatTurn,
  type PromptSection,
} from "./prompt";

/**
 * Browser-side generation for the on-device model and the Advanced
 * local endpoint. Both share the short-prompt caps; retrieval and
 * saving still go through the server (plan 5.1: this is not an
 * offline mode), and the server never calls a provider for them.
 */
export type BrowserEngine =
  | { kind: "on-device"; modelId: string }
  | { kind: "local-endpoint"; config: LocalEndpointConfig };

export function browserEngineModel(engine: BrowserEngine): string {
  return engine.kind === "on-device" ? engine.modelId : engine.config.model;
}

async function streamLocalEndpoint(
  config: LocalEndpointConfig,
  messages: BrowserChatMessage[],
  options: {
    maxTokens?: number;
    signal: AbortSignal;
    onToken: (text: string) => void;
  },
): Promise<string> {
  const response = await fetch(`${config.baseUrl}/chat/completions`, {
    method: "POST",
    headers: {
      "content-type": "application/json",
      ...(config.apiKey
        ? { authorization: `Bearer ${config.apiKey}` }
        : {}),
    },
    body: JSON.stringify({
      model: config.model,
      messages,
      stream: true,
      temperature: 0.3,
      max_tokens: options.maxTokens ?? 512,
    }),
    signal: options.signal,
  });
  if (!response.ok || !response.body) {
    throw new Error(`Local endpoint answered ${response.status}`);
  }
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  let answer = "";
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    buffer += decoder.decode(value, { stream: true });
    const lines = buffer.split("\n");
    buffer = lines.pop() ?? "";
    for (const line of lines) {
      const trimmed = line.trim();
      if (!trimmed.startsWith("data:")) continue;
      const data = trimmed.slice(5).trim();
      if (data === "[DONE]") continue;
      try {
        const parsed = JSON.parse(data) as {
          choices?: { delta?: { content?: string } }[];
        };
        const text = parsed.choices?.[0]?.delta?.content ?? "";
        if (text) {
          answer += text;
          options.onToken(text);
        }
      } catch {
        /* keep-alive or partial line */
      }
    }
  }
  return answer;
}

export async function streamBrowser(
  engine: BrowserEngine,
  messages: BrowserChatMessage[],
  options: {
    maxTokens?: number;
    signal: AbortSignal;
    onToken: (text: string) => void;
    onLoadProgress?: (progress: LoadProgress) => void;
  },
): Promise<string> {
  const raw =
    engine.kind === "on-device"
      ? await streamOnDevice(engine.modelId, messages, options)
      : await streamLocalEndpoint(engine.config, messages, options);
  return stripThink(raw);
}

interface ContextResult {
  sections: PromptSection[];
  citations: Citation[];
}

/**
 * Cited context for a question: hybrid retrieval first (on-device
 * budget server-side), falling back to generation-context sections
 * when retrieval is not configured (503) on this deployment.
 */
export async function questionContext(input: {
  notebookId: string;
  question: string;
  sourceIds: string[];
  selection?: { text: string; source_id?: string; anchor?: TextAnchor };
}): Promise<ContextResult> {
  try {
    const retrieved = await retrieveForDevice({
      notebookId: input.notebookId,
      query: input.question,
      sourceIds: input.sourceIds,
      selection: input.selection,
    });
    const byChunk = new Map(
      retrieved.citations.items.map((c) => [c.chunk_id, c]),
    );
    const sections = retrieved.chunks
      .map((chunk) => {
        const citation = byChunk.get(chunk.chunk_id);
        return citation
          ? {
              n: citation.n,
              sourceTitle: chunk.source_title,
              text: chunk.text,
            }
          : undefined;
      })
      .filter((s): s is PromptSection => Boolean(s));
    if (sections.length > 0) {
      return { sections, citations: retrieved.citations.items };
    }
  } catch {
    /* fall through to generation-context */
  }
  const context = await fetchGenerationContext({
    notebookId: input.notebookId,
    sourceIds: input.sourceIds,
    maxTokens: 1800,
  });
  return {
    sections: context.sections.map((s) => ({
      n: s.n,
      sourceTitle: s.source_title,
      text: s.text,
    })),
    citations: context.citations.items,
  };
}

export async function answerOnDevice(input: {
  engine: BrowserEngine;
  notebookId: string;
  chatId: string;
  question: string;
  sourceIds: string[];
  history: ChatTurn[];
  selection?: { text: string; source_id?: string; anchor?: TextAnchor };
  language?: string;
  signal: AbortSignal;
  onToken: (text: string) => void;
  onCitations: (citations: Citation[]) => void;
  onLoadProgress?: (progress: LoadProgress) => void;
}): Promise<{ answer: string; citations: Citation[]; mockedSave: boolean }> {
  const { sections, citations } = await questionContext(input);
  const messages = buildCitedMessages({
    question: input.question,
    sections,
    history: input.history,
    selectionText: input.selection?.text,
    language: input.language,
  });
  let streamed = "";
  const answer = await streamBrowser(input.engine, messages, {
    signal: input.signal,
    onLoadProgress: input.onLoadProgress,
    onToken: (text) => {
      streamed += text;
      input.onToken(stripThink(streamed));
    },
  });
  const cited = citedOnly(answer, citations);
  input.onCitations(cited);
  const { mocked } = await saveClientMessage({
    chatId: input.chatId,
    userContent: input.question,
    assistantContent: answer,
    citations: cited,
    model: browserEngineModel(input.engine),
    selection: input.selection,
  });
  return { answer, citations: cited, mockedSave: mocked };
}

// Same structures as the server generators (Phase 10), shortened
// for a small on-device model.
const OUTPUT_INSTRUCTIONS: Record<MarkdownOutputKind, string> = {
  summary:
    "Write a summary in Markdown: ## Overview, ## Key ideas in logical order, ## Conclusion. Cite with [n] markers.",
  study_guide:
    "Write a study guide in Markdown with four sections: ## Key concepts, ## Glossary, ## Review questions (open-ended, no answers), ## Things to revisit. Cite with [n] markers.",
  faq: "Write a FAQ in Markdown: 8 questions as ## headings ending in a question mark, each with a short direct answer. Cite with [n] markers.",
  briefing:
    "Write a briefing in Markdown: a # title, ## Executive summary, ## Key points, ## Open questions. Cite with [n] markers.",
};

export async function generateOutputOnDevice(input: {
  engine: BrowserEngine;
  notebookId: string;
  kind: MarkdownOutputKind;
  title: string;
  language?: string;
  focus?: string;
  sourceIds: string[];
  signal: AbortSignal;
  onToken: (body: string) => void;
  onLoadProgress?: (progress: LoadProgress) => void;
}): Promise<{ output: NotebookOutput; mocked: boolean }> {
  const context = await fetchGenerationContext({
    notebookId: input.notebookId,
    sourceIds: input.sourceIds,
    maxTokens: 1800,
  });
  const messages = buildGenerationMessages({
    instruction:
      OUTPUT_INSTRUCTIONS[input.kind] +
      (input.focus ? ` Focus: ${input.focus}` : ""),
    sections: context.sections.map((s) => ({
      n: s.n,
      sourceTitle: s.source_title,
      text: s.text,
    })),
    language: input.language,
  });
  let streamed = "";
  const body = await streamBrowser(input.engine, messages, {
    maxTokens: 900,
    signal: input.signal,
    onLoadProgress: input.onLoadProgress,
    onToken: (text) => {
      streamed += text;
      input.onToken(stripThink(streamed));
    },
  });
  if (!body.trim()) throw new Error("Empty generation");
  return saveClientOutput({
    notebookId: input.notebookId,
    kind: input.kind,
    title: input.title,
    language: input.language,
    focus: input.focus,
    body: body.trim(),
    citations: citedOnly(body, context.citations.items),
    sourceIds: input.sourceIds,
    model: browserEngineModel(input.engine),
  });
}

export function parseSummaryReply(text: string): {
  summary: string;
  keyTopics: string[];
} {
  const jsonMatch = /\{[\s\S]*\}/.exec(text);
  if (jsonMatch) {
    try {
      const parsed = JSON.parse(jsonMatch[0]) as {
        summary?: unknown;
        key_topics?: unknown;
      };
      if (typeof parsed.summary === "string" && parsed.summary.trim()) {
        return {
          summary: parsed.summary.trim(),
          keyTopics: Array.isArray(parsed.key_topics)
            ? parsed.key_topics.filter(
                (topic): topic is string => typeof topic === "string",
              )
            : [],
        };
      }
    } catch {
      /* fall through to plain text */
    }
  }
  return { summary: text.trim(), keyTopics: [] };
}

export async function summariseSourceOnDevice(input: {
  engine: BrowserEngine;
  notebookId: string;
  sourceId: string;
  language?: string;
  signal: AbortSignal;
  onLoadProgress?: (progress: LoadProgress) => void;
}): Promise<{ summary: string; keyTopics: string[]; mocked: boolean }> {
  const context = await fetchGenerationContext({
    notebookId: input.notebookId,
    sourceIds: [input.sourceId],
    maxTokens: 1800,
  });
  const messages = buildGenerationMessages({
    instruction:
      'Summarise this source. Reply with only JSON: {"summary": string, "key_topics": [string]}.',
    sections: context.sections.map((s) => ({
      n: s.n,
      sourceTitle: s.source_title,
      text: s.text,
    })),
    language: input.language,
  });
  const reply = await streamBrowser(input.engine, messages, {
    maxTokens: 512,
    signal: input.signal,
    onLoadProgress: input.onLoadProgress,
    onToken: () => {},
  });
  const { summary, keyTopics } = parseSummaryReply(reply);
  if (!summary) throw new Error("Empty summary");
  const { mocked } = await saveClientSummary({
    sourceId: input.sourceId,
    summary,
    keyTopics,
    model: browserEngineModel(input.engine),
  });
  return { summary, keyTopics, mocked };
}
