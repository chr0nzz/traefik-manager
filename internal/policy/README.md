# policy

Who may call each route. `internal/gate` uses it. Written by hand, it began as what the decorators of v1 said.

| File | |
|---|---|
| `policy.txt` | One line per method route: method, rule, endpoint, checks, flags (tab separated). `contract/tools/policy.py` shows the one of v1 |
| `testdata/werkzeug.tsv` | Paths matched by the Flask URL map, made by `python -I contract/tools/record.py policy` |

| Check | v1 decorator |
|---|---|
| `public` | No `login_required` |
| `login` | `login_required` |
| `csrf` | `csrf_protect` on POST, PUT, DELETE, PATCH |
| `session_only` | `session_only` |
| `limit:<name>` | `limiter.limit` (`rate(...)`) or a shared limit (`login_failure_limit`, `confirm_attempt_limit`, ...) |

Checks are listed in decorator order, outermost first. All limits of a route sit where flask-limiter checks them: at the innermost limit decorator.

| Flag | |
|---|---|
| `pwchange-exempt` | In `_PASSWORD_CHANGE_EXEMPT` |
| `inline-csrf`, `inline-auth`, `inline-apikey` | The view checks CSRF, sign-in or the API key itself |

`Lookup` matches like Werkzeug: leading slashes dropped, static parts before `int`, then default, then `path`, the next rule tried when the method does not fit, other double slashes only redirect.

`Resolve` says what Werkzeug does with an address: a view, `404`, `405`, a redirect with single slashes, or the automatic `OPTIONS` answer. `Allow` is sorted, in v1 the order changes from start to start.

| Guard | |
|---|---|
| `policy_test.go` | Every route in `contract/routes.txt` has a policy; `Lookup` and `Resolve` equal Werkzeug on every path in `werkzeug.tsv`; a public write needs review |
