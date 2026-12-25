# settingsapi

Settings routes served in Go by the gate.

| Endpoint | Route | Status |
|---|---|---|
| `api_save_theme` | `POST /api/settings/theme` | Go |
| `api_save_language` | `POST /api/settings/language` | Go |
| `api_ui_prefs` | `GET`, `POST /api/settings/ui` | Go |
| `api_save_log_lines` | `POST /api/settings/log-lines` | Go |
| `api_save_route_health` | `POST /api/settings/route-health` | Go |
| `api_save_backup_retention` | `POST /api/settings/backup-retention` | Go |
| `api_save_tabs` | `POST /api/settings/tabs` | Go |
| `api_get_settings` | `GET /api/settings` | Go |
| `api_save_settings` | `POST /api/settings` | Go |
| `api_webhook_test` | `POST /api/settings/webhook-test` | Go |
| `api_settings_test_connection` | `POST /api/settings/test-connection` | Go |

## Odd requests

| Request | Answer |
|---|---|
| A body that is not an object | 400 |
| `NaN`, `Infinity`, half a character | 400 |
| A value of the wrong type, a path with a NUL byte | 400 |
| `GET /api/settings` with dates, big integers or `.nan` in the file | Text or the number, never broken JSON |

## Differences from v1

| Case | v1 | Go |
|---|---|---|
| TLS handshake and verify failures (both routes) | OpenSSL reason or verify message | Go `tls`/`x509` reason in the same sentence |
| Other transport errors without a known kind | Python exception text | Go error text (`reach.FailureText` fallback, cut at 100) |
| `test-connection` 200 answer that is not UTF-8, has a BOM, or is invalid JSON other than "Expecting value" (`Extra data`, unterminated strings, `NaN`) | `requests` charset guess and the Python `json` error | `Invalid JSON from the Traefik API` |
| Timeouts | `timeout=4` (`test-connection`) or `5` (`webhook-test`) for connect and for each read | Dial, TLS and response header limits stay at 5 s (`reach.Timeout`); the whole request is capped at twice the v1 value |

## Tests

| File | |
|---|---|
| `testdata/views.json.gz` from `testdata/gen.py` | 11,148 answers from the real v1 views (shared harness `internal/viewtest`), 20 settings files (secrets, channels, credentials in URLs, ssh users, odd URL types, CrowdSec from settings and env, `ADMIN_PASSWORD`, no password) x 7 callers, 114 `POST /api/settings` bodies (stored secrets kept with their address, masked URL round trips, edited masks). Go must give the same status, body, `manager.yml`, log lines. `webhook-test` and `test-connection` cases (6 settings files, scripted answers and failures, fake DNS) also compare every request sent out: method, URL, body, `Content-Type`, `Authorization`, ntfy headers, TLS verify, timeout |
| `outbound_test.go` | `webhook-test` error text: secrets scrubbed, 120 character cut; request bodies equal to Python `json.dumps` |
| `internal/secreturl` `TestHelpersMatchV1` from `internal/secreturl/testdata/gen.py` | URL credential masking, channel URL masking, URL and git remote comparison, masked URL round trip: equal to v1 on 356 vectors. `internal/notify` `TestScrubMatchesV1` checks `Scrub` on 6 more from the same file |
| `settingsget_test.go` | `has_password` with an unreadable `manager.yml` |
| `internal/i18n/languages_test.go` | `available_languages` equal to v1 `language_options()` on 6 catalog sets |
| `internal/pyurl` | Python `urlparse` (channel URL masking): scheme, netloc, hostname, port, errors on 46 inputs |
| `origin_test.go` from `testdata/origin_gen.py` | `same_api_origin` (password re-entry) equal to v1 on 27 URL pairs |
| `internal/settings` `TestSavedPathProblemMatchesV1` from `testdata/paths_gen.py` | `saved_path_problem` equal to v1 on 44 paths in a real tree with symlinks |
| `internal/pypath` from `testdata/gen.py` | Python `os.path.realpath` on 26 paths with symlinks, loops and missing parts |

Record again: `python -I contract/tools/record.py settingsapi` ([contract/recorder](../../contract/recorder/README.md)).

Path and `realpath` vectors come from the Python in the dev venv (3.14). The image runs 3.11, whose `realpath` stops at a symlink loop where 3.14 keeps resolving. Paths through a loop cannot be opened (ELOOP), so the answers differ only for paths that never work.
