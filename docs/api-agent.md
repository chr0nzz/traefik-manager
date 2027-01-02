# Agent API Reference

The Traefik Manager Agent (TMA) exposes an HTTP API on port 8090. Every endpoint except `/health` requires authentication.

## Authentication

Send your API key in the `X-Api-Key` header:

```http
X-Api-Key: your-api-key-here
```

`Authorization: Bearer <key>` works too.

The key is trimmed of surrounding whitespace on both sides - in the header and in `TMA_API_KEY` - so a trailing newline from a secrets file or a copy-paste does not cause a `401`.

TM handles authentication automatically when proxying calls through `/api/agents/proxy/<id>/...`.

## Rate limiting

`/api/` requests with a valid key are rate-limited per IP using `TMA_RATE_LIMIT` (default: 300 requests/minute), and return `429 Too Many Requests` when exceeded. Requests with a wrong or missing key are counted on their own (300 per minute at most) and never use up the limit of a valid key, unless `TMA_API_KEY` has fewer than 20 characters: then all requests count before the key is checked. Set `TMA_RATE_LIMIT=0` to disable. The default is generous because TM makes many API calls per tab switch; lower it only if you need stricter access control.

## Endpoints

| Method | Path | Description |
|---|---|---|
| GET | `/health` | Health check - no auth required |
| GET | `/api/events` | Failures the agent could not report in a response, newest last - `?since=<id>&boot=<token>` returns only newer ones |
| GET | `/api/traefik/overview` | Traefik API overview |
| GET | `/api/traefik/routers` | Routers across all protocols, see [Traefik data envelope](#traefik-data-envelope) |
| GET | `/api/traefik/router/{protocol}/{name}` | One router as Traefik reports it, including its provider labels |
| GET | `/api/traefik/services` | Services across all protocols, same form |
| GET | `/api/traefik/middlewares` | Middlewares across all protocols, same form without `udp` |
| GET | `/api/traefik/entrypoints` | Entrypoints |
| GET | `/api/traefik/version` | Traefik version |
| GET | `/api/traefik/logs` | Last N access log lines (requires `ACCESS_LOG_PATH`) - `?lines=100`, a positive whole number capped at 50000. Line data stops at 20 MB |
| GET | `/api/logs/pq` | Count of the key exchanges in the access log, since 2.0.0-beta.4. Same answer as [the Host's](api.md#get-api-logs-pq) - `?lines=100` counts only the last lines, a number above 50000 is lowered. `?days=1` answers with `daily` instead: requests per route and day for 14 days, kinds of devices by name only, also from rotated files |
| GET | `/api/traefik/certs/status` | Whether this agent can remove certificates: `available`, `writable`, `restart_method`, `reason`, `paths` |
| POST | `/api/traefik/certs/delete` | Remove entries from `acme.json` and restart Traefik - body: `{"certs": [{"resolver": "...", "main": "..."}]}`. Refused unless the mount is writable and `RESTART_METHOD` is set. Counts toward the restart limit (`429`) |
| GET | `/api/traefik/certs` | Certificates from acme.json (requires `ACME_JSON_PATH`) |
| GET | `/api/traefik/plugins` | Plugins declared in the agent's static config (requires `STATIC_CONFIG_PATH`) |
| GET | `/api/configs` | Read dynamic config file(s): `{"files": [{"name": "...", "content": "<yaml>"}], "single": true}`. `single` is `true` when `CONFIG_PATH` is one file, `false` when it is a directory. Files the agent cannot read are in [`unreadable`](#files-that-cannot-be-read) |
| POST | `/api/configs` | Write a dynamic config file (creates a `.bak` first, and refuses to write if that fails) - body: `{"name": "...", "content": "<yaml>"}`. The name must end in `.yml` or `.yaml`. When `CONFIG_PATH` is one file, only the name of that file is accepted, anything else returns `409` with code `single_config_file` |
| GET | `/api/static` | Read static config (requires `STATIC_CONFIG_PATH`) |
| POST | `/api/static` | Write static config - body: `{"content": "<yaml>"}`. Answers `400` for empty or invalid YAML, and `409` with `inUseBy` when a removed plugin is still used by a middleware |
| GET | `/api/static/status` | `up` (Traefik API answers), `configured`, `path`, `restart_method`, `traefik_container`, `proxy_too_open` (the socket proxy also lists containers) and `restart_error` (why the last restart failed, empty when it did not) |
| POST | `/api/static/restart` | Restart Traefik (requires `RESTART_METHOD`). Answers `500` when the Docker API cannot find the container or returns an error. A `403` from a restart-only socket proxy is accepted, the outcome shows in `restart_error`. At most `TMA_RESTART_LIMIT` per minute per IP and `TMA_RESTART_TOTAL_LIMIT` in total, then `429` with `Retry-After` |
| GET | `/api/crowdsec/decisions` | CrowdSec active decisions (requires CrowdSec config) |
| POST | `/api/crowdsec/decisions` | Add a decision - body: `{"value": "<ip or range>", "type": "ban", "duration": "24h", "reason": "..."}`; `type` is `ban`, `captcha` or `bypass`. A range is sent with scope `Range`, a single address with scope `Ip`, anything else returns 400 (`ban_value_invalid`). When CrowdSec refuses it returns 502: `crowdsec_refused` for its 401 and 403, `decision_add_failed` for the rest |
| GET | `/api/crowdsec/alerts` | CrowdSec recent alerts - `?limit=N` (0 to 100000, defaults to `CROWDSEC_ALERT_LIMIT`), `?full=1` forces a full resync of the alert cache. Returns `X-CS-Alert-Limit` and `X-CS-Alert-Capped` (`1` when the response hit the limit) |
| GET | `/api/crowdsec/summary` | Decision counts, decisions added by hand and trimmed alerts in one response - `?version=<v>` answers `{"version", "unchanged": true}` when nothing changed, `?limit=N` as for alerts, `?full=1` resyncs both caches. Same shape as the Host endpoint |
| GET | `/api/crowdsec/decisions/search` | One page of active decisions filtered on the agent - `q`, `origin`, `type`, `ip`, `scenario`, `page`, `per`. Same shape as the Host endpoint |
| DELETE | `/api/crowdsec/decisions/<id>` | Unban an IP: `{"ok": true, "nbDeleted": "1"}`. `<id>` is a positive whole number, anything else returns 400. When CrowdSec refuses it returns 502: `crowdsec_refused` for its 401 and 403, `decision_delete_failed` for the rest |
| GET | `/api/backups` | List local `.bak` backup files |
| POST | `/api/backup/create` | Create `.bak` backups for all config files (one per file) |
| POST | `/api/restore/<filename>` | Restore a config file or certificate store from a `.bak` backup. A certificate store restore counts toward the restart limit (`429`) |
| POST | `/api/backup/delete/<filename>` | Delete a `.bak` backup file |
| GET | `/api/backup/git/status` | Git backup status |
| POST | `/api/backup/git/push` | Manual git push - body: `{"message": "..."}`, optional. Files the agent cannot read keep their last version in the backup and are listed in [`unreadable`](#files-that-cannot-be-read) |
| POST | `/api/backup/git/test` | Test git connectivity. Refuses link-local targets and does not follow redirects |
| GET | `/api/backup/git/commits` | Last 50 commits |
| GET | `/api/backup/git/commit/<sha>/diff` | Per-file diff for a commit |
| POST | `/api/backup/git/restore/<sha>` | Restore configs from a git commit. Files the agent no longer has and empty files are listed in `skipped` |
| DELETE | `/api/backup/git/repo` | Reset (delete) local git repo clone |
| GET | `/api/routes/<id>/raw` | Raw YAML for a single route: router, service, and the `serversTransports`, middlewares and TLS options it references, plus `origins` naming the file each one lives in and `fingerprints` to send back on save - `id` is the route name or `configFile::routeName`. `?protocol=tcp` picks one of several routes with that name, without it the first of `http`, `tcp`, `udp` |
| POST | `/api/routes/<id>/raw` | Save raw YAML for a route - body: `{"content": "<yaml>", "applyShared": false, "fingerprints": {}}`. A changed definition that lives in another file, or that other routes use in the same file, answers `409` with `needsConfirm` and `sharedChanges`; repeat with `applyShared: true` to write it to the file that owns it. `protocol` (`http`, `tcp`, `udp`) names the type of the route. Without it, a save that does not keep the first of several routes with that name answers `409` `route_type_needed` |
| GET | `/api/keys` | List API keys |
| POST | `/api/keys` | Create an API key - body: `{"name": "..."}`. Main key only |
| DELETE | `/api/keys/<id>` | Delete an API key. Main key only |

## Failure events

Some work happens after the agent has already answered: a git auto-push, or a Traefik restart. A
failure there has no response left to report in, so the agent keeps the last 100 in memory and
Traefik Manager collects them every two minutes and raises them as notifications.

```
GET /api/events?since=12&boot=5f0c9a1e2b7d4c38a6e1f09b3d2c7a41
```

```json
{
  "events": [
    { "id": 13, "at": 1756574400, "kind": "git", "message": "auto-push failed: no remote" }
  ],
  "latest": 13,
  "boot": "5f0c9a1e2b7d4c38a6e1f09b3d2c7a41"
}
```

Pass the previous `latest` back as `since` and the previous `boot` back as `boot` to get only what is new. `boot` changes every time the agent starts, and a `boot` that no longer matches returns every event, since IDs start again at 1. `kind` is one of `git`, `restart`, `backup` or `storage`. The list lives in memory, so it starts empty after a restart.

## Health check

```http
GET /health
```

Response (no auth required):
```json
{"ok": true, "version": "2.0.0"}
```

## Error responses

| Status | Meaning |
|---|---|
| 400 | Bad request (invalid body or filename, `RESTART_METHOD` not configured). Config files must end in `.yml` or `.yaml` |
| 401 | Missing or invalid API key. Never an answer of Traefik or CrowdSec: those are 502 |
| 403 | An extra API key tried to create or delete keys (`main_key_required`). Only the main key can |
| 404 | Endpoint not available: the static config and CrowdSec endpoints when their path or LAPI is unset. Plugins, certs and logs instead answer `200` with an `error` field and an empty list |
| 413 | Request body larger than `TMA_MAX_BODY_MB` |
| 429 | Rate limit exceeded |
| 500 | Internal error |
| 502 | Cannot reach Traefik or the CrowdSec LAPI |
| 503 | The agent cannot read its API key file (`keys_unreadable`). The main key still works |

All errors return `{"error": "message", "ok": false}`. Most also carry a stable `code` and, when the message has variable parts, a `params` object:

```json
{"error": "invalid YAML: line 3", "code": "invalid_yaml", "params": {"detail": "line 3"}, "ok": false}
```

The `error` text from the agent is always English. When a browser session in another language calls the agent through TM, TM swaps `error` for the translated message for that `code` and leaves `code` and `params` as they are. An error without a `code` (from an older agent, or one that only relays git or CrowdSec output) keeps its English text. The certificate status endpoint does the same with `reason` and `reason_code`.

Match on `code` rather than the wording.

## Backup format

Local backups are per-file `.bak` files, not zip archives, named `filename.YYYYMMDD_HHMMSS.bak` (e.g. `dynamic.yml.20250601_143022.bak`) with a UTC timestamp. When restoring, the agent strips the timestamp suffix to recover the original filename and writes it back to `CONFIG_PATH` - or to `STATIC_CONFIG_PATH` when the recovered name is that of the static config file. A `.bak` of the destination is taken before the restore overwrites it.

A certificate store backup goes back into its `acme.json` in place at mode `600`. It needs a writable mount and `RESTART_METHOD`, and restarts Traefik. When two stores share a file name, their backups carry the store's folder, for example `a-acme.json.20250601_143022.bak`. Any other name must match a dynamic config file, or the restore answers `400`. When `CONFIG_PATH` is one file, only backups of that file match.

`POST /api/backup/create` creates one `.bak` per config file found in `CONFIG_PATH` (and `STATIC_CONFIG_PATH` if configured) in a single request. `POST /api/configs` also creates a `.bak` for the affected file before writing.

## Files that cannot be read

`GET /api/configs` and `POST /api/backup/git/push` list files the agent found but could not read. The key is missing when there are none.

```json
{
  "files": [{ "name": "routes.yml", "content": "http: {}\n" }],
  "single": false,
  "unreadable": [
    {
      "name": "private.yml",
      "code": "file_unreadable",
      "error": "could not read private.yml: open /app/config/private.yml: permission denied",
      "params": { "file": "private.yml", "detail": "open /app/config/private.yml: permission denied" }
    }
  ]
}
```

| Case | Result |
|---|---|
| Missing permission, not a regular file, over 16 MB, link to a certificate store or another kind of file | Listed |
| Link out of the config folder that belongs to another user, see [Links in the config folder](agent.md#links-in-the-config-folder) | Listed with the code `link_owner` and `params` `file`, `link` and `uid` |
| Write to a listed file | Refused, the file is unchanged |
| Git backup | Keeps the last version |
| `CONFIG_PATH` is one file | `500` with `config_file_unreadable` instead |

## Traefik data envelope

`/api/traefik/routers`, `/api/traefik/services` and `/api/traefik/middlewares` do NOT proxy the Traefik API directly. They fetch every protocol, following the API's pagination, and return a structured envelope:

| Path | Answer |
|---|---|
| `/api/traefik/routers` | `{"http": [...], "tcp": [...], "udp": [...], "complete": true}` |
| `/api/traefik/services` | `{"http": [...], "tcp": [...], "udp": [...], "complete": true}` |
| `/api/traefik/middlewares` | `{"http": [...], "tcp": [...], "complete": true}` |

| Field | Meaning |
|---|---|
| `complete` | `false` when a TCP or UDP list could not be read, or a list was cut at 50 pages. A name missing from an incomplete answer can still exist. 1.x agents send it for routers only |
| `tcp_error`, `udp_error` | Routers only: why that list could not be read. The list is then empty or cut |

This matches the format TM expects for its own Traefik API calls, so agent data renders identically to local data.

If the agent cannot reach its Traefik API, or Traefik answers with a non-`200` status, these endpoints return `502` with `{"error": "traefik unavailable...", "ok": false}`.

## API keys

The agent supports multiple named API keys, stored in `<BACKUP_DIR>/api_keys.json`. Only a SHA-256 hash of each key is stored - the raw key is shown once at creation and cannot be recovered. The main key (`TMA_API_KEY`) always works regardless of the key store. To replace a lost one see [API keys](agent.md#api-keys). Create, list and delete additional keys via `/api/keys`, which is useful when several TM instances connect to the same agent. Through the TM proxy these endpoints need a browser session, not a TM API key.

| Key | List keys | Create and delete keys | Everything else |
|---|---|---|---|
| Main key (`TMA_API_KEY`) | Yes | Yes | Yes |
| Extra key | Yes | No, `403` with `main_key_required` | Yes |

If the key file cannot be read, only the main key works, `/api/keys` answers `503` and the file is left as it is. The reason is in the agent log and in `/api/events`.

## Proxying through TM

TM proxies agent calls server-side via `/api/agents/proxy/<agent-id>/<path>`. For example:

```
GET /api/agents/proxy/abc123/traefik/routers
```

Routes to:
```
GET https://agent-host:8090/api/traefik/routers
```

TM injects the `X-Api-Key` header automatically using the stored (encrypted) key, and passes the agent's JSON answer back to the caller with the `X-CS-Stale`, `X-CS-Alert-Limit` and `X-CS-Alert-Capped` headers.
