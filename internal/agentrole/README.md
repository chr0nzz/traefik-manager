# agentrole

The agent (`cmd/tma`). Image: `Dockerfile.agent`. The v1 agent it replaced is in `contract/agent-v1/`.

| File | Content |
|---|---|
| `config.go` | `Load(environ)`, read once. `Lookup`, `Getenv` and `Environ` hand the agent's own values to shared packages |
| `app.go`, `run.go` | `App`, start, stop (8 s for requests and background tasks together) |
| `routes.go` | The only route table |
| `signin.go`, `limiter.go`, `keys.go` | Key, rate limit (before the key when the main key is short), body size, then the route |
| `events.go`, `storage.go`, `tasks.go`, `answers.go` | Events, start check, background work, answers |
| `configs.go`, `static.go`, `backups.go` | Config files, static config, backups |
| `traefik.go`, `logs.go` | Traefik API, access log |
| `restart.go`, `certs.go` | Restart, certificate stores |
| `crowdsec.go` | CrowdSec |
| `git.go` | Git backup |
| `rawroutes.go` | Raw route editor |

## Work on an area

| | |
|---|---|
| Handler | `func(w http.ResponseWriter, c *call)`. `c.Arg` is the decoded `{}` part of the path and can hold `/`, `..` or nothing: check it. `c.Body` is already limited |
| Answer | `reply(w, v)`, `writeJSON(w, status, v)`, `fail(w, status, "code", params, "English text")`, `detail(err)`, `readJSON(c, &v)` |
| New codes | `internal/agenterrors/messages.json` and `testdata/vectors-new.json` there, then `make i18n-extract`. `tests/test_agent_errors.py` reads the codes from `fail(w, ..., "code"` |
| Failure to report | `a.failed("git", ...)`: log and event. Kinds: `git`, `restart`, `backup`, `storage` |
| Work after the answer | `a.background(func(ctx context.Context) {...})`: the stop waits for it, `ctx` ends when the time is up |
| Config files | Hold `a.files` while reading and writing config or static files, never while an answer is sent: `a.withFiles` |
| Shared packages | Pass `a.cfg.Lookup`, `a.cfg.Getenv` or `a.cfg.Environ` (without the agent's secrets). Outbound calls: `reach.NewClient(a.cfg.Getenv)`, one per area. `reach.Default()` and `http.ProxyFromEnvironment` read the environment of the process: a test refuses both |
| Compare with v1 | `TestCorpusOfTheV1Agent` runs the recorded cases. Differences on purpose go into `corpus_differences_test.go`. See `internal/agentcorpus/README.md` |
| Tests | `start(t, "v1" or "v2", dir, env...)` runs both agents, `same` compares them |

Calls between areas.

| Call | From | Used by |
|---|---|---|
| `a.git.changed(action)` | `git.go`: starts an auto-push when it is on | `configs.go` after a saved config, raw save. Call it without holding `a.files` |
| `a.backups.before(was, name) error` | `backups.go`: backup of what was read, before a write. An error means: write nothing | `configs.go`, `git.go` |
| `restoreStore(w, c, path, data)` on `a.certs` | `certs.go`: the whole restore of a certificate store, with its answer | `backups.go` when a backup belongs to a store. Called without `a.files` |
| `a.restart.reserve(w, c) (settle, ok)` | `restart.go`: takes a restart slot. Not ok: already answered | Certificate store restore, `restart.go` |
| `a.restart.configured() bool`, `a.restart.afterCertChange(c) bool` | `restart.go` | `backups.go`, `certs.go` |
| `a.restart.started()` | `restart.go`: check of the socket proxy at the start | `Run` |

Helpers for every area. Hold `a.files` around them.

| Helper | |
|---|---|
| `a.configFiles()` | Paths of the config files, one or a folder |
| `a.open(path)` | Resolves the path once and checks it: kind of file, stores, own files, owner of the links. The `fileio.Place` it returns holds the folder open. Read, backup and write go through it, so a path that is exchanged later changes nothing |
| `a.readFile(path)`, `a.readContent(path)` | Regular files up to 16 MiB, through `a.open` |
| `a.replace(path, name, data, mode)` | Backup of the bytes that were read, check that the file did not change, write. Mode and owner stay, `mode` is for a new file |
| `a.withFiles(w, func(w))` | Runs the work with `a.files` held and sends the answer after it is free. Use it instead of the lock in a handler |
| `a.stores()`, `a.isStore(path)` | Certificate stores |

## Restart and certificates

| | |
|---|---|
| Docker | `internal/dockerhost`: every form of `DOCKER_HOST`, `DOCKER_TLS_VERIFY`, `DOCKER_CERT_PATH`. Same requests as v1: inspect, restart, one list request to see if the proxy is too open |
| `RESTART_METHOD=socket` | Always `/var/run/docker.sock`, `DOCKER_HOST` is ignored |
| `RESTART_METHOD` empty or unknown | No restart, certificate stores are not changed |
| Proxy variables | Used for Docker over TCP, as in v1: `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY`. An agent that reaches Docker only through a proxy keeps working. Never for a socket |
| Order | Inspect, answer, 400 ms, restart. An error of the restart is in `restart_error` and in the events |
| Agent stopped during a restart | Docker and Podman finish the restart without the agent. Run with a Traefik that needs 10 s on Docker 20.10 to 29.10 and Podman 4.9 to 6.2 |
| Limits | In memory, a sliding minute, per caller and in total. A restart that did not happen does not count |
| Certificate stores | `acmestore`: backup with mode 0600 first, compare, write in place, read back, put back when it failed. Lock file `.acme-store.lock` in `BACKUP_DIR` |
| Restore | Only a backup that is empty or a JSON object |

## Config files

| | |
|---|---|
| Links | Followed to `.yml` and `.yaml` files, or to a file with the same ending as the link, inside or outside the config folder. Never to a certificate store or the agent's own keys, backups and clone |
| Refused link | One log line and one `storage` event per file and reason, again only after it was usable in between |
| Owner of a link | A link that leads out of the folder is followed only when `root` or the user of the agent owns it. Every link of a chain counts, linked folders too. Else the file is in `unreadable` and writes answer 409, both with the code `link_owner`. The path of `CONFIG_PATH` itself is not checked, a `STATIC_CONFIG_PATH` that is a link is |
| Files that cannot be read | `files` stays as in v1. They are in `unreadable`: `name`, `code`, `error`, `params`. The key is missing when there are none. Every write to them is refused |
| Why not `content: null` in `files` | A 1.17 host reads it as an empty file and pushes that to its git backup |
| 1.17 host | Ignores `unreadable`, its git backup keeps the last version |
| v2 host | Its git backup keeps the last version. The Routes tab shows `unreadable` with the reasons |
| Folder | No lock files. The temp file of a write ends in `.tmp.<pid>.<n>`, which Traefik does not load, and is gone after the write |
| Bind-mounted file, writable file in a read-only folder | Written in place: blank lines at the end when the file grows, one write over the whole file, then cut. The file is complete after every step, so Traefik never loads an empty one. When that fails the old content is put back |

## Git backup

| | |
|---|---|
| Package | `internal/gitbackup`, clone in `BACKUP_DIR/git-repo`, identity `Traefik Manager Agent`. The clone of a v1 agent is continued, and v1 can go on with it |
| Settings | Only from `a.cfg`. Git gets `a.cfg.Environ()`: `GIT_SSH_COMMAND`, `GIT_SSH`, proxy variables and `NO_PROXY`, without the agent's secrets |
| Branch | As it is written. A name git refuses is an error |
| Pushed | `.yml`, `.yaml`, `.toml` (any case) of the config folder or the one file, and the static config. Never stores (by path and by name) or the agent's own files |
| Files that cannot be read | Keep their last version. In `unreadable` of the push answer, same form as in `/api/configs`, and in the log |
| Automatic push | After a config save and a raw save, not after a static save. One running and one waiting push. A failure is an event |
| Stop | A running push is waited for, 8 s together with the requests |
| Restore | Compare, back up every file that will change, then write. Equal files are not touched. Exact bytes |
| Not restored | Empty files, links, stores, own files, and files the agent does not have any more. An agent without a config file gets all of them. In `skipped` and `warning` |
| One config file | Only that file, from `dynamic/<name>` or `<name>`, also when it was deleted |
| `ssh://` | The image has no ssh client, in v1 neither: "ssh: not found". Works in both when the user adds one |

## Rules in detail

| Case | Rule |
|---|---|
| Key changes with an extra key | 403 `main_key_required`. Listing stays open |
| Unreadable key file | 503 `keys_unreadable` for `/api/keys`, event, file untouched, read again on the next request for `/api/keys` |
| Broken key file that cannot be moved aside | The same 503 |
| Key deleted, file cannot be written | 500 `key_delete_failed`, the key keeps working |
| New key that cannot be stored | Error, no key |
| Key file as a link | Link followed, owner kept |
| Wrong and missing keys | Counted on their own: `TMA_RATE_LIMIT`, at most 300 per minute and address, also with 0. They never use up the limit of a right key. With a main key under 20 characters the limits count before the key is checked and are shared, and there is one warning at the start. Extra keys always have 64 characters |
| Answer that nobody reads | 30 s for every 64 KiB, the files are free before the answer is sent |
| Half-sent header, idle connection | 30 s, 120 s |
| Body that does not arrive: no key or an address outside `/api/`, with a key, `OPTIONS *` | 30 s, 5 minutes, 60 s |
| `/health` | `GET` and `HEAD` |
| Paths with `//`, `.` or `..` segments | 404 |
| Paths outside `/api/` | 404 as JSON |
| Write probe at the start | Never through a link |
| Credentials in `TRAEFIK_API_URL` | Hidden |
| `SIGTERM` | Finishes requests, then exit code 0 |
| `TM_ROLE=host` | Exit code 1 with the reason |
| Traefik answer that is not JSON | 502 with the reason. For a TCP or UDP list: `complete` is `false` and the list is empty |
| Traefik answers 401 | 502 `traefik_unavailable` |
| Traefik answer over 32 MiB, all pages of a list together | 502, or `complete` is `false` for a TCP or UDP list |
| `services`, `middlewares` | The same lists, and `complete` says if all of them were read |
| More than 50 pages | The first 50 pages, `complete` is `false` |
| Entry points | All pages |
| Router name in the address | Escaped as on the host |
| Texts in `detail` and `error` when Traefik does not answer | Short texts of `reach` |
| Login in `TRAEFIK_API_URL` | Hidden |
| Access log is a folder or a pipe | `access_log_not_found` |
| Links to other file types, stores or the agent's own files | In `unreadable`, writes 409 `write_failed` |
| Config or static file as a link | Link followed, out of its folder only when `root` or the user of the agent owns every link on the way |
| Mode of a config, static config or backup | As the file had it |
| Two saves in one second | Two backups, the second save waits for a free name |
| File changed by someone else during the save | Backed up too. Still changing after 3 tries: 409 |
| "Create backup" when a file could not be saved | 500 `backup_failed` with the names, the other files are saved |
| Writable file in a read-only folder | Written in place |
| Save of a single mounted file | The file is never empty (above) |
| Saves and restores over 16 MiB (`TMA_MAX_BODY_MB` above 16) | 413 `write_failed` or `restore_failed` |
| Static config that is a list or plain text | 400 `invalid_yaml` |
| Raw editor | See `internal/routes/README.md`. English texts of v1 where v1 has the same code |
| Raw editor beside a broken file | Not looked at for a route that is in another file. A route that is nowhere: 409 with the broken file |
| `DOCKER_TLS_VERIFY`, `DOCKER_CERT_PATH` | TLS for `tcp://` and no scheme. Without TLS only when the server has none and never had, so agents that set them for nothing go on working (`internal/dockerhost/README.md`) |
| `https://` Docker address | System certificates, plus `ca.pem` and a client certificate when they are there |
| `DOCKER_HOST` with `ssh://`, another scheme or a query | An error that names the forms, also at the start |
| Redirect of the Docker API | Error |
| Docker that does not answer the check | 60 s. The restart goes on when the caller leaves |
| Container name | Escaped, `.` and `..` refused |
| `up` in the status | 200 with JSON |
| Signal file that is a link or a pipe | Error, nothing is written |
| Signal file that cannot be written after a certificate change | `restarted` is `false`, and an event |
| Order of keys in a store after a delete, `null` lists | As Traefik wrote them |
| Store that is a pipe, over 32 MiB or not UTF-8 | Refused with the reason |
| Restore of a list, a text or `null` into a store | 400 `backup_not_json` |
| Relative `ACME_JSON_PATH` | Shown as a full path |
| Range bans | Scope `Range`, old ones with scope `Ip` read as `Range` |
| Ban of something that is not an address or range | 400 `ban_value_invalid`, LAPI not asked |
| LAPI refuses a ban or a removal | 502: `crowdsec_refused` for 401 and 403, else `decision_add_failed` or `decision_delete_failed` with the LAPI status in the text |
| Unban | The answer of LAPI with `ok: true`, always status 200 |
| LAPI answer that is not JSON | 502 `crowdsec_unavailable`. Alerts already read are still served |
| LAPI answer lost or 5xx | The next read asks for everything |
| Texts when LAPI does not answer | Short texts of `reach` |
| `CROWDSEC_CA_CERT` cannot be used | 502 with the reason |
| LAPI answer over 64 MiB, error text over 2,000 characters | 502, text cut |
| Clone that belongs to another user, or that others can write to | Replaced by a new clone. An error that names the folder when that is not possible |
| Two git pushes at once | One after the other, 30 s per git command |
| First push to a repository with commits, git without an identity | Works |
| Config files that were deleted | Removed from the backup branch when this agent pushed them |
| Git restore of deleted files | Named, not written |
| Git restore: line break at the end, bytes that are not UTF-8 | Kept |
| Git restore of an empty file or a link | 404 `commit_no_configs` when nothing else is left |
| Link in the place of a config or static file | In `unreadable`, last version kept |
| One config file or static config with another ending | In `unreadable`, Traefik does not load such a file |
| Stored token in the git test | Path must match |
| Login in the git address | Hidden |
| Reset of the clone during a push | Waits |

Calls to Traefik never use the proxy variables, as in v1.

LAPI calls use the proxy variables, as in v1: only without a client certificate and without `CROWDSEC_CA_CERT`.
