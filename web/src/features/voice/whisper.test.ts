// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";

import {
  MIC_CONSTRAINTS,
  WHISPER_MODELS,
  loadWhisperModelChoice,
  prepareSamplesForWhisper,
  saveWhisperModelChoice,
  whisperDownloadMb,
  whisperLanguageHint,
} from "./whisper";

function memoryStorage(initial: Record<string, string> = {}) {
  const map = new Map(Object.entries(initial));
  return {
    getItem: (key: string) => map.get(key) ?? null,
    setItem: (key: string, value: string) => void map.set(key, value),
    map,
  };
}

describe("whisper model choice", () => {
  it("defaults to Accurate whisper-base with stated sizes", () => {
    expect(loadWhisperModelChoice(memoryStorage())).toBe("accurate");
    expect(WHISPER_MODELS.accurate.modelId).toBe("onnx-community/whisper-base");
    expect(whisperDownloadMb("accurate", false)).toBe(80);
    expect(whisperDownloadMb("accurate", true)).toBe(146);
    expect(WHISPER_MODELS.fast.modelId).toBe("onnx-community/whisper-tiny");
    expect(whisperDownloadMb("fast", false)).toBe(39);
    expect(whisperDownloadMb("fast", true)).toBe(73);
  });

  it("persists the choice and ignores unknown values", () => {
    const storage = memoryStorage();
    saveWhisperModelChoice("fast", storage);
    expect(loadWhisperModelChoice(storage)).toBe("fast");
    saveWhisperModelChoice("accurate", storage);
    expect(loadWhisperModelChoice(storage)).toBe("accurate");
    expect(
      loadWhisperModelChoice(
        memoryStorage({ "pagr.voice.whisperModel": "large-v3" }),
      ),
    ).toBe("accurate");
  });

  it("survives storage that throws", () => {
    const broken = {
      getItem: () => {
        throw new Error("denied");
      },
      setItem: () => {
        throw new Error("denied");
      },
    };
    expect(loadWhisperModelChoice(broken)).toBe("accurate");
    expect(() => saveWhisperModelChoice("fast", broken)).not.toThrow();
  });
});

describe("whisper language hint", () => {
  it("prefers the notebook language over the UI language", () => {
    expect(whisperLanguageHint("fr", "en-US")).toBe("fr");
    expect(whisperLanguageHint("yo", "en")).toBe("yo");
    expect(whisperLanguageHint("pt-BR", "en")).toBe("pt");
  });

  it("falls back to the UI language, then auto-detect", () => {
    expect(whisperLanguageHint(undefined, "es-ES")).toBe("es");
    expect(whisperLanguageHint("xx", "de")).toBe("de");
    expect(whisperLanguageHint("xx", "zz")).toBeUndefined();
    expect(whisperLanguageHint(undefined, undefined)).toBeUndefined();
    expect(whisperLanguageHint("", "")).toBeUndefined();
  });
});

describe("microphone constraints", () => {
  it("asks for echo/noise/auto-gain processing, mono", () => {
    expect(MIC_CONSTRAINTS).toEqual({
      audio: {
        echoCancellation: true,
        noiseSuppression: true,
        autoGainControl: true,
        channelCount: 1,
      },
    });
  });
});

describe("prepareSamplesForWhisper", () => {
  const rate = 16_000;
  const silence = (seconds: number) =>
    new Float32Array(Math.round(seconds * rate));
  const tone = (seconds: number, amplitude: number) => {
    const out = new Float32Array(Math.round(seconds * rate));
    for (let i = 0; i < out.length; i++) {
      out[i] = amplitude * Math.sin((2 * Math.PI * 220 * i) / rate);
    }
    return out;
  };
  const join = (...parts: Float32Array[]) => {
    const out = new Float32Array(parts.reduce((n, p) => n + p.length, 0));
    let offset = 0;
    for (const part of parts) {
      out.set(part, offset);
      offset += part.length;
    }
    return out;
  };
  const peakOf = (samples: Float32Array) =>
    samples.reduce((peak, s) => Math.max(peak, Math.abs(s)), 0);

  it("returns empty for silence so the model never runs on it", () => {
    expect(prepareSamplesForWhisper(silence(3), rate)).toHaveLength(0);
    expect(prepareSamplesForWhisper(tone(2, 0.001), rate)).toHaveLength(0);
    expect(prepareSamplesForWhisper(new Float32Array(0), rate)).toHaveLength(0);
  });

  it("trims leading/trailing silence, keeping a small pad", () => {
    const prepared = prepareSamplesForWhisper(
      join(silence(2), tone(1, 0.5), silence(2)),
      rate,
    );
    // 1s of speech + 200ms pad each side, well under the 5s input.
    expect(prepared.length).toBeGreaterThan(rate);
    expect(prepared.length).toBeLessThan(1.6 * rate);
  });

  it("peak-normalises quiet speech without clipping", () => {
    const prepared = prepareSamplesForWhisper(tone(1, 0.05), rate);
    expect(peakOf(prepared)).toBeGreaterThan(0.9);
    expect(peakOf(prepared)).toBeLessThanOrEqual(0.95);
  });

  it("leaves already-loud speech at its level", () => {
    const prepared = prepareSamplesForWhisper(tone(1, 0.99), rate);
    expect(peakOf(prepared)).toBeGreaterThan(0.95);
    expect(peakOf(prepared)).toBeLessThanOrEqual(1);
  });

  it("caps the gain on very quiet speech", () => {
    const prepared = prepareSamplesForWhisper(tone(1, 0.01), rate);
    // 24x cap: 0.01 -> at most 0.24, not a noise blow-up to 0.95.
    expect(peakOf(prepared)).toBeLessThanOrEqual(0.25);
    expect(prepared.length).toBeGreaterThan(0);
  });
});
