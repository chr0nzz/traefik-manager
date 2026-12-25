# agentproxy

Where a proxied agent request goes and what it names. The handler is in `internal/agentsapi`.

| Call | |
|---|---|
| `Prepare(agentURL, "/api/<path>", rawQuery)` | The URL as Python `requests` sends it. `false` for a query that is not ASCII |
| `LeavesAPI(path)` | The path has a `.` or `..` segment in any of 8 decode rounds (also with `;`, backslash, control characters), does not settle, or does not start with `<url path>/api/` |
| `AgentKeys()`, `Restart()`, `CertChange()` | The path names `/api/keys`, `/api/static/restart`, or a certificate change in any reading |
| `ChangesConfig()` | A write there takes the edit lock of the agent |

`testdata/paths.json.gz` from `testdata/gen.py`: 20,325 paths and queries through `requests` and the checks of v1. Go gives the same URL and the same four answers.
