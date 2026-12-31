// SPDX-License-Identifier: AGPL-3.0-only
import type { ReactNode } from "react";

/**
 * Safe Markdown rendering for model answers. No raw HTML ever:
 * everything is built as React nodes, links only become anchors for
 * http(s) URLs, and citation markers ([1], [W2]) are handed to the
 * caller's renderer so chips keep working inside formatted text.
 *
 * Supports headings, bold/italic/strikethrough, inline code, fenced
 * code blocks, bullet/numbered lists (with indentation), blockquotes,
 * horizontal rules, links, and tables. Partial Markdown while an
 * answer streams degrades to plain text instead of breaking.
 */

type CitationRenderer = (token: string) => ReactNode | null;

const INLINE_RE =
  /(`[^`\n]+`)|(\[W\d+\]|\[\d+\])|(\[[^\]\n]+\]\([^)\s]+(?:\s+"[^"]*")?\))|(\*\*[^*\n]+\*\*)|(~~[^~\n]+~~)|(\*[^*\n]+\*)|(_[^_\n]+_)/g;

function safeHref(raw: string): string | undefined {
  try {
    const url = new URL(raw);
    return url.protocol === "http:" || url.protocol === "https:"
      ? raw
      : undefined;
  } catch {
    return undefined;
  }
}

function renderInline(
  text: string,
  renderCitation: CitationRenderer,
  keyPrefix: string,
): ReactNode[] {
  const nodes: ReactNode[] = [];
  let last = 0;
  let i = 0;
  for (const match of text.matchAll(INLINE_RE)) {
    const index = match.index ?? 0;
    if (index > last) nodes.push(text.slice(last, index));
    const token = match[0];
    const key = `${keyPrefix}-${i++}`;
    if (match[1]) {
      nodes.push(
        <code
          key={key}
          className="rounded-md bg-secondary px-1.5 py-0.5 font-mono text-[0.85em]"
        >
          {token.slice(1, -1)}
        </code>,
      );
    } else if (match[2]) {
      const chip = renderCitation(token);
      nodes.push(chip ? <span key={key}>{chip}</span> : <span key={key}>{token}</span>);
    } else if (match[3]) {
      const link = /^\[([^\]]+)\]\(([^)\s]+)/.exec(token);
      const href = link ? safeHref(link[2]) : undefined;
      if (link && href) {
        nodes.push(
          <a
            key={key}
            href={href}
            target="_blank"
            rel="noreferrer noopener"
            className="font-medium underline decoration-primary/60 underline-offset-2 hover:decoration-primary"
          >
            {renderInline(link[1], renderCitation, key)}
          </a>,
        );
      } else {
        nodes.push(<span key={key}>{token}</span>);
      }
    } else if (match[4]) {
      nodes.push(
        <strong key={key} className="font-semibold">
          {renderInline(token.slice(2, -2), renderCitation, key)}
        </strong>,
      );
    } else if (match[5]) {
      nodes.push(
        <s key={key}>
          {renderInline(token.slice(2, -2), renderCitation, key)}
        </s>,
      );
    } else {
      nodes.push(
        <em key={key}>
          {renderInline(token.slice(1, -1), renderCitation, key)}
        </em>,
      );
    }
    last = index + token.length;
  }
  if (last < text.length) nodes.push(text.slice(last));
  return nodes;
}

function splitTableRow(line: string): string[] {
  return line
    .trim()
    .replace(/^\||\|$/g, "")
    .split("|")
    .map((cell) => cell.trim());
}

const isTableSeparator = (line: string) =>
  /^\|?[\s:|-]+\|?$/.test(line.trim()) && line.includes("-");

export function Markdown({
  content,
  renderCitation = () => null,
}: {
  content: string;
  renderCitation?: CitationRenderer;
}) {
  const lines = content.split("\n");
  const blocks: ReactNode[] = [];
  let paragraph: string[] = [];
  let list: { ordered: boolean; items: { indent: number; text: string }[] } | null =
    null;
  let quote: string[] = [];

  const inline = (text: string, key: string) =>
    renderInline(text, renderCitation, key);

  const flushParagraph = (key: string) => {
    if (!paragraph.length) return;
    const text = paragraph;
    paragraph = [];
    blocks.push(
      <p key={key} className="leading-relaxed">
        {text.map((line, i) => (
          <span key={i}>
            {i > 0 ? <br /> : null}
            {inline(line, `${key}-${i}`)}
          </span>
        ))}
      </p>,
    );
  };
  const flushList = (key: string) => {
    if (!list) return;
    const { ordered, items } = list;
    list = null;
    const Tag = ordered ? "ol" : "ul";
    blocks.push(
      <Tag
        key={key}
        className={
          ordered
            ? "list-decimal space-y-1.5 pl-6 leading-relaxed"
            : "list-disc space-y-1.5 pl-6 leading-relaxed"
        }
      >
        {items.map((item, i) => (
          <li
            key={i}
            style={
              item.indent > 0
                ? { marginLeft: `${Math.min(item.indent, 4) * 1.25}rem` }
                : undefined
            }
          >
            {inline(item.text, `${key}-${i}`)}
          </li>
        ))}
      </Tag>,
    );
  };
  const flushQuote = (key: string) => {
    if (!quote.length) return;
    const text = quote;
    quote = [];
    blocks.push(
      <blockquote
        key={key}
        className="border-l-[3px] border-primary/50 pl-4 italic text-muted-foreground"
      >
        {text.map((line, i) => (
          <span key={i}>
            {i > 0 ? <br /> : null}
            {inline(line, `${key}-${i}`)}
          </span>
        ))}
      </blockquote>,
    );
  };
  const flushAll = (key: string) => {
    flushParagraph(`${key}-p`);
    flushList(`${key}-l`);
    flushQuote(`${key}-q`);
  };

  for (let index = 0; index < lines.length; index++) {
    const line = lines[index];
    const trimmed = line.trim();

    // Fenced code block (also while streaming, unclosed).
    if (/^```/.test(trimmed)) {
      flushAll(`b${index}`);
      const code: string[] = [];
      index++;
      while (index < lines.length && !/^```/.test(lines[index].trim())) {
        code.push(lines[index]);
        index++;
      }
      blocks.push(
        <pre
          key={`code-${index}`}
          className="overflow-x-auto rounded-xl bg-secondary/70 p-3.5 font-mono text-[13px] leading-relaxed"
        >
          <code>{code.join("\n")}</code>
        </pre>,
      );
      continue;
    }

    if (!trimmed) {
      flushAll(`b${index}`);
      continue;
    }

    const heading = /^(#{1,6})\s+(.*)$/.exec(trimmed);
    if (heading) {
      flushAll(`b${index}`);
      const level = heading[1].length;
      const className =
        level === 1
          ? "text-xl font-bold tracking-tight"
          : level === 2
            ? "pt-1 text-lg font-bold tracking-tight"
            : "pt-1 text-[15px] font-semibold";
      const Tag = level === 1 ? "h3" : level === 2 ? "h4" : "h5";
      blocks.push(
        <Tag key={index} className={className}>
          {inline(heading[2], `h${index}`)}
        </Tag>,
      );
      continue;
    }

    if (/^(-{3,}|\*{3,}|_{3,})$/.test(trimmed)) {
      flushAll(`b${index}`);
      blocks.push(<hr key={index} className="border-border" />);
      continue;
    }

    // Table: header row followed by a separator row.
    if (
      trimmed.includes("|") &&
      index + 1 < lines.length &&
      isTableSeparator(lines[index + 1])
    ) {
      flushAll(`b${index}`);
      const head = splitTableRow(trimmed);
      const rows: string[][] = [];
      index += 2;
      while (index < lines.length && lines[index].trim().includes("|")) {
        rows.push(splitTableRow(lines[index]));
        index++;
      }
      index--;
      blocks.push(
        <div key={`table-${index}`} className="overflow-x-auto">
          <table className="w-full border-collapse text-sm">
            <thead>
              <tr>
                {head.map((cell, i) => (
                  <th
                    key={i}
                    className="border border-border bg-secondary/60 px-3 py-2 text-left font-semibold"
                  >
                    {inline(cell, `th-${index}-${i}`)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((row, r) => (
                <tr key={r} className="even:bg-secondary/30">
                  {head.map((_, c) => (
                    <td
                      key={c}
                      className="border border-border px-3 py-2 align-top"
                    >
                      {inline(row[c] ?? "", `td-${index}-${r}-${c}`)}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>,
      );
      continue;
    }

    const quoteMatch = /^>\s?(.*)$/.exec(trimmed);
    if (quoteMatch) {
      flushParagraph(`b${index}-p`);
      flushList(`b${index}-l`);
      quote.push(quoteMatch[1]);
      continue;
    }

    const item =
      /^(\s*)[-*+]\s+(.*)$/.exec(line) ?? /^(\s*)\d+[.)]\s+(.*)$/.exec(line);
    if (item) {
      flushParagraph(`b${index}-p`);
      flushQuote(`b${index}-q`);
      const ordered = /^\s*\d/.test(line);
      if (!list || list.ordered !== ordered) {
        flushList(`b${index}-l`);
        list = { ordered, items: [] };
      }
      list.items.push({
        indent: Math.floor(item[1].replace(/\t/g, "  ").length / 2),
        text: item[2],
      });
      continue;
    }

    flushList(`b${index}-l`);
    flushQuote(`b${index}-q`);
    paragraph.push(trimmed);
  }
  flushAll("end");

  return <div className="space-y-3 text-[15px]">{blocks}</div>;
}
