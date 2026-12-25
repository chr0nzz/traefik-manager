# pytestcorpus

The requests of v1's pytest suite, answered by v1 and by Go. The suite itself needs Flask, the recorded requests do not.

| File | |
|---|---|
| `testdata/requests.json.gz` | 3,979 distinct requests of the suite, each with the config folder, the settings and the session it was sent with, and the test files it comes from. Made once, by a plugin that listened to a full run. It stays when the tests go |
| `testdata/gen.py` | Asks v1 (`contract/host-v1`) each of them again. Services outside answer 404 |
| `testdata/views.json.gz` | v1's status, headers, body, cookie, log lines, files and the writes it sent. v1 reads an agent in parallel threads, so reads have no fixed order and are left out |
| `testdata/views-differs.txt` | Answers that are different on purpose, with the reason. Checked like in `internal/viewtest`: the reason has to be right, and nothing may change on a refusal |
| `replay_test.go` | All parts of the program together, compared case by case |

| Left out | Where it is tested |
|---|---|
| Pages (HTML) | `internal/pagecorpus`, `internal/signin`, `internal/setup` |
| Git, hash tools, storage probe, static files | The corpora of `internal/backupsapi`, `internal/setup`, `internal/toolsapi`, `internal/monitorapi`, `internal/assets` |

The case name starts with a number and the names of the test files, so a failure says which tests asked for it.
