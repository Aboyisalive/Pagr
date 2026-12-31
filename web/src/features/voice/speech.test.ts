// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it, vi } from "vitest";

import {
  dictationMode,
  pickVoice,
  speakText,
  startDictation,
  type SpeechRecognitionLike,
  type VoiceLike,
} from "./speech";

class FakeRecognition implements SpeechRecognitionLike {
  lang = "";
  continuous = false;
  interimResults = false;
  onresult: SpeechRecognitionLike["onresult"] = null;
  onerror: SpeechRecognitionLike["onerror"] = null;
  onend: SpeechRecognitionLike["onend"] = null;
  started = false;
  start() {
    this.started = true;
  }
  stop() {}
  abort() {}
}

class LocalRecognition extends FakeRecognition {
  processLocally = false;
}

function fakeWindow(overrides: Record<string, unknown>): Window {
  return {
    navigator: { userAgent: "Mozilla/5.0 Chrome/140" },
    ...overrides,
  } as unknown as Window;
}

describe("dictationMode", () => {
  it("is unsupported without a recognition constructor", () => {
    expect(dictationMode(fakeWindow({}))).toBe("unsupported");
  });

  it("is cloud for Chrome-style recognition without processLocally", () => {
    const win = fakeWindow({ webkitSpeechRecognition: FakeRecognition });
    expect(dictationMode(win)).toBe("cloud");
  });

  it("is on-device when processLocally exists", () => {
    const win = fakeWindow({ SpeechRecognition: LocalRecognition });
    expect(dictationMode(win)).toBe("on-device");
  });

  it("is on-device for Firefox desktop", () => {
    const win = fakeWindow({
      SpeechRecognition: FakeRecognition,
      navigator: { userAgent: "Mozilla/5.0 Firefox/160.0" },
    });
    expect(dictationMode(win)).toBe("on-device");
  });
});

describe("startDictation", () => {
  it("refuses cloud mode without the opt-in tick", () => {
    const onError = vi.fn();
    const result = startDictation({
      mode: "cloud",
      cloudOptIn: false,
      onFinal: vi.fn(),
      onInterim: vi.fn(),
      onError,
      onEnd: vi.fn(),
      win: fakeWindow({ SpeechRecognition: FakeRecognition }),
    });
    expect(result).toBeUndefined();
    expect(onError).toHaveBeenCalledWith("cloud-opt-in-required");
  });

  it("sets processLocally in on-device mode and streams finals", () => {
    const onFinal = vi.fn();
    const onInterim = vi.fn();
    const recognition = startDictation({
      mode: "on-device",
      cloudOptIn: false,
      onFinal,
      onInterim,
      onError: vi.fn(),
      onEnd: vi.fn(),
      win: fakeWindow({ SpeechRecognition: LocalRecognition }),
    }) as LocalRecognition;
    expect(recognition.processLocally).toBe(true);
    expect(recognition.started).toBe(true);
    recognition.onresult?.({
      resultIndex: 0,
      results: [
        { isFinal: false, length: 1, 0: { transcript: "ent" } },
        { isFinal: true, length: 1, 0: { transcript: "entropy rises" } },
      ],
    });
    expect(onInterim).toHaveBeenCalledWith("ent");
    expect(onFinal).toHaveBeenCalledWith("entropy rises");
  });
});

const voices: VoiceLike[] = [
  { name: "Remote English", lang: "en-US", localService: false },
  { name: "Local French", lang: "fr-FR", localService: true },
  { name: "Local English", lang: "en-GB", localService: true },
];

describe("pickVoice / speakText (TTS privacy)", () => {
  it("prefers a local same-language voice over an exact remote one", () => {
    expect(pickVoice(voices, "en-US")?.name).toBe("Local English");
  });

  it("never picks a remote voice without explicit opt-in", () => {
    const remoteOnly = voices.filter((v) => !v.localService);
    expect(pickVoice(remoteOnly, "en-US")).toBeUndefined();
    expect(pickVoice(remoteOnly, "en-US", true)?.name).toBe("Remote English");
  });

  it("reports remote-only instead of speaking", () => {
    const speak = vi.fn();
    class FakeUtterance {
      lang = "";
      voice: unknown;
      constructor(public text: string) {}
    }
    const win = fakeWindow({
      SpeechSynthesisUtterance: FakeUtterance,
      speechSynthesis: {
        getVoices: () => voices.filter((v) => !v.localService),
        cancel: vi.fn(),
        speak,
      },
    });
    expect(speakText("question", { win })).toEqual({ status: "remote-only" });
    expect(speak).not.toHaveBeenCalled();
  });

  it("speaks with the local voice", () => {
    const speak = vi.fn();
    class FakeUtterance {
      lang = "";
      voice: { name: string } | undefined;
      constructor(public text: string) {}
    }
    const win = fakeWindow({
      SpeechSynthesisUtterance: FakeUtterance,
      speechSynthesis: {
        getVoices: () => voices,
        cancel: vi.fn(),
        speak,
      },
    });
    const result = speakText("question", { win });
    expect(result.status).toBe("speaking");
    expect(speak).toHaveBeenCalledOnce();
    expect(speak.mock.calls[0][0].voice.name).toBe("Local English");
  });
});
