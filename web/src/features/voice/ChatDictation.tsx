// SPDX-License-Identifier: AGPL-3.0-only
import { Loader2, Mic, Square, X } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

import { transcribeOnDevice, type Transcription } from "./transcribe";
import {
  MIC_CONSTRAINTS,
  loadWhisperModelChoice,
  pickRecorderMimeType,
  saveWhisperModelChoice,
  whisperDownloadMb,
  whisperLanguageHint,
  type WhisperModelChoice as Choice,
} from "./whisper";
import { WhisperModelChoice } from "./WhisperModelChoice";

const CONSENT_STORAGE_KEY = "pagr.voice.chatDictationConsent";
const MAX_DICTATION_SECONDS = 120;

type Phase = "idle" | "consent" | "recording" | "transcribing";

function formatElapsed(totalSeconds: number): string {
  const seconds = Math.max(0, Math.floor(totalSeconds));
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
}

function hasConsent(): boolean {
  try {
    return localStorage.getItem(CONSENT_STORAGE_KEY) === "yes";
  } catch {
    return false;
  }
}

function rememberConsent(): void {
  try {
    localStorage.setItem(CONSENT_STORAGE_KEY, "yes");
  } catch {
    // Consent will simply be asked again next time.
  }
}

/**
 * Chat dictation: record, transcribe on this device with Whisper,
 * and hand the text to the composer as an editable draft. It never
 * sends the message and never sends audio anywhere. The first tap
 * shows the privacy note and the one-time model download size
 * before the microphone opens; later taps record straight away.
 * Rendered by ChatPanel only while the voice_capture flag is on.
 */
