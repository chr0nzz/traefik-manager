# routesapi

Routes area routes served in Go by the gate .

| Endpoint | Route | Status |
|---|---|---|
| `api_configs` | `GET /api/configs` | Go |
| `api_manager_router_names` | `GET /api/manager/router-names` | Go (with `server`: agent `GET /api/configs`) |
| `api_routes_health` | `GET /api/routes/health` | Go (reads `monitor.json` only) |
| `api_routers` | `GET /api/traefik/routers` | Go |
| `api_router_detail` | `GET /api/traefik/router/<protocol>/<path:name>` | Go |
| `api_routes` | `GET /api/routes` | Go (builder in `internal/routes`) |
| `api_routes_all` | `GET /api/routes/all` | Go (builder in `internal/routes`) |
| `api_route_raw_get` | `GET /api/routes/<path:route_id>/raw` | Go (`routes.RawGet`) |
| `api_route_raw_save` | `POST /api/routes/<path:route_id>/raw` | Go (`routes.RawSave`); holds the v1 edit lock |
| `api_toggle_route` | `POST /api/routes/<path:route_id>/toggle` | Go (`routes.Toggle`); host and agent routes |
| `delete_entry` | `POST /delete/<router_id>` | Go (`routes.Delete`); host and agent routes |
| `save_entry` | `POST /save` | Go (`routes.Save`), HTTP, TCP and UDP routes on the host and on agents. Urlencoded (mobile) and multipart (web UI) forms |
| `save_middleware`, `delete_middleware` | `POST /save-middleware`, `POST /delete-middleware/<name>` | Go (`routes.MiddlewareSave`, `MiddlewareDelete`); host and agents |
| `api_services` | `GET /api/traefik/services` | Go; removes stale `svc::` rows from `manager.yml` |
| `api_service_save`, `api_service_delete` | `POST /api/services`, `DELETE /api/services/<name>` | Go (`routes.ServiceSave`, `ServiceDelete`); host and agents |
| `api_service_ownership` | `POST /api/services/<name>/ownership` | Go (`routes.ServiceOwnership`) |
| `api_tls_options_list`, `api_tls_options_save`, `api_tls_options_delete` | `/api/tls-options` | Go (`routes.TLSOptionsList`, `TLSOptionSave`, `TLSOptionDelete`) |
| `api_get_self_route` | `GET /api/settings/self-route` | Go (`routes.FindSelfRoute`) |
| `api_save_self_route` | `POST /api/settings/self-route` | Go (`routes.WriteSelfRouteFile`, `WriteSelfRouteInto`, `DeleteSelfRouteFrom`); holds the v1 edit lock |
| `api_route_ping` | `GET /api/ping` | Go (`internal/reach` `Prober`) |

| Git push after an edit | |
|---|---|
| When | `API.Pushed(agentID, action)` after a 200, once the edit lock is free. `internal/backupsapi` decides whether auto-push applies |
| Actions | The texts of v1: `route save`, `route toggle`, `route delete`, `route raw save`, `middleware save`, `middleware delete`, `service save`, `service delete`. TLS options push too (`tls options save`, `tls options delete`), v1 does not |
| Never | Service ownership and self-route, as in v1 |
| Tests | Every corpus records the pushes v1 asks for (`git_pushes`) and Go must ask for the same. `internal/launcher` `TestEditsWithAutoPushStayInGoAndPushTheSavedFile`: each edit on the Host and on an agent with a local git server |

Each handler decides after the sign-in checks (`gate.Decider`), so nothing is read or fetched for a refused caller.

## Forms without the fetch header

`plainForm` (`forms.go`) wraps the four form routes: the same code runs, then the text of the answer becomes a flash message and the browser goes back to `/` (base path and language kept). Refusals of the gate (CSRF, sign-in, 413) stay pages. Every other refusal is a message too: an agent that is down, a form that is cut off, no free slot.

| | |
|---|---|
| Message | `success` only for a 200 with `ok`, else `error` |
| Tests | `TestFormViewsMatchV1`: 1,349 answers of the real v1 forms from `testdata/genforms.py`. `TestAFormDoesWhatTheFetchAnswerDoes`: same files, same text for both kinds |

## Route health

