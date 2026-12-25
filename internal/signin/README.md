# signin

Sign-in, two-factor code, sign-out and forced password change in Go.

| Address | Handler | Limits (POST, in this order) |
|---|---|---|
| `/login` | `login` | `LOGIN_FAILURE_LIMIT` for the account, 5 a minute per address |
| `/login/otp` | `code` | `OTP_FAILURE_LIMIT` for the account, 5 a minute per address. 5 wrong codes per password step, 10 minutes |
| `/logout` | `logout` | - |
| `/force-change-password` | `forceChange` | - |

`/setup` is in `internal/setup`, OIDC in `internal/oidc`. Session, messages, CSRF token and counters are shared.

## Shared pieces

| Piece | Use |
|---|---|
| `Sessions.Start(c, Start{...})` | The only way to sign someone in: new session, `Epoch`, notification, closes the reset window. `Extra` for `auth_method`, `Note` for another notification text, `Quiet` for none |
| `Epoch(settings)` | Give `Start` the epoch of the settings the password or token was checked against, never a fresh read. After `BumpSessionEpoch`, the number it returned |
| `SafeNext(c, next)` | Where to go afterwards. Always with `gate.Redirect` |
| `WaysOn(c, settings)`, `GoesToProvider(c)`, `AutoTried` | Which ways to sign in are on, and whether `/login` goes to the provider by itself |
| `AdminPassword(c)`, `TemporaryPassword(c, settings)`, `PasswordError(t, password)` | `ADMIN_PASSWORD`, the temporary password hint, the length rules |
| `PasswordFailures(f, exempt)`, `CodeFailures(f, exempt)`, `PerAddress(c)` | The limits. One `ratelimit.Failures` for the program |
| `ReadForm`, `RedirectTo`, and in `gate`: `Call.Form`, `Query`, `CSRFRefusal`, `ClearSession`, `Flash` | Forms and redirects |

## Odd requests

| Request | Answer |
|---|---|
| Large, not UTF-8 or multipart forms | Read like v1 up to the limits of `internal/gate`, then 413 |
| CSRF token that is not ASCII | 403, not counted |

## Rules in detail

| Case | Rule |
|---|---|
| `ADMIN_PASSWORD` or typed password not ASCII, with `ADMIN_PASSWORD` set | Compared: signs in or "Incorrect password." |
| Password changed while an old one is being checked | The sign-in ends at the next request |
| The fifth wrong code of a password step | Ends the step and counts |
| Parallel wrong codes for one password step | 5 are checked |
| No password stored, damaged hash, password over 72 bytes | Takes as long as a wrong password |
| `BASE_PATH` that is not ASCII | Works |

## `manager.yml` nobody can read

The form stays, only `ADMIN_PASSWORD` signs in, no stored password, code or API key counts, and the reason is only in the log. The provider button and the automatic redirect are left out, as `/auth/oidc/login` leads back here. `/force-change-password` answers 503 in the gate.

A code is valid for its time window (up to 90 seconds).

## Tests

| Test | |
|---|---|
| `TestPagesLikeV1` | Every page of `internal/pagecorpus` for these addresses |
| `TestViewsMatchV1` | 16,875 answers of the real v1 views from `testdata/gen.py`: status, headers, cookie, `manager.yml`, notifications, counters, log lines, random values. Of pages only language, messages, fields and address: the whole page is in the page corpus |
| `security_test.go` | Limits under parallel tries and with two processes, code counter, epoch, new session, CSRF, `next` (1.28 million combinations), one compare per refused password, secrets in logs, `ADMIN_PASSWORD`, sign-in off, reset window, hand-over, API keys, cookie flags |
