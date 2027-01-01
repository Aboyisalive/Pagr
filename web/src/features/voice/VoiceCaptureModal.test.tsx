// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import "@/i18n";

const mocks = vi.hoisted(() => ({
  createVoiceNote: vi.fn(),
  createVoiceSource: vi.fn(),
  transcribeOnDevice: vi.fn(),
}));

vi.mock("@/lib/api/voice", () => ({
  createVoiceNote: mocks.createVoiceNote,
  createVoiceSource: mocks.createVoiceSource,
  isNetworkFailure: (error: unknown) => error instanceof TypeError,
}));

vi.mock("./speech", () => ({
  speakText: vi.fn(() => ({ status: "unavailable" })),
  stopSpeaking: vi.fn(),
}));

vi.mock("./transcribe", () => ({
  transcribeOnDevice: mocks.transcribeOnDevice,
}));

import { VoiceCaptureModal } from "./VoiceCaptureModal";
import type { QueueStore, QueuedCapture } from "./queue";

class FakeMediaRecorder {
  static isTypeSupported = (mime: string) => mime.includes("webm");
  state: "inactive" | "recording" | "paused" = "inactive";
  mimeType = "audio/webm";
  ondataavailable: ((event: { data: Blob }) => void) | null = null;
  onstop: (() => void) | null = null;
  constructor(
    public stream: MediaStream,
    public options?: { mimeType?: string },
  ) {
    if (options?.mimeType) this.mimeType = options.mimeType.split(";")[0];
  }
  start() {
    this.state = "recording";
  }
  pause() {
    this.state = "paused";
  }
  resume() {
    this.state = "recording";
  }
  stop() {
    this.state = "inactive";
    this.ondataavailable?.({
      data: new Blob(["audio-bytes"], { type: "audio/webm" }),
    });
    this.onstop?.();
  }
}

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

const trackStop = vi.fn();
const getUserMedia = vi.fn(async () => ({
  getTracks: () => [{ stop: trackStop }],
}));

function renderModal(store = memoryStore(), language?: string) {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <VoiceCaptureModal
        notebookId="nb-1"
        language={language}
        onClose={vi.fn()}
        queueStore={store}
      />
    </QueryClientProvider>,
  );
  return store;
}

beforeEach(() => {
  vi.clearAllMocks();
  localStorage.clear();
  mocks.createVoiceNote.mockResolvedValue({ id: "note-1" });
  mocks.createVoiceSource.mockResolvedValue({ id: "source-1" });
  vi.stubGlobal("MediaRecorder", FakeMediaRecorder);
  Object.defineProperty(window, "isSecureContext", {
    value: true,
    configurable: true,
  });
  Object.defineProperty(navigator, "mediaDevices", {
    value: { getUserMedia },
    configurable: true,
  });
  URL.createObjectURL = vi.fn(() => "blob:voice");
  URL.revokeObjectURL = vi.fn();
});

afterEach(() => {
  vi.unstubAllGlobals();
  document.body.style.overflow = "";
});

