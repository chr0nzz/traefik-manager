# monitor

Background checks, their state file and the scheduler. `internal/monitorapi` serves `GET /api/storage/status` and `GET /api/health`.

Go runs the checks. `internal/launcher/checks.go` builds them from the stores of the routes and starts them once the program answers.

| Owner of `monitor.json` | Rule |
|---|---|
| Lock | `Owner` takes `flock` on `CONFIG_DIR/.monitor.lock`, the file v1 uses, and keeps it until the last cycle is over |
| Held by another process | Tried again every 15 s, nothing is checked or written, one log line |
| Cannot be made, or no `flock` on the file system | No checks, one log line, tried again |
| Nobody can read `manager.yml`, at the start or later | Go keeps the lock and skips cycles until the file is repaired |
| Stop | The running cycle ends or is dropped before its write, notifications are sent (both within `GUNICORN_GRACEFUL_TIMEOUT`), then the lock is freed |
| Rollback to v1 | Same file, same `due` times. v1 ignores `also` and `host\|local`, and keeps sections it does not know |
| Crash | State is saved before its notifications are raised |

| Part | |
|---|---|
| `Storage` | v1's `storage_targets` and `_probe_writable`: a probe file per folder, created without following links and removed again |
| `File` | Reads and writes `monitor.json` with the bytes of v1's `json.dump`. Unknown sections stay |
| `State`, `Section` | Sections by name, `MigrateHostKeys`, `Prune` |
| `Monitor` | `RunOnce`. Checks are due by the stored `due` times |
| `Owner` | The lock and the loop (15 s) |
| `Checks` | The checks themselves. `List` gives them to the `Monitor`, `Ready` reads the settings for one cycle |

| Check | Every | File |
|---|---|---|
| `agents`, `agent_events` | 2 min | `health.go` |
| `certs` | 1 day | `certs.go`. `acme.json` files, `certFile` entries of the config files, agents |
| `crowdsec_agents`, `crowdsec` | 5 min | `crowdsec.go` |
| `traefik` | 60 s | `checks.go`. Also turns provider tabs on (`internal/providers`) |
| `geoip` | 1 day | `upkeep.go`. Shares a running download with a manual update (`geoip.Updater.Refresh`) |
| `storage` | 5 min | `upkeep.go` |
| `updates` | 1 day | `updates.go`. Shares the release cache of the dashboard |
| `notify-flush` | 60 s | `checks.go`, `notify.Store.FlushQueue` |
| `routes` | 60 s to look, 1 to 30 min per setting | `routes.go`, lists from `routelist.go` (`internal/routes` builders), probe from `internal/reach` |

| State file | Rule |
|---|---|
| Missing or empty | Empty state |
| Broken, not a map, nested over 200 levels or over 16 MiB | Kept as `monitor.json.corrupt-<time>-<pid>`, empty state |
| `NaN`, `Infinity` | The key is missing, `null` in a list |
| Lone surrogate | U+FFFD |
| No read permission, or not a regular file | State in memory, never written over, one log line |
| Cannot be saved | The memory wins until a save works, one log line |

| Cycle | Rule |
|---|---|
| Limits | One at a time; 5 minutes per check, or `Limit`. A check that does not return 15 seconds after that is left out until it does |
| Stop | Finished checks are saved and raised. The check that was running is not, and runs again at the next start |
| A check fails | Logged, the others go on |
| A check panics or hangs | The same, and nothing it changed in the state is kept |
| Clock that was wrong | A `due` time more than a day in the future counts as due |
| Settings cannot be read (`Ready`) | The cycle is skipped, one log line |

| Agents | Rule |
|---|---|
| Requests | 6 agents at once, `/health` 5 s, others 15 s to answer and 20 s in total. After 45 s of waiting an agent is left out for the rest of the cycle |
| Not checked (left out, limit reached, stop, `agents.yml` cannot be read) | State stays as it is, no notification |
| Answer | Size cap per path, 300,000 values, 200 levels. Unreadable counts as v1: no answer |
| Key | Sent to the address of the agent, redirects are not followed |
| Text | Control and direction characters removed, length cap |

| Routes check | Rule |
|---|---|
| At once | 6 probes, servers of a pool included. Addresses are checked before the probe and again when connecting |
| Time | Each server gets its share of the 5 minutes. Routes that were not reached keep their state and come first next time |
| Limits | 2,000 routes per agent, 50 servers per pool, 2,000 characters per address |
| Config file Go cannot read (merge keys, template in a key, broken) | Its routes come from the `@file` routers of Traefik, one log line. With several config files the router name is looked up in the text of the skipped files |
| Router list of Traefik not complete | Routes that are missing keep their state |

| Case | Rule |
|---|---|
| Traefik restarts while a route is down | State kept |
| Name of a route that is down stops resolving | State kept |
| Pools | 6 servers at once in total |
| `providers` in the overview of one agent is a number | No tabs for that agent |
| `agents.yml` cannot be read | State kept |
| Agents | 6 at once |
| Two certificates with one name and different end dates | Told once each. The state entry has an extra `also` list, which v1 ignores |
| Certificate source that cannot be read for a day | State kept |
| More than 50 certificates of one server to tell | 50 per day, the rest the next day |
| CrowdSec alerts on the Host | Told once: highest id in `crowdsec` under `host\|local`, which v1 ignores |
| CrowdSec database of an agent was reset | A lower highest id resets the mark, alerts since the last run are told |
| Odd entries in the events of an agent | Skipped |
| Same log line each cycle (redirect, wrong address) | Once until it changes |

Tests: `owner_test.go` (100 rounds with real v1 processes in both orders, kills, 48 cycles in 6 orders of owners with the same notifications as v1 alone), `tests/test_monitor_switch.py` (real launcher), `testdata/genchecks.py` (3,920 cycles of v1 with scripted answers: state after and notifications), `routelist_test.go` (815 route lists recorded from v1 for `internal/routesapi` and `internal/agentsapi`), `robust_test.go`, `robust2_test.go`, `robust3_test.go`, `testdata/gen.py` (410 state files, 5 of them from the upgrade fixtures, and 26 cycles from v1), `state_test.go`; `internal/monitorapi/testdata/gen.py` (92 answers of v1 with the files after the request).
