# sendfile

Answers for one file like Flask `send_file` (Werkzeug 3.1.8, `conditional=True`). Used by `internal/toolsapi` (`/api`), `internal/dashboardapi` (icons) and `internal/assets` (`/static/`).

| Function | |
|---|---|
| `Open(path, max, ctype)` | Regular files only, no symlink followed, size limit |
| `Answer(request, file, maxAge, now)` | `ETag` (`mtime-size-adler32 of the path`), `Last-Modified`, `Cache-Control`, `Expires`, `Accept-Ranges`, `Content-Disposition`, one byte range, `304`, `412`, `416`. `maxAge` `NoMaxAge` is Flask's default (`no-cache`) |
| `Plan(request, info, maxAge, now)` | The same answer from size and time only, with the part of the file to send. For files that are streamed |

`Answer` and `Plan` return `false` for:

| Request | Why |
|---|---|
| `Range` that is not `<unit>=<digits>-<digits>` items | Werkzeug reads some of them |
| `If-Modified-Since` or `If-Range` date that is not `Wed, 17 Dec 2025 19:33:20 GMT` from 1970 on | Python's mail date parser reads many forms |
| `If-Range` that is neither such a date nor one quoted tag | Same |
| `If-None-Match` or `If-Match` with commas inside a tag, empty items or text after a tag | Werkzeug's own tag pattern |
| A file name outside `A-Z a-z 0-9 _ . -` and space | `Content-Disposition` quoting |

Kept from Werkzeug: `If-Match: *` answers `412`, more than one range answers `416`, `If-Range` compares without the weak mark.

Tests: `testdata/sendfile.json.gz` from `testdata/gen.py` (3,755 real Flask answers with Werkzeug 3.1.9, all equal), `Open` on links, folders and pipes.
