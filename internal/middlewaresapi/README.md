# middlewaresapi

Middleware routes served in Go.

| Endpoint | Route | Status |
|---|---|---|
| `api_mw_templates_list`, `api_mw_templates_create`, `api_mw_templates_update`, `api_mw_templates_delete` | `/api/mw/templates*` | Go |
| `api_middlewares`, `api_plugins`, `api_plugin_catalog` | `GET /api/traefik/middlewares`, `GET /api/traefik/plugins`, `GET /api/plugins/catalog` | Go |
| `save_middleware`, `delete_middleware` | `POST /save-middleware`, `POST /delete-middleware/<name>` | Go, in `internal/routesapi` |
| `api_plugins_install` | `POST /api/plugins/install` | Go, in `internal/staticapi`; the snippets are read here (`ReadInstall`) |

## templates.yml

JSON content under the old name through `internal/ownfile` (`internal/mwtemplates`). The launcher converts an old file once at the start, with one backup `templates.yml.before-json`.

| Case | |
|---|---|
| A file nothing can read, or that has no list of templates | Shown as empty with a log line, stays as it is. Every write answers 409 |
| Mode | 600 for the file and the backup: templates can hold password hashes |
| Lock | `templates.yml.lock`, shared with Python |

## Parts used by save, delete and install

| Part | |
|---|---|
| `internal/routes/mwuse.go` | One walk over routers, chains and disabled routes. A name without a provider or with `@file` is the file middleware, in its own protocol only. `Opens` lists the routes that would lose a sign-in or allow list, also through chains |
| `internal/routes/mwbody.go` | Body of a save: the middleware itself or a whole `http:` or `tcp:` block. Tags, anchors, dates, special numbers, keys that are not text and invalid YAML: see `internal/routes/README.md` |
| `snippet.go` | Both plugin snippets. Template marks are searched in the parsed keys and values at any depth, names are checked, nothing is dropped without a message |

## Differences from v1

| Case | v1 | Go |
|---|---|---|
| Plugins of a static file nobody can read, or with a section that is not a map | Python error text | `error` with file, line and reason |
| Bodies that are a list, text, number or `true` | HTML 500 | 400 |
| Plugin setting `&x true` (a boolean with an anchor) | `1` | `true` |

| Rule | |
|---|---|
| Unreadable `templates.yml` | Every write is a 409, the file stays |
| Two saves at once | Both stay |
| Template renamed to an empty name | 400 |
| Catalog redirects | Only on `https://plugins.traefik.io/`, 5 at most |
| Catalog answer over 8 MiB, with `NaN` or nested too deep | Counts as a failed lookup: the last good catalog stays, asked again after 15 minutes |

The catalog is kept for a day, 15 minutes after a failure. Readers at the same time share one request.

## Odd requests

| Request | Answer |
|---|---|
| Bodies with half a character or `NaN` | 400 |
| Odd Traefik answers | As in `internal/routesapi` |

## Tests

| File | |
|---|---|
| `testdata/views.json.gz` from `testdata/gen.py` | Real v1 answers: 9 callers, 14 old file forms, every value type, with the file, its backup and their modes after the request; Traefik answers per protocol, pages and connection settings; 24 static files, paths and links; catalog answers and items |
| `internal/mwtemplates/testdata/v1.json.gz` from its `gen.py` | 1,552 `templates.yml` files read by the loader of v1.17.1, before and after the conversion |
| `catalog_test.go` | Times, last good catalog kept, redirects, sizes, one request for 30 readers |
| `testdata/snippets.json.gz` from `testdata/gensnippet.py` | 891 bodies saved and 309 plugin snippets installed by v1, with what it stored |
| `internal/routes/testdata/mwuse.json.gz` from `genmwuse.py` | 3,000 random configs: users and renames by v1 (one protocol, no other provider) |
| `templates_test.go` | Refused writes, odd bodies, two writers at the same time |
