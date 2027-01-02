# gate

Sign-in checks in the launcher, in front of every request. Go answers every request, also the ones it cannot read. Every address of `internal/policy` has a handler (`internal/launcher` `TestEveryAddressHasAHandler`), one without is a 500 for everybody.

| Step (v1 order) | v1 | Go answer |
|---|---|---|
| Password change | `_require_password_change` | `403 {"error"}` on `/api/`, else redirect to `/force-change-password` or `/setup` |
| `csrf` | `csrf_protect` | `403 {"message","ok"}` for `fetch` or JSON, else the Werkzeug 403 page |
| `login` | `login_required` with inactivity and session epoch | `401 {"auth_required","error","ok"}` on `/api/`, else redirect to `/login?next=` |
| `session_only` | `session_only` | `403 {"error","ok"}` |

Same as v1: `BASE_PATH`, language prefix (`/de/...`), `AUTH_ENABLED`, `ADMIN_PASSWORD`, OIDC, API keys (`sha256:` and bcrypt), the session cookie (cleared, refreshed or rewritten when Flask did), message language, security headers, `Vary: Cookie`.

New in v2: every answer a browser shows as a page carries `ContentPolicy` (`headers.go`). No `form-action`: a sign-in proxy in front may redirect after a form.

## Plain answers (`plain.go`)

Addresses without a view are answered before the sign-in checks, like v1: `404`, `405` with `Allow`, `308` for a double slash, and `OPTIONS` (after the password change check). Same bytes as Werkzeug.

| Odd request | Answer |
|---|---|
| A redirect with a host or scheme outside plain characters | The path only, never the odd host |
| A WebSocket request, a method that is not 3 to 20 capital letters, `CONNECT` | 400 |
| A path that is not UTF-8 | Read with replacement characters, like v1 |

## `manager.yml` nobody can read (`locked.go`)

The gate, the settings store and the start read the file with `settings.Document` and `settings.Problem`, so they always agree. It accepts what v1's loader accepts, in the same order of attempts, and the hand edits of the JSON form. Several documents in one file count only when all of them can be read.

| Case | Answer |
|---|---|
| Broken, not UTF-8, a folder, a pipe, over 16 MB, no permission, a link to nothing, a key given twice, a number out of range (`.inf`, 4300 digits) | Sign-in checks with the safe values: sign-in on, no API key, no stored password. A caller they refuse gets the same answer as before |
| A caller who passes them | 503 with file, line and reason. The reason never holds a value of the file |
| `/setup`, `/setup/test-*`, `/force-change-password`, `/auth/oidc/callback` | 503, no reason for visitors. `/auth/oidc/login` leads to the password form |
| `/login`, `/logout`, `/`, `/static`, API docs, health, password tools | As always. Sign-in with `ADMIN_PASSWORD` works |
| A stored key hash that is not ASCII | Fits no key, and no key after it is tried |
| Fixed file | Read again with the next request |
| Open sessions | Stay, they get the 503. A session that is over stays over: the last known `session_epoch` counts |

### Settings that get lost while the program runs (`settings.Watch`)

The gate and the settings store share one `Watch`. It holds what the last good file had, in memory only: a new start knows nothing of it. A file that lost one of these is locked like one nobody can read, until it is whole again or the program restarts.

| Lost | Locked when |
|---|---|
| The file, or everything in it | A password, a finished setup or a recorded `ADMIN_PASSWORD` was there |
| `password_hash` | It was there and is missing or empty |
| `setup_complete` | It was on and is missing or off |
| `otp_enabled` | It was on, there is a password, and the key is missing or has no value |
| `auth_enabled` | It was on and has no value |
| `oidc_enabled` | It was on and the key is missing or has no value |
| The end of the file | The rest is the start of the last good file, and `session_epoch`, `otp_enabled`, `oidc_enabled`, the allow lists or `oidc_groups_claim` were cut off |

A value that is there counts as a change: `otp_enabled: false` by hand, another hash, an older copy of the file.

| With JSON | |
|---|---|
| Cut anywhere | Never parses, so it is a file nobody can read. The row "The end of the file" is only for a YAML file put back by hand |
| Emptied, deleted, a line taken out by hand | As in the table |
| The conversion at the start or after a repair | No loss: same values |

Traefik Manager and `reset-password` always write every key, so their changes are never locked.

Files with their own rule, in `probe_test.go` `probeDiffersFor`: one broken document of several (locked), `!!binary ''` as the whole file (locked) or as `auth_enabled` (sign-in stays on).

## Go handlers

A Go handler (`Handler`: `Prepare`, `Limits`, `Serve`) is looked up by Flask endpoint name. `Prepare` runs before the sign-in checks and must not call out. `Reply.Stream` sends a file in pieces, `Call.OnDone` closes it. A handler that also implements `Decider` gets `Decide` after the checks pass.

## Refusals (`refusal.go`)

`Prepare` or `Decide` says why with a `Call.Refuse...` function and returns `false`. The first reason counts. The sign-in checks, CSRF and the rate limits run first, so a refused caller never learns what is wrong with the body.

