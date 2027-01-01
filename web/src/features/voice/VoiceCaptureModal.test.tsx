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
  listConnections: vi.fn(),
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

vi.mock("@/lib/api/connections", () => ({
  connectionsQueryKey: ["connections"],
  listConnections: mocks.listConnections,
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

class FakeRecognition {
  static instances: FakeRecognition[] = [];
  continuous = false;
  interimResults = false;
  lang = "";
  onresult:
    | ((event: {
        resultIndex: number;
        results: ArrayLike<{
          isFinal: boolean;
          0: { transcript: string };
          length: number;
        }>;
      }) => void)
    | null = null;
  onerror: ((event: { error: string }) => void) | null = null;
  onend: (() => void) | null = null;
  start = vi.fn(() => undefined);
  stop = vi.fn(() => {
    this.onend?.();
  });
  abort = vi.fn(() => {
    this.onend?.();
  });
  constructor() {
    FakeRecognition.instances.push(this);
  }
  emitFinal(text: string) {
    this.onresult?.({
      resultIndex: 0,
      results: [{ isFinal: true, 0: { transcript: text }, length: 1 }],
    });
  }
}

const groqConnection = {
  id: "conn-groq",
  kind: "api_key",
  adapter: "openai_chat",
  base_url: "https://api.groq.com/openai/v1",
  label: "Groq",
  status: "active",
  last_used_at: "2026-02-01T00:00:00Z",
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-02-01T00:00:00Z",
};

const fetchMock = vi.fn();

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
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  delete (window as any).SpeechRecognition;
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  delete (window as any).webkitSpeechRecognition;
  mocks.listConnections.mockResolvedValue([]);
  fetchMock.mockImplementation(async () =>
    Promise.resolve(
      new Response(
        JSON.stringify({
          text: "cloud words",
          provider_label: "Groq",
          model: "whisper-large-v3",
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      ),
    ),
  );
  vi.stubGlobal("fetch", fetchMock);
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
    expect(screen.getByLabelText(/on this device \(whisper\)/i)).toBeChecked();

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

  it("offers all three modes honestly, defaults to device here, and persists Fast", async () => {
    const actor = userEvent.setup();
    renderModal();
    // Cloud is disabled without a capable connection, with the hint.
    expect(
      screen.getByLabelText(/cloud via your connected provider/i),
    ).toBeDisabled();
    expect(screen.getByText(/connect openrouter/i)).toBeInTheDocument();
    // Browser speech is unsupported in this environment.
    expect(screen.getByLabelText(/browser speech/i)).toBeDisabled();
    expect(
      screen.getByText(/not supported in this browser/i),
    ).toBeInTheDocument();
    // Device is the default here; sizes for both paths are stated
    // before the mic opens, and nothing has been downloaded.
    expect(screen.getByLabelText(/on this device \(whisper\)/i)).toBeChecked();
    expect(screen.getAllByText(/80 MB on this device/).length).toBeGreaterThan(
      0,
    );
    expect((await screen.findAllByText(/146 MB/)).length).toBeGreaterThan(0);
    expect(screen.getByLabelText(/accurate/i)).toBeChecked();
    expect(mocks.transcribeOnDevice).not.toHaveBeenCalled();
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

  it("transcribes via the user's cloud provider without downloading Whisper", async () => {
    mocks.listConnections.mockResolvedValue([groqConnection]);
    const actor = userEvent.setup();
    renderModal();
    await waitFor(() =>
      expect(
        screen.getByLabelText(/cloud via your connected provider/i),
      ).toBeChecked(),
    );
    expect(screen.getByText(/Groq · whisper-large-v3/)).toBeInTheDocument();

    await actor.click(screen.getByRole("button", { name: /start recording/i }));
    await actor.click(await screen.findByRole("button", { name: /^stop$/i }));
    await actor.click(screen.getByRole("button", { name: /^transcribe$/i }));
    const transcript = await screen.findByLabelText(
      /transcript \(edit freely\)/i,
    );
    await waitFor(() => expect(transcript).toHaveValue("cloud words"));
    expect(mocks.transcribeOnDevice).not.toHaveBeenCalled();
    expect(fetchMock).toHaveBeenCalledOnce();
    const [url, init] = fetchMock.mock.calls[0] as unknown as [
      string,
      RequestInit,
    ];
    expect(url).toBe("/api/v1/dictation/transcribe");
    const form = (init as RequestInit & { body: FormData }).body;
    expect(form.get("connection_id")).toBe("conn-groq");
    expect(Number(form.get("duration_ms"))).toBeGreaterThan(0);
  });

  it("runs browser speech alongside recording and fills the transcript from its final text", async () => {
    FakeRecognition.instances = [];
    Object.defineProperty(window, "SpeechRecognition", {
      value: FakeRecognition,
      configurable: true,
    });
    const actor = userEvent.setup();
    renderModal();
    await waitFor(() =>
      expect(screen.getByLabelText(/browser speech/i)).toBeChecked(),
    );

    await actor.click(screen.getByRole("button", { name: /start recording/i }));
    const recognition = FakeRecognition.instances[0];
    expect(recognition).toBeDefined();
    recognition.emitFinal("browser words");
    await actor.click(await screen.findByRole("button", { name: /^stop$/i }));

    await actor.click(screen.getByRole("button", { name: /^transcribe$/i }));
    const transcript = await screen.findByLabelText(
      /transcript \(edit freely\)/i,
    );
    await waitFor(() => expect(transcript).toHaveValue("browser words"));
    expect(mocks.transcribeOnDevice).not.toHaveBeenCalled();
    expect(fetchMock).not.toHaveBeenCalled();
  });
});
