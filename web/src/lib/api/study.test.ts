// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";

import { parseStudyReply } from "@/features/ondevice/generate";
import { flashcardsToCsv, type StudyItem } from "./study";

function card(prompt: string, answer: string): StudyItem {
  return {
    id: prompt,
    output_id: "out-1",
    notebook_id: "nb-1",
    position: 0,
    type: "flashcard",
    prompt,
    answer,
    choices: [],
    correct_index: null,
    explanation: "",
    citations: [],
    known: null,
    created_at: "2026-12-31T00:00:00Z",
    updated_at: "2026-12-31T00:00:00Z",
  } as StudyItem;
}

describe("flashcardsToCsv", () => {
  it("quotes fields and tags the deck for Anki import", () => {
    const csv = flashcardsToCsv(
      [card('What is "ATP"?', "Energy, currency")],
      "Bio Flashcards — Dec 31",
    );
    expect(csv).toBe(
      '"What is ""ATP""?","Energy, currency","bio-flashcards-dec-31"\r\n',
    );
  });
});

describe("parseStudyReply (on-device validation)", () => {
  const valid = new Set([1, 2]);
  it("accepts valid flashcards and dedupes citations", () => {
    const items = parseStudyReply(
      "flashcards",
      '{"items":[{"type":"flashcard","prompt":"Q?","answer":"A","citations":[1,1]}]}',
      valid,
    );
    expect(items).toEqual([
      { type: "flashcard", prompt: "Q?", answer: "A", citation_ns: [1] },
    ]);
  });
  it("rejects fabricated citations and over-cap decks", () => {
    expect(() =>
      parseStudyReply(
        "flashcards",
        '{"items":[{"type":"flashcard","prompt":"Q?","answer":"A","citations":[9]}]}',
        valid,
      ),
    ).toThrow(/cites no source/);
    const many = JSON.stringify({
      items: Array.from({ length: 11 }, (_, i) => ({
        type: "flashcard",
        prompt: `Q${i}?`,
        answer: "A",
        citations: [1],
      })),
    });
    expect(() => parseStudyReply("flashcards", many, valid)).toThrow(/1-10/);
  });
  it("validates quiz shapes", () => {
    const items = parseStudyReply(
      "quiz",
      '{"items":[{"type":"multiple_choice","prompt":"Q?","choices":["a","b","c"],"correct_index":2,"explanation":"c is right","citations":[2]}]}',
      valid,
    );
    expect(items[0].correct_index).toBe(2);
    expect(() =>
      parseStudyReply(
        "quiz",
        '{"items":[{"type":"multiple_choice","prompt":"Q?","choices":["a","b"],"correct_index":0,"explanation":"e","citations":[1]}]}',
        valid,
      ),
    ).toThrow(/multiple choice/);
  });
});
