# agentsapi

Agent routes served in Go by the gate. Tested against the real agent (`TestAgainstTheRealAgent`).

| Endpoint | Route | Status |
|---|---|---|
| `api_agents_list`, `api_agents_create`, `api_agents_update`, `api_agents_delete`, `api_agents_rotate_key` | `/api/agents`, `/api/agents/<id>`, `/rotate-key` | Go (`internal/agentstore`) |
| `api_agents_health` | `GET /api/agents/<id>/health` | Go |
| `api_agent_routes` | `GET /api/agents/<id>/routes` | Go (`routes.BuildAgentList`) |
| `api_agent_cert_resolvers` | `GET /api/agents/<id>/cert-resolvers` | Go |
| `api_agents_proxy` | `/api/agents/proxy/<id>/<path>` | Go (`internal/agentproxy`) |

## Proxy

| Rule | |
|---|---|
| Order | Unknown agent, path check, agent keys (API key callers refused, a new key needs a confirmation), restart limit, request |
| Request body | JSON is sent again without `confirm_password` and `confirm_otp`; other text as it is; forms are not sent. Up to 16 MiB, read past 64 KiB only for a signed-in caller |
| Answer | JSON only, up to 32 MiB for `GET` and 4 MiB for writes. Anything else, and a status outside 200 to 599: `the agent answered HTTP <status>`. Only `restarted` is read from the answer of a write; error codes are translated up to 96 MiB of parsed values, larger answers pass unchanged. Headers: `X-CS-Stale`, `X-CS-Alert-Limit`, `X-CS-Alert-Capped` |
| Edit lock | Writes that change config files take `config:agent:<id>`, the lock of the host's own edits |
| Caller gone | A write runs to its end |
| Git | `AutoPush` after the lock is free, for the same paths as v1 |
| Static config | `staticedit.Warnings` (HTTP/3 port clashes) are added to the answer of the agent, as `warnings` |
| Agent key | Sent to the stored URL only, no redirects. Not sent to `/health` |

## Where a rule is kept

| Rule | Where | Test |
|---|---|---|
| Unreadable files and stored secrets stay | `internal/agentstore` | `TestUnreadableFilesAreNeverWrittenOver`, `TestAWrongKeyLosesNoSecret` |
| JSON only, fixed list of headers | `internal/agentsapi` | `TestProxyMatchesV1` (`answer-*`) |
| Proxied writes take the edit lock | `internal/agentsapi` | `TestProxiedWritesTakeTheEditLock` |
| Two writes to one agent | `internal/agentcfg` | `TestSecondAgentWriteFailingNamesBothFiles` (`internal/routesapi`) |

## Odd requests

| Request or answer | Answer |
|---|---|
| Proxy paths with `//`, `HEAD`, a query that is not ASCII | Sent like v1 |
| A proxy path with a line break or an empty one | 404 |
| A body over 16 MiB | 413 |
| Static config `staticedit.Check` cannot read | 400 before the agent is asked |
| An agent that is down, answers something else or uses an address outside `reach.ParseStrict` | 502 `agent_unreachable` with the reason. Never an empty list |
| `routes` with files that do not parse | Named in `configErrors`, the other files are shown |

`CertUsage` (`certusage.go`) reads one agent for `GET /api/certs/usage?server=`.

## Differences from v1

| Case | v1 | Go |
|---|---|---|
| Files the agent cannot read (`unreadable` of a 2.0 agent) | Not shown | In `configErrors` with the reason, at most 200, 500 characters each. In a proxied answer their texts are translated |
| Text the agent sends as `text/plain` with `NaN` in it | Shown | Refused as not JSON |
| Size of agent answers | - | 32 MiB, writes 4 MiB, `routes` and `cert-resolvers` 8 MiB (`cert-resolvers` also 96 MiB of parsed values), `health` 64 KiB |
| JSON of an agent nested deeper than 500 levels (`flaskjson.MaxDepth`) | Python's own limit, about 1,000 | Not valid JSON. A request body that deep: 400 |
| Lists while an agent hangs | - | The agent is asked first, a list slot is taken only to parse the answer |
| Whole request | 15 s per read | 15 s to connect and for the first byte, 30 s in total |

## Tests

| File | |
|---|---|
| `testdata/views.json.gz` from `testdata/gen.py` | 1,540 real v1 answers with every request and `agents.yml`, `manager.yml` and the clones after it. Go answers 1,505, all equal |
| `testdata/proxy.json.gz` from `testdata/genproxy.py` | 1,140 proxied requests: callers, 20 bodies and 38 answers x 5 methods, paths, keys, restart limits, pushes, 19 static configs. Go answers 1,112, all equal |
| `direct_test.go` | Locks, limits, key handling, sizes, parallel changes, the real agent |
