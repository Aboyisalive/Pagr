// SPDX-License-Identifier: AGPL-3.0-only
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import {
  browserSpeechSupported,
  cloudTargetFor,
  hasDictationConsent,
  loadDictationMode,
  pickCloudConnection,
  saveDictationChoice,
  startBrowserDictation,
  transcribeViaCloud,
  type DictationConnectionLike,
} from "./dictation";

function memoryStorage(initial: Record<string, string> = {}) {
  const data = { ...initial };
  return {
    getItem: (key: string) => (key in data ? data[key] : null),
    setItem: (key: string, value: string) => {
      data[key] = value;
    },
    data,
  };
}

function connection(
  overrides: Partial<DictationConnectionLike>,
): DictationConnectionLike {
  return {
    id: "conn-1",
    kind: "api_key",
    adapter: "openai_chat",
    base_url: "https://api.openai.com/v1",
    status: "active",
    last_used_at: null,
    created_at: "2026-01-01T00:00:00Z",
    ...overrides,
  };
}

describe("cloudTargetFor (mirrors the backend mapping)", () => {
  it("maps the named providers", () => {
    expect(cloudTargetFor(connection({ kind: "openrouter" }))).toEqual({
      label: "OpenRouter",
      model: "openai/whisper-large-v3",
      costKey: "openrouter",
    });
    expect(
      cloudTargetFor(connection({ base_url: "https://openrouter.ai/api/v1" }))
        ?.model,
    ).toBe("openai/whisper-large-v3");
    expect(
      cloudTargetFor(connection({ base_url: "https://api.openai.com/v1" })),
    ).toEqual({
      label: "OpenAI",
      model: "gpt-transcribe",
      costKey: "openai",
    });
    expect(
      cloudTargetFor(
        connection({ base_url: "https://api.groq.com/openai/v1" }),
      ),
    ).toEqual({ label: "Groq", model: "whisper-large-v3", costKey: "groq" });
  });

  it("falls back to a custom endpoint for other OpenAI-compatible bases", () => {
    expect(
      cloudTargetFor(connection({ base_url: "https://public.example/v1" })),
    ).toEqual({
      label: "Custom endpoint",
      model: "whisper-1",
      costKey: "custom",
    });
    expect(
      cloudTargetFor(
        connection({
          adapter: "openai_responses",
          base_url: "https://public.example/v1",
        }),
      )?.label,
    ).toBe("Custom endpoint");
  });

  it("rejects chat-only providers, kinds and adapters", () => {
    const incapable: DictationConnectionLike[] = [
      connection({
        adapter: "anthropic",
        base_url: "https://public.example/v1",
      }),
      connection({ base_url: "https://api.anthropic.com/v1" }),
      connection({ kind: "meta", base_url: "https://api.openai.com/v1" }),
      connection({ base_url: "https://api.meta.ai/v1" }),
      connection({ kind: "chatgpt_plan", adapter: "openai_responses" }),
      connection({ kind: "local_endpoint" }),
      connection({
        base_url: "https://generativelanguage.googleapis.com/v1beta/openai",
      }),
      connection({ base_url: "https://integrate.api.nvidia.com/v1" }),
      connection({ base_url: "https://api.deepseek.com" }),
      connection({
        adapter: "bogus" as never,
        base_url: "https://public.example/v1",
      }),
    ];
    for (const candidate of incapable) {
      expect(cloudTargetFor(candidate)).toBeUndefined();
    }
  });

  it("does not let a lookalike host borrow OpenAI's model", () => {
    expect(
      cloudTargetFor(
        connection({ base_url: "https://api.openai.com.evil.example/v1" }),
      )?.label,
    ).toBe("Custom endpoint");
  });
});

describe("pickCloudConnection", () => {
  it("prefers the most recently used active capable connection", () => {
    const never = connection({
      id: "never",
      base_url: "https://api.groq.com/openai/v1",
    });
    const recent = connection({
      id: "recent",
      last_used_at: "2026-02-01T00:00:00Z",
    });
    const older = connection({
      id: "older",
      last_used_at: "2026-01-15T00:00:00Z",
      created_at: "2026-01-20T00:00:00Z",
    });
    const picked = pickCloudConnection([never, older, recent]);
    expect(picked?.connection.id).toBe("recent");
    expect(picked?.target.label).toBe("OpenAI");
  });

  it("skips disabled, needs-reconnect and incapable connections", () => {
    const picked = pickCloudConnection([
      connection({ id: "off", status: "disabled" }),
      connection({ id: "stale", status: "needs_reconnect" }),
      connection({
        id: "anthropic",
        adapter: "anthropic",
        base_url: "https://public.example/v1",
      }),
    ]);
    expect(picked).toBeUndefined();
    expect(pickCloudConnection(undefined)).toBeUndefined();
    expect(pickCloudConnection([])).toBeUndefined();
  });

  it("falls back to newest created when nothing was ever used", () => {
    const picked = pickCloudConnection([
      connection({ id: "old", created_at: "2026-01-01T00:00:00Z" }),
      connection({ id: "new", created_at: "2026-03-01T00:00:00Z" }),
    ]);
    expect(picked?.connection.id).toBe("new");
  });
});

