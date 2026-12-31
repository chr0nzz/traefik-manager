# routes

Route list builder, a port of `core/routes_build` (`_build_all_apps`, `_build_apps`, `disabled_app`, `_build_middlewares`, live TLS and rules, external routes) and `core/config.parse_config_file`.

| Function | |
|---|---|
| `ReadFile`, `ParseText` | Read and parse one dynamic config file like `parse_config_file` / `parse_config_text`: `{{ }}` templates kept out of the YAML and put back in values, empty sections, malformed sections dropped, duplicate keys (first wins, error text `while constructing a mapping`) |
| `ParseConfig` fallback (`parsewide.go`) | Files the first way cannot read: every YAML form v1 reads. Broken files: `Error` with the line. Only for showing, edits have their own loader |
| `Build` | Apps and middlewares from parsed files. Files come from the host or from an agent's `/api/configs` (`ParseText`) |
| `EntryPointMiddlewares` | `_entrypoint_mw_map` on the static config |
| `CollectServices`, `SelfRouteName` | `_collect_file_services` |

| `RawGet`, `RawSave` | `api_route_raw_get`, `api_route_raw_save`: route YAML with its dependencies (`_add_route_dependencies`), fingerprints, reference warnings; save with the rename, copy, read-only, stale, missing reference and shared definition checks, shared definition writes, backups. `RawSave` plans everything first and writes only in `Commit` |

Python semantics are kept on purpose (truthiness, `or` defaults, `str()`, iterating strings and maps). The list shows every value (`show.go`); entries in Traefik answers that are not objects are left out. Edits have two ways to write: see below.

| Limit | |
|---|---|
| File size | 16 MiB, a bigger file is named as too large |
| Request memory | One budget per request over every file read (list, raw view, raw save, user text, agent replies): 2 per raw byte, 512 per YAML node counted by `yaml.CountNodes` before any tree is built, 512 per extra value from aliases, restored template bytes. Over 256 MiB: lists name the file as too large and skip further files over 64 KiB, edits answer 409 |
| Nesting | 100 levels |
| Values | 2 per input byte plus 1 Mi, alias expansion counted |
| Work | Linear in the file: key lookups and comment checks are indexed |

## Tests

| File | |
|---|---|
| `everyentry_test.go` | Every route of every fixture and shape switched off, on, deleted and saved as text: other lines stay, values equal the way like v1 |
| `savetext_test.go` | 37 hostile texts in every form field of HTTP, TCP and UDP routes: always a value, never a key |
| `editwrite_test.go` | File changed meanwhile, failed second write, links, owned parts |
| `testdata/vectors.json.gz` from `testdata/vectors.py` | 4615 v1 answers of `_build_all_apps` + `parse_errors_from` with settings, Traefik answers and static config injected: 76 config shapes (`testdata/shapes.py`, every router, service, transport, TLS, middleware and comment shape in the list tests, plus odd types), the 18 upgrade fixture files, 1500 seeded random mutations; single file, two files, `CONFIG_DIR`; with and without external routes, live TLS, disabled routes and the ownership ledger. Go must equal v1 byte for byte where it answers, answer every case (`testdata/undecided.txt` is empty) and differ exactly in `testdata/differs.txt`, each with a reason the test checks (`go test -run TestVectorsMatchV1 -update` rewrites it; review the diff) |
| `testdata/vectors.json.gz` (`static`) | 18 static configs through v1 `_entrypoint_mw_map`: valid, gaps, wrong types, duplicate keys, empty, broken, TOML (the last two have no entry points) |
| `hostile_test.go` | Missing, directory, locked, non-UTF-8, FIFO, oversize, deep, alias bomb, BOM, multi-document, tags; 20000 routers, services and middlewares in about a second |

## Edits

Every edit (`EditEnv.attempt`) runs its planner up to twice. Nothing is written before the plan is complete.

| Way | When | Writes |
|---|---|---|
| Like v1 | Files ruamel and Go write the same | The whole file, byte for byte as v1 |
| As text (`edittext.go`, `yamlrt.Patch`) | The first way stops: comments in an edited section, anchors, aliases, merge keys, tags, dates, BOM, CRLF, templates in names, marker text, line breaks in a form value, very large numbers | Only the lines of changed values |

| Outcome | |
|---|---|
| Switching a route on whose name is live in the same protocol, in any config file (`liveTwin`) | 409, names the file, nothing written. A file that cannot be read, on the Host or named by the agent: 409 `raw_name_unchecked`, also for a new route or a new name. A file with broken YAML is skipped: Traefik does not load it either |
| Several routes with one ID, no type sent (`routetype.go`) | 409 `route_type_needed`, nothing written. An edit whose `protocol` is one of them takes that one. A raw save with the route under the first of them takes the first |
| Not safe | 409 with `code`, `params` (file, line, name) and the text as `message` and `error`. Codes: `internal/agenterrors/raw.json`, `disabled_copy_odd`, `agent_one_file` |
| Section or entry of another type than Traefik wants | 409 `raw_section_form` with its line |
| Odd request body | `BadInput` (`badinput.go`): 400 with what is wrong, nothing written |
| `backendsJson*` that is no JSON object, or whose `servers` hold nothing usable | 400, nothing written (`TestBackendsThatCannotBeReadAreNotDropped`). Odd rows beside usable ones are left out |

