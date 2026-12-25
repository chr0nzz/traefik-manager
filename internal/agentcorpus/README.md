# agentcorpus

What the last v1 agent (`contract/agent-v1/`) answers and does, recorded, so the v2 agent (`internal/agentrole`) can be compared with it. Tests only: no program imports this package.

| | |
|---|---|
| Record again | `go run ./internal/agentcorpus/gen`, one area or case: `-run 'crowdsec/'` |
| Check (CI) | `go run ./internal/agentcorpus/gen -check`, under load: `-check -repeat 20 -j 64` |
| Compare the v2 agent | `go test ./internal/agentrole -run TestCorpusOfTheV1Agent`, one case: `-run 'TestCorpusOfTheV1Agent/crowdsec/search'` |
| Not as root | Root reads files without permission. The generator refuses, the test skips those cases |

## When an answer changes

| | |
|---|---|
| Recorded answers | `internal/agentcorpus/testdata/<area>.json` |
| A difference on purpose | Add it to `differences` (`internal/agentrole/corpus_differences_test.go`) with the reason and the exact new value of each part |
| Missing case | Add it to `cases_<area>.go`, record with `-run` |

| Rule of the test | |
|---|---|
| An area stays in `openAreas` | Only while one of its routes answers 501 |
| A listed part is equal to v1 again | Fails: take it out |
| A listed part has another value | Fails |
| A part that is not listed differs | Fails |
| The log of the v2 agent holds a key, password or token | Fails |

Parts: `start`, `<step>.status`, `<step>.body`, `<step>.header.<name>`, `<step>.sent`, `<step>.missed`, `file <path>`, `remote <branch>`, `clone`, `events`. `(nothing)` means the part is not there: for a file, it is as before.

Areas are named after the files in `internal/agentrole`. `server` holds sign-in, keys, limits and health.

## A case

A fresh folder, an agent process, fake services on 127.0.0.1, steps. Placeholders in variables, files, paths and bodies: `{D}` (the folder), `{traefik}`, `{lapi}`, `{docker}`, `{proxy}` (address with scheme), `{docker address}` (without), `{git}`, `{commit 1}`, `{commit 1 short}`, `{dynamic.yml.time 1.bak}` (a backup made by an earlier step).

| Recorded | |
|---|---|
| Answer | Status, headers without `Date` and `Content-Length`, body. JSON is compared by value, numbers digit by digit |
| `sent` | Every request the agent made: Traefik sorted (v1 asks in parallel), LAPI and Docker in order, git as a set of requests with credentials |
| `files` | Changed files with mode and content, `gone` for removed ones, links. Not the inside of `git-repo`, and not `.git-push.lock` and `.acme-store.lock`, which only v2 makes |
| `remote`, `clone` | New commits with author, message and files, and where the clone stands |
| `events` | Events at the end |

| Made stable | How |
|---|---|
| Order | Lists v1 takes from a map are sorted: decisions, certificates, warnings, shared changes |
| Background work | Waits for the restart request and its event, for the push, for the key file, or until the agent has no child process |
| Seconds in backup names | `fresh()` starts at a new second. `within()` runs the case again when the machine was too slow, not for the v2 agent, which waits for a free backup name |
| Values | Times, boot id, ids, keys, commits, ports, folders, version, temp names, process ids |
| Timeouts and lost connections | One text each: Go words them by where they hit |
| Rate limit | Off by a high number unless the case sets `TMA_RATE_LIMIT`, because waiting asks for events |
| Ports | The agent must own its port before the first request, else the case starts again |

## Limits

| | |
|---|---|
| No network | Services listen on 127.0.0.1. Names that need DNS appear only behind a fake HTTP proxy |
| No Docker | The agent is built with `docker.sock` in its working folder instead of the real socket, and a build that still holds the real address is not started. Containers have a name nobody uses |
| Not covered | Default folders and addresses (`/app/config`, `http://traefik:8080`): `TestConfigMatchesTheV1Agent`. A store changed by Traefik during a delete. The hourly full CrowdSec read. git over ssh |
| Error texts of git | From the git on the machine, made neutral where versions differ |
