// SPDX-License-Identifier: AGPL-3.0-only
/**
 * Dedicated Web Worker hosting the on-device engine (plan F9), so
 * generation never freezes the UI. Loaded lazily; the weights are
 * fetched and cached by the engine itself on first setup.
 */
import { WebWorkerMLCEngineHandler } from "@mlc-ai/web-llm";

const handler = new WebWorkerMLCEngineHandler();
self.onmessage = (event: MessageEvent) => {
  handler.onmessage(event);
};
