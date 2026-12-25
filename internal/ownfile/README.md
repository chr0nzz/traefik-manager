# ownfile

Traefik Manager's own state files as JSON content under their old names. Traefik's YAML files never use this package.

| Call | |
|---|---|
| `Parse(blob)` | Reads JSON, any YAML v1's loader reads, and hand edits. `Doc.Form` is `Blank`, `JSON`, `YAML` or `Edited`; `Doc.Duplicates` when a key was given twice (last value wins) |
| `NewV1Reader(size).Parse(text)` | Reads exactly what v1's loader accepts, with a reason and line for the rest. For `manager.yml` and shown static files |
| `ParseConfig(text, room)` | Reads a Traefik config file like ruamel's round trip loader: unknown tags kept as text, first of two equal keys wins and is reported |
| `Marshal(v)` | The stored form. Same bytes as `testdata/ownform.py` `dumps`, a second writer for the tests |
| `File.Read()` | `Parse` of a regular file up to 32 MiB. `*UnreadableError` when nothing can read the content |
| `File.Write(v)` | Atomic write. The first write over a file that is not JSON keeps a backup. Refuses to replace a file it cannot read |
| `File.WriteJSON(v)` | As `Write`, but an error where `Write` would keep YAML |
| `File.Convert()` | Stores a YAML or edited file as JSON, with the backup. Leaves JSON, empty and missing files alone |

The caller holds the lock of its file. Set `Locked` when that lock is `fileio.Lock(Path)`, so a bind-mounted file is written in place without waiting for its own lock. Set `Private` for files with secrets: the file and its backup get at most mode 600. Set `Owner` when root writes a file of another user: the file and its backup keep the owner.

## Stored form

| Rule | |
|---|---|
| Layout | One key per line, two spaces, keys in their order |
| Text | U+007F to U+FFFF as `\uXXXX`, characters above U+FFFF as they are (ruamel splits JSON surrogate pairs), a lone surrogate becomes U+FFFD |
| Numbers | Infinity as `1e999`, NaN as `null` |
| Dates, `!!binary` | Text, as Python `str()` shows a date |
| Keys | Text. `5: a` is stored as `"5": "a"` |

## Reading

| Step | |
|---|---|
| 1 | Strict JSON (a BOM is skipped) |
| 2 | YAML: a port of ruamel.yaml 0.19.1's safe loader, so everything v1 reads is read with the same values: tags, directives, tabs, NEL, LS, PS, `:` at the start of a flow value, dates, merges |
| 3 | A JSON object with hand edits: lines without a comma, YAML lines in the object, YAML lines after the closing brace |

| Read here, refused by v1 | Value |
|---|---|
| Duplicate keys, several `<<`, several documents of maps | Last value wins, `Duplicates` is set |
| Unknown tags, `=`, a date or number that does not exist (`2026-13-01`) | The text |
| Maps and lists as keys | Their JSON as text |

| Refused | |
|---|---|
| Not UTF-8, control characters, broken YAML, an unclosed object | `*UnreadableError`; the caller decides, never defaults |
| More than 1,048,576 values, 1,000 levels, aliases or merges that expand past twice the file size plus 1,048,576 values | Bounded memory |

## Backup

`<file>.before-json` with the mode of the old file, then `-1` to `-99`.

| | |
|---|---|
| Written | To a temp file beside it, synced, then given its name with a hard link, else a rename that replaces nothing, else a new file. The folder is synced |
| Skipped | Only when a copy with the same bytes exists |
| Something else under the name (another copy, a cut file, a link, a folder) | Never changed or followed, the next free name is used |
| No free name | No conversion, saves stay YAML |
| No copy possible | No conversion, saves are refused |
| A file laid down with plain secrets at every start | A new copy each time, the encrypted form never has the same bytes |

## Stays YAML

`Convert` and `WriteJSON` refuse. `Write` saves as YAML without a copy, or as JSON with one when v1 could not read the YAML either:

| | |
|---|---|
| The JSON form cannot be read by v1 | A key of more than 1,024 characters in the stored form, more than 400 levels |
| The JSON form is over the read limit | `File.Max`, 32 MiB without one, 16 MiB for `manager.yml` |

## Tests

| File | |
|---|---|
| `testdata/load.json.gz` from `testdata/gen.py` | 32,960 texts read by real ruamel.yaml: scalars in 15 positions, block text, structure, notification files as older v1 versions dumped them (5 dumpers, 550 messages with control characters, surrogates and line separators), 30,000 random texts. Go gives the same JSON for all 11,542 that v1 reads. The generator also checks that v1 reads every stored JSON form back unchanged |
| `TestTheStrictReaderAcceptsExactlyWhatV1Accepts` | The same 32,960 texts: accepted when v1 accepts them, refused when v1 refuses them |
| `ownfile_test.go` | Forms, hand edits at every line, limits, every old file kept, modes, links at the backup name, unreadable files left alone |
| `backup_test.go` | Which copies count, no free name, what stays YAML, owner (needs root, CI runs it with `sudo`) |
| `internal/yamlperf` | Time and memory grow in step with the input |

## Known limit

A file that is JSON already and gets a key of more than 1,024 characters is saved as JSON. Go reads it, v1 does not.
