# staticapi

Static config routes served in Go.

| Endpoint | Route | Status |
|---|---|---|
| `api_static_available` | `GET /api/static/available` | Go |
| `api_static_status` | `GET /api/static/status` | Go |
| `api_static_restart` | `POST /api/static/restart` | Go |
| `api_traefik_runtime` | `GET /api/traefik/runtime` | Go |
| `api_static_config_get` | `GET /api/static/config`, with `server` too | Go |
| `api_static_config_save` | `POST /api/static/config` | Go |
| `api_static_section_update` | `POST /api/static/section` (`internal/staticedit`) | Go |
| `api_plugins_install` | `POST /api/plugins/install`, with `server` too (`staticedit.Install`, `routes.InstallMiddlewares`) | Go |
| `api_static_trusted_ips_preview` | `POST /api/static/trusted-ips/preview` (`internal/staticedit`) | Go |

## Save

| Step | |
|---|---|
| `server` or `agent_id` in the URL or the body | 400 before anything else |
| Lock | `config:local`, shared with v1. No change of hands for 3 s: 503 |
| File changed since the read | 409, nothing written |
| Checks | Path, content, YAML, plugins still used by middlewares (409), HTTP/3 port warnings |
| Write | Backup, then temporary file and rename with mode and owner kept. In place only on bind mounts, in folders TM cannot write to, or when the owner cannot be kept |
| Renamed plugin | Renamed in the middlewares of the dynamic files, with a backup of each. When that fails the static config is put back. A middleware that uses both names: 409 |
| After | Notification, git push (`backupsapi.AutoPush`). TM waits for a running push when it stops |

| Limit | |
|---|---|
| Request body | 1 MiB, read after the sign-in checks. Larger ones: 413 |
| Static file | 4 MiB |
| Memory | 96 MiB of parsed values per request, 2 requests at a time, 3 s wait, then 503 "Try again" |

## Plugin install

| Rule | |
|---|---|
| Both or nothing | Both files are planned under one lock. The static file is written first; when the middleware file then fails, the old static text is written back and the answer is an error |
| Taken names | 409, unless the middleware in the file is the same as the one in the snippet |
| File | `middleware_file` through the same path check as `/save`; without one `plugin-middlewares.yml`. No `CONFIG_DIR`: 400 |
| Agents | `GET /api/static` again before the write, 409 when it changed |
| Git | Pushed after the save |

| Checks | |
|---|---|
| Before the first write | Agent, middleware snippet, target file, taken names |
| Taken names in a dynamic file Go cannot edit | Searched in the parsed YAML, with aliases and merge keys (`internal/routes/taken.go`) |
| Agent | `server` and `agent_id` from the body or the URL |

## Odd requests

| Case | Answer |
|---|---|
| An agent that cannot be reached, or answers something that is not the expected JSON | 502 `agent_unreachable` |
| Odd `/api/overview` answers | `up` is true: Traefik answered |

## Rules in detail

| Case | Rule |
|---|---|
| Reading a file nobody can read | 409 with file, line and reason |
| Save with `server` | 400 |
| Save of text or a list | 400 |
| Save over one of TM's own files through a link | 403 |
| Full disk during a save | The old file is kept (not on bind mounts) |
| Log line of a failed restart or signal file | Go error text, same prefix as v1 |
| Signal file that is a FIFO without a reader | Fails at once |

## Tests

| File | |
|---|---|
| `testdata/views.json.gz` from `testdata/gen.py` | Answers of the real v1 views with a scripted Docker API: status, body, headers, logs, `Retry-After`, files, `.rate_limits.json`, notifications and every Docker and Traefik request. Nothing opens a Docker socket |
| `testdata/config.json.gz` from `testdata/genconfig.py` | Read, save, section and preview through the real v1 views: answers, logs, notifications, agent requests and every file with its mode |
| `testdata/views-install.json.gz` from `testdata/geninstall.py` | Installs through the real v1 view on 44 static files, 8 dynamic files and agents. `-differs.txt` lists the ones with another answer |
| `install_test.go` | Both files or nothing, take back after a failed write, refused files and names, agents, git push |
| `direct_test.go` | Agent saves, git push, failed backup, own files, lock, simultaneous saves, secrets in logs, limits, hostile YAML |
| `internal/traefikctl` | Fake Docker API over TCP and a Unix socket: answers, slow, redirects, names, sizes, labels, limits |
| `internal/launcher` `labels_test.go` | Labels reach every route that uses them |
