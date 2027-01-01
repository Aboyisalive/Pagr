// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it, vi } from "vitest";

import { pickVoice, speakText, type VoiceLike } from "./speech";

function fakeWindow(overrides: Record<string, unknown>): Window {
  return {
    navigator: { userAgent: "Mozilla/5.0 Chrome/140" },
    ...overrides,
  } as unknown as Window;
}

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
