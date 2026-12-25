# localetest

A frozen copy of `locale/` for tests. No program imports this package.

| | |
|---|---|
| Used by | Every recorded answer of v1 (`internal/*/testdata`, the page corpus) and the Go tests that compare with them |
| Go | `localetest.Dir(t)`: a folder with `LINGUAS`, `messages.pot` and the `.po` files |
| Python | `frozen.unpack(folder)`: the same, with `.mo` files |
| Update | `python -I internal/localetest/frozen.py`, then `python -I contract/tools/record.py` |
| When | Only when a recorded answer should show newer translations, or a new language. Never needed for a pull request from Weblate |

| What finds a difference between Go and v1 | Catalogues |
|---|---|
| Recorded answers and pages | The frozen copy |
| `internal/i18n/live_test.go`: every text, plural, context, page text and browser catalogue of every language, asked from v1 while the test runs | `locale/` as it is now, and the frozen copy |

The live test needs Python with the packages of `contract/recorder/packages.lock` (`TM_PYTHON`). In CI it always runs, without Python it is skipped.
