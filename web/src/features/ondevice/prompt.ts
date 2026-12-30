// SPDX-License-Identifier: AGPL-3.0-only
import type { Citation } from "@/lib/api/chat";
import { languageName } from "@/lib/languages";

/**
 * Short prompts for the on-device path (plan 6.2): chunks capped near
 * 500 tokens, at most 3-4 of them, history about 2 turns, so the
 * whole request stays inside a 4,096-token context with room to
 * answer. The same caps apply to a local endpoint, whose context is
 * unknown.
 */
export const MAX_CONTEXT_CHUNKS = 4;
export const CHUNK_TOKEN_CAP = 500;
export const HISTORY_TURNS = 2;
const CHARS_PER_TOKEN = 4;
const HISTORY_CHAR_CAP = 600;

export interface PromptSection {
  n: number;
  sourceTitle: string;
  text: string;
}

export interface ChatTurn {
  role: "user" | "assistant";
  content: string;
}

export interface BrowserChatMessage {
  role: "system" | "user" | "assistant";
  content: string;
}

export function trimToTokens(text: string, tokens: number): string {
  const cap = tokens * CHARS_PER_TOKEN;
  const trimmed = text.trim();
  return trimmed.length <= cap
    ? trimmed
    : `${trimmed.slice(0, cap).trimEnd()}…`;
}

/** Cap sections to 3-4 chunks of ~500 tokens each. */
export function capSections(sections: PromptSection[]): PromptSection[] {
  return sections
    .slice(0, MAX_CONTEXT_CHUNKS)
    .map((s) => ({ ...s, text: trimToTokens(s.text, CHUNK_TOKEN_CAP) }))
    .filter((s) => s.text.length > 0);
}

/** Last ~2 turns, each trimmed, oldest first. */
export function capHistory(history: ChatTurn[]): ChatTurn[] {
  return history
    .slice(-HISTORY_TURNS * 2)
    .map((turn) => ({
      role: turn.role,
      content: trimToTokens(turn.content, HISTORY_CHAR_CAP / CHARS_PER_TOKEN),
    }))
    .filter((turn) => turn.content.length > 0);
}

export function buildCitedMessages(input: {
  question: string;
  sections: PromptSection[];
  history?: ChatTurn[];
  selectionText?: string;
  language?: string;
}): BrowserChatMessage[] {
  const sections = capSections(input.sections);
  const context =
    sections.length > 0
      ? sections
          .map((s) => `[${s.n}] (${s.sourceTitle})\n${s.text}`)
          .join("\n\n")
      : "";
  const system = [
    "You answer questions about the user's own sources in PaGR.",
    "Answer only from the numbered sources below. Cite every claim with its [n] marker.",
    "If the sources do not contain the answer, say so plainly instead of guessing.",
    "Keep the answer short and clear.",
    input.language
      ? `Write in ${languageName(input.language)}. Keep citation markers unchanged.`
      : "",
    context ? `\nSources:\n${context}` : "\nNo sources were retrieved.",
  ]
    .filter(Boolean)
    .join("\n");
  const question = input.selectionText
    ? `About this passage: "${trimToTokens(input.selectionText, 250)}"\n\n${input.question}`
    : input.question;
  return [
    { role: "system", content: system },
    ...capHistory(input.history ?? []),
    { role: "user", content: question },
  ];
}

export function buildGenerationMessages(input: {
  instruction: string;
  sections: PromptSection[];
  language?: string;
}): BrowserChatMessage[] {
  const sections = capSections(input.sections);
  const context = sections
    .map((s) => `[${s.n}] (${s.sourceTitle})\n${s.text}`)
    .join("\n\n");
  return [
    {
      role: "system",
      content: [
        "You write short study material from the user's own sources in PaGR.",
        "Use only the numbered sources. Cite claims with [n] markers.",
        "Keep it tight; this runs on a small on-device model.",
        input.language
          ? `Write in ${languageName(input.language)}. Keep citation markers unchanged.`
          : "",
        context ? `\nSources:\n${context}` : "",
      ]
        .filter(Boolean)
        .join("\n"),
    },
    { role: "user", content: input.instruction },
  ];
}

/** Keep only citations the answer actually markers, in marker order. */
export function citedOnly(answer: string, citations: Citation[]): Citation[] {
  const used = new Set<number>();
  for (const match of answer.matchAll(/\[(\d+)\]/g)) {
    used.add(Number(match[1]));
  }
  const kept = citations.filter((c) => used.has(c.n));
  return kept.length > 0 ? kept : citations;
}

/** Some small models emit <think>…</think>; never show or save it. */
export function stripThink(text: string): string {
  return text
    .replace(/<think>[\s\S]*?<\/think>/g, "")
    .replace(/<think>[\s\S]*$/, "")
    .trimStart();
}
