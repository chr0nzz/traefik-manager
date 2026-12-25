# pages

The HTML pages in Go. It answers `GET /` and `GET /static/manifest.json`. The sign-in pages are answered by `internal/signin`, setup and reset by `internal/setup`.

## Templates

| | |
|---|---|
| Source | `internal/pages/templates/`, edited by hand. They began as v1's Jinja templates |
| Read by | The program, Tailwind (`static/css/tailwind.input.css`), the text extractor (`scripts/i18n`), the page tests |
| A new value in a page | A field in the page struct |
| A new or changed text | `make i18n-extract` |
| Macros, `{% set %}` blocks | Own defines in the same file: `sections/lang_menu.html#field`, `index.html#confirm_word` |

| In a Go template | |
|---|---|
| `$.Field` | Always `$`, never `.`: a loop changes `.` |
| `t`, `tp`, `tag`, `captured` | `internal/i18n/pagetext`, the only place that makes trusted markup |
| `json` | A Go value as JSON, right in a script, a handler and an attribute. `json (json x)` is a string that holds JSON |
| `args` | The arguments of a macro. The page is `$.Page` in there |

## Make a page

```go
page := pages.NewSignIn(a.Pages.Common(c, settings), message)
page.Flashes = c.TakeFlashes()
page.Next = next
return a.Pages.Reply(c, page)
```

| Struct | Page |
|---|---|
| `Index` | `/` |
| `NewSignIn` | `/login`. The only signed-out page that shows, and so removes, flash messages |
| `NewCode` | `/login/otp` |
| `NewForceChange` | `/force-change-password` |
| `NewSetup`, `NewReset` | `/setup`, new and after `reset-password` |

| Rule | |
|---|---|
| One `Pages` for the program | It keeps the parsed templates. `internal/launcher` makes it |
| `Common` | `settings` is the loaded `manager.yml`, for the theme. Call it in `Serve`, not in `Decide`: it creates the CSRF token in the session |
| Types | Numbers and booleans stay what they are, a list for a script is never `nil` when v1 shows `[]` |
| `Reply` | Renders into a buffer. An error is logged and answers a plain 500 page |
| Redirects | `gate.Redirect(address)`, the answer of Flask's `redirect`. `pages.URLFor(c.ScriptRoot(), "login")` is `url_for`: base path and language prefix included |
| Flash | `c.Flash("error", text)`, `c.TakeFlashes()` in `internal/gate`, the form Flask writes |

## Odd requests

| Request | Answer |
|---|---|
| `/` when Traefik answers oddly | The page, with the reason in the list, as `GET /api/routes` |

## Differences from v1

| | v1 | Go |
|---|---|---|
| Characters in scripts and attributes | `é`, `'` | The same characters, written directly or as another escape |
| `BASE_PATH` with quotes, `<` or `>` in an address | As they are | `%27`, as browsers send them |
| HTTP answer of the manifest | With spaces and line breaks | Without |

## Speed

16 languages: 17 ms and 2.7 MB each, on the first page in that language. The index: 9 ms. Measured with `go test -bench . ./internal/pages`.

## Tests

| Test | |
|---|---|
| `TestPagesLikeV1` | The recorded index and manifest cases through the gate. Where v1 shows its template marker, Go shows the real name |
| `TestIndexPagesFromTheirData` | Every index page, also those, with the values read out of the page of v1 |
| `TestSignInAndSetupPagesFromTheirData` | Every sign-in, code, forced change, setup and reset page, the same way |
| `TestHostileValuesStayValues` | Eight hostile texts in every value: same tags, same attributes, only strings differ in scripts |
| `TestManyLanguagesAtTheSameTime` | All languages from many requests at once |
