# configpaths

The dynamic config file list, like v1 `env.CONFIG_PATHS` after `env.refresh_config_paths()`.

| Environment | List |
|---|---|
| `CONFIG_DIR` (stripped) | Every `*.yml` and `*.yaml` below it (hidden names and directories skipped, Traefik Manager's own files left out), sorted; `CONFIG_DIR/dynamic.yml` when none |
| `CONFIG_PATHS` (stripped) | Comma list, each entry stripped, empty entries dropped, order and duplicates kept |
| `CONFIG_PATH` | Taken as is; `/app/config/dynamic.yml` when unset |

`glob.go` is a port of Python `glob` with `**`: wildcards, relative folders, `//`, `.`, `..`, linked folders, names that are not UTF-8. The launcher works in the program folder, so a relative path means the same file as in v1.

| Different from v1 | |
|---|---|
| A folder linked into itself | Each file once |
| `CONFIG_PATHS` without an entry (`,`) | `CONFIG_PATH` |
| More than 200,000 entries | `Current` returns `false`: no list is better than a part of one |

Go scans on every call; v1 caches a scan for 2 s per directory mtime. Tests: `testdata/gen.py`, 700 folder trees with 7,702 patterns through Python's own `glob`.
