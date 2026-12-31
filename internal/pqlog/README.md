# pqlog

Counts post-quantum and classic key exchanges in Traefik's JSON access log. The host (`internal/logsapi`) and the agent (`internal/agentrole`) use the same counter, and the host uses `Lines` for agents that cannot count.

| File | |
|---|---|
| `scan.go` | Reads the few fields it needs from one JSON line, without decoding the rest |
| `curve.go` | Post-quantum, classic or not known, also for `CurveID(4588)`, as Go writes numbers it has no name for |
| `tally.go` | The counts per router and entry point. At most 500 rows and 32 names, what does not fit is in `rest` |
| `pqlog.go` | From the end of the file in windows of 2 MiB, up to 1 GiB or 3 s. Then only new lines |
| `report.go` | The answer and the reason when there is no share |

| Case | |
|---|---|
| Rotated, replaced, emptied, emptied and longer again | Another file, a smaller size or another hash of the last 512 bytes before the place: count again |
| Half a last line | Waits for its end |
| A line longer than a window | Skipped, counts as broken |
| Two callers | One after the other, the second reads nothing twice. Counts of the last lines have their own turn and stop at 64 MiB or 1 s |
| Memory | One window and the counts. Nothing is written to disk |

`go test -bench Count ./internal/pqlog`: about 950 MB/s.
