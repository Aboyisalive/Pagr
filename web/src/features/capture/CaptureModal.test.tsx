// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import "@/i18n";

const mocks = vi.hoisted(() => ({
  ocrCapturePage: vi.fn(),
  createCapture: vi.fn(),
}));

vi.mock("@/lib/api/capture", () => ({
  ocrCapturePage: mocks.ocrCapturePage,
  createCapture: mocks.createCapture,
  capturePageFileUrl: (id: string, page: number) =>
    `/api/v1/captures/${id}/pages/${page}/file`,
}));

import { CaptureModal } from "./CaptureModal";
import type { QueueStore, QueuedCapture } from "./queue";

function memoryStore(): QueueStore & { items: QueuedCapture[] } {
  const items: QueuedCapture[] = [];
  return {
    items,
    list: async () => [...items],
    put: async (item) => {
      items.push(item);
    },
    remove: async (id) => {
      const index = items.findIndex((item) => item.id === id);
      if (index >= 0) items.splice(index, 1);
    },
  };
}

function renderModal(store = memoryStore()) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      <CaptureModal notebookId="nb-1" onClose={vi.fn()} queueStore={store} />
    </QueryClientProvider>,
  );
  return store;
}

function jpegFile(name = "page.jpg") {
  return new File(["jpeg-bytes"], name, { type: "image/jpeg" });
}

beforeEach(() => {
  vi.clearAllMocks();
  URL.createObjectURL = vi.fn(() => "blob:preview");
  URL.revokeObjectURL = vi.fn();
  mocks.ocrCapturePage.mockResolvedValue({
    text: "Mitochondria is the powerhouse",
    confidence: 88,
    words: [
      { text: "Mitochondria", confidence: 42, bbox: [0, 0, 10, 10] },
      { text: "powerhouse", confidence: 97, bbox: [0, 0, 10, 10] },
    ],
    engine: "tesseract",
  });
  mocks.createCapture.mockResolvedValue({
    capture_id: "cap-1",
    save_as: "source",
    source_id: "src-1",
    page_count: 1,
  });
});

afterEach(() => {
  vi.restoreAllMocks();
  // @ts-expect-error test-only matchMedia stub cleanup
  delete window.matchMedia;
});

