// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { QuizPanel } from "./QuizPanel";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

const questions = [
  {
    id: "q-1",
    output_id: "out-1",
    notebook_id: "nb-1",
    position: 0,
    type: "multiple_choice",
    prompt: "What do mitochondria produce?",
    answer: "ATP",
    choices: ["ATP", "DNA", "RNA"],
    correct_index: 0,
    explanation: "Mitochondria produce ATP.",
    citations: [
      {
        n: 1,
        chunk_id: "c1",
        source_id: "s1",
        source_title: "Cells",
        quote: "Mitochondria produce ATP",
      },
    ],
    known: null,
    created_at: "2026-12-31T00:00:00Z",
    updated_at: "2026-12-31T00:00:00Z",
  },
  {
    id: "q-2",
    output_id: "out-1",
    notebook_id: "nb-1",
    position: 1,
    type: "short_answer",
    prompt: "What captures light?",
    answer: "Chlorophyll",
    choices: [],
    correct_index: null,
    explanation: "Chlorophyll absorbs light.",
    citations: [],
    known: null,
    created_at: "2026-12-31T00:00:00Z",
    updated_at: "2026-12-31T00:00:00Z",
  },
];

function mockServer() {
  let attempts: Record<string, unknown>[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url =
        typeof input === "string"
          ? input
          : input instanceof Request
            ? input.url
            : input.toString();
      const method =
        init?.method ?? (input instanceof Request ? input.method : "GET");
      if (url.includes("/study-items") && method === "GET") {
        return json({ items: questions });
      }
      if (url.includes("/attempts") && method === "GET") {
        return json({ items: attempts });
      }
      if (url.includes("/attempts") && method === "POST") {
        const graded = [
          {
            id: "a-1",
            output_id: "out-1",
            item_id: "q-1",
            answer_text: "",
            choice_index: 0,
            correct: true,
            overridden: false,
            grading_note: "Mitochondria produce ATP.",
            created_at: "2026-12-31T01:00:00Z",
          },
          {
            id: "a-2",
            output_id: "out-1",
            item_id: "q-2",
            answer_text: "chlorophyll",
            choice_index: null,
            correct: false,
            overridden: false,
            grading_note: "Missing the key idea.",
            created_at: "2026-12-31T01:00:00Z",
          },
        ];
        attempts = graded;
        return json({ items: graded }, 201);
      }
      if (url.includes("/study-attempts/") && method === "PATCH") {
        const updated = {
          ...attempts.find((a) => a.id === "a-2"),
          correct: true,
          overridden: true,
        };
        attempts = attempts.map((a) => (a.id === "a-2" ? updated : a));
        return json(updated);
      }
      return json({ detail: "not found" }, 404);
    }),
  );
}

function renderQuiz() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <QuizPanel outputId="out-1" onOpenCitation={() => {}} />
    </QueryClientProvider>,
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("QuizPanel", () => {
  it("takes the quiz, scores with explanations, and overrides", async () => {
    mockServer();
    const actor = userEvent.setup();
    renderQuiz();

    await actor.click(
      await screen.findByRole("button", { name: /start quiz/i }),
    );
    expect(screen.getByText("What do mitochondria produce?")).toBeTruthy();
    const submit = screen.getByRole("button", { name: /submit answers/i });
    expect(submit).toHaveProperty("disabled", true);

    await actor.click(screen.getByRole("radio", { name: "ATP" }));
    await actor.type(screen.getByLabelText("Your answer"), "chlorophyll");
    expect(submit).toHaveProperty("disabled", false);
    await actor.click(submit);

    expect(await screen.findByText("You scored 1 of 2")).toBeTruthy();
    expect(screen.getByText(/missing the key idea/i)).toBeTruthy();
    expect(screen.getByText(/expected answer: chlorophyll/i)).toBeTruthy();

    await actor.click(screen.getByRole("button", { name: /i was right/i }));
    await waitFor(() =>
      expect(screen.getByText(/you scored 2 of 2/i)).toBeTruthy(),
    );
    expect(screen.getByText(/marked correct by you/i)).toBeTruthy();
    // History shows both attempts.
    expect(screen.getByText("Attempt history")).toBeTruthy();
  });
});
