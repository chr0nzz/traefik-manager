# crowdsec

CrowdSec LAPI client and the shared caches, like v1 `core/crowdsec.py`. `internal/crowdsecapi` has the routes.

| Go | v1 |
|---|---|
| `FromSettings` | `_cs_lapi_url`, `_cs_api_key`, ..., `cs_timeout`, `cs_alert_limit`: `manager.yml` first, then the environment |
| `Query.strict` | `_cs_request_strict`: bouncer key and client certificate |
| `Query.login`, `machine` | `_cs_jwt`, `_cs_machine_request`: one new login after a 401 |
| `Query.Decisions` | `cs_decisions_stream` and the paged walk of `_cs_active_decisions` |
| `Query.Alerts` | `cs_alerts` |
| `Query.LocalAlerts`, `Summarise`, `WindowLabel` | `poll_local_alerts`, `summarise_alerts`, `_cs_window_label`. No route uses them yet: they are for the monitoring checks |
| `Files` | `crowdsec-decisions.json` and `crowdsec-alerts.json`, same fields and `.lock` files, so v1 and Go read each other's caches |

| `Memory` | The same cache in memory, for the agent |
| `Client.Agent`, `Query.Ask` | The agent's rules, see below |

## The agent

`Client.Agent` is set only by `internal/agentrole`. Without it nothing changes for the host.

| Point | Host | Agent |
|---|---|---|
| Errors | Translated text | `Unavailable.Detail`: `LAPI <status>: <answer>` or the short text of `reach` |
| Decisions already read, LAPI refuses (4xx) | Served | Error, like the v1 agent |
| Missing key | Refused before asking | LAPI decides |
| Refused machine login | `false`, reason in the log | Error with the status |
| Time of the last read | Written when something changed, or every 5 minutes | Always |

## Rules

| Rule | |
|---|---|
| Token | Kept with the address, machine id, password, certificate, key and CA it was made for. Any other combination logs in again |
| Changed address or credential | Drops the token and both cache files |
| Address | Not checked, like the Traefik API: a private or loopback LAPI is normal. Redirects are never followed |
| Limits | Body 64 MiB (the paged walk 64 MiB in total and 200 pages), nesting 200, connect 1 to 30 s, read 1 to 25 s between bytes (agent: up to 120 s) |
| Caller that leaves | The LAPI answer is still read and stored: LAPI sends each change once |
| Busy cache file | The last known data is served, nobody waits. Without data the request waits |
| Cache write fails | Kept in memory, full sync next time |
| LAPI answer that cannot be used after it was sent (cut, not JSON, 5xx) | Full sync next time |
| User name and password in the LAPI address | Masked in log lines |
| Cache files | Mode 0600 |

## Differences from v1

| Case | v1 | Go |
|---|---|---|
| Rows that are not objects, ids that are not numbers | 500 | Rows skipped, such ids sort last |
| LAPI without `/v1/decisions/stream` | Remembered until a reset | Remembered for that address and those credentials |
| Text of connection errors | `requests` exception text | Reason text of `internal/reach` (translated) |
| LAPI error text | Whole body | First 2,000 characters |
| Range bans | Scope `Ip` | `BanTarget`: scope `Range`. Rows with a range and scope `Ip` read as `Range` (host and agent) |

## Real CrowdSec

Checked with CrowdSec v1.8.3, host and agent through their HTTP routes.

| Case | Result |
|---|---|
| Range ban with scope `Ip` or `Range` | Stored as sent. `/v1/decisions?ip=` finds every address in it, removing works |
| The same in the stream | Missing for a bouncer that asks for `scopes=range` only |
| Traefik plugin `crowdsec-bouncer-traefik-plugin` v1.8.5 | `live`: ranges block with scope `Ip` and `Range`. `stream`: ranges block with neither |
| Value that is no address | 201 with an empty list, nothing stored |
| Unknown decision id | 500 |
| Bouncer key on `/v1/alerts` | 401 |
| Restart of LAPI | Stream goes on, the token stays valid |
| Client certificate | Works for reads and writes when its OU is allowed for bouncers and agents |

## Odd answers of LAPI

| Case | Answer |
|---|---|
| `NaN`, half a character, nesting over 200, cut JSON, another type | `Unavailable`: rows kept from before are shown, else 502. The next read is a full sync |

## Tests

| File | |
|---|---|
| `testdata/vectors.json.gz` from `testdata/gen.py` | v1 answers for settings, durations, times, local alerts, summary texts |
| `client_test.go` | Real HTTP: token and cache per address and credential, one new login, no redirects, no secrets in logs, lost answers, failed writes, busy cache, hostile and large answers |
| `scope_test.go` | Scope of what is sent, old range bans read as ranges |
| `memory_test.go` | Copies and locks of `Memory`. The agent rules are tested in `internal/agentrole` |
| `share_test.go` with `testdata/share_v1.py` | v1 and Go on the same cache files at the same time, no change lost |
