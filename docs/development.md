# Development

How the project is laid out, how to run it locally, and what is expected of a pull request.

For bug reports and feature requests see [CONTRIBUTING.md](https://github.com/chr0nzz/traefik-manager/blob/dev/CONTRIBUTING.md).

## Branches

| Branch | What | Pull requests |
|---|---|---|
| `dev` | Version 2: features, fixes, docs | **Yes, the usual target** |
| `v1-dev` | Version 1: security, data loss and real bug fixes only | For a fix that version 1 needs too, or alone |
| `main` | Releases. Version 1 until 2.0.0 is out, then version 2 | Never |

A bug that is in both versions is fixed in `dev` first, then in `v1-dev`, as two pull requests for one issue. New features and new texts only go to version 2.

| Published | From |
|---|---|
| `:beta` and `:2.0.0-beta.N`, a pre-release with the program files | A tag `v2.0.0-beta.N` on `dev`. A merge into `dev` publishes nothing |
| `:v1-beta` | Every push to `v1-dev` |
| `:latest`, `:1`, `:1.17`, `:1.17.N`, a release | A tag `v1.17.N` |

## Project layout

```
cmd/traefik-manager/    The program of the Traefik Manager image
cmd/tma/                TMA, the agent for remote servers
internal/               Go packages, shared by both
internal/pages/         The pages, html/template
    templates/index.html    SPA shell and side nav, plus the theme/pref bootstrap and the agent-switcher JS
    templates/sections/     Top bar, stats bar
    templates/tabs/         One file per tab
    templates/modals/       Route, middleware, settings and other modals
internal/version/       The version, one place for the program, the agent and the catalogues
locale/                 Translations, read by the program as they are
static/
    css/app.css         Custom styles for the app shell (login.html and index.html each carry their own inline <style> block)
    css/tailwind.css    Generated from tailwind.input.css and tailwind.base.css at image build - never edit it
    js/                 Application JS, one file per area
    vendor/             Third-party JS/CSS, bundled at image build
    sw.js               Service worker; openapi.yaml sits alongside it
third_party/goyaml/     Copy of the YAML library with a few changes, listed in PATCHES.md
contract/               HTTP contract suite, upgrade fixtures, the last v1 agent (agent-v1/) and v1 itself in one packed file (host-v1/), for tests only
tests/                  pytest suite: page code, docs, styles, workflows, image files, upgrade fixtures
scripts/                Image and translation checks, frontend test drivers
docs/                   This VitePress site
```

### `internal/`

Most packages have a `README.md` with their rules and the differences from v1.

| Package | Owns |
|---|---|
| `launcher` | The start, the address it listens on, the stop, which handler answers which address |
| `command` | `reset-password`, `hash-password`, `healthcheck`, and the old names `flask`, `gunicorn` and `python3` in the image |
| `startup` | What happens once at the start: first password, plain secrets, file modes, warnings |
| `gate`, `policy` | Who may call an address: session, API key, CSRF, rate limits, security headers |
| `auth`, `ratelimit`, `confirm` | Password hashes, secrets at rest, session cookie, counters, confirmations |
| `signin`, `setup`, `oidc`, `authapi` | Sign-in, the setup wizard, OIDC, account settings |
| `settings`, `ownfile`, `agentstore` | `manager.json` and the other files of Traefik Manager |
| `yamlrt`, `dynconfig`, `staticedit` | Traefik's YAML and TOML files, comments and Go templates stay |
| `configpaths`, `fileio` | Which files are config files, locks, safe writes |
| `routes`, `routesapi` | Routes, services, middlewares, TLS options, on the host and on agents |
| `reach` | Every outbound request: address checks, redirects, time limits, error texts |
| `traefikapi`, `traefikctl`, `dockerhost` | Traefik API and restarts |
| `agentsapi`, `agentproxy`, `agentrole` | Agents seen from the host, and the agent itself |
| `monitor`, `notify` | Background checks and notifications |
| `gitbackup`, `backupsapi` | Git and local backups |
| `pages`, `i18n`, `assets` | Pages, translations, files below `/static/` |

### `static/js/`

Classic scripts, loaded in order, no bundler and no ES modules. Over 200 functions are called from inline `onclick=` handlers in the templates, so **every top-level function must stay a global**. `init.js` holds the code that runs at load time; everything else is function declarations and self-contained state. It is loaded near the end, though not strictly last - check `internal/pages/templates/index.html` for the real order before assuming.

::: warning Tailwind purges what it cannot see
`static/css/tailwind.input.css` scans `internal/pages/templates/**/*.html` and `static/js/**/*.js`. Utility classes used only in JS-generated markup are purged if the file is not covered by an `@source`. Moving class-bearing markup to a new location means adding one - `tests/test_assets.py` fails if you forget.
:::

| Tailwind CSS 4 | |
|---|---|
| Theme, fonts, colours | `@theme` in `static/css/tailwind.input.css`, there is no `tailwind.config.js` |
| No cascade layers | The parts of Tailwind are imported without `layer()`. In a layer every rule of `app.css` would win over a utility class |
| `static/css/tailwind.base.css` | Defaults of Tailwind 3 the pages are built on: border and placeholder colour, pointer on buttons, `space-y-*`. A new `space-y-*` size needs a rule here |

## Running locally

```bash
./scripts/setup-assets.sh --no-program
mkdir -p config backups && touch config/dynamic.yml
TM_APP_DIR=$PWD SETTINGS_PATH=$PWD/config/manager.json CONFIG_PATH=$PWD/config/dynamic.yml BACKUP_DIR=$PWD/backups \
  COOKIE_SECURE=false TRAEFIK_API_URL=http://your-traefik:8080 go run ./cmd/traefik-manager
```

`static/vendor/` and `static/css/tailwind.css` are git-ignored and built at image build, so run `setup-assets.sh` once or the UI comes up unstyled. Re-run it after adding utility classes in a file Tailwind had not seen. The page templates are part of the program: start it again after a change.

`--no-program` leaves the program to you and builds the stylesheet with Tailwind, on amd64 and arm64 only, on Alpine after `apk add libstdc++`. Without it the script downloads the program and the stylesheet of the version in `internal/version/version.go`, which do not exist before that release. To run your own build in a native install: `go build -trimpath -o traefik-manager ./cmd/traefik-manager`, then `./scripts/setup-assets.sh --no-program`.

`app.py`, `gunicorn.conf.py` and the empty `requirements.txt` in the root only hand the start command and update steps of v1 native installs over to the program.

| Variable for development | Default | |
|---|---|---|
| `TM_APP_DIR` | `/app` | Folder with `static/` and `locale/` |
| `TM_BIND` | `0.0.0.0:5000` | Address to listen on. `GUNICORN_BIND` from v1 works too |

The UI is at `http://localhost:5000`. See [Environment Variables](env-vars.md) for the full list, and [CONTRIBUTING.md](https://github.com/chr0nzz/traefik-manager/blob/dev/CONTRIBUTING.md) for the Docker build.

### Image

| What | Command |
|---|---|
| Image for this machine | `docker build -t traefik-manager:local .` |
| Image and its check | `make image` |

`scripts/check-image.py` lists the image and fails on anything that does not belong in it. With `--start` it also starts it as root, with `PUID` and `PGID`, as a plain user and with a read-only root, resets passwords, runs the old start commands and upgrades a volume that v1.17.1 wrote. CI runs it on every pull request and before each push of the image.

### Agent

| What | Command |
|---|---|
| Run it | `TMA_API_KEY=test TRAEFIK_API_URL=http://your-traefik:8080 CONFIG_PATH=$PWD/config BACKUP_DIR=$PWD/backups go run ./cmd/tma` |
| Image for this machine | `docker build -f Dockerfile.agent -t traefik-manager-agent:local .` |
| Image and its check | `make agent-image` |
| Image for amd64 and arm64, pushed to your registry | `docker buildx build -f Dockerfile.agent --platform linux/amd64,linux/arm64 -t registry.example.com/traefik-manager-agent:dev --push .` |
| Binary for another machine | `CGO_ENABLED=0 GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o tma ./cmd/tma` |

The base images and the Go modules are pinned. `scripts/check-agent-image.py` fails when the image holds anything but the agent, its entrypoint and its packages.

## Tests

```bash
pip install -r requirements-dev.txt
pytest              # page code, docs, styles, workflows, upgrade fixtures (needs Go and Node)
make lint           # ruff, undefined names are a hard failure
make go-test        # Go vet and test, host and agent
(cd contract && go test ./...)   # the contract runner itself
make agent-test     # the agent only
make browser-test   # every tab, dialog and settings pane in headless Chrome (needs Docker, Go, Node, Chrome)
make docs-dev       # this site, live
node scripts/markup/check.mjs   # every value the page code puts into HTML is escaped, every link checked (needs make i18n-tools)
```

### Route actions of the page

`tests/test_route_page_actions.py` starts the Host and an agent, loads the real page code (`scripts/press_routes.mjs`), presses the buttons of every route and checks that only that route changed. `TM_PAGE_AGENTS=/path/agent-1.17.2,/path/agent-1.15.0` adds agents of older releases.

### HTTP contract

The same requests against version 1 and version 2, and every answer checked against `static/openapi.yaml`:

```bash
cd contract && go run . check -start "$PWD/targets/go.sh"
```

CI runs it on every pull request (job `contract`). Details in [contract/README.md](https://github.com/chr0nzz/traefik-manager/blob/dev/contract/README.md).

### Recorded answers of v1

The Go tests compare every answer, file and log line with what v1.17.1 does. The recordings are in `internal/*/testdata`, made by a generator beside them. v1's code is one packed file, `contract/host-v1/host-v1.tar.xz`, with its commit and checksum.

```bash
python3 -I contract/tools/record.py --check               # record all again and compare (needs Docker, about 10 minutes)
python3 -I contract/tools/record.py routesapi settings/gen # write one package or one generator
python3 -I contract/tools/host_v1.py --check               # the packed v1 is the released one
```

| | |
|---|---|
| Where it runs | One image for this machine and CI: Python 3.11, the packages of the released image with their hashes, a normal user, UTC, no network |
| In CI | Workflow `Recordings`, when a recording, a generator or the packed file changes, and on request |
| v2 answers otherwise on purpose | `<name>-v2.json` beside the recording, with a reason, or `<name>-differs.txt`. See [contract/host-v1](https://github.com/chr0nzz/traefik-manager/tree/dev/contract/host-v1) |
| Go tests that run v1 beside Go | Need the packages of `contract/recorder/packages.lock` in the Python that `TM_PYTHON` names, else they are skipped |
| Which Go test replaces which pytest file | `contract/test-ledger.md` |

The tests use temporary folders and never touch a real Traefik or your own config. They run on every pull request, with ruff, the Go vet and tests, the contract runner and the checks of both images.

### What is covered

| Area | Where |
|---|---|
| Every address, caller and refusal | `internal/gate`, `internal/policy`, `contract/` |
| Every request of v1's own test suite | `internal/pytestcorpus` |
| Route, middleware, service and TLS edits | `internal/routesapi`, `internal/routes` |
| Sign-in, setup, OIDC, confirmations | `internal/signin`, `internal/setup`, `internal/oidc`, `internal/confirm` |
| Pages in every language, hostile values and translations | `internal/pages`, `internal/pagecorpus` |
| Page code | `scripts/test_*.mjs`, run by `tests/test_*.py` |
| A config folder of every v1 release | `tests/test_upgrade_fixtures.py`, `contract/upgrade/` |
| Every version string is the one of `internal/version/version.go` | `tests/test_version_sync.py` |
| Every `/api/` route is in `docs/api.md` and both OpenAPI copies, and the two specs are identical | `tests/test_api_docs_coverage.py` |
| Tailwind scans every file that emits utility classes | `tests/test_assets.py` |
| The translation checks reject hostile or broken catalogues | `tests/test_i18n_checks.py` |
| Every setting shown in these pages is JSON that the program reads | `internal/settings/docs_test.go` |
| No em dashes, no comments | `tests/test_no_dashes.py`, `tests/test_no_comments.py` |

### Translations

To add or change a text:

| Step | |
|---|---|
| 1 | Mark it: <code v-pre>{{t "Save"}}</code> in a page template, `t("Save")` or `th("Save")` in JavaScript, `Gettext("Save")` or an `i18n.Spec` in Go |
| 2 | `make i18n-extract`. The first time run `make i18n-tools` before it |
| 3 | `make i18n-check` |
| 4 | Commit the changes below `locale/` with your change. Leave the translations empty |

The rules in detail. Strings are marked with <code v-pre>{{t}}</code> and <code v-pre>{{tp}}</code> in the page templates, with the functions below in Go, and with `t()`, `tn()` and `tc()` in JavaScript. Pass plain string literals with named placeholders (`%(name)s` in Go and templates, `{name}` in JavaScript) and keep HTML outside the translated text.

```bash
make i18n-tools     # once: installs the pinned JS parser under scripts/i18n
make i18n-extract   # rebuild locale/messages.pot and update every catalogue (needs Go and Node)
make i18n-check     # every translation check CI runs
make i18n-pseudo    # pseudo-translated catalogue in /tmp/tm-pseudo-locale (OUT=dir to change)
```

Go files and page templates are read by `scripts/i18n/extract_go`:

| In Go | Example |
|---|---|
| Text without values | `c.T().Gettext("Agent not found")` |
| With values | `&i18n.Spec{ID: "Route %(name)s deleted", Params: params}`, shown with `i18n.Render`. `params` is a list of `i18n.Param` |
| With a plural | `Plural: &many, N: n` in the same `Spec`. `%(num)d` is filled in |
| With a context | `Ctx: "agent event"`, or `PGettext("agent event", "restart")` |
| Own helper | A function that takes the text as a parameter, such as `say("Agent %(name)s is unreachable", p("name", name))`. Found by itself, at any depth |
| Agent and raw editor codes | `internal/agenterrors/raw.json` and `messages.json` |

| Rule for Go | |
|---|---|
| Every text is a constant | Constants, variables, maps, struct fields and return values are followed. A text built with `+` from a variable, with `Sprintf`, or taken from input is an error |
| A text and its plural | Given together in one call |
| Placeholders | Every `%(name)s` has a value, every value has a placeholder |
| A helper | Called by its name, not passed on as a value |
| Exceptions | Functions that show a text saved earlier: `exceptions` in `extract_go/main.go`, each with a reason. An entry that is not needed is an error |
| Not read | `_test.go` files, packages that import `testing`, `contract/`, `third_party/` |

The program reads `messages.po` itself, there is nothing to compile.

In templates, a sentence stays one message even when it holds markup. Inline code, emphasis and links go in as named placeholders built with `tag`, which only produces a short list of inline tags and refuses `on*` attributes and non-http links:

::: v-pre
```html
{{t "Leave blank to use the %(acme_json_path)s env var." "acme_json_path" (tag "code" "ACME_JSON_PATH" "class_" "font-mono")}}
```

Single words get a context with `{{tp "button" "Save"}}`, so translators know where they appear.
:::

Text that must stay English sits in `<code>`, a `font-mono` element or an element with `translate="no"`.

In JavaScript, `t()`, `tn()` and `tc()` return plain text for `textContent`, `showToast` and attributes set through the DOM. Text that goes into HTML uses `th()`, `thn()` and `thc()`, which escape the translation and every value; a value that is markup on purpose is wrapped in `tmHtml()`. CI rejects a plain `t()` placed into HTML, a translation used as a class, id, style or input value, a helper hidden by a local variable named `t`, and a call whose values do not match its placeholders. Numbers, dates and relative times go through `tmNumber()`, `tmDate()` and `tmAgo()`, and code never compares displayed text: state lives in a data attribute. Only strings JavaScript uses are sent to the browser; the extractor marks them `Used in the browser` in `messages.pot`.

CI fails when a template shows English text that is not marked for translation, and when `messages.pot` is stale, so run `make i18n-extract` and commit the result with the change that added or reworded a string. `make i18n-check` also rejects translations that add markup, quotes, links, placeholders or invisible control characters, and a pull request from Weblate may only change `locale/<lang>/LC_MESSAGES/messages.po`. Every translation is escaped when a template renders it, so none can inject HTML. The translator side lives in [tm-locale](https://github.com/chr0nzz/tm-locale).

The recorded answers in `internal/*/testdata` use a frozen copy of the catalogues (`internal/localetest`), so a pull request that only changes translations does not touch them. `go test ./internal/i18n/...` compares today's catalogues with v1, text by text.

To find English that never reaches a catalogue, build the pseudo catalogue, copy its `eo` folder into `locale/` of a test install, add `eo` to `locale/LINGUAS` there, and pick Esperanto in Settings. Every translated string shows as accented text between `⟦` and `⟧`, so plain English on screen is a string that is not marked. Do not commit the `eo` catalogue.

### Screenshots

`scripts/screenshots/run.sh` recaptures every desktop screenshot for the docs and README from a seeded demo environment - both themes, all tabs and modals - straight into `docs/public/images/`. Run it against the beta image after visual changes and review the git diff. Details in [scripts/screenshots/README.md](https://github.com/chr0nzz/traefik-manager/tree/dev/scripts/screenshots).

### In the browser

`scripts/browser/run.sh` builds the image, starts it on a network without internet and opens every tab, dialog and settings pane in headless Chrome: dark and light, desktop and phone, English, German and Persian. It fails on a page error, a violation of the security policy, a missing file and a request to another host. A second run fills every field with text that tries to run as script. A new tab or dialog goes into `scripts/browser/steps.mjs`. CI runs it on every pull request (job `browser`) and keeps the pictures and logs of a failed run for 7 days. Details in [scripts/browser/README.md](https://github.com/chr0nzz/traefik-manager/tree/dev/scripts/browser).

### Pages and the security policy

| Rule | Checked by |
|---|---|
| Scripts, styles, fonts and data come from `static/`, nothing from another server. New third-party files: `scripts/vendor-assets.sha256`, `scripts/setup-assets.sh` and the `Dockerfile`, with a checksum | `tests/test_no_outside_addresses.py`, the browser test |
| No `eval`, no `new Function`, no text as code | The policy refuses it, the browser test fails on a violation |
| Every page answer has the policy | `internal/gate` `TestPolicyIsOnEveryAnswerABrowserShows`, `contract/` with `targets/go.sh` |
| The policy itself | `internal/gate`, described in [Security](security.md#what-the-browser-may-load) |

### Values in HTML

Page code that puts a value into HTML escapes it with `_esc()`, or with `_jsArg()` inside a handler. `scripts/markup/check.mjs` follows every value through the page code and names each one that is not escaped, and each link that may start with a scheme from data. What it does not catch: `scripts/markup/README.md`.

### Conventions

- **Assert the YAML, not the status code.** A `200` from `/save` proves nothing about what landed on disk. Load the written file and assert its structure - that is where config-corrupting bugs show up.
- **Add a test when you change the write path.** `/save`, middleware saves and backups are the code that touches someone's live proxy config.
- **A test that guards a bug should fail without the fix.** Check that it does before opening the PR.

## Pull requests

- **Target `dev`**, or `v1-dev` for a fix of version 1. `main` only moves with releases, a check refuses pull requests against it.
- **One concern per PR.** Small, focused PRs get reviewed and merged quickly. A large refactor mixed with a fix is hard to review and hard to revert.
- **Say what you tested.** Especially for anything touching route or middleware saves. If you tested against a real Traefik, say which version.
- **Host and agent parity.** If a feature works on the Host it should work when a remote agent is selected. The write path is shared, but the read path often is not - check both.

### Code style

- **Go** - `gofmt` and `go vet`. A new dependency needs a reason.
- **Python** - only tests and tools. 4-space indent, single quotes.
- **HTML/JS** - stay within the existing Tailwind and vanilla-JS patterns. No new frameworks.
- **CSS** - add rules to `static/css/app.css`. No inline styles unless the value is dynamic.
- **No comments.** Use clear names instead; the codebase follows this throughout.
- **No dead code.** ruff runs in CI (`ruff.toml`, pyflakes rule set) and fails on unused imports.
- **One-line commits.** An imperative subject line with a conventional prefix, referencing the issue or discussion in brackets. No body; the reasoning goes in the release notes.

## Releasing

`internal/version/version.go` holds the version, and four other files must match it:

| File | What |
|---|---|
| `internal/version/version.go` | `App` - the source of truth, part of the host and agent programs |
| `static/sw.js` | `CACHE_NAME` - bump it or browsers serve stale assets |
| `static/openapi.yaml` | `info.version` |
| `docs/public/openapi.yaml` | `info.version`, and byte-identical to the file above |
| `docs/.vitepress/config.ts` | the nav version label and its `releases/tag/` link |

`tests/test_version_sync.py` fails the build when any of them drifts, so you do not have to remember the list.

Before every tag:

| Run | Must say |
|---|---|
| `python3 -I scripts/check-latest.py` | Nothing is behind. It compares Go, modules, test tools, npm packages, browser files, Tailwind, Actions and images with their registries, and also runs every Monday. It also asks for a new look at the list of clients without post-quantum encryption (`internal/readiness/clients.go`) after 60 days |

A pin that has to stay goes into `ALLOWED` in the script, with its version and a reason. Version 1.17.1, which the tests compare with, stays as it was released.

The tag starts everything: it audits the dependencies, checks and pushes the images, builds the program files and publishes the release. A draft release prepared for the tag keeps its notes. Tag and `internal/version/version.go` must agree, else nothing is published.

| Release | Tag | GitHub |
|---|---|---|
| Beta of version 2 | `v2.0.0-beta.N` on `dev` | Pre-release, never `latest` |
| Version 1 | `v1.17.N` on `main`, after merging `v1-dev` | Release |

Files of a release: `traefik-manager-linux-*` and `tma-linux-*` for amd64, arm64 and armv7, the stylesheet `tailwind.css` (the one of the image) and `SHA256SUMS`, with a build attestation.