| Rule | |
|---|---|
| Writer | Not here. `internal/monitor` writes `monitor.json` under `.monitor.lock` |
| Unreadable state | Missing, empty, truncated, not UTF-8, BOM or not a JSON object: `routes: {}`, `checked_at: null` |
| Entries | Not an object: skipped. Keys without `\|` belong to the host |
| `pending` | `fails > 0` and `state` is not `down` |
| `error`, `note` | Stored message specs rendered in the caller's language (`internal/i18n`) |
| `enabled`, `interval` | From settings; interval outside 60, 300, 900, 1800 reads as 300 |
| `agent_id` | Unknown agent: 404 |

## Files Go shows

Every list, name and lookup reads a config file with `routes.ReadFile`: the exact reader first (same bytes as v1), then one that reads every YAML form v1 reads (`internal/ownfile` `ParseConfig`): tags, anchors, merge keys, dates, BOM, big numbers, templates in names, 400 levels.

| File | Answer |
|---|---|
| Broken YAML, a second document, control characters | Route list: banner with file, line and reason, the other files are shown. `router-names`: 409 |
| Not UTF-8, a folder, a pipe, no permission | "Could not read this file", never an empty list without a word. A pipe never blocks |
| Over 16 MiB, or over the memory of one request (256 MiB) | "This file is too large to be shown". Later small files are still shown |
| `agents.yml` nobody can read | 409 with the reason |

| Shown differently from v1 | |
|---|---|
| A name that is a number, a date or `true` | Text, as Traefik names it |
| Templates in names | The real name, never a marker |
| Dates, `.inf`, `.nan` in a field | As text |
| Middleware and TLS profile text with comments, tags or templates | The lines of the file when they stand alone with the same values, else written new. Same values |

Each case is in `testdata/views-*-differs.txt` with its reason. The test checks the reason: same values, and a working answer of v1 never becomes a refusal unless the reason says `refused`.

## Odd requests and answers

| Case | Answer |
|---|---|
| Traefik answers with `NaN`, half a character, more than 200 levels, cut off, over 8 MiB, not a list of objects | Named as the reason, the routes of the files are shown |
| `X-Next-Page` that is not a number | The pages read so far, marked as incomplete |
| Names with `//` or a slash at the end, query strings with `;` or a bad `%` | Read like Werkzeug |
| `disabled_routes`, `managed_middlewares` that are not maps | 409 for edits, named in the list |
| `server` instead of `agent_id` | Means the same in every edit of a route, middleware or service, also in the query of the service routes. Both with different names: 400. In a raw save on the Host either one is a 400: agents are edited through the proxy. (`TestServerMeansTheAgentInEveryEdit`, `TestARawSaveForAnAgentNeverEditsTheHost`) |
| `agent_id` or `server` in the query | Counts like in the body |
| Bodies that are not an object, fields of the wrong type | 400, nothing written |
| An agent that is down or answers something else | 502 `agent_unreachable`, nothing written |

## Route save (`/save`)

