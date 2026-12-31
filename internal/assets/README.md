# assets

`GET /static/<path>` from the `static/` folder of the app, like Flask `send_static_file`. Public, also during a forced password change.

| | |
|---|---|
| Answer | `internal/sendfile`: `ETag`, `Last-Modified`, `no-cache`, one byte range, `304`, `412`, `416`. The file is streamed, not read into memory |
| Content type | `types.json`: the table of Python 3.11, the version in the image. Unknown endings (`.woff2`, `.yaml`) are `application/octet-stream`, as in v1 |
| `..`, `.`, double slashes in the path | Resolved first. A result outside `static/` is a `404` |
| Encoded once | Decoded by the server, then checked like the rest. Encoded twice: a file name with `%`, `404` |
| Backslash, NUL, folders, pipes, missing files | `404` |
| `sw.js` | Carries `Service-Worker-Allowed` with the base path, so that the worker may cover page loads. Only Firefox uses it |
| Links | Followed inside `static/`. A link to a place outside is a `404`. The image has no links there |

| Odd request | Answer |
|---|---|
| A file that exists but cannot be read | 404 |
| Names outside `A-Z a-z 0-9 _ . -` and space | Quoted in `Content-Disposition` like Flask |
| `.gz`, `.br`, `.svgz` and other packed files | `Content-Encoding` like Flask |
| Odd `Range`, `If-*` and date headers | `internal/sendfile` |

`/static/manifest.json` is a page with its own route: `internal/pages` (`static_manifest`).

Unknown addresses, wrong methods, double slashes and `OPTIONS` have no view: `internal/gate/plain.go` answers them.

| Tests | |
|---|---|
| `testdata/views.json.gz` from `testdata/gen.py` | Answers of v1, 21 different on purpose in `views-differs.txt`: files, paths, conditions, callers, `BASE_PATH`, language prefix, hosts, schemes, plain errors |
| `types.json` from `testdata/types_gen.py` | The types of Python 3.11 |
| `assets_test.go` | Nothing outside the folder, files closed, large files in pieces |
