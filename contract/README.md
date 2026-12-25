# HTTP contract suite

Runs the same requests against v1 (Python) and v2 (Go) and diffs the answers. Python's answers are recorded in `recorded/` and are the reference.

## Commands

Run from `contract/`.

| Command | What |
|---|---|
| `go run . record` | Run every case against the target and write `recorded/<file>.json` |
| `go run . check` | Run every case, diff against `recorded/`, check `openapi.yaml`, check route coverage |
| `go run . coverage` | List Flask routes without a case (no target needed) |
| `go run . serve -listen <address> -ca <file>` | Only the stub, for `scripts/browser` |
| `python tools/routes.py` | Regenerate `routes.txt` from the packed v1 (venv Python) |
| `python tools/policy.py` | Write the policy of the packed v1 to `internal/policy/policy.txt`, to compare (venv Python) |

| Flag | Default | |
|---|---|---|
| `-start` | `targets/python.sh` | Command that starts the target on `$TM_PORT` |
| `-only` | | Only case files whose name starts with this (`4`, `41-static`) |
| `-spec` | `fail` | `openapi.yaml` findings: `fail`, `warn`, `off` |
| `-keep` | `false` | Keep temp folders (config, `target.log`) |
| `-venv` | `~/.venvs/traefik-manager/bin` | Put first on `PATH` for the target |
| `-recorded` | `recorded` | Folder of the recorded answers |
| `-agent`, `-agent-key` | | A running agent answers for `{{STUB}}/_/agent` instead of the fixture. Expected statuses are not checked. Needs `-recorded` |

| Target | |
|---|---|
| `targets/python.sh` | v1.17.1, unpacked from `host-v1/` |
| `targets/go.sh` | The Go program, built by `targets/compile.sh`. `TM_GO_BIN`: a finished binary of `targets/compile.sh` |

`tools/agents_case.sh` runs `50-agents` through the Go host with the frozen v1 agent and with the v2 agent and shows what differs. Expected: 4 cases (a new key, two shorter texts when Traefik is down, 404 instead of a redirect for a path with `//`).

With `targets/go.sh`, `check` also asks for the Content-Security-Policy on every answer a browser shows as a page, and for none on the others.

`check` fails on any diff, any `openapi.yaml` finding (with `-spec fail`) and, when `-only` is not set, any route in `routes.txt` without a case.

## How a run works

| Step | |
|---|---|
| Stub | One local server: Traefik API from `fixture/traefik-api/`, other services from `fixture/services/<name>/` at `{{STUB}}/_/<name>/`, and an HTTP and HTTPS proxy for every outbound call. Hosts with a folder in `fixture/external/<host>/` get those files, everything else gets `502`. Nothing reaches the internet |
| Translations | The Python target compiles `locale/` into a temp folder, as the image does. Go reads the `.po` files |
| OIDC | The stub is an OIDC provider at `https://10.200.0.50` (HS256 id_tokens, client secret `contract-oidc-client-secret-0123456789`). The token endpoint puts the `code` it gets into the id_token `nonce`, so a callback case sends the captured nonce as `code`. `<kind>.<nonce>` gives a token of another kind (`idTokens` in `oidc.go`: another key, issuer, audience, old, unsigned, ...) or another answer (`used`, `redirect`, `no-token`) |
| Background monitor | The Python target (`targets/python_app.py`) runs one monitor cycle before it serves, then none, so its startup effects (provider tabs, first notifications) are recorded and nothing arrives at a random time later. The Go target does the same: `targets/compile.sh` sets it with `-ldflags -X`, no variable of the environment can |
| Per case file | Fresh temp folder from `fixture/config/` and `fixture/logs/`, `settings:` merged into `manager.yml`, target started, session logged in |
| Per case | Request sent, answer normalized, recorded or diffed |

Fixture files are served as `<path>.json`, `<path>.txt` or `<path>` (content type from the extension). For non-GET requests `<path>.<METHOD>.json` wins.

Test credentials: password `contract-pass-1`, API key `tm_contract_key_0123456789abcdef`. Test-only values, used nowhere else.

