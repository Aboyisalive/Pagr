// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { FlashcardDeck } from "./FlashcardDeck";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

const cards = [
  {
    id: "card-1",
    output_id: "out-1",
    notebook_id: "nb-1",
    position: 0,
    type: "flashcard",
    prompt: "What do mitochondria produce?",
    answer: "ATP",
    choices: [],
    correct_index: null,
    explanation: "",
    citations: [
      {
        n: 1,
        chunk_id: "c1",
        source_id: "s1",
        source_title: "Cells",
        quote: "Mitochondria produce ATP",
      },
    ],
    known: true,
    created_at: "2026-12-31T00:00:00Z",
    updated_at: "2026-12-31T00:00:00Z",
  },
  {
    id: "card-2",
    output_id: "out-1",
    notebook_id: "nb-1",
    position: 1,
    type: "flashcard",
    prompt: "What captures light?",
    answer: "Chlorophyll",
    choices: [],
    correct_index: null,
    explanation: "",
    citations: [],
    known: null,
    created_at: "2026-12-31T00:00:00Z",
    updated_at: "2026-12-31T00:00:00Z",
  },
];

function mockServer() {
  const calls: string[] = [];
  let state = cards.map((card) => ({ ...card }));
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
      calls.push(`${method} ${url}`);
      if (url.includes("/study-items") && method === "GET") {
        return json({ items: state });
      }
      if (url.includes("/review") && method === "POST") {
        const body = JSON.parse(
          input instanceof Request ? await input.text() : String(init?.body),
        ) as { known: boolean };
        const id = url.split("/study-items/")[1].split("/")[0];
        state = state.map((card) =>
          card.id === id ? { ...card, known: body.known } : card,
        );
        return json(state.find((card) => card.id === id));
      }
      if (url.includes("/study-items/") && method === "PATCH") {
        const body = JSON.parse(
          input instanceof Request ? await input.text() : String(init?.body),
        ) as { prompt: string; answer: string };
        const id = url.split("/study-items/")[1];
        state = state.map((card) =>
          card.id === id ? { ...card, ...body } : card,
        );
        return json(state.find((card) => card.id === id));
      }
      if (url.includes("/study-items/") && method === "DELETE") {
        const id = url.split("/study-items/")[1];
        state = state.filter((card) => card.id !== id);
        return new Response(null, { status: 204 });
      }
      return json({ detail: "not found" }, 404);
    }),
  );
  return calls;
}

function renderDeck() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <FlashcardDeck
        outputId="out-1"
        title="Flashcards"
        onOpenCitation={() => {}}
      />
    </QueryClientProvider>,
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("FlashcardDeck", () => {
  it("resumes at the first unknown card, flips, and saves know-it", async () => {
    const calls = mockServer();
    const actor = userEvent.setup();
    renderDeck();

    // Card 1 is already known, so resume lands on card 2.
    expect(await screen.findByText("What captures light?")).toBeTruthy();
    expect(screen.getByText("Card 2 of 2")).toBeTruthy();
    expect(screen.getByText("1 of 2 known")).toBeTruthy();

    await actor.click(screen.getByRole("button", { name: /flip card/i }));
    expect(screen.getByText("Chlorophyll")).toBeTruthy();

    await actor.click(screen.getByRole("button", { name: /know it/i }));
    await waitFor(() =>
      expect(
        calls.some((call) => call.includes("POST") && call.includes("/review")),
      ).toBe(true),
    );
    expect(await screen.findByText(/deck complete/i)).toBeTruthy();
  });

  it("edits and deletes a card", async () => {
    mockServer();
    const actor = userEvent.setup();
    renderDeck();
    expect(await screen.findByText("What captures light?")).toBeTruthy();

    await actor.click(screen.getByRole("button", { name: /edit card/i }));
    const prompt = screen.getByLabelText("Question");
    await actor.clear(prompt);
    await actor.type(prompt, "Which pigment captures light?");
    await actor.click(screen.getByRole("button", { name: /save card/i }));
    expect(
      await screen.findByText("Which pigment captures light?"),
    ).toBeTruthy();

    await actor.click(screen.getByRole("button", { name: /delete card/i }));
    await actor.click(screen.getByRole("button", { name: /^delete$/i }));
    await waitFor(() =>
      expect(screen.queryByText("Which pigment captures light?")).toBeNull(),
    );
    expect(screen.getByText("What do mitochondria produce?")).toBeTruthy();
  });
});
