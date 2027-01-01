// SPDX-License-Identifier: AGPL-3.0-only
import { useQueryClient } from "@tanstack/react-query";
import {
  ArrowDown,
  ArrowUp,
  Camera,
  ImagePlus,
  Loader2,
  RefreshCw,
  Trash2,
  Video,
  X,
} from "lucide-react";
import { useCallback, useEffect, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { createPortal } from "react-dom";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  createCapture,
  ocrCapturePage,
  type CaptureOCRWord,
} from "@/lib/api/capture";
import { ApiProblemError } from "@/lib/api/client";
import { notesQueryKey } from "@/lib/api/notes";
import { sourcesQueryKey } from "@/lib/api/sources";
import { isNetworkFailure } from "@/lib/api/voice";
import { useModalDialog } from "@/lib/useModalDialog";
import { cn } from "@/lib/utils";

import {
  enqueueCapture,
  flushQueue,
  indexedDbQueueStore,
  newClientId,
  type QueueStore,
  type QueuedCapture,
} from "./queue";

export const MAX_CAPTURE_PAGES = 20;
export const MAX_PAGE_BYTES = 10 * 1024 * 1024;
/** Words below this OCR confidence (0-100) are flagged for review. */
export const LOW_CONFIDENCE = 60;
const ACCEPTED_TYPES = ["image/jpeg", "image/png", "image/webp"];

type PageStatus = "ocr" | "ready" | "empty" | "failed";

interface CapturePage {
  id: string;
  image: Blob;
  mimeType: string;
  previewUrl: string;
  status: PageStatus;
  text: string;
  confidence?: number;
  words: CaptureOCRWord[];
  error?: string;
}

/**
 * Camera capture (Phase 1B, docs/CAPTURE.md): photograph or pick
 * pages, per-page OCR with editable review and low-confidence
 * marking, save as note or citable source, offline queue. No AI
 * connection required. Rendered only when the server flags are on
 * (AppConfig.camera_capture); lazy-loaded by the workspace.
 */