## Case files

`cases/NN-area.yaml`. Cases run in order and share state inside one file.

| File key | |
|---|---|
| `settings` | Keys merged into `manager.yml` before start (`null` deletes a key) |
| `env` | Extra environment for the target |
| `v2_only` | A reason: the recorded answers of the whole file are those of v2. With `targets/python.sh` they are neither compared nor recorded |
| `login` | `false` skips the runner's sign-in (for files where sign-in cannot work, such as 2FA on) |
| `setup` | Cases run first, not recorded, must not return 4xx or 5xx |
| `cases` | The recorded cases |

| Case key | |
|---|---|
| `name` | Unique in the file |
| `method`, `path` | Request. Query strings allowed |
| `as` | `session` (default), `apikey`, `badkey`, `anon`, `guest` (keeps cookies, never signed in by the runner) |
| `json`, `form`, `raw` | Body, at most one |
| `headers` | Extra headers |
| `csrf` | `false` sends a session write without the CSRF token |
| `status` | Expected status, checked on record too |
| `body` | `json`, `text` or `skip`. Default: from the content type, HTML is `skip` |
| `ignore` | JSON paths replaced before compare: `$.a.b`, `$.items[*].id`, `..key`. Quote paths that start with `$[` |
| `unordered` | JSON paths of lists compared without order (`"$"`, `$.names`) |
| `files` | Files read after the case and compared, relative to the temp folder (`config/dynamic.yml`) |
| `route` | Flask rule this case covers, when the path alone is ambiguous |
| `differs` | `{status, why}`: Go answers with another error status on purpose. `check` also accepts this status. The recorded answer stays v1's. `{line_end: true, why}`: a file in `files` may end with one more line break. `{files: {<name>: <text>}, why}`: exactly this text is accepted too |
| `v2` | `{why, headers: {<name>: <value>}, json: {<field>: <value>}}`: what only Go answers. Checked with `targets/go.sh`, ignored for Python. `""` means the header must be missing. A field of `json` replaces the recorded one |
| `v2_only` | A reason: v2 answers in its own way on purpose. The recorded answer is that of v2. With `targets/python.sh`, `check` fails when v1 answers the same, `record` keeps the answer |
| `capture` | `NAME: <source>`. Sources: `$.path[0].to.value` (JSON answer), `csrf` (CSRF token in an HTML answer), `location:<param>` (query parameter of the `Location` header). Later cases use `{{NAME}}`; in every later answer and file the value is replaced by `{{NAME}}` |

Placeholders in paths, bodies and `env`: `{{CONFIG}}`, `{{LOGS}}`, `{{STUB}}`, `{{CSRF}}` (session CSRF token, for tokens sent in a `raw` body), captured names, `{{TOTP:<base32 secret>}}` (current 2FA code). In answers the temp folder becomes `{{TMP}}`, the stub `{{STUB}}`, the target `{{TARGET}}`, the CSRF token `{{CSRF}}`.

## Rules for cases

| Rule | |
|---|---|
| Callers | Each route: allowed callers, and at least one refused caller (anon, bad key, missing CSRF, API key on session-only routes) |
| Writes | Add `files:` for every file the route writes |
| Volatile values | `ignore` only values that change between runs (times, random ids). Never ignore to hide a difference. The version of the program is ignored, `internal/dashboardapi` tests it |
| Secrets | No real secrets. Responses must never contain the test password or API key |

`manager.yml`, `notifications.yml`, `dashboard.yml`, `templates.yml` and `agents.yml` in `files` are compared by value: v1 writes YAML. Go has to write JSON.

## The packed v1 host

`host-v1/` holds the code of v1.17.1 in one file, for `targets/python.sh` and every recording in `internal/*/testdata`. [host-v1/README.md](host-v1/README.md), and [recorder/README.md](recorder/README.md) for the image that records.

## The frozen v1 agent

`agent-v1/` is the source of the last v1 agent, its own module, for tests only. `python tools/agent_v1.py --check` shows which commit it is, `--refresh <commit>` takes another one. Its recorded answers are in `internal/agentcorpus`.
