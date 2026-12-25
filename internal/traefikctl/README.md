# traefikctl

Restarts Traefik and reads its Docker labels. Host only. The Docker addresses and the client of the agent are in `internal/dockerhost`.

| Part | |
|---|---|
| `Control.Restart` | `RESTART_METHOD` `proxy` or `socket`: Docker API. `poison-pill`: empties `SIGNAL_FILE_PATH`, a regular file, never through a link. Returns nil or the message to show |
| `Control.ProxyTooOpen` | One container list request in `proxy` mode with a TCP `DOCKER_HOST`, answer kept 300 s |
| `Control.ContainerFound` | Inspect for `/api/traefik/runtime` with `poison-pill` |
| `Control.ReadLabels` | `traefik-manager.*` labels, read once by the launcher and set in its environment |
| `Limits` | `RESTART_LIMIT` and `RESTART_TOTAL_LIMIT` in `.rate_limits.json`, the same keys as v1, so both count together. A failed restart is given back |

## Docker requests

| Request | When |
|---|---|
| `GET /version` | Before every call, like the Docker library v1 uses. Allow lists on a socket proxy keep working |
| `POST /v<api>/containers/<name>/restart?t=10` | Restart |
| `GET /v<api>/containers/<name>/json` | `poison-pill` runtime check |
| `GET /v<api>/containers/json` | Labels at start, "proxy too open" check |

| Rule | |
|---|---|
| Name | Escaped as one path segment; empty, `.` and `..` refused |
| Redirects | Never followed |
| `HTTP_PROXY` | Host: not used for the Docker API (v1 uses it unless `NO_PROXY` lists the host). |
| Time | 60 s per call, 70 s for the restart, 3 s for the probe, 15 s in total for labels at start (v1: 60 s per call) |
| Size | Answers capped, error text cut to 300 characters |
| Browser gone | The restart goes on: Traefik often carries the request that restarts it |

## DOCKER_HOST forms

See `internal/dockerhost`.
