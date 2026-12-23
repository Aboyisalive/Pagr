// SPDX-License-Identifier: AGPL-3.0-only
import { renderToString } from "react-dom/server";
import { describe, expect, it } from "vitest";

import App from "./App";

describe("App", () => {
  it("renders the placeholder", () => {
    const html = renderToString(<App />);
    expect(html).toContain("Pagr");
  });
});
