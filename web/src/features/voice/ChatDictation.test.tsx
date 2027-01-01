// SPDX-License-Identifier: AGPL-3.0-only
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import "@/i18n";

const mocks = vi.hoisted(() => ({
  transcribeOnDevice: vi.fn(),
}));

vi.mock("./transcribe", () => ({
  transcribeOnDevice: mocks.transcribeOnDevice,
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

const trackStop = vi.fn();
const getUserMedia = vi.fn(async () => ({
  getTracks: () => [{ stop: trackStop }],
}));

beforeEach(() => {
  vi.clearAllMocks();
  localStorage.clear();
  mocks.transcribeOnDevice.mockImplementation(
    (_blob: Blob, onProgress: (n: number) => void) => {
      onProgress(1);
      return { promise: Promise.resolve("what is entropy"), cancel: vi.fn() };
    },
  );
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

afterEach(() => vi.unstubAllGlobals());

describe("chat dictation", () => {
  it("shows privacy and model size on first tap before the mic opens", async () => {
    const actor = userEvent.setup();
    const onTranscript = vi.fn();
    render(<ChatDictation language="yo" onTranscript={onTranscript} />);

    await actor.click(
      screen.getByRole("button", { name: /dictate into the message box/i }),
    );
    expect(getUserMedia).not.toHaveBeenCalled();
    expect(
      screen.getByText(/never sent to a cloud service/i),
    ).toBeInTheDocument();
    expect(screen.getByText(/never sent automatically/i)).toBeInTheDocument();
    expect(screen.getByText(/80 MB.*146 MB/)).toBeInTheDocument();
    expect(screen.getByLabelText(/accurate/i)).toBeChecked();

    await actor.click(screen.getByRole("button", { name: /start dictating/i }));
    expect((await screen.findAllByText(/recording/i)).length).toBeGreaterThan(
      0,
    );
    expect(getUserMedia).toHaveBeenCalledWith({
      audio: {
        echoCancellation: true,
        noiseSuppression: true,
        autoGainControl: true,
        channelCount: 1,
      },
    });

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
    expect(
      (await screen.findAllByText(/added to the message box/i)).length,
    ).toBeGreaterThan(0);
    expect(trackStop).toHaveBeenCalled();
  });

  it("records straight away once consent is remembered", async () => {
    localStorage.setItem("pagr.voice.chatDictationConsent", "yes");
    const actor = userEvent.setup();
    render(<ChatDictation onTranscript={vi.fn()} />);
    await actor.click(
      screen.getByRole("button", { name: /dictate into the message box/i }),
    );
    expect((await screen.findAllByText(/recording/i)).length).toBeGreaterThan(
      0,
    );
    expect(screen.queryByText(/start dictating/i)).not.toBeInTheDocument();
    // Discard drops the recording without transcribing.
    await actor.click(
      screen.getByRole("button", { name: /discard recording/i }),
    );
    await waitFor(() =>
      expect(screen.queryAllByText(/recording/i)).toHaveLength(0),
    );
    expect(mocks.transcribeOnDevice).not.toHaveBeenCalled();
  });

  it("announces mic denial and keeps the draft untouched", async () => {
    localStorage.setItem("pagr.voice.chatDictationConsent", "yes");
    getUserMedia.mockRejectedValueOnce(
      new DOMException("denied", "NotAllowedError"),
    );
    const actor = userEvent.setup();
    const onTranscript = vi.fn();
    render(<ChatDictation onTranscript={onTranscript} />);
    await actor.click(
      screen.getByRole("button", { name: /dictate into the message box/i }),
    );
    expect(
      (await screen.findAllByText(/microphone access was blocked/i)).length,
    ).toBeGreaterThan(0);
    expect(onTranscript).not.toHaveBeenCalled();
  });

  it("reports no speech without inserting anything", async () => {
    localStorage.setItem("pagr.voice.chatDictationConsent", "yes");
    mocks.transcribeOnDevice.mockImplementation(
      (_blob: Blob, onProgress: (n: number) => void) => {
        onProgress(1);
        return { promise: Promise.resolve(""), cancel: vi.fn() };
      },
    );
    const actor = userEvent.setup();
    const onTranscript = vi.fn();
    render(<ChatDictation onTranscript={onTranscript} />);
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
