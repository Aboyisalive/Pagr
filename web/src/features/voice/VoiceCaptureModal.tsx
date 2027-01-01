// SPDX-License-Identifier: AGPL-3.0-only
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Loader2,
  Mic,
  Pause,
  Play,
  Square,
  Trash2,
  Volume2,
  X,
} from "lucide-react";
import {
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
} from "react";
import { useTranslation } from "react-i18next";
import { createPortal } from "react-dom";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { connectionsQueryKey, listConnections } from "@/lib/api/connections";
import { notesQueryKey } from "@/lib/api/notes";
import { sourcesQueryKey } from "@/lib/api/sources";
import {
  createVoiceNote,
  createVoiceSource,
  isNetworkFailure,
} from "@/lib/api/voice";
import { useModalDialog } from "@/lib/useModalDialog";
import { cn } from "@/lib/utils";

import {
  browserSpeechSupported,
  loadDictationMode,
  pickCloudConnection,
  saveDictationChoice,
  startBrowserDictation,
  transcribeViaCloud,
  type DictationMode,
} from "./dictation";
import { DictationModeChoice } from "./DictationModeChoice";
import { speakText, stopSpeaking } from "./speech";
import {
  MIC_CONSTRAINTS,
  loadWhisperModelChoice,
  pickRecorderMimeType,
  saveWhisperModelChoice,
  whisperLanguageHint,
  type WhisperModelChoice as ModelChoice,
} from "./whisper";
import {
  enqueueCapture,
  flushQueue,
  indexedDbQueueStore,
  type QueueStore,
  type QueuedCapture,
} from "./queue";
import { transcribeOnDevice } from "./transcribe";

const MAX_VOICE_SECONDS = 600;
const MAX_VOICE_BYTES = 15 * 1024 * 1024;

function formatElapsed(totalSeconds: number): string {
  const seconds = Math.max(0, Math.floor(totalSeconds));
  const minutes = Math.floor(seconds / 60);
  return `${minutes}:${String(seconds % 60).padStart(2, "0")}`;
}

type Phase = "idle" | "recording" | "paused" | "review" | "saving" | "saved";

/**
 * Voice capture (Phase 1C + cloud dictation slice B,
 * docs/VOICE.md): record/pause and transcribe in the chosen
 * dictation mode — cloud via the user's own connected provider,
 * browser speech alongside the recording, or on-device Whisper
 * (Accurate base by default, Fast tiny as a persisted choice;
 * only ever downloaded after device mode is explicitly chosen
 * and Transcribe pressed). Editable transcript, save as note or
 * source, offline queue.
 * Rendered only when the server flag is on; lazy-loaded by the
 * workspace so flag-off users download none of it.
 */
