# startup

What Traefik Manager does once at its start, before it serves a request. `internal/launcher` prepares TM's own files (`ownfiles.go`), listens, runs `Start.Run`, then serves.

| Part | Rule |
|---|---|
| First password | Made and stored under the lock of `manager.yml`, shown after it is stored. Cannot be stored: the program stops |
| `ADMIN_PASSWORD` | Same fingerprint as v1. Changed: `session_epoch` goes up, every session ends |
| Plain secrets | Encrypted in `manager.yml` and `agents.yml`, one notification with both names |
| Log | Texts and levels of v1, one time. v1 writes them once per worker. `LOG_LEVEL` counts |
| `manager.yml` missing, empty or without `password_hash` at the start | A first start, or a new password for a finished setup. Only a running program treats it as damage |
| `manager.yml` nobody can read | Go still does the start: no password is made, nothing is written, the reason is logged. The background checks wait and go on once the file is fixed |
| `manager.yml` in YAML | Stored as JSON once, with the copy `manager.yml.before-json` or the next free number (at most mode 600, no plain secrets). First the result is read back and compared: a file whose settings would change stays as it is. Plain secrets that cannot be encrypted, a result over 16 MB or that v1 could not read, a folder or disk that cannot be written: one warning, the old file is used |
| Agents still in `manager.yml` that cannot be moved to `agents.yml` | Saves of `manager.yml` are refused with the reason until they are moved. Tried again by the background checks |

## A start

| | |
|---|---|
| `/api/health` | 200 from the first request: the address is only served after the start is done |
| `Server is UP and Ready` | When the address is served |
| Background checks | Start with the server |
| Children nobody waits for (git), as process 1 | `reapStrays` |
| `SIGHUP` | One log line, nothing to reload |
| `WEB_CONCURRENCY`, `GUNICORN_*` | One log line names those that are set and do nothing. `GUNICORN_BIND` (when `TM_BIND` is empty) and `GUNICORN_GRACEFUL_TIMEOUT` work |

| What Python did in the background | Go |
|---|---|
| `.secret_key`, `.otp_key`, first password, `ADMIN_PASSWORD`, plain secrets, file modes, log lines, storage check | `internal/launcher`, `internal/startup`, `ownfiles.go` |
| Labels of the Traefik container, warning about an open Docker proxy | `labels.go` |
| Monitor loop with its lock and 11 checks, GeoIP download | `internal/monitor`, `internal/geoip` |
| Notifications: broken file set aside, queue, webhooks in the background | `internal/notify` |
| Git pushes after an edit | `internal/backupsapi`, waited for at the stop |
| Rate limits shared by workers, old rows removed | `internal/auth` `RateStore` |
| `config/cache` made at the start | Made with the first icon |
| `/etc/ssl/certs` as CA file | The system store of Go, `REQUESTS_CA_BUNDLE` counts too |

| Check | |
|---|---|
| Corpus | `internal/launcher/testdata/start_gen.py`: 37 v1 starts (log, `manager.yml`, modes, notices) |
| First password | When the first password cannot be stored, it is not shown |
