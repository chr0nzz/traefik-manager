# yamlrt

YAML round trip with the same bytes as v1 (`ruamel.yaml` with `preserve_quotes`, indent 2/4/2, width 4096).

| Function | v1 equivalent |
|---|---|
| `Parse` | `config.yaml.load` after `sanitize_go_templates` |
| `Doc.Bytes`, `Doc.BytesWith` | `config.yaml.dump`, then the templates put back |
| `Marshal` | `config.yaml.dump` of plain data (`manager.yml`, `agents.yml`, templates) |
| `Doc.Set`, `Delete`, `Append`, `RemoveAt` | Assigning, deleting and appending on `CommentedMap` and `CommentedSeq` |
| `Doc.Replace`, `CarryNotes`, `TakeNotes` | A map or list put in place of another value keeps the comments of its key; one that moves under another key takes its own along |

Parsing uses `go.yaml.in/yaml/v3` with one patch (`third_party/goyaml/PATCHES.md`): `?` inside a value in `[...]` or `{...}` does not end the value, as in ruamel. Comments, blank lines and comment columns are read from the source lines and attached the way ruamel attaches them. The writer is a port of ruamel's scalar analysis and writers.

## Kept from ruamel

| Behaviour | |
|---|---|
| Comments and blank lines | Kept with the entry before them. After a flow value or an empty value, kept with the next entry. After a key with an end-of-line comment, kept with the key |
| Deleted then re-added key | Gets its old end-of-line comment back |
| Replaced value | A quoted, literal or folded string keeps its style when replaced by a string |
| `{}` and `[]` | Turn into block style when filled. A flow map or list that had items stays flow |
| Folded text (`>`) | Line breaks kept where they were |
| Anchors | Kept on scalars. Kept on maps and lists only while something refers to them |
| Duplicate keys, tab indentation | Refused |

## Gate

`testdata/gen.py` writes what ruamel produces. The Go tests compare byte for byte:

| Set | Cases |
|---|---|
| Round trips: every upgrade fixture file, contract fixture, spike files, edge cases, 400 random documents with comments | `golden/*.rt.yml` |
| Edits on those: set, add, delete, re-add, append, remove, 21 awkward strings | `ops/*.json` |
| Fresh data: fixture settings and 300 random values | `values/*.json` |

## Static config format

`ParseStatic` and `NewStatic` write what v1's static config editor writes: plain `YAML()` with `preserve_quotes`, width 80, list items at the indent of their key. No template handling. `Doc.OddNotes` is true when a comment or blank line sits inside a flow value, or between a key and a value on the next line: ruamel moves those, callers use the text way (`Patch`) then.

`testdata/genstatic.py` (`--check`) writes `golden-static.json.gz`: the documents above, 700 random ones with long text, 2,800 edits and 900 fresh values.

## Known differences

| Input | v1 | v2 |
|---|---|---|
| Lists inside lists, and empty list items, with comments | Some comment placements differ | |
| Multi-line keys with comments | Comment placement differs | |
| Lines longer than 4096 characters | Wrapped | Not wrapped |

## State files

Traefik Manager's own files are JSON (`internal/ownfile`). Config files double-quote any string with U+0085, U+2028 or U+2029, as v1's `_BreakSafeRepresenter`. Checked against `testdata/golden.json` (`breaks-*`).

## Text edits

`ParseSource` reads a file for edits of single entries (`internal/routes` raw editor). It keeps every line as it is.

| | |
|---|---|
| `Source.Section`, `Entry` | Line ranges of the entries of a block map, with their comments |
| `Edit` | Replaces line ranges; line ends, BOM and a missing last line break stay |
| `Unfold` | Writes a `{ }` map as an indented one |
| `Comments` | Every comment with its line, never text inside quotes or block text |
| `Comparer` | Compares values and tags with aliases resolved, with a limit |
| `Values` | The typed values of a file, aliases and merge keys resolved |
| `Patch` | Old values and new values in, new text out: only the lines of changed values differ |
| `Problem` | What is wrong and on which line: syntax, characters, second document, repeated key, template over two lines |

## Patch

Used by every edit in `internal/routes` and `internal/staticedit` that the ruamel way cannot do.

| Rule | |
|---|---|
| Changed value | Its own lines, down to one key or one list item. A quoted value keeps its quotes, a comment behind it stays behind it |
| Renamed entry | One entry gone and one new in the same map: the old one is changed in place |
| `{ }` and `[ ]` | Written again on the same line. Comments inside move above |
| Alias or merge key | An alias whose value changes is written out. A key from a merge is overridden. Removing one is refused |
| Anchor used elsewhere | A change of its value is refused with the line of the other use |
| New text | Line breaks and other unusual characters are escaped inside double quotes, so a value never becomes a key |
| Check | The new text is parsed again. Every value must be the wanted one, every comment and anchor of an entry that stays must be there. Otherwise nothing is given back |

`TestPatchRandomEdits`: 30,000 random edits, every line of another entry must stay.

## Templates

`SanitizeTemplates` hides each `{{ }}` behind a marker before the YAML is parsed, `Restorer` puts them back in one pass. Text in the file that looks like a marker (`__TM_TEMPLATE_0__`) gets a marker of its own, so it stays text.
