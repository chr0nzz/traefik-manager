# readiness

Judges whether a server could accept only post-quantum encryption. Pure: `Check(Input)` gets everything, asks nobody and changes nothing. `internal/routesapi/readiness.go` collects the input for the host and for an agent with the calls every agent has, so older agents work too.

| Rule | |
|---|---|
| `ready` | No reason at all is left. A new doubt is a new `Reason`, never an exception |
| `unused_routes` | Only routes with hardly any requests are left. Not `ready`: nobody knows who uses them |
| `not_ready` | A reason with `stops`: something is known to break |
| `cannot_tell` | Every other reason |

The switch itself is `internal/routes/pqonly.go` (what is written) and `internal/routesapi/pqonly.go`, `pqown.go`, `pqprobe.go` (what is offered, TM's own route, the look afterwards).

`clients.go` is the list of apps and devices, with source and date. `scripts/check-latest.py` asks for a new look after 60 days: check the sources, correct the rows, set `ClientsChecked`.

| Evidence | |
|---|---|
| For ready | Only `Count.Days`: different days with at least 2 requests to a route that carry a key exchange, not in the future, at most 60 days old. `period()` is the one place that reads them, so another source of days fits in there |
| Against ready | Every line, whatever its date |
| Notes | What the result does not cover. They never change it |

`log_test.go` runs log lines through the counter and the judge. A new way to a wrong Ready is a new row there.
