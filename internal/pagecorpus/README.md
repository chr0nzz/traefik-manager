# pagecorpus

What the v1 page views answer, recorded, and a compare that says whether another page is the same document. Tests only: no program imports this package.

| | |
|---|---|
| Record again | `python -I contract/tools/record.py pagecorpus`. For new translations in the pages, first `python -I internal/localetest/frozen.py` |
| Check | The same with `--check` |
| What v2 changed in the pages | `withDecided` in `corpus.go` puts it into the pages of v1: the place for a refusal in the YAML editor, the id of a route, the type of a middleware in its delete button, the box for `http` OIDC addresses, the place of the static config banner, the TCP timeouts below each other on a phone, the plural of Domain, the message of the sign-in page to the page that asked for a new sign-in |
| The look | `look.go`: blue became the accent colour in the pages of v1, the old theme switch is taken out of them, the Customize panel and its scripts are taken out of ours. The lines that end open forms when the server changes are put back to those of v1; `tests/test_route_page_actions.py` checks them. `internal/pages/customize_test.go` and `scripts/test_look.mjs` check those |
| Translations | From the frozen copy in `internal/localetest`, on both sides. A change in `locale/` does not touch the corpus |
| Needs | Node and acorn for the compare: `make i18n-tools`. Without them the tests are skipped, with `TM_NODE` set (CI) they fail |

## Run Go pages against it

```go
func TestPagesLikeV1(t *testing.T) {
	pagecorpus.Run(t, pagecorpus.Endpoints("index"), func(d pagecorpus.Deps) map[string]gate.Handler {
		return (&API{Settings: d.Settings, Reach: d.Reach, Random: d.Random, AssetVersion: d.AssetVersion}).Handlers()
	})
}
```

| | |
|---|---|
| Where | A package directly under `internal/` (the files are found by relative path) |
| Endpoints | Flask names: `index`, `login`, `login_otp`, `force_change_password`, `setup`, `logout`, `static_manifest` (compared as JSON). Another choice: any `func(Case) bool` |
| Checked | Status, all headers, `Set-Cookie` with the session inside, the page, changed files, notifications, rate store, log lines, outbound requests, random values used |
| `Deps` | Everything of `viewtest.Deps`, `AssetVersion` (fixed), `Case` with `Docker` (the containers v1 saw, `null`: no Docker) |
| `Case.Odd` | v1 must answer: `manager.yml` cannot be read |
| Compare two pages only | `NewScripts(t).Compare(v1, other, 5)` |

`TestIndexCasesRunThroughTheGate` is a working example with the pages of v1 themselves.

## The compare

| Part | Same when |
|---|---|
| Tags, comments, doctype | Same order, same names |
| Attributes | Same order, names and values, after reading entities. Quotes do not matter |
| `href`, `src`, `action` | Same characters. A quote, `<`, `>`, a space or a character outside ASCII may also be written as `%27`, as browsers do before they ask. Everything else counts: `/` is not `%2F`, another scheme is a difference |
| Text, `<style>` | Same characters, spaces included |
| `on...` attributes, scripts | Same syntax tree (acorn). Spaces, quotes, escapes and comments in the code do not matter, the order of object keys does |
| `JSON.parse('...')` in a script, `application/json` blocks, `data-` attributes that hold an object or a list | Same JSON: order of keys, types and digits count, spaces and escapes do not |

Everything else is a difference. There is no list of exceptions: a page that differs is fixed, or the rule for everybody changes here.

## What is recorded

| Cases | |
|---|---|
| 16 languages, 28 pages each | Index full and empty, sign-in (plain, with hint and messages, identity provider only), code, forced change, setup (new, temporary password), reset (with and without code), and every error those forms show |
| 16 languages, how it was chosen | Prefix, saved, `?lang=`, `Accept-Language`, `BASE_PATH` with prefix, API key |
| English | `BASE_PATH` (in the request and stripped by the proxy), `COOKIE_SECURE`, `HEAD`, folder and several config files, sign-in off, on, OIDC, hostile names in every value, odd and broken files, Traefik down, themes, preferences, redirects, the manifest |
| Forms | Wrong CSRF token, and one success of each form. The rest belongs to `internal/signin` and `internal/setup` |

The generator marks every `{% if %}`, `{% for %}` and text of the templates and stops when no case reaches one of them. `NOT_REACHED` in `coverage_of_templates.py` lists what cannot be reached, with the reason, and an entry that is reached fails.

| Values that change | Fixed value |
|---|---|
| CSRF token, ids | The next one of `Case.Random`. Go gets the same from `Deps.Random`, so a missing one is a difference |
| Time | `meta.now`, `Deps.Now` |
| Asset version | `Deps.AssetVersion`. How v1 builds it (`_static_build_stamp`) is not recorded |

## Size

671 pages, 210 MB as text, are stored in 1.5 MB:

| | |
|---|---|
| `pool` | Every different line once, in the order of its first use |
| `page` | Pairs of numbers. `0, n`: the next `n` new lines. `back, n`: `n` lines again, from `back` lines before |

Nothing is left out to make it small.