describe("capture modal", () => {
  it("adds a gallery page, OCRs it, marks low-confidence words, saves as source", async () => {
    const user = userEvent.setup();
    renderModal();
    await user.upload(screen.getByLabelText("From gallery"), jpegFile());
    const textarea = await screen.findByLabelText(/Page 1 text/);
    await waitFor(() =>
      expect(textarea).toHaveValue("Mitochondria is the powerhouse"),
    );
    expect(
      screen.getByText("Mitochondria", { selector: "mark" }),
    ).toBeVisible();
    await user.type(screen.getByLabelText("Title"), "Bio notes");
    await user.click(screen.getByRole("button", { name: "Save capture" }));
    await waitFor(() => expect(mocks.createCapture).toHaveBeenCalledTimes(1));
    const [notebookId, input] = mocks.createCapture.mock.calls[0];
    expect(notebookId).toBe("nb-1");
    expect(input.saveAs).toBe("source");
    expect(input.title).toBe("Bio notes");
    expect(input.clientId).toBeTruthy();
    expect(input.pages).toHaveLength(1);
    expect(input.pages[0].text).toContain("powerhouse");
    expect(await screen.findByText(/saved as a source/i)).toBeVisible();
  });

  it("rejects HEIC with guidance and never OCRs it", async () => {
    const user = userEvent.setup({ applyAccept: false });
    renderModal();
    await user.upload(
      screen.getByLabelText("From gallery"),
      new File(["heic"], "photo.heic", { type: "image/heic" }),
    );
    expect(await screen.findByText(/HEIC photos/)).toBeVisible();
    expect(mocks.ocrCapturePage).not.toHaveBeenCalled();
  });

  it("empty OCR (422) lets the user type the text manually", async () => {
    const { ApiProblemError } = await import("@/lib/api/client");
    mocks.ocrCapturePage.mockRejectedValueOnce(
      new ApiProblemError(422, {
        title: "No text",
        detail: "ocr_no_text",
      } as never),
    );
    const user = userEvent.setup();
    renderModal();
    await user.upload(screen.getByLabelText("From gallery"), jpegFile());
    expect(await screen.findByText(/No text was recognised/)).toBeVisible();
    const textarea = screen.getByLabelText(/Page 1 text/);
    await user.type(textarea, "typed by hand");
    await user.click(screen.getByRole("button", { name: "Note" }));
    await user.click(screen.getByRole("button", { name: "Save capture" }));
    await waitFor(() => expect(mocks.createCapture).toHaveBeenCalledTimes(1));
    expect(mocks.createCapture.mock.calls[0][1].saveAs).toBe("note");
    expect(mocks.createCapture.mock.calls[0][1].pages[0].text).toBe(
      "typed by hand",
    );
  });

  it("reorders and deletes pages; save payload keeps the new order", async () => {
    mocks.ocrCapturePage
      .mockResolvedValueOnce({
        text: "first page",
        confidence: 90,
        words: [],
        engine: "tesseract",
      })
      .mockResolvedValueOnce({
        text: "second page",
        confidence: 90,
        words: [],
        engine: "tesseract",
      });
    const user = userEvent.setup();
    renderModal();
    await user.upload(screen.getByLabelText("From gallery"), [
      jpegFile("a.jpg"),
      jpegFile("b.jpg"),
    ]);
    await screen.findByDisplayValue("second page");
    await user.click(screen.getAllByLabelText("Move page down")[0]);
    await user.click(screen.getByRole("button", { name: "Save capture" }));
    await waitFor(() => expect(mocks.createCapture).toHaveBeenCalledTimes(1));
    expect(
      mocks.createCapture.mock.calls[0][1].pages.map(
        (page: { text: string }) => page.text,
      ),
    ).toEqual(["second page", "first page"]);
  });

  it("queues the capture on network failure instead of losing it", async () => {
    mocks.createCapture.mockRejectedValueOnce(new TypeError("offline"));
    const user = userEvent.setup();
    const store = renderModal();
    await user.upload(screen.getByLabelText("From gallery"), jpegFile());
    await screen.findByDisplayValue(/powerhouse/);
    await user.click(screen.getByRole("button", { name: "Save capture" }));
    expect(await screen.findByText(/saved on this device/)).toBeVisible();
    expect(store.items).toHaveLength(1);
    expect(store.items[0].pages[0].text).toContain("powerhouse");
    expect(store.items[0].clientId).toBeTruthy();
  });

  it("sheet is solid, take-photo is camera-only, gallery has no capture", () => {
    renderModal();
    const dialog = screen.getByRole("dialog");
    expect(dialog.className).toContain("bg-card");
    expect(dialog.className).not.toContain("glass-strong");
    const takePhoto = screen.getByLabelText("Take photo");
    expect(takePhoto).toHaveAttribute("capture", "environment");
    expect(takePhoto).toHaveAttribute("accept", "image/*");
    const gallery = screen.getByLabelText("From gallery");
    expect(gallery).not.toHaveAttribute("capture");
  });

  it("hides Use webcam on coarse-pointer (touch) devices", () => {
    Object.defineProperty(window, "matchMedia", {
      configurable: true,
      value: (query: string) => ({
        matches: query.includes("coarse"),
        media: query,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      }),
    });
    renderModal();
    expect(
      screen.queryByRole("button", { name: "Use webcam" }),
    ).not.toBeInTheDocument();
    expect(screen.getByLabelText("Take photo")).toBeInTheDocument();
  });

  it("webcam denial shows a readable fallback message", async () => {
    Object.defineProperty(navigator, "mediaDevices", {
      configurable: true,
      value: {
        getUserMedia: vi.fn(async () => {
          throw new DOMException("denied", "NotAllowedError");
        }),
      },
    });
    const user = userEvent.setup();
    renderModal();
    await user.click(screen.getByRole("button", { name: "Use webcam" }));
    expect(await screen.findByText(/Camera access was blocked/)).toBeVisible();
  });
});