describe("dictation mode persistence", () => {
  it("saves mode and v2 consent together", () => {
    const storage = memoryStorage();
    expect(hasDictationConsent(storage)).toBe(false);
    expect(loadDictationMode(storage)).toBeUndefined();
    saveDictationChoice("cloud", storage);
    expect(hasDictationConsent(storage)).toBe(true);
    expect(loadDictationMode(storage)).toBe("cloud");
    expect(storage.data["pagr.voice.dictationConsent"]).toBe("v2");
  });

  it("does not count the old on-device-only consent as v2 consent", () => {
    const storage = memoryStorage({
      "pagr.voice.chatDictationConsent": "yes",
      "pagr.voice.dictationMode": "device",
    });
    expect(hasDictationConsent(storage)).toBe(false);
  });

  it("ignores unknown stored modes", () => {
    const storage = memoryStorage({
      "pagr.voice.dictationMode": "carrier-pigeon",
    });
    expect(loadDictationMode(storage)).toBeUndefined();
  });
});

describe("browserSpeechSupported", () => {
  it("detects both constructor spellings", () => {
    const ctor = function () {} as never;
    expect(browserSpeechSupported({})).toBe(false);
    expect(browserSpeechSupported({ SpeechRecognition: ctor })).toBe(true);
    expect(browserSpeechSupported({ webkitSpeechRecognition: ctor })).toBe(
      true,
    );
  });
});

describe("transcribeViaCloud", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("posts multipart with CSRF and maps the response", async () => {
    const fetchMock = vi.fn(async () => {
      return new Response(
        JSON.stringify({
          text: "cloud words",
          provider_label: "Groq",
          model: "whisper-large-v3",
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    });
    vi.stubGlobal("fetch", fetchMock);

    const result = await transcribeViaCloud(
      new Blob(["audio-bytes"], { type: "audio/webm" }),
      {
        durationMs: 2500,
        language: "en",
        connectionId: "conn-9",
      },
    );
    expect(result).toEqual({
      text: "cloud words",
      providerLabel: "Groq",
      model: "whisper-large-v3",
    });

    const [url, init] = fetchMock.mock.calls[0] as unknown as [
      string,
      RequestInit & { headers: Record<string, string> },
    ];
    expect(url).toBe("/api/v1/dictation/transcribe");
    expect(init.method).toBe("POST");
    expect(init.credentials).toBe("include");
    expect(init.headers["X-Pagr-CSRF"]).toBe("1");
    const form = init.body as FormData;
    expect(form.get("duration_ms")).toBe("2500");
    expect(form.get("language")).toBe("en");
    expect(form.get("connection_id")).toBe("conn-9");
    const file = form.get("file") as File;
    expect(file.name).toBe("dictation.webm");
    expect(file.type).toBe("audio/webm");
    expect(file.size).toBe("audio-bytes".length);
  });

  it("throws the server problem detail on failure", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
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
      ),
    );
    await expect(
      transcribeViaCloud(new Blob(["x"], { type: "audio/webm" }), {
        durationMs: 1000,
      }),
    ).rejects.toThrow("No dictation-capable connection is connected.");
  });
});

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
  emitError(error: string) {
    this.onerror?.({ error });
  }
}

describe("startBrowserDictation", () => {
  beforeEach(() => {
    FakeRecognition.instances = [];
    Object.defineProperty(window, "SpeechRecognition", {
      value: FakeRecognition,
      configurable: true,
    });
  });

  afterEach(() => {
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    delete (window as any).SpeechRecognition;
  });

  it("streams interim text and delivers the final on stop", () => {
    const onInterim = vi.fn();
    const onFinal = vi.fn();
    const onError = vi.fn();
    const stop = startBrowserDictation({
      language: "en",
      onInterim,
      onFinal,
      onError,
    });
    const recognition = FakeRecognition.instances[0];
    expect(recognition.continuous).toBe(true);
    expect(recognition.interimResults).toBe(true);
    expect(recognition.lang).toBe("en");
    expect(recognition.start).toHaveBeenCalledOnce();

    recognition.emitInterim("hel");
    expect(onInterim).toHaveBeenLastCalledWith("hel");
    recognition.emitFinal("hello");
    expect(onInterim).toHaveBeenLastCalledWith("hello");

    stop();
    expect(onFinal).toHaveBeenCalledTimes(1);
    expect(onFinal).toHaveBeenCalledWith("hello");
    expect(onError).not.toHaveBeenCalled();
  });

  it("reports errors instead of a final transcript", () => {
    const onFinal = vi.fn();
    const onError = vi.fn();
    startBrowserDictation({ onInterim: vi.fn(), onFinal, onError });
    const recognition = FakeRecognition.instances[0];
    recognition.emitError("no-speech");
    recognition.onend?.();
    expect(onError).toHaveBeenCalledOnce();
    expect(onError.mock.calls[0][0].message).toContain("no-speech");
    expect(onFinal).not.toHaveBeenCalled();
  });

  it("calls onError immediately when unsupported", () => {
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    delete (window as any).SpeechRecognition;
    const onError = vi.fn();
    const stop = startBrowserDictation({
      onInterim: vi.fn(),
      onFinal: vi.fn(),
      onError,
    });
    expect(onError).toHaveBeenCalledOnce();
    expect(() => stop()).not.toThrow();
  });
});