| Function | Status and `code` |
|---|---|
| `Refuse(status, code, text)` | Any |
| `RefuseField(name)`, `RefuseObject()` | 400 `bad_request` |
| `RefuseWith(reply)` | A whole answer |
| `RefusalText()` | The text of the reason, for forms that show it as a message |
| None, only `false` | 503 `try_again`: no slot, no lock, a cancelled request |
| A body over its limit | 413 `too_large` |
| A body that is cut off | 400 `bad_request` |

`/api/`, `fetch` and JSON requests get `{"ok": false, "error", "message", "code"}`, others an HTML page. The text is escaped and translated.

| Body | Limit |
|---|---|
| Not signed in, an old or idle session | 64 KiB |
| Forms of pages without sign-in, forms of signed-in callers | 500,000 bytes, multipart 1 MiB |
| Signed in | 1 MiB |
| `LargeBody` | Its own limit, read after all checks |
| `SignedInBody` (agent proxy) | Its own limit, with a valid API key or a fitting `X-CSRF-Token` header |

The limits hold for bodies sent in chunks too.

| Time | |
|---|---|
| A body | 30 s, and 30 s more when a handler reads the rest of a large one (`timedBody`) |
| A body nobody reads, or the rest after an answer | The same 30 s, then the connection closes. Unknown addresses too |
| `OPTIONS *`, answered by the Go server | 60 s for the whole request (`ReadTimeout` in `internal/launcher`) |
| An answer | No limit. The time of the body ends with its last byte |

## What a page needs

| `Call` | |
|---|---|
| `Language`, `URLLanguage`, `SavedLanguage`, `Catalogs` | The language of the answer, the one in the address, the saved one, all translations |
| `BasePath`, `ScriptRoot` | `BASE_PATH`, and the same with the language prefix (`url_for` in v1) |
| `CSRFToken(random)` | The token of the session, made when it is missing |
| `Form`, `Query` | The posted form, `false` with a refusal when it cannot be read, and a value of the address. The first value counts |
| `CSRFRefusal` | For views that check the token themselves: the answer of v1 when it does not fit, then the refusal of `Prepare`, else nothing |
| `ClearSession` | An empty session, as before every sign-in |
| `CheckSession`, `EndOldSession`, `SignedIn` | For addresses without `login_required`: end a session that is over and note the visit, only end it, and whether someone is signed in |
| `Flash`, `TakeFlashes` | Messages for the next page, in the session as `[category, text]`. Reading removes them. Entries in another form are left out |

## Multipart forms

`MultipartForm` is a port of the decoder of Werkzeug 3.1.9, used for the CSRF token and for every handler.

| Case | Answer |
|---|---|
| Preamble, epilogue, LF or CR line ends, continuation lines, `name*`, charsets | Read like Werkzeug |
| Text that is not UTF-8 | Replacement characters |
| No boundary, cut off, over 1000 parts, part headers over the limit | No form: the token does not fit, or 400 |
| File parts | Left out |

## Tests

| File | |
|---|---|
| `testdata/requests.jsonl.gz` from `testdata/gen.py` | Every route in `policy.txt` that v1 has, with 20 callers and 17 settings files (7 that cannot be used), answered by v1 with the views stubbed. Go must give the same status, location, body, content type, `Vary` and cookie |
| `testdata/settings.json` from `testdata/settings_gen.py` | `manager.yml` edge cases read like `_load_settings` |
| `testdata/clientip.json` from `testdata/clientip_gen.py` | Client address like v1 `_TrustedProxyFix` (Werkzeug `ProxyFix`, `parse_list_header`) for peers, `X-Forwarded-For` values, `TRUSTED_PROXIES` and `PROXY_FIX_HOPS` |
| `unit_test.go` | Bodies reach the handler intact, sessions nobody made, `BASE_PATH`, cookies, logs |
| `body_test.go` | Body limits per caller; `Decide` runs only for signed-in callers |
| `multipart_test.go` | Browser, Firefox and curl shaped bodies and every odd shape read like Werkzeug |
| `testdata/probes.json.gz` from `testdata/probe_gen.py` | Over 6,000 hostile `manager.yml` files, each with v1's settings and v1's answers for 5 callers, 4 environments and 3 routes. `TestProbeRequestsMatchV1`: a refused caller is never let in, a file that can be read gives the same answers, any other answers 503. `TestHostileFilesConvertWithTheSameSettings`: the same files before and after they become JSON |
| `TestSettingsNobodyCanUseAnswer503AfterTheSameChecks` | Every route of `policy.txt` with every caller on the files that cannot be used |
| `internal/launcher/requests_test.go`, `fuzz_test.go` | Every route with every odd body for 9 callers, the forms and bodies of the apps and `tm`, odd answers from outside, fuzzing of both |
| `internal/launcher/fallback_test.go` | The real Go handlers behind the gate: 503 with a file nobody can read, `/setup` closed |
| `internal/launcher/oddbodies_test.go` | Setup and single sign-on answer odd bodies themselves |

`python -I <gen> --check` (pytest CI job) fails when v1 answers differently from the stored data.