| Rule | |
|---|---|
| Lock | `config:local` or `config:agent:<agent_id>` edit lock and an edit slot, like toggle and delete |
| Order | v1 order: backup of the target file (none for a refusal, v1 makes one), the old file of a move (no backup), `managed_middlewares` ledger, `disabled_routes`, then the config file. One backup per save |
| Logs | Warnings v1 logs after its backup (clone and move lookups) come after `Backup created` |
| Composite | `children` in `backendsJsonHttp`: weighted, mirroring, failover (two backends), `loadBalancer`; `<route>-backend-N` children, cycle checks, `svc::` ledger rows (raw `agent_id` in the key, like v1) |
| Clone | `cloneOf`/`cloneOfFile` on create: TLS domains from the source route, a disabled snapshot, another file or the first file that has it |
| Move | `originalId` in another file: the router, its unshared service, owned transports and the header preset leave the old file, which is written without a backup (`{}` when v1 read it as missing) |
| New file | `configFile` that `resolve_config_path` maps to a missing file in `CONFIG_DIR`: created with the umask like v1, counted in the name check |
| Disabled | Edit of a disabled route: the snapshot is seeded into the file, edited, taken out again and stored under the new key, templates restored from the file |
| Agents | Agent config client (`internal/agentcfg`): one `GET /api/configs` wherever v1 loads the agent files, `POST` of the target file then the old file (see Agent files), `agent_<id>::` ledger and snapshot keys |
| YAML | Loaded maps keep their nodes. A value replaced by new text keeps the old quote or block style (ruamel `CommentedMap.__setitem__`); values copied with `dict()` keep their source style, new maps are block style |
| TCP | `HostSNI` rule from `tcpRule` or the subdomain, entry points from the second `entryPoints`, `middlewaresTcp` (kept from the old router when not sent), TLS from `useTls` and the second `certResolver` (domains and options kept), passthrough; backends `address`, priority |
| TCP transport | `tcpBackendTls`, server name, peer SANs, TLS versions, ciphers and curves, dial and keep-alive timeouts, termination delay, PROXY protocol: `<route>-transport` with a `tcptp::` ledger row, a foreign transport of that name is linked and left as is, an emptied owned transport and its row are removed, the old owned link is dropped when unused |
| UDP | `udpEntryPoint`, backends `address` |
| Port | TCP and UDP without a port take it from `host:port` in `targetIp`, or answer 400 |
| Notification | `Route %(name)s created` / `updated`, `success`, category `config` |
| Move | Checked fully before any write (#372): the target file is written first, then the old file; a late 400 or 409 writes nothing |
| File that is not a map | A list or scalar config file answers 409 `<file> could not be parsed, so nothing was saved. Fix the file first: it is not a map of sections` and writes nothing (#370); raw save the same with `error` and `message` |

| Edits in files ruamel writes in another way, form values with line breaks or marker text | `internal/routes/README.md`, "Edits" |
|---|---|
| Old and new file are one file under two names | No move: the route stays there |
| No `domains` set | Only a rule built from a domain needs one: 400 |
| A failed write | `managed_middlewares` and `disabled_routes` are put back |

## Self-route and ping

| Rule | |
|---|---|
| Lock | `config:local` edit lock and an edit slot, like the other writes. The certificate resolver is read again under the lock; changed meanwhile: the new one is used |
| `CONFIG_DIR` | Own file `traefik-manager-self.yml`, removed when the domain is empty. Otherwise the first config file, no backup (as v1) |
| Delete | Always removes the router and service named `traefik-manager`, whatever name was saved (as v1) |
| Ping order | URL form, address check (SSRF), own host and own domain, server pool, then `HEAD` with `GET` fallback |
| Ping requests | 5 s, no redirects followed, certificate not checked, answer body not read, at most 6 servers of a pool at once, stopped when the caller leaves |
| Own host | `X-Forwarded-Host` only from a trusted proxy (`internal/gate` `Call.HostName`) |

| Own file | |
|---|---|
| `traefik-manager-self.yml` is a link | The link is replaced, as in v1. Nothing is written to its target |
| It is a folder or a pipe, or its folder cannot be written | 409 with the reason |
| Resolver changed while waiting for the lock | The new one is used |

## Agent files

| Rule | |
|---|---|
| Client | `internal/agentcfg`: `Load`, `Unchanged`, `WriteAll`. Services, TLS options and middlewares use the same client |
| Text | `routes.LoadAgentFile`: every `{{ }}` and every `__TM_TPL_` in the file is hidden behind a marker with a random part per file and shown again after the dump. No other marker text is decoded. Quotes, unquoted templates, flow style and comments stay |
| Write | `GET /api/configs` again, compare the text with what was edited, then `POST`. The write goes on when the caller closes the connection |
| Refused (409) | The target file has a key twice or is not a map of sections: `<file> could not be parsed, so nothing was saved` |
| Unreadable other files | Route edits: 409 that names the file. Middleware and TLS edits that do not need every file ignore them, like v1 |
| One file, and the agent does not say whether it can hold others (before 1.17.1) | Without a file name the edit goes into that file. Another name: 409, because such an agent may write any name into its only file |
| File changed since the read | 409, try again |

## Middlewares, services and TLS options

One planner per edit in `internal/routes` (`mwsave.go`, `mwdelete.go`, `svcsave.go`, `svcdelete.go`, `tlsoptions.go`), on one file set (`entityfiles.go`) for the host and for agents.

| Rule | |
|---|---|
| Plan | Every file is read and checked and every new text is built before the first write. A refusal writes nothing |
| Users | Counted in every file, in disabled routes of the same server and, for middlewares, in chains. Only names without a provider or with `@file`, only in the same protocol |
| Entry points | `entryPoints.<name>.http.middlewares` and `http.tls.options` of the static config (the agent's own for an agent) count as users: 409 with `entryPoints`, for a delete and for a rename. `force` still deletes a middleware. YAML and TOML are read. A static config that is there but cannot be read: deleting an HTTP middleware answers 409 with `needsConfirm`, and the raw editor asks |
| Lost sign-in | `opens` names routes that lose a sign-in or allow list. `mayOpen` names routes that lose a plugin: it may be the sign-in |
| TLS profile `default` | Deleting or renaming it answers 409 with `needsConfirm`, `covers` (routes with TLS and no profile of their own, also through an entry point) and `clientCertificates`. `force` (query for the delete, body for the save) goes on. Checked on Traefik 3.8.3: such routes, and routes with `options: default`, stop asking for a client certificate at once. The web UI asks and sends `force`. The mobile apps only list profiles |
| Taken names | 409, in any file, for a rename and for a create. A service save is an edit only when `originalName` is the same name: the web UI and both apps send it |
| Chain that loses its only member | With `force` the chain stays with `middlewares: []`, which Traefik 3.8.3 accepts. Never `chain: {}`: Traefik refuses the config of every file then (`TestForceDeleteOfTheOnlyMemberKeepsAnEmptyChain`) |
| File | A `configFile` that cannot be used: 400. An unknown agent: 404. An edit that names another file moves the entry, an edit without a file name stays in the file that has it |
| Files that cannot be parsed | 409 with Go's reason when the edit needs every file (rename, move, delete, services). Other middleware and TLS edits ignore them, like v1 |
| Single file agents | `single: true`: always the one real file. Not reported and another name sent: 409 |
| Comments | Written like ruamel, also inside the edited section. Comments inside a flow value, or between a key and a scalar on the next line: the text way |
| Names with templates | Answers and the ledger hold the real text, never a marker |
| Write order | Target, other files, `disabled_routes`, `managed_middlewares`. A second agent write that fails names both files |
| Services | A generated child is removed only when its `svc::` row names this parent and nothing else uses it |
| Stale rows | Rows of services that exist only in a disabled route stay |

| Checks before anything else | |
|---|---|
| Unknown agent | 404 before a lock or a file, 409 when `agents.yml` cannot be read |

| Different from v1 | Where listed |
|---|---|
| Cases with another answer | `testdata/views-<area>-differs.txt`; the test fails when one of them becomes equal |

## Raw route editor

| Rule | |
|---|---|
| Lock | `POST` takes `fileio.EditLock(SETTINGS_PATH, "config:local")` (the v1 `config_edit_lock` file) in `Decide` and keeps it until the write in `Serve` is done. `Call.OnDone` releases it on every path |
| Busy | The lock does not change hands for 3 s, or 30 s in all, or no slot within 3 s: 503 "Try again", nothing written (`busy.go`). The lock file cannot be made: 503 that says so. Every edit here and in `internal/staticapi` |
| Order | Every check runs before the first write (readable files, writable folders, usable backup folder) |
| Refused | 409 with `error`, `code` and `params`: the reason, the file, the line and the name. Nothing is written. Invalid text: 400. Codes: `internal/agenterrors/raw.json` |
| Logs | Lines are held and written after the request log line, as v1 does |
| Writes | Only the files v1 writes: the target config file, the files that own a confirmed shared definition, one backup of each in `BACKUP_DIR` (same name, same pruning), `notifications.yml` |
| Paths | `resolve_config_path` port: names from `CONFIG_PATHS` or, with `CONFIG_DIR`, a plain name inside it (realpath inside the folder, not v1's own state). Anything else is logged like v1 and the route is looked up in `CONFIG_PATHS`. A plain name in `CONFIG_DIR` that is not a listed file is refused |

Comments, anchors, aliases, tags and templates: see `internal/routes/README.md`.

## Toggle, delete, agent router names

| Rule | |
|---|---|
| Lock | `fileio.StrictEditLock(SETTINGS_PATH, scope)`, scope `config:local` or `config:agent:<agent_id>` as v1's `_edit_scope`; an `agent_id` not in `agents.yml` is refused before the lock. Released by the gate on every path (`Call.OnDone`) |
| Order | Plan first (every file and `manager.yml` value checked), preflight the writes, then in `Serve`: config files with backups, agent `POST /api/configs`, `disabled_routes` or `managed_middlewares` merged like `_save_edit_dicts`, delete notification |
| Snapshots | Plain values with the file's templates restored, as v1 stores them after its JSON round trip. A service moved out of another file is restored with that file's map from before the cut, as v1 does |
| Same id in two protocols | A disabled route and a live route of another protocol can share an id. The delete removes the disabled one and never the live one. A `protocol` field (`http`, `tcp`, `udp`) names the route that is meant, the web UI sends it. (`TestDeletingADisabledRouteKeepsALiveTwin`, contract `11-routes-twin`) |
| Live or disabled | An `enabled` field on a delete: `true` means only the live route, `false` only the saved copy, 404 when that one does not exist. The web UI sends the state of the card. With `false` no config file and no agent is read. Without the field the rows above apply (`TestADeleteNamesTheLiveOrTheDisabledRoute`) |
| Single file agents | A delete under an old file name uses the real file, unless the id is a disabled route |
| Agents | `internal/agentstore` record (first matching id), `X-Api-Key` header, 15 s connect, TLS and header timeouts (whole request capped at 30 s), replies charged to the request memory budget, redirects never followed, `http`/`https` only. Same addresses as v1: no address guard |


| Refused with 409 | |
|---|---|
| `disabled_routes` or `managed_middlewares` that are not maps | Names the key in `manager.yml` |
| A saved copy whose protocol, router or file name is of the wrong kind | Names the route |
| A section or route that is not a map | File and line |

## Rules in detail

| Case | Rule | Test |
|---|---|---|
| Templates in router names | The real name everywhere: list, raw, switch, save, delete | `TestRoutesWithTemplatesInTheirNames`, `internal/routes` vectors (`template-key/*`) |
| Text in a raw save that looks like a marker | Stays text in the file and in the route | `TestRawSaveMarkersStayInTheEditedRoute` |
| Switching a route with templates off and on | The saved copy keeps the text of the route (`source`) | `TestEveryEntryEditedAsText` (`internal/routes`) |
| `<route>-backend-*` services, on a save and on a delete | Only children whose `svc::` row names this parent go | `TestOnlyOwnedChildrenAndTransportsGo` (`internal/routes`), corpora |
| `<name>-transport` when a service reference is saved | Only an owned, unused transport goes, with its row | `TestOnlyOwnedChildrenAndTransportsGo`, corpora |
| Disabled local routes named `agent_*` | Taken: 409 | `TestLocalAgentNamedSnapshotIsTaken` |
| Saved copy that points to one of Traefik Manager's own files | 409 | `TestSnapshotFallbackOwnState` |
| Switching off a route when a disabled route of another protocol has its id | 409 that names both, nothing written | `TestSwitchingOffKeepsTheSavedCopyOfAnotherProtocol`, corpora (`twin-off-*`, `twin-*-off`), contract `11-routes-twin` |
| Unknown `agent_id` in a save, toggle or delete | 404, nothing written. 409 when `agents.yml` cannot be read | `TestUnknownAgentsNeverReachTheHost`, `TestAgentThatGoesDuringAnEditNeverMeansTheHost`, contract `11-routes-twin` |
| Two writes to one agent | Both files are read again before the first `POST`. If the second one still fails, the answer names the saved and the unsaved file | `TestSecondAgentWriteFailingNamesBothFiles`, `TestSecondAgentFileChangedBeforeItsWriteIsKept` |
| Agent with one config file | When the agent says `single: true`, the edit goes into its file. An agent that does not say it: see Agent files | `TestSingleFileAgentKeepsItsRoutesUnderAnotherName` |
| Templates in comments of an agent file | Shown again like values | `TestAgentEditKeepsTemplatesInComments`, `TestAgentTextMatchesV1` |
| File that changes between the read and the write, agent and Host | Compared before the write: 409, try again | `TestAgentFileChangedDuringAnEditIsNotOverwritten`, `TestAHostFileChangedBetweenReadAndWrite` |
| Edit, rename or move beside a route of another type with the same name | Only the edited route changes. v1 deletes the other one, or gives the edited one its service | `samename_test.go`, `views-save-differs.txt` ("a route of another type stays as it is", "the service comes from the route of the same type") |
| Edit of a route that is live and also saved as disabled, move of a disabled route onto another one | 409, nothing written | `TestADisabledRouteDoesNotReplaceAnother`, `views-save-differs.txt` (`set-disabled-web-edit`, `tdis-multi-cf-b`) |
| Move, or a type change by an older app, onto a service another route uses | 409, nothing written | `TestAMoveDoesNotOverwriteAService`, `TestAnOldClientThatChangesTheTypeDoesNotTakeAService`, `views-save-differs.txt` (`dis-*-t1-*`), `views-agentedit-differs.txt` (`rnd-*-move`) |
| Delete without a type while the name has several, live or disabled | 409 `route_type_needed`, nothing deleted | `TestADeleteWithoutTheTypeIsNotGuessed`, `TestADisabledRouteOfAnotherTypeCountsToo`, `views-toggle-differs.txt` |
| The file the route is in | `originalConfigFile` on an edit, `configFile` on every other call. Another file in the ID, or no such route there: 404 (raw save on the Host: 409 `raw_file_unlisted`) | `TestTheSentFileIsTheFileOfTheRoute`, `tests/test_route_page_actions.py` |
| Edit with a bare ID and no `originalConfigFile` | One match in all files is the origin, several: 409 `route_file_needed`, none: 404. `configFile` is only the target. v1 looks in the target and overwrites or creates there | `TestEveryActionPicksOneLiveRoute` ("bare name ..."), `views-save-differs.txt` |
| Disabled route whose file is gone, one file left | The list names that file, and every action takes it for the stored key. Switched on with it, the route goes into that file. An edit that keeps name and file keeps the ID | `tests/test_route_page_actions.py` ("a route of an older file") |
| Move into a file that has another route with that name and type, live or disabled | 409, nothing written, no backup | `TestAMoveOntoAnotherRouteIsRefused`, `TestAMoveOntoADisabledRouteIsRefused`, `views-save-differs.txt` (`x-*-cross-hdr`) |
| Switching off a route when a disabled route of the same type has its id | 409, both stay | `TestSwitchingOffDoesNotReplaceASavedRoute`, `views-toggle-differs.txt` |
| Edit of a route its file no longer has | Saved as before, nothing is cleaned up by the old name | `TestAnEditOfARouteThatIsGoneCleansNothing` |
| Which file an ID means | One locator for every route action (`internal/routes/place.go`). Never another file | `placetable_test.go` here, in `internal/agentrole` and in `internal/agentsapi` |
| Disabled route in a delete | Only in the chosen file and on the chosen server | `TestADeleteStaysInTheChosenFile`, `TestADeleteStaysOnTheChosenServer`, `TestEveryStoredRouteCanBeRemoved` |
| Two config files with one name in different folders | A route switched off there keeps the full path as `configFile` | `TestARouteOfTwoFoldersGoesBackToItsFile` |
| Disabled route with an unknown type | Counts as another type in a delete without a type. `enabled=false` deletes it | `TestAStoredRouteWithAnUnknownTypeCounts` |
| Transport or headers middleware that a service or route in any file still uses | Stays | `samenamekeeps_test.go` |
| Backend edit of a disabled route on an agent, or beside a disabled route with the same name | Saved. v1 answers 200 and keeps the old backend | `TestABackendEditIsSaved`, `views-agentedit-differs.txt` ("the edit of a disabled route is saved") |
| Move between two names of one file | The route stays | `views-save-differs.txt` |
| Save that fails on an agent | Its rows in `manager.yml` are put back | `views-save-differs.txt` |
| Notifications file that cannot be set aside | A bind-mounted file is copied aside and history goes on; when no copy can be made the file is kept and writes are refused | `TestBindMountedNotificationsAreCopiedAside`, `TestFailedMoveAsideKeepsFileAndNoPlaceholder` (`internal/notify`) |
| Form on a page when a config file cannot be parsed | A message on the page with file, line and reason | `TestAFormDoesWhatTheFetchAnswerDoes`, `views-forms-differs.txt` |
| Bind-mounted `notifications.yml` | Written in place under the lock already held | `TestInPlaceWriteUnderTheCallersLock` (`internal/fileio`) |
| Large files with many templates or services | Linear time | `internal/yamlperf` |

## Differences from v1

| Case | v1 | Go |
|---|---|---|
| `CONFIG_DIR` scan | Cached 2 s per directory mtime; `router-names` uses the list from the last scan | Scans on every call |
| Traefik timeout | 3 s connect and per read | 3 s limits, whole request capped at 6 s |
| `monitor.json` missing, truncated or unwritable | The worker that runs the monitor answers from its memory (`checked_at` of its last pass) | No data (`routes: {}`, `checked_at: null`) |
| Header `X-Next-Page` with surrounding spaces | Not a page number | Spaces trimmed by Go's HTTP reader |
| Raw routes and `CONFIG_DIR` | Use the list from the worker's last scan (another route must refresh it) | Scan with the same 2 s cache as `/api/configs` |
| Raw save write failure after preflight (disk full, race) | 500 with `str(e)` naming `<file>.tmp.<pid>.<thread>` | 500 with the same `[Errno N] text: 'path'` form, Go's temp name |
| Agent `POST /api/configs` fails on the network during a toggle | 500 with the `requests` exception text | 500 with Go's error text (HTTP errors and redirects match v1) |

## Tests

| File | |
|---|---|
| `testdata/views.json.gz` from `testdata/gen.py` | 639 answers from the real v1 views (`internal/viewtest`): 15 config path settings x 6 fixture trees (files, hidden, own state, links, locked, empty), 37 router-name YAML files, 16 Traefik settings, 37 scripted Traefik answers (pages, 5xx, timeouts, partial pages, redirects, odd JSON and charsets), 40 router detail names, 31 `monitor.json` variants, 15 `agents.yml` variants, 3 `manager.yml` files that cannot be used (configs, router names, routers, health; session, API key, anon, bad key), callers and languages. Status, body, logs and every Traefik request (URL, `Authorization`, TLS verify, timeout) must equal v1 |
| `quote_test.go` | `quote(name, safe='@')`: no `/`, `?`, `#` left in the name; YAML plain-string rule |
| `internal/traefikapi` | Pages, `X-Next-Page` bytes, lone surrogates, charsets; real HTTP: redirect not followed, credentials only to the configured address and never logged |
| `internal/configpaths` | Path forms, directory scan, own state, directory symlinks |
| `testdata/views-list.json.gz` from `testdata/genlist.py` | 2414 answers from the real v1 `/api/routes` and `/api/routes/all`: the 18 upgrade fixtures (their `dynamic.yml` and the `disabled_routes`, `managed_middlewares`, `self_route` from their `manager.yml`) and 42 config shapes, each on a single file, `CONFIG_PATHS` with two files and `CONFIG_DIR`; Traefik up, down, timeout, slow, partial pages, 5xx, empty, odd and not-JSON answers; static config entry point middlewares (valid, broken, TOML, duplicate keys, wrong types, missing, refused, relative); odd `manager.yml` values; missing, locked, directory and symlinked files; callers and languages. Go must equal v1 or differ as listed. Traefik requests are compared without order because both fetch live routers in parallel |
| `internal/routes` | Builder vectors from v1 `_build_all_apps` and `parse_errors_from` (4615, see its README) |
| `testdata/views-raw.json.gz` from `testdata/genraw.py` | 3368 answers from the real v1 raw views, with every file and folder under the config folder after the request (config files, backups, mode bits, links). GET on every router of the 18 upgrade fixtures and the contract fixture (single file, two files, `CONFIG_DIR`, `CONFIG_DIR` holding `manager.yml`); 30 raw shapes (dependencies in the same and other files, warnings, service forms, templates in keys and values, comments, blank lines, block scalars, odd types); 1107 POSTs: unchanged saves of every shown router (with and without fingerprints), edits, renames, `{}`, shared definitions (unchanged, changed, confirmed, stale, read-only, renamed), copies, missing references, 50 user YAML shapes, 21 body shapes, target names and traversal ids, read-only and symlinked targets, backup pruning and names, git settings, callers and languages. Go must equal v1 or differ as listed |
| `testdata/views-agentedit.json.gz` from `testdata/genagentedit.py` | 2659 answers from real v1 for agent toggle off and on, delete, new, edit, rename, move, reference, clone and router names, with every agent request: 27 file shapes (templates in values, keys, comments, flow, folded and literal text; markers as text; CRLF; broken, list, scalar and duplicate-key files) on two files, one file (`single`) and a folder, plus 220 random files. Go must equal v1 or differ exactly as listed in `views-agentedit-differs.txt`. Nothing goes to v1 |
| `internal/routes/testdata/agenttext.json.gz` from `genagenttext.py` | 3307 agent texts loaded and dumped by v1: values, refusal and bytes |
| `race_test.go` | A v1 process edits the same file under `config_edit_lock` while Go raw saves run through the gate: no update is lost. Needs Python with the v1 requirements (`TM_PYTHON`; set but unusable fails the test) |
| `testdata/views-toggle.json.gz` from `testdata/gentoggle.py` | 4878 answers from real v1 with every file after the request and `manager.yml`: disable, enable from the result, delete and delete of the disabled route for every router of the 18 upgrade fixtures and the builder shapes (single file, two files, `CONFIG_DIR`); service in another file (moved, shared, templates), shared services, middleware and composite users; owned transports, TCP transports, `-backend-` children and ledger rows (`tp::`, `tcptp::`, `svc::`, agent prefixes) with and without protecting snapshots; 21 snapshot shapes; body, path, caller, settings and file system variants; agent fake server (`a1`, git agent, unknown) recording every request with 14 answer scripts, plus `router-names?server=`; every fetch delete again as a web UI multipart body (1396, token in the form) and 75 odd multipart shapes (boundaries, duplicate fields, file parts, charsets, sizes, part counts, line ends, header forms) on single and two files. Go must equal v1 or differ exactly as listed in `views-toggle-differs.txt` |
| `race_toggle_test.go` | v1 edits while Go toggles and deletes 30 routes each through the gate: no update lost, every snapshot kept |
| `testdata/views-save.json.gz` from `testdata/gensave.py` | 20278 answers from real v1 `/save` with every file after the request, `manager.yml` and every agent request: the 18 upgrade fixtures and the builder shapes (new, edit, rename, taken, TLS, headers, transports) on single file, two files and `CONFIG_DIR`; the pytest `/save` bodies; names, protocols, backend JSON, fields, ledgers, settings, callers, bodies and file system states; composites (51 shapes on plain, composite and mirroring files with and without ledgers, chains); moves (two files and `CONFIG_DIR`, ledgers, shared services, templates, unknown files, late 400s where nothing may be written, local and agent, one file reached through a symlinked folder); new files in `CONFIG_DIR`; clones (files, snapshots, templates); 18 disabled snapshot shapes with 12 edits; agent saves on a fake agent with 16 answer scripts (known, unknown, git and keyless agents, moves, clones, snapshots); 64 hostile texts in 13 form fields on four file shapes; TCP and UDP saves (91 TCP form shapes: rules, entry points, middlewares, TLS, passthrough, backends, ports, service references, transport TLS, SANs, versions, timeouts, PROXY protocol, error order; 18 UDP shapes) as new, edit, rename and move of plain, passthrough, shared, referenced and owned-transport routes with and without `tcptp::` rows on single file, two files and `CONFIG_DIR`, 33 TCP and UDP file shapes (with detach from a provider service), chains, disabled TCP and UDP snapshots, clones, agent saves, the upgrade fixtures and 64 hostile texts in 11 TCP fields; every fetch save again as a multipart body. Go must equal v1 or differ exactly as listed in `views-save-differs.txt` |
| `testdata/views-selfping.json.gz` from `testdata/genselfping.py` | 1054 answers from the real v1 self-route and ping views with every file after a save: 30 config shapes looked up by host on single file, two files and `CONFIG_DIR`; 19 entry point answers; 20 file shapes x new, full, delete; odd bodies, callers, settings, links, folders and modes; ping with fake DNS (24 refused and 12 allowed addresses, 32 odd URLs), 8 forwarded host forms, status codes, 9 failure kinds, 31 `Location` forms, pools. Go must equal v1 or differ exactly as listed |
| `selfroute_lock_test.go`, `selfroute_fail_test.go` | v1 and Go share the lock, no update lost; a failed write, remove or settings save answers 500 and frees the lock; FIFO, folder modes, no slot, relative settings path and a resolver changed during the wait |
| `race_save_test.go`, `race_move_test.go`, `race_tcp_test.go` | v1 edits and adds ledger rows while Go saves 30 routes, moves 25 routes between two files and saves 30 TCP and UDP routes with owned transports through the gate: no update and no ledger row lost. 25 agent saves next to v1 edits keep every ledger row (`TestAgentSavesKeepV1LedgerRows`) |

The reason of a listed difference is worked out from the files, `manager.yml` and the answer (`internal/viewtest/editdiff.go`), and must be the listed one. A refusal must not have changed any file.

Record again: `python -I contract/tools/record.py routesapi`, or one of them: `routesapi/gensave` ([contract/recorder](../../contract/recorder/README.md)).