export function ChatDictation({
  language,
  onTranscript,
  disabled = false,
}: {
  /** Notebook output language, used as the transcription hint. */
  language?: string;
  onTranscript: (text: string) => void;
  disabled?: boolean;
}) {
  const { t, i18n } = useTranslation();
  const ids = useId();
  const [phase, setPhase] = useState<Phase>("idle");
  const [model, setModel] = useState<Choice>(() => loadWhisperModelChoice());
  const [elapsed, setElapsed] = useState(0);
  const [progress, setProgress] = useState(0);
  const [status, setStatus] = useState<string | undefined>();
  const [error, setError] = useState<string | undefined>();

  const micButtonRef = useRef<HTMLButtonElement>(null);
  const consentStartRef = useRef<HTMLButtonElement>(null);
  const recorderRef = useRef<MediaRecorder | undefined>(undefined);
  const streamRef = useRef<MediaStream | undefined>(undefined);
  const chunksRef = useRef<Blob[]>([]);
  const startedAtRef = useRef(0);
  const discardRef = useRef(false);
  const transcriptionRef = useRef<Transcription | undefined>(undefined);
  const phaseRef = useRef<Phase>("idle");
  phaseRef.current = phase;

  function chooseModel(choice: Choice) {
    setModel(choice);
    saveWhisperModelChoice(choice);
  }

  function stopTracks() {
    streamRef.current?.getTracks().forEach((track) => track.stop());
    streamRef.current = undefined;
  }

  // Release the microphone and any worker on unmount, always.
  useEffect(
    () => () => {
      streamRef.current?.getTracks().forEach((track) => track.stop());
      transcriptionRef.current?.cancel();
    },
    [],
  );

  // Focus the consent action when the panel opens; Escape closes
  // it and returns focus to the mic button.
  useEffect(() => {
    if (phase === "consent") consentStartRef.current?.focus();
  }, [phase]);

  // Elapsed timer + cap: at the limit, stop and transcribe what
  // was captured rather than discarding it.
  useEffect(() => {
    if (phase !== "recording") return;
    const timer = setInterval(() => {
      const total = (Date.now() - startedAtRef.current) / 1000;
      setElapsed(total);
      if (total >= MAX_DICTATION_SECONDS) recorderRef.current?.stop();
    }, 250);
    return () => clearInterval(timer);
  }, [phase]);

  async function transcribe(blob: Blob) {
    setPhase("transcribing");
    setProgress(0);
    setStatus(t("voice.chatDictateTranscribing", { progress: 0 }));
    const job = transcribeOnDevice(
      blob,
      (value) => {
        const percent = Math.round(value * 100);
        setProgress(percent);
        setStatus(t("voice.chatDictateTranscribing", { progress: percent }));
      },
      {
        model,
        language: whisperLanguageHint(language, i18n.language),
      },
    );
    transcriptionRef.current = job;
    try {
      const text = (await job.promise).trim();
      if (text) {
        onTranscript(text);
        setStatus(t("voice.chatDictateInserted"));
      } else {
        setStatus(t("voice.chatDictateNoSpeech"));
      }
      setPhase("idle");
    } catch (transcribeError) {
      if (
        transcribeError instanceof Error &&
        transcribeError.message === "cancelled"
      ) {
        setStatus(undefined);
      } else {
        setError(t("voice.chatDictateFailed"));
        setStatus(undefined);
      }
      setPhase("idle");
    } finally {
      transcriptionRef.current = undefined;
    }
  }

  async function startRecording() {
    setError(undefined);
    setStatus(undefined);
    if (!window.isSecureContext) {
      setError(t("voice.insecure"));
      setPhase("idle");
      return;
    }
    if (
      typeof MediaRecorder === "undefined" ||
      !navigator.mediaDevices?.getUserMedia
    ) {
      setError(t("voice.unsupported"));
      setPhase("idle");
      return;
    }
    let stream: MediaStream;
    try {
      stream = await navigator.mediaDevices.getUserMedia(MIC_CONSTRAINTS);
    } catch (micError) {
      const name = micError instanceof DOMException ? micError.name : "";
      setError(
        name === "NotAllowedError" || name === "SecurityError"
          ? t("voice.micDenied")
          : name === "NotFoundError" || name === "OverconstrainedError"
            ? t("voice.micMissing")
            : t("voice.micFailed"),
      );
      setPhase("idle");
      return;
    }
    streamRef.current = stream;
    const picked = pickRecorderMimeType();
    const recorder = new MediaRecorder(
      stream,
      picked ? { mimeType: picked } : undefined,
    );
    recorderRef.current = recorder;
    chunksRef.current = [];
    discardRef.current = false;
    recorder.ondataavailable = (event) => {
      if (event.data.size > 0) chunksRef.current.push(event.data);
    };
    recorder.onstop = () => {
      stopTracks();
      recorderRef.current = undefined;
      if (discardRef.current) {
        setStatus(undefined);
        setPhase("idle");
        return;
      }
      const blob = new Blob(chunksRef.current, {
        type: recorder.mimeType || picked || "audio/webm",
      });
      void transcribe(blob);
    };
    startedAtRef.current = Date.now();
    setElapsed(0);
    recorder.start(1000);
    setPhase("recording");
    setStatus(t("voice.chatDictateRecording", { time: "0:00" }));
  }

  function onMicTap() {
    if (phase === "recording") {
      recorderRef.current?.stop();
      return;
    }
    if (phase !== "idle") return;
    // First tap ever: privacy + model size before the mic opens.
    if (!hasConsent()) {
      setError(undefined);
      setStatus(undefined);
      setPhase("consent");
      return;
    }
    void startRecording();
  }

  function confirmConsent() {
    rememberConsent();
    void startRecording();
  }

  function cancelConsent() {
    setPhase("idle");
    micButtonRef.current?.focus();
  }

  function discardRecording() {
    discardRef.current = true;
    recorderRef.current?.stop();
  }

  const panelOpen = phase !== "idle" || Boolean(error) || Boolean(status);

  return (
    <>
      {panelOpen ? (
        <div
          role={phase === "consent" ? "dialog" : undefined}
          aria-label={
            phase === "consent" ? t("voice.chatDictateTitle") : undefined
          }
          onKeyDown={(event) => {
            if (event.key === "Escape" && phase === "consent") {
              event.stopPropagation();
              cancelConsent();
            }
          }}
          className="absolute right-0 bottom-full z-20 mb-2 w-[min(24rem,calc(100vw-2rem))] rounded-3xl border border-[var(--glass-border)] bg-card p-4 text-card-foreground shadow-2xl"
        >
          {phase === "consent" ? (
            <div className="space-y-3">
              <h3 className="text-sm font-semibold">
                {t("voice.chatDictateTitle")}
              </h3>
              <p className="text-sm text-muted-foreground">
                {t("voice.chatDictatePrivacy", {
                  size: whisperDownloadMb(model),
                })}
              </p>
              <WhisperModelChoice
                value={model}
                onChange={chooseModel}
                idPrefix={ids}
              />
              <div className="flex flex-wrap gap-2">
                <Button
                  ref={consentStartRef}
                  type="button"
                  className="min-h-11 flex-1 rounded-full"
                  onClick={confirmConsent}
                >
                  <Mic aria-hidden="true" />
                  {t("voice.chatDictateStart")}
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  className="min-h-11 rounded-full"
                  onClick={cancelConsent}
                >
                  {t("voice.chatDictateCancel")}
                </Button>
              </div>
            </div>
          ) : phase === "recording" ? (
            <div className="flex flex-wrap items-center gap-2">
              <p className="flex min-w-0 flex-1 items-center gap-2 text-sm font-semibold">
                <span
                  aria-hidden="true"
                  className="size-3 shrink-0 animate-pulse rounded-full bg-destructive"
                />
                {t("voice.chatDictateRecording", {
                  time: formatElapsed(elapsed),
                })}
              </p>
              <Button
                type="button"
                size="sm"
                className="min-h-11 rounded-full"
                onClick={() => recorderRef.current?.stop()}
              >
                <Square aria-hidden="true" />
                {t("voice.chatDictateStop")}
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="min-h-11 rounded-full"
                onClick={discardRecording}
              >
                <X aria-hidden="true" />
                {t("voice.chatDictateDiscard")}
              </Button>
            </div>
          ) : phase === "transcribing" ? (
            <div className="flex flex-wrap items-center gap-2">
              <p className="flex min-w-0 flex-1 items-center gap-2 text-sm font-semibold">
                <Loader2
                  aria-hidden="true"
                  className="size-4 shrink-0 animate-spin"
                />
                {t("voice.chatDictateTranscribing", { progress })}
              </p>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="min-h-11 rounded-full"
                onClick={() => transcriptionRef.current?.cancel()}
              >
                {t("voice.chatDictateCancelTranscribe")}
              </Button>
            </div>
          ) : error ? (
            <p role="alert" className="text-sm font-medium">
              {error}
            </p>
          ) : status ? (
            <p className="text-sm text-muted-foreground">{status}</p>
          ) : null}
        </div>
      ) : null}

      {/* Screen-reader announcements for every state change. */}
      <span aria-live="polite" className="sr-only">
        {phase === "recording"
          ? t("voice.chatDictateRecording", { time: formatElapsed(elapsed) })
          : phase === "transcribing"
            ? t("voice.chatDictateTranscribing", { progress })
            : (error ?? status ?? "")}
      </span>

      <Button
        ref={micButtonRef}
        type="button"
        variant="ghost"
        size="icon"
        className={cn("shrink-0", phase === "recording" && "text-destructive")}
        aria-label={
          phase === "recording" ? t("voice.stop") : t("voice.chatDictate")
        }
        aria-expanded={phase === "consent"}
        disabled={disabled || phase === "transcribing"}
        onClick={onMicTap}
      >
        {phase === "transcribing" ? (
          <Loader2 aria-hidden="true" className="animate-spin" />
        ) : phase === "recording" ? (
          <Square aria-hidden="true" />
        ) : (
          <Mic aria-hidden="true" />
        )}
      </Button>
    </>
  );
}