export function CaptureModal({
  notebookId,
  onClose,
  queueStore = indexedDbQueueStore,
}: {
  notebookId: string;
  onClose: () => void;
  queueStore?: QueueStore;
}) {
  const { t } = useTranslation();
  const ids = useId();
  const queryClient = useQueryClient();
  const dialogRef = useRef<HTMLDivElement>(null);
  useModalDialog({ open: true, onEscape: onClose });

  const [pages, setPages] = useState<CapturePage[]>([]);
  const [title, setTitle] = useState("");
  const [saveAs, setSaveAs] = useState<"note" | "source">("source");
  const [error, setError] = useState<string | undefined>();
  const [notice, setNotice] = useState<string | undefined>();
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [webcamOn, setWebcamOn] = useState(false);
  // Touch devices get the native camera via "Take photo"; the
  // getUserMedia webcam preview renders black there, so hide it.
  const [coarsePointer] = useState(
    () =>
      typeof window !== "undefined" &&
      typeof window.matchMedia === "function" &&
      window.matchMedia("(pointer: coarse)").matches,
  );
  const [queued, setQueued] = useState<QueuedCapture[]>([]);
  const clientIdRef = useRef(newClientId());
  const videoRef = useRef<HTMLVideoElement>(null);
  const streamRef = useRef<MediaStream | undefined>(undefined);
  const replaceTargetRef = useRef<string | undefined>(undefined);
  const pagesRef = useRef<CapturePage[]>([]);
  pagesRef.current = pages;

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

  const stopWebcam = useCallback(() => {
    streamRef.current?.getTracks().forEach((track) => track.stop());
    streamRef.current = undefined;
    setWebcamOn(false);
  }, []);

  useEffect(
    () => () => {
      stopWebcam();
      pagesRef.current.forEach((page) => URL.revokeObjectURL(page.previewUrl));
    },
    [stopWebcam],
  );

  const runOcr = useCallback(
    async (pageId: string, image: Blob, mimeType: string) => {
      setPages((current) =>
        current.map((page) =>
          page.id === pageId
            ? { ...page, status: "ocr", error: undefined }
            : page,
        ),
      );
      try {
        const result = await ocrCapturePage(notebookId, image, mimeType);
        setPages((current) =>
          current.map((page) =>
            page.id === pageId
              ? {
                  ...page,
                  status: "ready",
                  text: result.text,
                  confidence: result.confidence,
                  words: result.words,
                }
              : page,
          ),
        );
      } catch (err) {
        const empty = err instanceof ApiProblemError && err.status === 422;
        setPages((current) =>
          current.map((page) =>
            page.id === pageId
              ? {
                  ...page,
                  status: empty ? "empty" : "failed",
                  error: empty
                    ? t("capture.ocrEmpty")
                    : err instanceof ApiProblemError
                      ? err.message
                      : t("capture.ocrFailed"),
                }
              : page,
          ),
        );
      }
    },
    [notebookId, t],
  );

  const addFiles = useCallback(
    (files: FileList | File[], replaceId?: string) => {
      setError(undefined);
      const incoming = [...files];
      for (const file of incoming) {
        if (
          file.type === "image/heic" ||
          file.type === "image/heif" ||
          /\.hei[cf]$/i.test(file.name)
        ) {
          setError(t("capture.heic"));
          continue;
        }
        if (!ACCEPTED_TYPES.includes(file.type)) {
          setError(t("capture.badType"));
          continue;
        }
        if (file.size > MAX_PAGE_BYTES) {
          setError(t("capture.tooLarge"));
          continue;
        }
        const page: CapturePage = {
          id: newClientId(),
          image: file,
          mimeType: file.type,
          previewUrl: URL.createObjectURL(file),
          status: "ocr",
          text: "",
          words: [],
        };
        if (replaceId) {
          setPages((current) =>
            current.map((existing) => {
              if (existing.id !== replaceId) return existing;
              URL.revokeObjectURL(existing.previewUrl);
              return { ...page, id: existing.id };
            }),
          );
          void runOcr(replaceId, file, file.type);
          return;
        }
        if (pagesRef.current.length >= MAX_CAPTURE_PAGES) {
          URL.revokeObjectURL(page.previewUrl);
          setError(t("capture.tooManyPages", { count: MAX_CAPTURE_PAGES }));
          return;
        }
        setPages((current) => [...current, page]);
        void runOcr(page.id, file, file.type);
      }
    },
    [runOcr, t],
  );

  async function startWebcam() {
    setError(undefined);
    if (!navigator.mediaDevices?.getUserMedia) {
      setError(t("capture.webcamUnsupported"));
      return;
    }
    try {
      const stream = await navigator.mediaDevices.getUserMedia({
        video: { facingMode: "environment" },
      });
      streamRef.current = stream;
      setWebcamOn(true);
    } catch {
      setError(t("capture.cameraDenied"));
    }
  }

  // Attach the stream once the <video> is actually mounted and
  // fail loudly instead of showing a black preview forever.
  useEffect(() => {
    if (!webcamOn) return;
    const video = videoRef.current;
    if (!video || !streamRef.current) return;
    video.srcObject = streamRef.current;
    void video.play().catch(() => undefined);
    const timer = window.setTimeout(() => {
      if (video.videoWidth === 0) {
        stopWebcam();
        setError(t("capture.webcamNoVideo"));
      }
    }, 4000);
    return () => window.clearTimeout(timer);
  }, [webcamOn, stopWebcam, t]);

  function snapPhoto() {
    const video = videoRef.current;
    if (!video || video.videoWidth === 0) return;
    const canvas = document.createElement("canvas");
    canvas.width = video.videoWidth;
    canvas.height = video.videoHeight;
    canvas.getContext("2d")?.drawImage(video, 0, 0);
    canvas.toBlob(
      (blob) => {
        if (blob) {
          addFiles([
            new File([blob], `page-${pagesRef.current.length + 1}.jpg`, {
              type: "image/jpeg",
            }),
          ]);
        }
      },
      "image/jpeg",
      0.9,
    );
  }

  function movePage(index: number, delta: number) {
    setPages((current) => {
      const next = [...current];
      const target = index + delta;
      if (target < 0 || target >= next.length) return current;
      [next[index], next[target]] = [next[target], next[index]];
      return next;
    });
  }

  function removePage(page: CapturePage) {
    URL.revokeObjectURL(page.previewUrl);
    setPages((current) => current.filter((p) => p.id !== page.id));
  }

  const anyOcrRunning = pages.some((page) => page.status === "ocr");
  const hasText = pages.some((page) => page.text.trim().length > 0);
  const canSave = pages.length > 0 && hasText && !anyOcrRunning && !saving;

  async function save() {
    if (!canSave) return;
    setSaving(true);
    setError(undefined);
    setNotice(undefined);
    const input = {
      clientId: clientIdRef.current,
      saveAs,
      title,
      pages: pages.map((page) => ({
        image: page.image,
        mimeType: page.mimeType,
        text: page.text,
        confidence: page.confidence,
      })),
    };
    try {
      await createCapture(notebookId, input);
      await queryClient.invalidateQueries({
        queryKey: sourcesQueryKey(notebookId),
      });
      await queryClient.invalidateQueries({
        queryKey: notesQueryKey(notebookId),
      });
      setSaved(true);
      setNotice(
        saveAs === "source" ? t("capture.savedSource") : t("capture.savedNote"),
      );
    } catch (err) {
      if (isNetworkFailure(err)) {
        const result = await enqueueCapture(queueStore, {
          notebookId,
          ...input,
        }).catch(() => "full" as const);
        if (result === "queued") {
          setSaved(true);
          setNotice(t("capture.queued"));
          await refreshQueue();
        } else {
          setError(t("capture.queueFull"));
        }
      } else if (err instanceof ApiProblemError && err.status === 413) {
        setError(t("capture.quota"));
      } else {
        setError(err instanceof Error ? err.message : t("capture.saveFailed"));
      }
    } finally {
      setSaving(false);
    }
  }

  async function flushQueued() {
    const result = await flushQueue(queueStore, undefined, notebookId);
    await refreshQueue();
    if (result.uploaded > 0) {
      await queryClient.invalidateQueries({
        queryKey: sourcesQueryKey(notebookId),
      });
      await queryClient.invalidateQueries({
        queryKey: notesQueryKey(notebookId),
      });
      setNotice(t("capture.queueUploaded", { count: result.uploaded }));
    }
  }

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
        className="app-panel flex max-h-[92dvh] w-full max-w-2xl flex-col gap-4 overflow-y-auto border border-[var(--glass-border)] bg-card p-5 text-card-foreground shadow-2xl"
        onDragOver={(e) => e.preventDefault()}
        onDrop={(e) => {
          e.preventDefault();
          if (e.dataTransfer.files.length) addFiles(e.dataTransfer.files);
        }}
      >
        <div className="flex items-start gap-3">
          <div className="min-w-0 flex-1">
            <h2 id={`${ids}-title`} className="text-lg font-bold">
              {t("capture.title")}
            </h2>
            <p className="text-sm text-muted-foreground">
              {t("capture.intro")}
            </p>
          </div>
          <Button
            type="button"
            variant="ghost"
            size="icon"
            aria-label={t("capture.close")}
            onClick={onClose}
          >
            <X aria-hidden="true" />
          </Button>
        </div>

        {queued.length > 0 ? (
          <div className="rounded-xl bg-secondary p-3 text-sm">
            <p className="font-semibold">{t("capture.queueTitle")}</p>
            <ul className="mt-1 space-y-1">
              {queued.map((item) => (
                <li key={item.id} className="flex items-center gap-2">
                  <span className="min-w-0 flex-1 truncate">
                    {item.title || t("capture.untitled")} ·{" "}
                    {t("capture.pageCount", { count: item.pages.length })}
                  </span>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    aria-label={t("capture.queueDelete")}
                    onClick={() => {
                      void queueStore.remove(item.id).then(refreshQueue);
                    }}
                  >
                    <Trash2 aria-hidden="true" className="size-4" />
                  </Button>
                </li>
              ))}
            </ul>
            <Button
              type="button"
              variant="outline"
              className="mt-2 rounded-full"
              onClick={() => void flushQueued()}
            >
              {t("capture.queueRetry")}
            </Button>
          </div>
        ) : null}

        {!saved ? (
          <>
            <div className="flex flex-wrap gap-2">
              <label className="inline-flex min-h-11 cursor-pointer items-center gap-2 rounded-full bg-primary px-4 text-sm font-semibold text-primary-foreground focus-within:ring-2 focus-within:ring-ring">
                <Camera aria-hidden="true" className="size-4" />
                {t("capture.takePhoto")}
                <input
                  type="file"
                  accept="image/*"
                  capture="environment"
                  className="sr-only"
                  aria-label={t("capture.takePhoto")}
                  onChange={(e) => {
                    if (e.target.files) addFiles(e.target.files);
                    e.target.value = "";
                  }}
                />
              </label>
              <label className="inline-flex min-h-11 cursor-pointer items-center gap-2 rounded-full bg-secondary px-4 text-sm font-semibold text-secondary-foreground focus-within:ring-2 focus-within:ring-ring">
                <ImagePlus aria-hidden="true" className="size-4" />
                {t("capture.fromGallery")}
                <input
                  type="file"
                  accept="image/jpeg,image/png,image/webp"
                  multiple
                  className="sr-only"
                  aria-label={t("capture.fromGallery")}
                  onChange={(e) => {
                    if (e.target.files) addFiles(e.target.files);
                    e.target.value = "";
                  }}
                />
              </label>
              {webcamOn ? (
                <>
                  <Button
                    type="button"
                    className="min-h-11 rounded-full"
                    onClick={snapPhoto}
                  >
                    <Camera aria-hidden="true" />
                    {t("capture.snap")}
                  </Button>
                  <Button
                    type="button"
                    variant="outline"
                    className="min-h-11 rounded-full"
                    onClick={stopWebcam}
                  >
                    {t("capture.stopWebcam")}
                  </Button>
                </>
              ) : coarsePointer ? null : (
                <Button
                  type="button"
                  variant="outline"
                  className="min-h-11 rounded-full"
                  onClick={() => void startWebcam()}
                >
                  <Video aria-hidden="true" />
                  {t("capture.webcam")}
                </Button>
              )}
            </div>
            <p className="hidden text-xs text-muted-foreground sm:block">
              {t("capture.dropHint")}
            </p>
            {webcamOn ? (
              <video
                ref={videoRef}
                autoPlay
                playsInline
                muted
                aria-label={t("capture.webcamPreview")}
                className="aspect-video w-full rounded-xl bg-black object-cover"
              />
            ) : null}

            {pages.length === 0 ? (
              <p className="rounded-xl border border-dashed border-border p-6 text-center text-sm text-muted-foreground">
                {t("capture.empty")}
              </p>
            ) : (
              <ol className="space-y-4">
                {pages.map((page, index) => {
                  const weak = page.words.filter(
                    (word) => word.confidence < LOW_CONFIDENCE,
                  );
                  return (
                    <li
                      key={page.id}
                      className="grid gap-3 rounded-xl bg-secondary/60 p-3 sm:grid-cols-[10rem_minmax(0,1fr)]"
                    >
                      <div>
                        <img
                          src={page.previewUrl}
                          alt={t("capture.pageAlt", { page: index + 1 })}
                          className="aspect-[3/4] w-full rounded-lg object-cover"
                        />
                        <div className="mt-2 flex items-center gap-1">
                          <span className="mr-auto text-xs font-semibold">
                            {t("capture.pageLabel", { page: index + 1 })}
                          </span>
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon"
                            aria-label={t("capture.moveUp")}
                            disabled={index === 0}
                            onClick={() => movePage(index, -1)}
                          >
                            <ArrowUp aria-hidden="true" className="size-4" />
                          </Button>
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon"
                            aria-label={t("capture.moveDown")}
                            disabled={index === pages.length - 1}
                            onClick={() => movePage(index, 1)}
                          >
                            <ArrowDown aria-hidden="true" className="size-4" />
                          </Button>
                          <label
                            className="inline-flex size-9 cursor-pointer items-center justify-center rounded-full hover:bg-muted focus-within:ring-2 focus-within:ring-ring"
                            aria-label={t("capture.retake")}
                            title={t("capture.retake")}
                          >
                            <RefreshCw aria-hidden="true" className="size-4" />
                            <input
                              type="file"
                              accept="image/*"
                              capture="environment"
                              className="sr-only"
                              aria-label={t("capture.retake")}
                              onChange={(e) => {
                                replaceTargetRef.current = page.id;
                                if (e.target.files) {
                                  addFiles(e.target.files, page.id);
                                }
                                e.target.value = "";
                              }}
                            />
                          </label>
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon"
                            aria-label={t("capture.deletePage")}
                            onClick={() => removePage(page)}
                          >
                            <Trash2 aria-hidden="true" className="size-4" />
                          </Button>
                        </div>
                      </div>
                      <div className="min-w-0">
                        {page.status === "ocr" ? (
                          <p
                            aria-busy="true"
                            className="flex items-center gap-2 text-sm text-muted-foreground"
                          >
                            <Loader2
                              aria-hidden="true"
                              className="size-4 animate-spin"
                            />
                            {t("capture.ocrRunning")}
                          </p>
                        ) : null}
                        {page.error ? (
                          <p role="alert" className="mb-2 text-sm">
                            {page.error}{" "}
                            {page.status === "failed" ? (
                              <button
                                type="button"
                                className="font-semibold underline"
                                onClick={() =>
                                  void runOcr(
                                    page.id,
                                    page.image,
                                    page.mimeType,
                                  )
                                }
                              >
                                {t("capture.ocrRetry")}
                              </button>
                            ) : null}
                          </p>
                        ) : null}
                        <Label htmlFor={`${ids}-text-${page.id}`}>
                          {t("capture.textLabel", { page: index + 1 })}
                        </Label>
                        <textarea
                          id={`${ids}-text-${page.id}`}
                          value={page.text}
                          rows={7}
                          placeholder={t("capture.textPlaceholder")}
                          onChange={(e) =>
                            setPages((current) =>
                              current.map((p) =>
                                p.id === page.id
                                  ? { ...p, text: e.target.value }
                                  : p,
                              ),
                            )
                          }
                          className="mt-1 w-full rounded-xl border border-border bg-background p-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                        />
                        {weak.length > 0 ? (
                          <p className="mt-2 text-xs text-muted-foreground">
                            {t("capture.lowConfidence")}{" "}
                            {weak.map((word, i) => (
                              <mark
                                key={`${word.text}-${i}`}
                                className="mr-1 rounded bg-amber-300/60 px-1 text-foreground dark:bg-amber-500/40"
                              >
                                {word.text}
                              </mark>
                            ))}
                          </p>
                        ) : null}
                      </div>
                    </li>
                  );
                })}
              </ol>
            )}

            <div className="grid gap-3 sm:grid-cols-2">
              <div>
                <Label htmlFor={`${ids}-capture-title`}>
                  {t("capture.titleLabel")}
                </Label>
                <Input
                  id={`${ids}-capture-title`}
                  value={title}
                  placeholder={t("capture.titlePlaceholder")}
                  onChange={(e) => setTitle(e.target.value)}
                  className="mt-1"
                />
              </div>
              <fieldset>
                <legend className="text-sm font-medium">
                  {t("capture.saveAs")}
                </legend>
                <div className="mt-1 flex gap-2">
                  {(["source", "note"] as const).map((target) => (
                    <button
                      key={target}
                      type="button"
                      aria-pressed={saveAs === target}
                      onClick={() => setSaveAs(target)}
                      className={cn(
                        "min-h-11 flex-1 rounded-full text-sm font-semibold focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                        saveAs === target
                          ? "bg-primary text-primary-foreground"
                          : "bg-secondary text-secondary-foreground",
                      )}
                    >
                      {target === "source"
                        ? t("capture.saveAsSource")
                        : t("capture.saveAsNote")}
                    </button>
                  ))}
                </div>
                <p className="mt-1 text-xs text-muted-foreground">
                  {saveAs === "source"
                    ? t("capture.saveAsSourceHint")
                    : t("capture.saveAsNoteHint")}
                </p>
              </fieldset>
            </div>
          </>
        ) : null}

        {error ? (
          <p role="alert" className="text-sm font-medium">
            {error}
          </p>
        ) : null}
        {notice ? (
          <p role="status" className="text-sm font-medium">
            {notice}
          </p>
        ) : null}

        <div className="flex gap-2">
          <Button
            type="button"
            variant="outline"
            className="min-h-11 flex-1 rounded-full"
            onClick={onClose}
          >
            {saved ? t("capture.done") : t("capture.cancel")}
          </Button>
          {!saved ? (
            <Button
              type="button"
              className="min-h-11 flex-1 rounded-full"
              disabled={!canSave}
              onClick={() => void save()}
            >
              {saving ? (
                <Loader2 aria-hidden="true" className="animate-spin" />
              ) : null}
              {saving ? t("capture.saving") : t("capture.save")}
            </Button>
          ) : null}
        </div>
      </div>
    </div>,
    document.body,
  );
}
