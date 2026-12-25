# confirm

Confirmation for sensitive actions, like v1 `core/confirm.py`.

| Go | v1 |
|---|---|
| `Actions`, `Codes`, `Fields`, `Version`, `RecentSeconds`, `MaxFieldLength`, `APIKeysMustConfirm` | Same names in `core/confirm.py` |
| `ParseBody` | `_body`, `_field` (`request.get_json(silent=True)`, strings cut to 1024 characters) |
| `Body.Sent` | `sent` |
| `Capability`, `Info.JSON` | `capability` |
| `Check` | `check`: `nil` answer = allowed, `Answer.Failure` = `g.confirm_failure` |
| `Refusal`, `RateLimited` | `refusal`, `rate_limited` (same JSON bytes) |
| `StripFields` | `strip_fields` |
| `SettingsFrom` | `settings_mod.load_settings()` fields used here (`password_hash`, `otp_enabled`, decrypted `otp_secret`) |
| `FromISOFormat` | `datetime.fromisoformat(...).timestamp()` for `login_time` |

| Caller input | Value |
|---|---|
| `Caller.AdminPassword` | `ADMIN_PASSWORD` stripped with `settings.PyStrip` |
| `Request.Location` | `time.Local` (naive `login_time` is local time, as in Python) |
| `Request.T` | Translations for the request language |
| `ParseBody` returns `false` | The refusal is recorded: 400 |

## Odd requests

| Body | Answer |
|---|---|
| UTF-8 with BOM, UTF-16, UTF-32, duplicate keys | Read like Python |
| `NaN`, `Infinity`, half a character, over 500 levels | 400 |
| Other broken JSON | No body, as in v1 |

A sign-in with OIDC confirms for 5 minutes when it was started with `?reauth=1` and finished (`SignedInAgain` is `true` in the session, set by the callback in `internal/oidc`). The recorded answers are compared with that mark set.

## Differences from v1

| Area | v1 | Go |
|---|---|---|
| ISO week dates in `login_time` (`2025-W51-4`) | Read | Refused (not recent) |
| Corrupt two-factor secret | Error line with a traceback | Same error line, no traceback |

## Tests

| File | |
|---|---|
| `testdata/golden.json.gz` from `testdata/gen.py` | 14,726 v1 answers: 9 settings x 4 env x 10 callers x 40 bodies, a 1024-character `ADMIN_PASSWORD`, 37 odd `login_time` values, 3 languages, every action, plus 70 `fromisoformat` results. Go must give the same capability, status, body, failure kind, log lines and 429 body |
| `unit_test.go` | `oidc_silent` truthiness, message codes, no loggers |

Record again: `python -I contract/tools/record.py confirm` ([contract/recorder](../../contract/recorder/README.md)).