describe("voice capture modal", () => {
  it("sheet is solid like Add sources (bg-card, no glass)", () => {
    renderModal();
    const dialog = screen.getByRole("dialog");
    expect(dialog.className).toContain("bg-card");
    expect(dialog.className).not.toContain("glass-strong");
  });

  it("records, pauses, resumes, stops and saves as a note", async () => {
    const actor = userEvent.setup();
    renderModal();
    expect(screen.getByText(/never leaves it/i)).toBeInTheDocument();

    await actor.click(screen.getByRole("button", { name: /start recording/i }));
    expect(await screen.findByText(/recording/i)).toBeInTheDocument();
    await actor.click(screen.getByRole("button", { name: /pause/i }));
    expect(screen.getByText(/paused/i)).toBeInTheDocument();
    await actor.click(screen.getByRole("button", { name: /resume/i }));
    await actor.click(screen.getByRole("button", { name: /^stop$/i }));

    const transcript = await screen.findByLabelText(
      /transcript \(edit freely\)/i,
    );
    await actor.type(transcript, "Entropy increases.");
    await actor.click(screen.getByRole("button", { name: /^save$/i }));

    await waitFor(() => expect(mocks.createVoiceNote).toHaveBeenCalledOnce());
    const [notebookId, input] = mocks.createVoiceNote.mock.calls[0];
    expect(notebookId).toBe("nb-1");
    expect(input.transcript).toBe("Entropy increases.");
    expect(input.mimeType).toBe("audio/webm");
    expect(input.audio.size).toBeGreaterThan(0);
    expect(await screen.findByText(/voice note saved/i)).toBeInTheDocument();
    expect(trackStop).toHaveBeenCalled();
  });

  it("shows a plain error when microphone permission is denied", async () => {
    getUserMedia.mockRejectedValueOnce(
      new DOMException("denied", "NotAllowedError"),
    );
    const actor = userEvent.setup();
    renderModal();
    await actor.click(screen.getByRole("button", { name: /start recording/i }));
    expect(
      await screen.findByText(/microphone access was blocked/i),
    ).toBeInTheDocument();
  });

  it("defaults to Accurate, persists Fast, and never offers cloud dictation", async () => {
    const actor = userEvent.setup();
    renderModal();
    // Sizes for both paths are stated before the mic opens.
    expect(screen.getByText(/80 MB.*146 MB/)).toBeInTheDocument();
    expect(screen.getByText(/39 MB.*73 MB/)).toBeInTheDocument();
    expect(screen.getByText(/no cloud service hears it/i)).toBeInTheDocument();
    expect(screen.queryByText(/browser maker/i)).not.toBeInTheDocument();
    expect(screen.getByLabelText(/accurate/i)).toBeChecked();
    await actor.click(screen.getByLabelText(/fast/i));
    expect(localStorage.getItem("pagr.voice.whisperModel")).toBe("fast");
    await actor.click(screen.getByRole("button", { name: /start recording/i }));
    await waitFor(() => expect(getUserMedia).toHaveBeenCalledOnce());
    expect(getUserMedia).toHaveBeenCalledWith({
      audio: {
        echoCancellation: true,
        noiseSuppression: true,
        autoGainControl: true,
        channelCount: 1,
      },
    });
  });

  it("queues the capture on network failure instead of losing it", async () => {
    mocks.createVoiceNote.mockRejectedValueOnce(new TypeError("offline"));
    const actor = userEvent.setup();
    const store = renderModal();
    await actor.click(screen.getByRole("button", { name: /start recording/i }));
    await actor.click(await screen.findByRole("button", { name: /^stop$/i }));
    await actor.type(
      await screen.findByLabelText(/transcript \(edit freely\)/i),
      "queued words",
    );
    await actor.click(screen.getByRole("button", { name: /^save$/i }));
    expect(
      await screen.findByText(/saved on this device/i),
    ).toBeInTheDocument();
    expect(store.items).toHaveLength(1);
    expect(store.items[0].transcript).toBe("queued words");
  });

  it("appends on-device transcription without overwriting edits", async () => {
    mocks.transcribeOnDevice.mockImplementation(
      (_blob: Blob, onProgress: (n: number) => void) => {
        onProgress(1);
        return { promise: Promise.resolve("machine words"), cancel: vi.fn() };
      },
    );
    const actor = userEvent.setup();
    renderModal(memoryStore(), "fr");
    await actor.click(screen.getByRole("button", { name: /start recording/i }));
    await actor.click(await screen.findByRole("button", { name: /^stop$/i }));
    const transcript = await screen.findByLabelText(
      /transcript \(edit freely\)/i,
    );
    await actor.type(transcript, "my words");
    await act(async () => {
      await actor.click(
        screen.getByRole("button", { name: /transcribe on this device/i }),
      );
    });
    await waitFor(() =>
      expect(transcript).toHaveValue("my words\n\nmachine words"),
    );
    expect(mocks.transcribeOnDevice.mock.calls[0][2]).toEqual({
      model: "accurate",
      language: "fr",
    });
  });

  it("shows no-speech instead of a hallucinated transcript", async () => {
    mocks.transcribeOnDevice.mockImplementation(
      (_blob: Blob, onProgress: (n: number) => void) => {
        onProgress(1);
        return { promise: Promise.resolve(""), cancel: vi.fn() };
      },
    );
    const actor = userEvent.setup();
    renderModal();
    await actor.click(screen.getByRole("button", { name: /start recording/i }));
    await actor.click(await screen.findByRole("button", { name: /^stop$/i }));
    await actor.click(
      screen.getByRole("button", { name: /transcribe on this device/i }),
    );
    expect(await screen.findByText(/no speech was heard/i)).toBeInTheDocument();
    expect(screen.getByLabelText(/transcript \(edit freely\)/i)).toHaveValue(
      "",
    );
  });
});
