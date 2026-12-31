<!-- SPDX-License-Identifier: AGPL-3.0-only -->

# Password recovery runbook (Stage 0.4)

PaGR password recovery uses single-use recovery codes. There is no
email reset yet (that needs a mail provider and the custom domain;
it is planned after those exist). Until then, recovery codes are the
only self-service way back into an account, and this document is the
operator procedure for the cases codes cannot solve.

## How recovery codes work

- Every new account gets 10 codes at signup, shown exactly once with
  copy and download. Each code is `XXXX-XXXX-XXXX` from an
  unambiguous alphabet and works once.
- Only a domain-separated SHA-256 hash of each code is stored
  (`recovery_codes.code_hash`, migration 0014). Plain codes are never
  stored, logged, or included in account export (export carries only
  `created_at`/`used_at` metadata and the unused count). Nobody —
  including the operator — can read a user's codes back.
- A signed-in user can generate a fresh set in **Account → Recovery
  codes**, confirming with their current password. Generating replaces
  the unused set (old unused codes stop working); used codes stay as
  history. Users with no codes (pre-0.4 alpha accounts, or a fully
  used set) are prompted on the notebooks home and on the account
  page.
- Reset is **Sign in → Forgot your password?**: email + one code +
  new password. On success the code is burned atomically, the
  password is replaced, **every session for the user is revoked**,
  and the remaining unused codes stay valid.
- Failures are uniform: unknown email, malformed, wrong, and
  already-used codes all return the identical 401, with equivalent
  argon2id work burned, so the endpoint does not reveal whether an
  account exists. Attempts are strictly rate-limited per IP and per
  email; a user who hits the limit should wait and retry rather than
  keep guessing.

## User has codes but reset fails

1. Confirm they are using the email the account was created with and
   a code that has not been used or replaced by regeneration.
2. Hyphens, spaces, and letter case do not matter; look-alike letters
   I, L, O, U never appear in a real code.
3. If they generated a new set at any point, only the newest set
   works.
4. If they are rate-limited (429), wait at least 15 minutes before
   the next attempt.
5. Never ask a user to send you a recovery code. A code is a
   password equivalent; if one has been shared with anyone, treat it
   as burned and have the user regenerate the set after signing in.

## User has no codes and cannot sign in

There is no self-service path. A manual reset is an account-takeover
decision, so treat it that way:

1. **Proof to accept.** Require evidence the requester controls the
   account's email address (for example, they write from that exact
   address) *and* corroborating account knowledge only the owner
   would have (notebook titles/topics, approximate signup date,
   connected provider). Email control alone is not proof of identity
   for an account that may hold private study material; when in
   doubt, refuse and say why. Record what proof was accepted, when,
   and by whom.
2. **Manual reset.** With database access on the deployment host,
   set a temporary password hash and revoke sessions in one
   transaction, then have the user sign in and immediately change
   the password by generating recovery codes and using one to reset
   to a password only they know. Generate the temporary hash with
   the app's own argon2id parameters (see
   `backend/internal/auth/password.go`); never invent a weaker hash,
   never reuse a temporary password across users, and deliver it
   over the same channel the proof came from.
3. **Force code regeneration.** After a manual reset the user must
   generate a fresh recovery-code set (Account → Recovery codes);
   any codes that existed before are replaced by that action. Do
   not close the case until they confirm the new set is saved.
4. **Audit.** Note the manual reset in the operator log (date, email,
   proof accepted). The app logs `user.password_reset` and
   `user.recovery_codes_generated` events for self-service actions;
   a manual reset leaves no such event, so the operator log is the
   record.

## What not to do

- Do not look up, reconstruct, or "resend" codes — only hashes exist.
- Do not reset a password on the strength of a screenshot, a display
  name, or a message from a different email address.
- Do not leave a temporary password in place, and do not skip
  session revocation: a manual reset that leaves old sessions alive
  has not secured the account.
