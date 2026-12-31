# Security policy

Pagr stores other people's study material and their provider API
keys (encrypted at rest). Security reports are taken seriously and
handled privately.

## Reporting a vulnerability

**Do not open a public issue for a security problem.**

Use GitHub's private vulnerability reporting for this repository
(the "Report a vulnerability" button under the Security tab). If
that button is not available, contact the maintainer privately
through their GitHub profile and say only that you have a security
report — share details once a private channel is open.

Please include, as far as you can:

- What the issue is and where (endpoint, page, or component)
- Steps to reproduce, ideally against your own account or a
  self-hosted instance
- Impact you believe it has (whose data, what access)
- Any suggested fix

Never include real users' data, provider keys, or session cookies
in a report. If you obtained any while testing, say so, delete it,
and do not use it further.

## What to expect

- Acknowledgement as soon as the maintainer sees the report —
  this is a small project, so allow a few days.
- A fix or mitigation prioritised by impact, with credit in the
  release notes if you want it.
- No legal action for good-faith research that follows this
  policy: test only your own accounts/instances, do not degrade
  the hosted service, and give the maintainer a reasonable window
  to fix before any public disclosure.

## Supported versions

Pagr is in alpha. Only the current `main` and the hosted alpha
deployment receive security fixes; there are no backported release
branches yet. Self-hosters should track `main` and redeploy
promptly when a security fix lands.

## Scope notes

- Provider API keys must remain encrypted at rest, never returned
  to clients, and never written to logs. Anything that breaks that
  is a security bug, full stop.
- SSRF protections on user-supplied URLs (custom provider
  endpoints, URL/YouTube source fetching) are part of the security
  boundary; bypasses are in scope.
- Vulnerabilities in third-party providers themselves (OpenRouter,
  Meta, etc.) belong to those providers, but tell us if Pagr's
  integration makes one worse.
- Known accepted exception, tracked in `docs/VERIFICATION.md`:
  Pillow `CVE-2026-137940` has no fixed release yet and is ignored
  in `pip-audit` with a dated comment; no `ImageMath` code path is
  used. Reports that show a reachable path change that assessment
  immediately.