export function VoiceCaptureModal({
  notebookId,
  language,
  onClose,
  queueStore = indexedDbQueueStore,
}: {
  notebookId: string;
  /** Notebook output language, used as the transcription hint. */
  language?: string;
  onClose: () => void;
  queueStore?: QueueStore;
}) {
  const { t, i18n } = useTranslation();
  const ids = useId();
  const queryClient = useQueryClient();
  const dialogRef = useRef<HTMLDivElement>(null);
  useModalDialog({ open: true, onEscape: onClose });

  const [phase, setPhase] = useState<Phase>("idle");
  const [elapsed, setElapsed] = useState(0);
  const [error, setError] = useState<string | undefined>();
  const [notice, setNotice] = useState<string | undefined>();
  const [audio, setAudio] = useState<Blob | undefined>();
  const [mimeType, setMimeType] = useState("audio/webm");
  const [durationMs, setDurationMs] = useState(0);
  const [transcript, setTranscript] = useState("");
  const [title, setTitle] = useState("");
  const [target, setTarget] = useState<"note" | "source">("note");
  const [model, setModel] = useState<ModelChoice>(() =>
    loadWhisperModelChoice(),
  );
  const [transcribing, setTranscribing] = useState<number | undefined>();
  const [listening, setListening] = useState(false);
  const [queued, setQueued] = useState<QueuedCapture[]>([]);
  const [mode, setMode] = useState<DictationMode>(
    () => loadDictationMode() ?? "device",
  );
  const [browserInterim, setBrowserInterim] = useState("");

  const connectionsQuery = useQuery({
    queryKey: connectionsQueryKey,
    queryFn: () => listConnections(),
  });
  const pickedCloud = useMemo(
    () => pickCloudConnection(connectionsQuery.data),
    [connectionsQuery.data],
  );
  const browserSupported = browserSpeechSupported();
  const modeEditedRef = useRef(false);
  const modeRef = useRef<DictationMode>(mode);
  modeRef.current = mode;

  const recorderRef = useRef<MediaRecorder | undefined>(undefined);
  const streamRef = useRef<MediaStream | undefined>(undefined);
  const chunksRef = useRef<Blob[]>([]);
  const bytesRef = useRef(0);
  const startedAtRef = useRef(0);
  const accumulatedRef = useRef(0);
  const capNoticeRef = useRef<string | undefined>(undefined);
  const transcriptionRef = useRef<{ cancel: () => void } | undefined>(
    undefined,
  );
  const audioUrlRef = useRef<string | undefined>(undefined);
  const [audioUrl, setAudioUrl] = useState<string | undefined>();
  const cloudAbortRef = useRef<AbortController | undefined>(undefined);
  const browserStopRef = useRef<(() => void) | undefined>(undefined);
  const browserFinalRef = useRef("");
  const browserInterimRef = useRef("");

  const refreshQueue = useCallback(async () => {
    try {
      const items = await queueStore.list();
      setQueued(items.filter((item) => item.notebookId === notebookId));
    } catch {
      setQueued([]);
    }
  }, [notebookId, queueStore]);

  useEffect(() => {
    void refreshQueue();
  }, [refreshQueue]);

  const stopTracks = useCallback(() => {
    streamRef.current?.getTracks().forEach((track) => track.stop());
    streamRef.current = undefined;
  }, []);

  function chooseModel(choice: ModelChoice) {
    setModel(choice);
    saveWhisperModelChoice(choice);
  }

  function chooseMode(next: DictationMode) {
    modeEditedRef.current = true;
    setMode(next);
    // Same persisted choice as chat dictation (mode + v2 consent).
    saveDictationChoice(next);
  }

  // Until the user picks, follow the best available default once
  // connections load: cloud, then browser, then device.
  useEffect(() => {
    if (!modeEditedRef.current && !loadDictationMode()) {
      setMode(pickedCloud ? "cloud" : browserSupported ? "browser" : "device");
    }
  }, [pickedCloud, browserSupported]);

  function startBrowserAlongside() {
    browserStopRef.current = startBrowserDictation({
      language: whisperLanguageHint(language, i18n.language) ?? i18n.language,
      onInterim: (text) => {
        browserInterimRef.current = text;
        const prior = browserFinalRef.current.trim();
        setBrowserInterim(prior ? `${prior} ${text}`.trim() : text);
      },
      onFinal: (text) => {
        browserStopRef.current = undefined;
        const prior = browserFinalRef.current.trim();
        browserFinalRef.current = [prior, text.trim()]
          .filter(Boolean)
          .join(" ");
        browserInterimRef.current = "";
        setBrowserInterim(browserFinalRef.current);
      },
      onError: () => {
        browserStopRef.current = undefined;
        // The recording itself is unaffected; Transcribe will
        // report that browser speech produced nothing.
      },
    });
  }

  function stopBrowserAlongside() {
    try {
      browserStopRef.current?.();
    } catch {
      // Recognition was already gone.
    }
    browserStopRef.current = undefined;
  }

  function cancelTranscription() {
    transcriptionRef.current?.cancel();
    cloudAbortRef.current?.abort();
  }

  // Release the microphone and any worker/voice on unmount, always.
  useEffect(
    () => () => {
      stopBrowserAlongside();
      cloudAbortRef.current?.abort();
      stopTracks();
      transcriptionRef.current?.cancel();
      stopSpeaking();
      if (audioUrlRef.current) URL.revokeObjectURL(audioUrlRef.current);
    },
    [stopTracks],
  );

  // Elapsed timer + 10-minute auto-stop.
  useEffect(() => {
    if (phase !== "recording") return;
    const timer = setInterval(() => {
      const total =
        accumulatedRef.current + (Date.now() - startedAtRef.current) / 1000;
      setElapsed(total);
      if (total >= MAX_VOICE_SECONDS) {
        capNoticeRef.current = t("voice.capReached");
        recorderRef.current?.stop();
      }
    }, 250);
    return () => clearInterval(timer);
  }, [phase, t]);

  async function startRecording() {
    setError(undefined);
    setNotice(undefined);
    if (!window.isSecureContext) {
      setError(t("voice.insecure"));
      return;
    }
    if (
      typeof MediaRecorder === "undefined" ||
      !navigator.mediaDevices?.getUserMedia
    ) {
      setError(t("voice.unsupported"));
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
      return;
    }
    streamRef.current = stream;
    const recordingMode = modeRef.current;
    browserFinalRef.current = "";
    browserInterimRef.current = "";
    setBrowserInterim("");
    const picked = pickRecorderMimeType();
    const recorder = new MediaRecorder(
      stream,
      picked ? { mimeType: picked } : undefined,
    );
    recorderRef.current = recorder;
    chunksRef.current = [];
    bytesRef.current = 0;
    accumulatedRef.current = 0;
    capNoticeRef.current = undefined;
    setElapsed(0);
    setAudio(undefined);
    recorder.ondataavailable = (event) => {
      if (event.data.size === 0) return;
      chunksRef.current.push(event.data);
      bytesRef.current += event.data.size;
      if (bytesRef.current > MAX_VOICE_BYTES) {
        capNoticeRef.current = t("voice.sizeCapReached");
        recorder.stop();
      }
    };
    recorder.onstop = () => {
      if (recordingMode === "browser") stopBrowserAlongside();
      const totalSeconds =
        accumulatedRef.current +
        (startedAtRef.current ? (Date.now() - startedAtRef.current) / 1000 : 0);
      const blob = new Blob(chunksRef.current, {
        type: recorder.mimeType || picked || "audio/webm",
      });
      stopTracks();
      setAudio(blob);
      setMimeType((blob.type || "audio/webm").split(";")[0]);
      setDurationMs(
        Math.min(MAX_VOICE_SECONDS * 1000, Math.max(1, totalSeconds * 1000)),
      );
      if (audioUrlRef.current) URL.revokeObjectURL(audioUrlRef.current);
      const url = URL.createObjectURL(blob);
      audioUrlRef.current = url;
      setAudioUrl(url);
      if (capNoticeRef.current) setNotice(capNoticeRef.current);
      setPhase("review");
    };
    startedAtRef.current = Date.now();
    recorder.start(1000);
    setPhase("recording");
    if (recordingMode === "browser") startBrowserAlongside();
  }

  function pauseRecording() {
    const recorder = recorderRef.current;
    if (!recorder || recorder.state !== "recording") return;
    accumulatedRef.current += (Date.now() - startedAtRef.current) / 1000;
    startedAtRef.current = 0;
    recorder.pause();
    if (modeRef.current === "browser") stopBrowserAlongside();
    setPhase("paused");
  }

  function resumeRecording() {
    const recorder = recorderRef.current;
    if (!recorder || recorder.state !== "paused") return;
    startedAtRef.current = Date.now();
    recorder.resume();
    setPhase("recording");
    if (modeRef.current === "browser") startBrowserAlongside();
  }

  function stopRecording() {
    if (phase === "paused") {
      // onstop computes duration from accumulated time only.
      startedAtRef.current = 0;
    }
    recorderRef.current?.stop();
  }

  function discard() {
    transcriptionRef.current?.cancel();
    cloudAbortRef.current?.abort();
    stopBrowserAlongside();
    browserFinalRef.current = "";
    browserInterimRef.current = "";
    setBrowserInterim("");
    setTranscribing(undefined);
    stopSpeaking();
    setListening(false);
    setAudio(undefined);
    setAudioUrl(undefined);
    setTranscript("");
    setTitle("");
    setError(undefined);
    setNotice(undefined);
    setElapsed(0);
    setPhase("idle");
  }

  function applyTranscription(text: string) {
    if (!text.trim()) {
      // Silence produces nothing in every mode, so there is no
      // hallucinated transcript to clean up.
      setNotice(t("voice.noSpeech"));
      return;
    }
    if (!transcript.trim()) {
      setTranscript(text);
    } else {
      setTranscript(`${transcript.trim()}\n\n${text}`);
      setNotice(t("voice.transcribeAppend"));
    }
  }

  async function transcribe() {
    if (!audio) return;
    setError(undefined);
    setNotice(undefined);

    if (mode === "browser") {
      // Recognition ran alongside the recording; its final text
      // (or the latest interim, if it never settled) fills the
      // transcript now.
      const text =
        browserFinalRef.current.trim() || browserInterimRef.current.trim();
      applyTranscription(text);
      return;
    }

    setTranscribing(0);

    if (mode === "cloud") {
      const controller = new AbortController();
      cloudAbortRef.current = controller;
      try {
        const result = await transcribeViaCloud(audio, {
          durationMs,
          language: whisperLanguageHint(language, i18n.language),
          signal: controller.signal,
          connectionId: pickedCloud?.connection.id,
        });
        applyTranscription(result.text);
      } catch (cloudError) {
        if (
          controller.signal.aborted ||
          (cloudError instanceof Error && cloudError.name === "AbortError")
        ) {
          // Cancelled by the user: stay quiet, recording is safe.
        } else if (cloudError instanceof TypeError) {
          setError(t("voice.transcribeFailed"));
        } else {
          // The server's problem detail, shown honestly.
          setError(
            cloudError instanceof Error && cloudError.message
              ? cloudError.message
              : t("voice.transcribeFailed"),
          );
        }
      } finally {
        if (cloudAbortRef.current === controller) {
          cloudAbortRef.current = undefined;
        }
        setTranscribing(undefined);
      }
      return;
    }

    // Device mode: this is the only path that downloads Whisper,
    // and it runs only because the user chose device mode and
    // pressed Transcribe.
    const job = transcribeOnDevice(
      audio,
      (progress) => setTranscribing(Math.round(progress * 100)),
      {
        model,
        language: whisperLanguageHint(language, i18n.language),
      },
    );
    transcriptionRef.current = job;
    try {
      applyTranscription(await job.promise);
    } catch {
      setError(t("voice.transcribeFailed"));
    } finally {
      transcriptionRef.current = undefined;
      setTranscribing(undefined);
    }
  }

  function listen() {
    if (listening) {
      stopSpeaking();
      setListening(false);
      return;
    }
    const result = speakText(transcript);
    if (result.status === "speaking") {
      setListening(true);
    } else if (result.status === "remote-only") {
      setNotice(t("voice.listenRemoteBlocked"));
    } else {
      setNotice(t("voice.listenUnavailable"));
    }
  }

  async function save() {
    if (!audio) return;
    setError(undefined);
    setNotice(undefined);
    setPhase("saving");
    const input = {
      audio,
      mimeType,
      durationMs,
      title: title.trim() || t("voice.titlePlaceholder"),
      transcript,
    };
    try {
      if (target === "source") {
        await createVoiceSource(notebookId, input);
        await queryClient.invalidateQueries({
          queryKey: sourcesQueryKey(notebookId),
        });
        setNotice(t("voice.savedSource"));
      } else {
        await createVoiceNote(notebookId, input);
        await queryClient.invalidateQueries({
          queryKey: notesQueryKey(notebookId),
        });
        setNotice(t("voice.savedNote"));
      }
      setPhase("saved");
    } catch (saveError) {
      if (isNetworkFailure(saveError) || !navigator.onLine) {
        // Never reached the server: keep it on this device.
        try {
          const result = await enqueueCapture(queueStore, {
            notebookId,
            target,
            title: input.title,
            transcript,
            durationMs,
            mimeType,
            audio,
          });
          if (result === "full") {
            setError(t("voice.queueFull"));
            setPhase("review");
            return;
          }
          await refreshQueue();
          setNotice(t("voice.queued"));
          setPhase("saved");
          return;
        } catch {
          setError(t("voice.saveFailed"));
          setPhase("review");
          return;
        }
      }
      // A server rejection is shown, never queued.
      setError(
        saveError instanceof Error ? saveError.message : t("voice.saveFailed"),
      );
      setPhase("review");
    }
  }

  async function retryQueued() {
    const result = await flushQueue(queueStore, undefined, notebookId);
    await refreshQueue();
    if (result.uploaded > 0) {
      await queryClient.invalidateQueries({
        queryKey: notesQueryKey(notebookId),
      });
      await queryClient.invalidateQueries({
        queryKey: sourcesQueryKey(notebookId),
      });
    }
    if (result.rejected instanceof Error) setError(result.rejected.message);
  }

  const canPause =
    typeof MediaRecorder !== "undefined" && "pause" in MediaRecorder.prototype;

  return createPortal(
    <div
      className="app-scope fixed inset-0 z-50 flex items-end justify-center bg-black/60 p-3 sm:items-center"
      onPointerDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        tabIndex={-1}
        aria-labelledby={`${ids}-title`}
        className="app-panel max-h-[92dvh] w-full max-w-lg overflow-y-auto border border-[var(--glass-border)] bg-card p-5 text-card-foreground shadow-2xl sm:p-6"
      >
        <div className="flex items-start gap-2">
          <div className="min-w-0 flex-1">
            <h2 id={`${ids}-title`} className="text-lg font-semibold">
              {t("voice.title")}
            </h2>
            <p className="mt-1 text-sm text-muted-foreground">
              {t("voice.intro")}
            </p>
          </div>
          <Button
            type="button"
            variant="ghost"
            size="icon"
            aria-label={t("voice.close")}
            onClick={onClose}
          >
            <X aria-hidden="true" />
          </Button>
        </div>

        <div aria-live="polite" className="mt-3 space-y-2">
          {error ? (
            <p
              role="alert"
              className="rounded-xl bg-destructive px-3 py-2 text-sm font-medium text-destructive-foreground"
            >
              {error}
            </p>
          ) : null}
          {notice ? (
            <p className="rounded-xl bg-secondary px-3 py-2 text-sm text-secondary-foreground">
              {notice}
            </p>
          ) : null}
        </div>

        {phase === "idle" ? (
          <div className="mt-4 space-y-4">
            <DictationModeChoice
              value={mode}
              onChange={chooseMode}
              cloudTarget={pickedCloud?.target}
              browserSupported={browserSupported}
              whisperModel={model}
              onWhisperModelChange={chooseModel}
              idPrefix={`${ids}-idle`}
            />
            <Button
              type="button"
              className="min-h-12 w-full rounded-full"
              onClick={() => void startRecording()}
            >
              <Mic aria-hidden="true" />
              {t("voice.start")}
            </Button>
          </div>
        ) : null}

        {phase === "recording" || phase === "paused" ? (
          <div className="mt-4 space-y-4">
            <p
              aria-live="polite"
              className="flex items-center gap-2 text-base font-semibold"
            >
              <span
                aria-hidden="true"
                className={cn(
                  "size-3 rounded-full bg-destructive",
                  phase === "recording" && "animate-pulse",
                )}
              />
              {phase === "recording" ? t("voice.recording") : t("voice.paused")}
              {" · "}
              {t("voice.elapsed", { time: formatElapsed(elapsed) })}
            </p>
            {browserInterim ? (
              <p className="max-h-32 overflow-y-auto text-sm">
                {browserInterim}
              </p>
            ) : transcript ? (
              <p className="max-h-32 overflow-y-auto text-sm">{transcript}</p>
            ) : null}
            <div className="flex flex-wrap gap-2">
              {phase === "recording" && canPause ? (
                <Button
                  type="button"
                  variant="outline"
                  onClick={pauseRecording}
                >
                  <Pause aria-hidden="true" />
                  {t("voice.pause")}
                </Button>
              ) : null}
              {phase === "paused" ? (
                <Button
                  type="button"
                  variant="outline"
                  onClick={resumeRecording}
                >
                  <Play aria-hidden="true" />
                  {t("voice.resume")}
                </Button>
              ) : null}
              <Button type="button" onClick={stopRecording}>
                <Square aria-hidden="true" />
                {t("voice.stop")}
              </Button>
            </div>
          </div>
        ) : null}

        {phase === "review" || phase === "saving" || phase === "saved" ? (
          <div className="mt-4 space-y-4">
            {audioUrl ? (
              <audio
                controls
                src={audioUrl}
                aria-label={t("voice.attachedAudio")}
                className="w-full"
              />
            ) : null}
            <div>
              <Label htmlFor={`${ids}-transcript`}>
                {t("voice.transcriptLabel")}
              </Label>
              <textarea
                id={`${ids}-transcript`}
                value={transcript}
                onChange={(e) => setTranscript(e.target.value)}
                placeholder={t("voice.transcriptPlaceholder")}
                rows={4}
                disabled={phase !== "review"}
                className="mt-1 w-full rounded-xl border border-input bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              />
            </div>
            <DictationModeChoice
              value={mode}
              onChange={chooseMode}
              cloudTarget={pickedCloud?.target}
              browserSupported={browserSupported}
              whisperModel={model}
              onWhisperModelChange={chooseModel}
              idPrefix={`${ids}-review`}
              disabled={phase !== "review" || transcribing !== undefined}
            />
            <span aria-live="polite" className="sr-only">
              {transcribing !== undefined
                ? mode === "cloud"
                  ? t("voice.dictationTranscribingCloud", {
                      label: pickedCloud?.target.label ?? "your provider",
                    })
                  : t("voice.transcribing", { progress: transcribing })
                : ""}
            </span>
            <div className="flex flex-wrap gap-2">
              <Button
                type="button"
                variant="outline"
                disabled={phase !== "review" || transcribing !== undefined}
                onClick={() => void transcribe()}
              >
                {transcribing !== undefined ? (
                  <Loader2 aria-hidden="true" className="animate-spin" />
                ) : (
                  <Mic aria-hidden="true" />
                )}
                {transcribing !== undefined
                  ? mode === "cloud"
                    ? t("voice.dictationTranscribingCloud", {
                        label: pickedCloud?.target.label ?? "your provider",
                      })
                    : t("voice.transcribing", { progress: transcribing })
                  : mode === "device"
                    ? t("voice.transcribeOnDevice")
                    : t("voice.transcribe")}
              </Button>
              {transcribing !== undefined ? (
                <Button
                  type="button"
                  variant="ghost"
                  onClick={cancelTranscription}
                >
                  {t("voice.cancelTranscribe")}
                </Button>
              ) : null}
              <Button
                type="button"
                variant="outline"
                disabled={!transcript.trim()}
                onClick={listen}
              >
                <Volume2 aria-hidden="true" />
                {listening ? t("voice.stopListening") : t("voice.listen")}
              </Button>
            </div>
            <div>
              <Label htmlFor={`${ids}-note-title`}>
                {t("voice.titleLabel")}
              </Label>
              <Input
                id={`${ids}-note-title`}
                value={title}
                maxLength={200}
                placeholder={t("voice.titlePlaceholder")}
                disabled={phase !== "review"}
                onChange={(e) => setTitle(e.target.value)}
                className="mt-1"
              />
            </div>
            <fieldset disabled={phase !== "review"}>
              <legend className="text-sm font-medium">
                {t("voice.saveAs")}
              </legend>
              <div className="mt-2 grid gap-2 sm:grid-cols-2">
                {(
                  [
                    ["note", t("voice.saveAsNote"), t("voice.saveAsNoteHint")],
                    [
                      "source",
                      t("voice.saveAsSource"),
                      t("voice.saveAsSourceHint"),
                    ],
                  ] as const
                ).map(([value, label, hint]) => (
                  <label
                    key={value}
                    className={cn(
                      "cursor-pointer rounded-xl border p-3",
                      target === value
                        ? "border-primary bg-secondary"
                        : "border-input",
                    )}
                  >
                    <span className="flex items-center gap-2 text-sm font-semibold">
                      <input
                        type="radio"
                        name={`${ids}-target`}
                        value={value}
                        checked={target === value}
                        onChange={() => setTarget(value)}
                        className="size-4 accent-[var(--primary)]"
                      />
                      {label}
                    </span>
                    <span className="mt-1 block text-xs text-muted-foreground">
                      {hint}
                    </span>
                  </label>
                ))}
              </div>
            </fieldset>
            {target === "note" && !transcript.trim() ? (
              <p className="text-sm text-muted-foreground">
                {t("voice.audioOnlyNote")}
              </p>
            ) : null}
            <div className="flex flex-wrap gap-2">
              {phase === "review" ? (
                <>
                  <Button
                    type="button"
                    className="min-h-11 flex-1 rounded-full"
                    disabled={target === "source" && !transcript.trim()}
                    onClick={() => void save()}
                  >
                    {t("voice.save")}
                  </Button>
                  <Button type="button" variant="outline" onClick={discard}>
                    {t("voice.rerecord")}
                  </Button>
                  <Button type="button" variant="ghost" onClick={discard}>
                    <Trash2 aria-hidden="true" />
                    {t("voice.discard")}
                  </Button>
                </>
              ) : phase === "saving" ? (
                <Button
                  type="button"
                  disabled
                  className="min-h-11 flex-1 rounded-full"
                >
                  <Loader2 aria-hidden="true" className="animate-spin" />
                  {t("voice.saving")}
                </Button>
              ) : (
                <Button
                  type="button"
                  className="min-h-11 flex-1 rounded-full"
                  onClick={onClose}
                >
                  {t("voice.close")}
                </Button>
              )}
            </div>
          </div>
        ) : null}

        {queued.length > 0 ? (
          <div className="mt-5 border-t border-border pt-4">
            <h3 className="text-sm font-semibold">{t("voice.queueTitle")}</h3>
            <ul className="mt-2 space-y-2">
              {queued.map((item) => (
                <li key={item.id} className="flex items-center gap-2 text-sm">
                  <span className="min-w-0 flex-1 truncate">
                    {t("voice.queueItem", {
                      title: item.title,
                      target:
                        item.target === "source"
                          ? t("voice.saveAsSource")
                          : t("voice.saveAsNote"),
                    })}
                  </span>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    aria-label={t("voice.queueDelete")}
                    onClick={() =>
                      void queueStore
                        .remove(item.id)
                        .then(refreshQueue)
                        .catch(() => undefined)
                    }
                  >
                    <Trash2 aria-hidden="true" />
                  </Button>
                </li>
              ))}
            </ul>
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="mt-2"
              onClick={() => void retryQueued()}
            >
              {t("voice.queueRetry")}
            </Button>
          </div>
        ) : null}
      </div>
    </div>,
    document.body,
  );
}
