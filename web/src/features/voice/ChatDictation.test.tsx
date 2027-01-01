// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import "@/i18n";

const mocks = vi.hoisted(() => ({
  transcribeOnDevice: vi.fn(),
  listConnections: vi.fn(),
}));

vi.mock("./transcribe", () => ({
  transcribeOnDevice: mocks.transcribeOnDevice,
}));

vi.mock("@/lib/api/connections", () => ({
  connectionsQueryKey: ["connections"],
  listConnections: mocks.listConnections,
}));

import { ChatDictation } from "./ChatDictation";

class FakeMediaRecorder {
  static isTypeSupported = (mime: string) => mime.includes("webm");
  state: "inactive" | "recording" = "inactive";
  mimeType = "audio/webm";
  ondataavailable: ((event: { data: Blob }) => void) | null = null;
  onstop: (() => void) | null = null;
  constructor(
    public stream: MediaStream,
    public options?: { mimeType?: string },
  ) {}
  start() {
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
  emitInterim(text: string) {
    this.onresult?.({
      resultIndex: 0,
      results: [{ isFinal: false, 0: { transcript: text }, length: 1 }],
    });
  }
  emitFinal(text: string) {
    this.onresult?.({
      resultIndex: 0,
      results: [{ isFinal: true, 0: { transcript: text }, length: 1 }],
    });
  }
}

const trackStop = vi.fn();
const getUserMedia = vi.fn(async () => ({
  getTracks: () => [{ stop: trackStop }],
}));
const fetchMock = vi.fn();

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

function renderDictation(onTranscript = vi.fn(), language?: string) {
  render(
    <QueryClientProvider
      client={
        new QueryClient({
          defaultOptions: { queries: { retry: false } },
        })
      }
    >
      <ChatDictation language={language} onTranscript={onTranscript} />
    </QueryClientProvider>,
  );
  return onTranscript;
}

function saveChoice(mode: string) {
  localStorage.setItem("pagr.voice.dictationConsent", "v2");
  localStorage.setItem("pagr.voice.dictationMode", mode);
}

function stubBrowserSpeech() {
  FakeRecognition.instances = [];
  Object.defineProperty(window, "SpeechRecognition", {
    value: FakeRecognition,
    configurable: true,
  });
}

function removeBrowserSpeech() {
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  delete (window as any).SpeechRecognition;
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  delete (window as any).webkitSpeechRecognition;
}

beforeEach(() => {
  vi.clearAllMocks();
  localStorage.clear();
  removeBrowserSpeech();
  mocks.listConnections.mockResolvedValue([]);
  mocks.transcribeOnDevice.mockImplementation(
    (_blob: Blob, onProgress: (n: number) => void) => {
      onProgress(1);
      return { promise: Promise.resolve("what is entropy"), cancel: vi.fn() };
    },
  );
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
  vi.stubGlobal("MediaRecorder", FakeMediaRecorder);
  Object.defineProperty(window, "isSecureContext", {
    value: true,
    configurable: true,
  });
  Object.defineProperty(navigator, "mediaDevices", {
    value: { getUserMedia },
    configurable: true,
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  removeBrowserSpeech();
});

describe("chat dictation", () => {
  it("first tap opens settings defaulting to cloud, and cloud inserts editable text without downloading Whisper", async () => {
    mocks.listConnections.mockResolvedValue([groqConnection]);
    const actor = userEvent.setup();
    const onTranscript = renderDictation(vi.fn(), "yo");

    await actor.click(
      screen.getByRole("button", { name: /dictate into the message box/i }),
    );
    expect(getUserMedia).not.toHaveBeenCalled();
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect(
      screen.getByLabelText(/cloud via your connected provider/i),
    ).toBeChecked();
    expect(screen.getByText(/Groq · whisper-large-v3/)).toBeInTheDocument();
    expect(screen.getByText(/Free tier first/)).toBeInTheDocument();
    expect(screen.getByText(/never stored by Pagr/i)).toBeInTheDocument();
    expect(mocks.transcribeOnDevice).not.toHaveBeenCalled();
    expect(fetchMock).not.toHaveBeenCalled();

    await actor.click(screen.getByRole("button", { name: /start dictating/i }));
    expect(localStorage.getItem("pagr.voice.dictationConsent")).toBe("v2");
    expect(localStorage.getItem("pagr.voice.dictationMode")).toBe("cloud");
    expect((await screen.findAllByText(/recording/i)).length).toBeGreaterThan(
      0,
    );

    await actor.click(
      screen.getByRole("button", { name: /stop and transcribe/i }),
    );
    await waitFor(() =>
      expect(onTranscript).toHaveBeenCalledWith("cloud words"),
    );
    // Cloud mode must never touch the on-device model.
    expect(mocks.transcribeOnDevice).not.toHaveBeenCalled();
    expect(fetchMock).toHaveBeenCalledOnce();
    const [url, init] = fetchMock.mock.calls[0] as unknown as [
      string,
      RequestInit & { headers: Record<string, string> },
    ];
    expect(url).toBe("/api/v1/dictation/transcribe");
    expect(init.headers["X-Pagr-CSRF"]).toBe("1");
    const form = init.body as FormData;
    expect(form.get("connection_id")).toBe("conn-groq");
    expect(Number(form.get("duration_ms"))).toBeGreaterThan(0);
    expect((form.get("file") as File).name).toBe("dictation.webm");
    expect(
      (await screen.findAllByText(/added to the message box/i)).length,
    ).toBeGreaterThan(0);
    expect(
      screen.getByRole("button", { name: /dictation settings/i }),
    ).toBeInTheDocument();
    expect(trackStop).toHaveBeenCalled();
  });

  it("defaults to browser speech when no cloud connection exists, disables cloud, and inserts the final transcript", async () => {
    stubBrowserSpeech();
    const actor = userEvent.setup();
    const onTranscript = renderDictation();

    await actor.click(
      screen.getByRole("button", { name: /dictate into the message box/i }),
    );
    const cloudRadio = screen.getByLabelText(
      /cloud via your connected provider/i,
    );
    expect(cloudRadio).toBeDisabled();
    expect(screen.getByText(/connect openrouter/i)).toBeInTheDocument();
    expect(screen.getByLabelText(/browser speech/i)).toBeChecked();
    expect(screen.getByText(/browser maker's cloud/i)).toBeInTheDocument();

    await actor.click(screen.getByRole("button", { name: /start dictating/i }));
    expect(getUserMedia).not.toHaveBeenCalled();
    const recognition = FakeRecognition.instances[0];
    expect(recognition).toBeDefined();

    recognition.emitInterim("browser words");
    expect(await screen.findByText("browser words")).toBeInTheDocument();
    recognition.emitFinal("browser words");

    await actor.click(
      screen.getByRole("button", { name: /stop and transcribe/i }),
    );
    await waitFor(() =>
      expect(onTranscript).toHaveBeenCalledWith("browser words"),
    );
    expect(mocks.transcribeOnDevice).not.toHaveBeenCalled();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("disables browser speech when unsupported and defaults to device", async () => {
    const actor = userEvent.setup();
    renderDictation();
    await actor.click(
      screen.getByRole("button", { name: /dictate into the message box/i }),
    );
    expect(screen.getByLabelText(/browser speech/i)).toBeDisabled();
    expect(
      screen.getByText(/not supported in this browser/i),
    ).toBeInTheDocument();
    expect(screen.getByLabelText(/on this device \(whisper\)/i)).toBeChecked();
    expect(screen.getAllByText(/80 MB on this device/).length).toBeGreaterThan(
      0,
    );
    expect(screen.getByLabelText(/accurate/i)).toBeChecked();
  });

  it("records straight away in the saved device mode and only then transcribes on device", async () => {
    saveChoice("device");
    const actor = userEvent.setup();
    const onTranscript = renderDictation(vi.fn(), "yo");
    await actor.click(
      screen.getByRole("button", { name: /dictate into the message box/i }),
    );
    expect((await screen.findAllByText(/recording/i)).length).toBeGreaterThan(
      0,
    );
    expect(screen.queryByText(/start dictating/i)).not.toBeInTheDocument();
    expect(mocks.transcribeOnDevice).not.toHaveBeenCalled();

    await actor.click(
      screen.getByRole("button", { name: /stop and transcribe/i }),
    );
    await waitFor(() =>
      expect(onTranscript).toHaveBeenCalledWith("what is entropy"),
    );
    expect(mocks.transcribeOnDevice.mock.calls[0][2]).toEqual({
      model: "accurate",
      language: "yo",
    });
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("does not treat the old on-device consent as consent for the new modes", async () => {
    localStorage.setItem("pagr.voice.chatDictationConsent", "yes");
    const actor = userEvent.setup();
    renderDictation();
    await actor.click(
      screen.getByRole("button", { name: /dictate into the message box/i }),
    );
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect(getUserMedia).not.toHaveBeenCalled();
  });

  it("reopens settings with a notice when the saved cloud connection is gone", async () => {
    saveChoice("cloud");
    mocks.listConnections.mockResolvedValue([]);
    const actor = userEvent.setup();
    renderDictation();
    await actor.click(
      screen.getByRole("button", { name: /dictate into the message box/i }),
    );
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
    expect(screen.getByText(/no longer connected/i)).toBeInTheDocument();
    expect(getUserMedia).not.toHaveBeenCalled();
  });

  it("discard drops the recording without transcribing", async () => {
    saveChoice("device");
    const actor = userEvent.setup();
    renderDictation();
    await actor.click(
      screen.getByRole("button", { name: /dictate into the message box/i }),
    );
    await actor.click(
      screen.getByRole("button", { name: /discard recording/i }),
    );
    await waitFor(() =>
      expect(screen.queryAllByText(/recording/i)).toHaveLength(0),
    );
    expect(mocks.transcribeOnDevice).not.toHaveBeenCalled();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("shows the server detail when cloud transcription fails", async () => {
    saveChoice("cloud");
    mocks.listConnections.mockResolvedValue([groqConnection]);
    fetchMock.mockImplementation(async () =>
      Promise.resolve(
        new Response(
          JSON.stringify({
            title: "Unprocessable Entity",
            detail: "No dictation-capable connection is connected.",
          }),
          {
            status: 422,
            headers: { "Content-Type": "application/problem+json" },
          },
        ),
      ),
    );
    const actor = userEvent.setup();
    const onTranscript = renderDictation();
    await actor.click(
      screen.getByRole("button", { name: /dictate into the message box/i }),
    );
    // Wait for the connections query so the cloud tap is not raced.
    await waitFor(() => expect(mocks.listConnections).toHaveBeenCalled());
    await actor.click(
      await screen.findByRole("button", { name: /stop and transcribe/i }),
    );
    expect(
      (
        await screen.findAllByText(
          /No dictation-capable connection is connected/,
        )
      ).length,
    ).toBeGreaterThan(0);
    expect(onTranscript).not.toHaveBeenCalled();
    expect(
      screen.getByRole("button", { name: /dictation settings/i }),
    ).toBeInTheDocument();
  });

  it("announces mic denial and keeps the draft untouched", async () => {
    saveChoice("device");
    getUserMedia.mockRejectedValueOnce(
      new DOMException("denied", "NotAllowedError"),
    );
    const actor = userEvent.setup();
    const onTranscript = renderDictation();
    await actor.click(
      screen.getByRole("button", { name: /dictate into the message box/i }),
    );
    expect(
      (await screen.findAllByText(/microphone access was blocked/i)).length,
    ).toBeGreaterThan(0);
    expect(onTranscript).not.toHaveBeenCalled();
  });

  it("reports no speech without inserting anything", async () => {
    saveChoice("device");
    mocks.transcribeOnDevice.mockImplementation(
      (_blob: Blob, onProgress: (n: number) => void) => {
        onProgress(1);
        return { promise: Promise.resolve(""), cancel: vi.fn() };
      },
    );
    const actor = userEvent.setup();
    const onTranscript = renderDictation();
    await actor.click(
      screen.getByRole("button", { name: /dictate into the message box/i }),
    );
    await actor.click(
      await screen.findByRole("button", { name: /stop and transcribe/i }),
    );
    expect(
      (await screen.findAllByText(/no speech was heard/i)).length,
    ).toBeGreaterThan(0);
    expect(onTranscript).not.toHaveBeenCalled();
  });
});