| Write (`editwrite.go`) | |
|---|---|
| Changed on disk since the read | 409, nothing written, also not `manager.yml` |
| Second file fails | The first one is put back |
| Link | Followed. Refused when it leads to one of TM's own files |

| Saved copy of a disabled route | |
|---|---|
| `source` | The lines of the route and its service, when they hold templates, comments, anchors or tags. Used when the route goes on again and its values are still those of `router` and `service`. v1.17.1 ignores the key |

| Owned parts | |
|---|---|
| `<route>-backend-N` | Goes only with a `svc::` row that names this parent, and when nothing else uses it |
| `<name>-transport` | Goes only with its `tp::` or `tcptp::` row and when unused. The row goes too |

## Raw editor

`RawGet` and `RawSave` serve the host and the agent. They take a `RawEnv` (config files, `CONFIG_DIR`, own-state and store checks, backup folder and count, clock, loggers, translations, disabled routes) and never read process state.

| `RawReply` | |
|---|---|
| `Outcome` | `RawShown`, `RawSaved`, `RawNotFound` or `RawRefused` |
| `Code`, `Params`, `Reason()` | Set for every answer that is not shown or saved. `Reason()` is the English text. Codes and texts: `internal/agenterrors` |
| `Status`, `Body` | The answer of the host, with the text in the caller's language. Answers v1 also gives have v1's body, new refusals add `code` and `params` |

| Two ways to write | |
|---|---|
| Like v1 (`rawsave.go`) | Plain files: the whole file is written again, byte for byte as v1 does |
| As text (`rawtext.go`, `rawplan.go`, `yamlrt.ParseSource`) | When the first way stops: comments or blank lines at an edited entry or in the text, anchors, aliases, tags, merge keys, CRLF or BOM, marker text, templates in keys, links. Only the lines of the edited entries change |

| Text way | |
|---|---|
| Entry | From the comment lines directly above its key, at the same indent, to its last line, with deeper comment lines after it. The view shows exactly that |
| Same entry | Same values, tags, anchors and comments: its lines stay as they are, also when only the layout of the text differs |
| Place | A changed entry stays where it is. A renamed one takes the place of the old one. A new one goes after the last entry of its section, with the indent of the file |
| Comments elsewhere in the text | Move above the next entry, or below the last one |
| Emptied section | Its key line goes, comments in it stay |
| `{ }` around the entries | Written out as an indented list first. Refused with a comment inside |
| Alias in the text | Means the anchor of the file |
| Check before the write | The new file is parsed again: every other value and every comment must still be there, and each edited entry must be what the text says. Otherwise the save is refused |

| Rule | Test |
|---|---|
| A save without the service section keeps a service that another route, service, error page or disabled route uses, or when a config file cannot be read to check | `TestSharedServiceSurvivesASaveWithoutIt` |
| A save without the service section keeps the service that the route in the text still names | `TestNamedServiceStaysWithoutItsSection` |
| A route name that is taken in the same protocol, in any config file or by a disabled route of the Host (`TestTheNameOfADisabledRouteIsTaken`), is refused. An agent does not know the Host's disabled routes: nothing is lost there, switching the old one on is refused while the name is live. So is a new name while a config file cannot be read | `TestTakenRouteNameIsRefused` |
| A changed middleware, transport, TLS profile or service that other routes use asks first, also in the route's own file (`sharedHere`) | `TestADefinitionOthersUseInTheSameFileAsks`, `TestIndirectUsersCount`, `TestTheDefaultProfileIsUsedByRoutesWithoutTheirOwn` |
| A failed write names the file and the reason, the full path is only logged | `TestFailedSecondWriteIsUndone`, `TestFailedBackupHidesItsFolder` |
| Only listed `.yml` and `.yaml` files: no certificate store, no new file by name | `TestOnlyListedYAMLFiles` |
| Text that is not part of a route (`tls.certificates`, other top keys) is refused | `TestTextThatWouldBeLostIsRefused` |
| A route of the same name in another protocol stays | `TestSameNameInAnotherProtocolStays` |
| `service: name@file` shows and keeps the service as `name` | `TestServiceWithProviderSuffixIsNotRenamed` |
| A link is followed, the owner is kept when possible | `TestLinkIsFollowed` |
| A file changed on disk during the save is kept, a failed second write undoes the first | `TestFileChangedBeforeTheWriteIsKept`, `TestFailedSecondWriteIsUndone` |

Users of a definition (`using.go`), for the question and the names in it:

| Used by | Counts for |
|---|---|
| Router | Its middlewares, service and TLS profile |
| `chain`, also in another chain | The middlewares in it |
| `errors`, `tap` | Their service |
| Weighted, mirroring, failover, highest random weight services | Their children, and the transports of those |
| Entry point of the static config | Its middlewares and TLS profile, for every HTTP route on it |
| TLS without a profile | `default`, also when the save adds that profile |
| Disabled route (Host only, an agent does not know them) | As a live one |
| Route of another provider, from the Traefik API | Middlewares. Asked only when no route of the files uses it |
| A route with a reference that is no text, a file that cannot be read | Might use anything: asks. A file with broken YAML does not count, Traefik does not load it |

The service goes only when the text leaves it out, no route in the text names it and nothing else uses it.
