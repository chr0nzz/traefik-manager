# providers

Provider tabs, like v1 `core/providers.py` and the two writers in `core/monitor.py`. The `traefik` check of `internal/monitor` calls it. No route.

| Go | v1 |
|---|---|
| `TabFor`, `TabsFromOverview`, `TabsFromRouters`, `NewlySeen` | Same names in `core/providers.py` |
| `Label` | `TAB_LABELS` |
| `Tabs.Host` | `_enable_host_provider_tabs`: `visible_tabs` and `provider_tabs_seen` in `manager.yml` |
| `Tabs.Agent` | `_enable_agent_provider_tabs`: the same two fields of one agent in `agents.yml` |

| Rule | |
|---|---|
| Names | Only names in the fixed table count. Other names never reach a file or a message |
| Files | One read and write under the lock of the file, only when a tab is new. The same provider list opens no file |
| Turned off by the user | Stays off: the tab is in `provider_tabs_seen` |
| File that cannot be read | Not written, tried again next time |
| `providers` in the overview is a number or `true` | No tabs |

`TabsFromRouters` is for the setup wizard.

Tests: `testdata/vectors.json.gz` from `gen.py`, `testdata/write.json.gz` from `genwrite.py` (400 files, 3 overviews each, same bytes as v1), `enable_test.go` with `share_v1.py` (v1 and Go on the same files at the same time).
