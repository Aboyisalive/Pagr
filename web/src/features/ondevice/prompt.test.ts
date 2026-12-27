// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";

import type { Citation } from "@/lib/api/chat";
import {
  buildCitedMessages,
  capHistory,
  capSections,
  citedOnly,
  stripThink,
} from "./prompt";

describe("on-device prompt caps (F9)", () => {
  it("caps chunks at 4 and ~500 tokens each", () => {
    const sections = Array.from({ length: 8 }, (_, i) => ({
      n: i + 1,
      sourceTitle: `S${i}`,
      text: "word ".repeat(2000),
    }));
    const capped = capSections(sections);
    expect(capped).toHaveLength(4);
    for (const section of capped) {
      expect(section.text.length).toBeLessThanOrEqual(2001);
    }
  });

  it("keeps about 2 history turns", () => {
    const history = Array.from({ length: 10 }, (_, i) => ({
      role: (i % 2 === 0 ? "user" : "assistant") as "user" | "assistant",
      content: `turn ${i}`,
    }));
    expect(capHistory(history)).toHaveLength(4);
    expect(capHistory(history)[0]?.content).toBe("turn 6");
  });

  it("builds a cited, source-only prompt", () => {
    const messages = buildCitedMessages({
      question: "What is entropy?",
      sections: [{ n: 1, sourceTitle: "Lecture", text: "Entropy measures disorder." }],
    });
    expect(messages[0]?.content).toContain("[1] (Lecture)");
    expect(messages[0]?.content).toContain("Answer only from");
    expect(messages.at(-1)).toEqual({
      role: "user",
      content: "What is entropy?",
    });
  });

  it("keeps only cited markers and strips think blocks", () => {
    const citations = [
      { n: 1, chunk_id: "a", source_id: "s", source_title: "A", quote: "q" },
      { n: 2, chunk_id: "b", source_id: "s", source_title: "B", quote: "q" },
    ] as Citation[];
    expect(citedOnly("Answer [2].", citations).map((c) => c.n)).toEqual([2]);
    expect(stripThink("<think>hmm</think>Answer.")).toBe("Answer.");
  });
});
