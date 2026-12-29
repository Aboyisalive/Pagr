// SPDX-License-Identifier: AGPL-3.0-only
import { Link } from "react-router-dom";

import { Logo } from "@/components/Logo";

/**
 * Terms / Privacy (Phase 7, alpha). Plain-language and honest about
 * what Pagr does today: bring-your-own-AI, keys encrypted at rest,
 * source text sent to the provider the user chose (or nowhere, on
 * the on-device path). The operator of a deployment should review
 * this copy for their jurisdiction before public launch.
 */

const UPDATED = "29 December 2026";

const TERMS: [string, string][] = [
  [
    "What Pagr is",
    "Pagr is an open-source (AGPL-3.0) study and research notebook. You add sources, and Pagr retrieves passages from them so a model can answer with citations. Pagr does not provide the AI model itself: you connect your own provider account or API key, or run a model on your own device, and any provider charges are yours.",
  ],
  [
    "Alpha software",
    "Pagr is in alpha/beta. Features may change, break, or be removed, and data may be lost. Keep your own copies of anything important. The software is provided as-is, without warranties, under the AGPL-3.0 licence in the source repository.",
  ],
  [
    "Your content and responsibilities",
    "You keep ownership of the sources, notes, and outputs you create. Only upload material you have the right to use. You are responsible for your provider accounts, API keys, and for checking answers before relying on them — citations help you verify, they do not guarantee correctness.",
  ],
  [
    "Acceptable use",
    "Do not use Pagr to break the law, infringe others' rights, attack the service or other users, or evade provider terms. The operator may suspend accounts that abuse the service or its rate limits.",
  ],
  [
    "Accounts",
    "Keep your password to yourself; you are responsible for activity under your account. You can delete notebooks, sources, notes, highlights, outputs, and provider connections in the app. Account deletion is not self-service yet — contact the operator of this deployment (for the public project, via the GitHub repository) to remove your account.",
  ],
];

const PRIVACY: [string, string][] = [
  [
    "What is stored",
    "Your account (email, display name, hashed password), notebooks, uploaded source files and their extracted text and embeddings, chats, notes, highlights, outputs, and provider connections. Provider API keys are encrypted at rest and are never returned to the browser after you save them.",
  ],
  [
    "What leaves this server",
    "When you chat or generate with a connected provider, the relevant source passages and your question are sent to that provider (for example OpenRouter, Meta, or an endpoint you configured) under that provider's terms and privacy policy. On-device generation runs in your browser; source text for it is fetched from this server but no provider receives it. URL and YouTube sources are fetched by the server to extract their text.",
  ],
  [
    "Cookies",
    "Pagr uses one essential session cookie to keep you signed in. There are no advertising or third-party tracking cookies.",
  ],
  [
    "Sharing",
    "Notebooks are private unless you share them with other users of this deployment. Highlights are personal to you. The operator does not sell your data.",
  ],
  [
    "Retention and deletion",
    "Data is kept until you delete it or the operator removes it. Deleting a source removes its file, extracted text, chunks, and highlights; deleting a notebook removes its contents. Backups, if the operator keeps them, may retain deleted data until they rotate.",
  ],
  [
    "Self-hosting",
    "Pagr is open source: you can run your own deployment and keep everything on your own machine. The operator of the deployment you are using is responsible for that deployment's data practices.",
  ],
];

export function LegalPage({ kind }: { kind: "terms" | "privacy" }) {
  const sections = kind === "terms" ? TERMS : PRIVACY;
  const title = kind === "terms" ? "Terms of use" : "Privacy";
  return (
    <main className="app-shell mx-auto w-full max-w-3xl px-4 py-10 sm:px-6">
      <Link to="/" aria-label="PaGR home">
        <Logo />
      </Link>
      <h1 className="mt-8 text-3xl font-bold tracking-tight sm:text-4xl">
        {title}
      </h1>
      <p className="mt-2 text-sm text-muted-foreground">
        Last updated {UPDATED}. Alpha/beta — this page describes the
        current behaviour of the software; the deployment operator
        should confirm it for their jurisdiction.
      </p>
      <div className="mt-8 space-y-8">
        {sections.map(([heading, body]) => (
          <section key={heading}>
            <h2 className="text-lg font-semibold">{heading}</h2>
            <p className="mt-1.5 leading-relaxed text-muted-foreground">
              {body}
            </p>
          </section>
        ))}
      </div>
      <nav
        aria-label="Legal"
        className="mt-12 flex gap-4 border-t border-border pt-6 text-sm"
      >
        <Link className="underline" to="/terms">
          Terms of use
        </Link>
        <Link className="underline" to="/privacy">
          Privacy
        </Link>
        <Link className="underline" to="/">
          Home
        </Link>
      </nav>
    </main>
  );
}
