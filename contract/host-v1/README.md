# host-v1

The code of the last v1 host (1.17.1), packed, for tests only. The recorded answers of v1 are made from it. Never in an image, never in a release (`contract/` is in `.dockerignore`).

| | |
|---|---|
| What is in it | `app.py`, `core/`, `templates/`, `gunicorn.conf.py`, `requirements.txt`, `static/api.html`, `static/openapi.yaml`. No translations: tests use `internal/localetest` |
| Which commit | `python -I contract/tools/host_v1.py --check` (also in CI): checksum of the packed file, every file compared with the commit |
| Take another one | `python -I contract/tools/host_v1.py --refresh <commit>`, then `python -I contract/tools/record.py` |
| Look at it | `python -I contract/tools/host_v1.py --unpack` prints a folder in `~/.cache/traefik-manager-v1` |
| Licence | GPL-3.0, as the rest of this repository |
| Never | Unpack it here: dependency and code scanners must not see v1. The check fails |

## v1 and differences on purpose

The recorded answers are those of the released v1.17.1, without a patch. Where v2 answers otherwise on purpose:

| | |
|---|---|
| `<name>-v2.json` beside a recording | Only the fields that differ, with the case and a reason. The Go test takes them instead of v1's, and fails when v1 has the same value (`internal/viewtest/decided`) |
| `<name>-differs.txt` beside a recording | Cases whose reason the Go test works out itself (`internal/viewtest`) |
| Notifications, groups, templates, agents | v1 writes YAML, v2 JSON. The Go tests compare the values, the JSON form and the backup (`internal/ownfile/v1form`) |
| `v2_only` in `contract/cases` | Answers only v2 gives |

| What v2 changed | Where it is tested |
|---|---|
| Own files as JSON | `v1form` |
| Range bans: scope `Range`, refused texts | `crowdsecapi/testdata/views-v2.json` |
| Unknown agent: 404 | `routesapi/testdata/views-*-v2.json*`, `v2_only` |
| Two routes of one name with other protocols | `routesapi/testdata/views-toggle-v2.json.gz`, `views-agentedit-v2.json.gz`, `v2_only` |
| Static config: this address saves the Host only | `staticapi/testdata/config-v2.json`, `v2_only` |
| Logins in addresses | `secreturl/testdata/vectors-v2.json.gz`, `settingsapi/testdata/origin-v2.json` |
| Paths for the log and the database | `monitorpaths/testdata/paths-v2.json.gz`, `logsapi/testdata/views-v2.json` |
| Notification types and length | `notifyapi/testdata/views-v2.json.gz` |
| Log line about proxies | `toolsapi/testdata/views-v2.json`, `assets/testdata/views-v2.json` |
| Log line for `templates.yml` | `middlewaresapi/testdata/views-v2.json` |
| Narrow list of trusted proxies | Generators set the list, `launcher/testdata/start-narrow.json` for the log |
| New agent error codes | `agenterrors/testdata/vectors-new.json` |
| Sign-in script of git that also works for 1.17.0 | `internal/gitbackup` `TestBranchVectorsMatchV1` |
| Changes in the pages | `internal/pagecorpus` `withDecided` |
| Launcher, start owner, monitor owner | Not in any recording |
