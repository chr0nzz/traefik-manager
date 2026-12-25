# staticedit

Edits Traefik's static config as text: the section editor, the trusted IPs preview and the checks before a save. It takes the text, returns the new text and never opens a file.

| Function | v1 |
|---|---|
| `Apply` | `POST /api/static/section`: entry points, resolvers, plugins, api, log, providers, observability, system |
| `TrustedIPs` | `POST /api/static/trusted-ips/preview` |
| `Install` | The static part of `POST /api/plugins/install` |
| `Check` | Plugin renames, removed plugins and HTTP/3 port warnings of `POST /api/static/config` |
| `Parsed` | The `parsed` value of the answers |

Text is written in the static format of `internal/yamlrt` (width 80, list items at the indent of their key).

## Rules in detail

| Case | Rule |
|---|---|
| A provider with invalid YAML | 400 with the reason. The same for text or a list instead of settings, and for YAML that cannot be read |
| Renaming an entry point, resolver, plugin or provider onto a name that is in use | 409 |
| A block written in another case, such as `entrypoints:` | The block in the file is edited |
| `permanent: false`, `scheme` and `priority` of a redirect | Kept |
| Text or a list as static config | 400 |
| `entryPoints:`, `providers:`, `certificatesResolvers:` or `experimental:` without a value | Filled in |

## Files ruamel writes in another way

Tags, merge keys, dates, special numbers, `\r`, comments inside a flow value: a second attempt on typed values (`text.go`), written with `yamlrt.Patch`. Only the lines of changed values differ. Not safe: 409 with line and reason. A text nobody can read: 409, or 400 when it is the text to be saved.

## Odd input

| Input | Answer |
|---|---|
| Fields of the wrong kind (`data` as text, `section` as a list), digits outside ASCII, `1_0` as sample rate | 400 with the field |
| A file no way of writing keeps whole | 409 that names the file |

## Tests

`testdata/gen.py` (`--check`) runs the real v1 views on 44 files (`docs.py`: fixtures, docs examples, comments, quotes, anchors, empty blocks) with every edit of `edits.py`: 6,940 cases in `vectors.json.gz`. `rules_test.go` covers the rules above.
