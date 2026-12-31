# readiness

Judges whether a server could accept only post-quantum encryption. Pure: `Check(Input)` gets everything, asks nobody and changes nothing. `internal/routesapi/readiness.go` collects the input for the host and for an agent with the calls every agent has, so older agents work too.

| Rule | |
|---|---|
| `ready` | No reason at all is left. A new doubt is a new `Reason`, never an exception |
| `not_ready` | A reason with `stops`: something is known to break |
| `cannot_tell` | Every other reason |

`clients.go` is the list of apps and devices, with source and date. `scripts/check-latest.py` asks for a new look after 60 days: check the sources, correct the rows, set `ClientsChecked`.
