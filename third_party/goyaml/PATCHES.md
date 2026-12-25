# Local patches

Copy of `go.yaml.in/yaml/v3` v3.0.6 (MIT and Apache 2.0, see `LICENSE` and `NOTICE`), used through a `replace` in the root `go.mod`. Test files are left out.

| File | Change | Why |
|---|---|---|
| `scannerc.go`, `yaml_parser_scan_plain_scalar` | `?` no longer ends a plain scalar inside `[...]` and `{...}` | YAML 1.2 rule, as in ruamel.yaml (v1). `{path: /health?full=1}` and `[web?x]` are read as one value. `?` at the start of a flow item is still the key indicator, as in ruamel |
| `count.go` (new file) | `CountNodes(in, limit)` runs the event parser without building nodes and counts documents, scalars, sequences, mappings and aliases, stopping past `limit` | Lets the routes code charge the request memory budget before a node tree is built |

`govulncheck` does not look at a replaced module, so `scripts/audit-patched-yaml.py` checks the upstream version named above in `audit.yml`. It must be the version in `go.mod`.

To update: copy the new upstream version over this folder, reapply the changes above, run `go test ./internal/...`.
