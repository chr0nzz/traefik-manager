# gitbackup

Git backup for the host and the agent. No settings, HTTP or agent code: the caller passes the remote, the files and the message.

| Call | |
|---|---|
| `Runner.Push` | Fetch, commit, push. `Change.Files` is read under the lock, right before the commit |
| `Remote.ExactBranch` | The branch as it is written, or a failure with reason `branch`. Without it characters outside letters, digits and `_./-` are dropped, like on the v1 host |
| `Outcome.Note` | Free for the caller of the `Worker`: the agent passes the files it could not read |
| `Runner.Test` | `git ls-remote` with the pinned address, no proxy fallback (like v1) |
| `Runner.Commits`, `Last`, `Diff` | Reads of the local clone |
| `Runner.Reset` | Removes `git-repo` or `git-agent-<id>`, nothing else |
| `Runner.Allowed` | Address check only, for a caller that must not contact an agent first |
| `Worker` | One running and one waiting push per repository. A push outlives the request. A manual push replaces the message of a waiting automatic one, the first manual message wins |

## Rules

| Rule | |
|---|---|
| Working tree | None. Commits are built from blobs and a private index, so nothing from the remote is written to disk and no link is followed. v1 can keep using the same clone |
| Links in the repo | A link where TM needs a folder or a file is replaced. A regular file in the place of a folder, or a folder in the place of a file, is a `commit` failure and stays as it is |
| Removed files | A file under `dynamic/` goes when the caller no longer lists it, this clone's reflog shows that this install committed it, and its last commit has TM's identity. Nothing goes when the caller has no config file at all (folder not mounted) or lists the path in `Keep`. `static/` is never cleaned |
| New clone | The reflog starts again, so files pushed by the old clone and deleted since then stay |
| `.gitignore` | A new file the repository ignores is not pushed, a tracked one is (like `git add -A`) |
| Owner | `git-repo`, `.git`, `config` (and `config.worktree`, `commondir`) must belong to the user TM runs as, and must not be links. They are opened and checked once, then held open: git gets `GIT_DIR=/proc/self/fd/3`, so a folder that is exchanged later is never used. No git command, `git config` included, runs in another clone. |
| Write permission | Group and others must not have it on any of them, else the clone counts as one of another user: something may already be in it. New clones never give it, whatever the umask is |
| Disk without file modes | Some disks (SMB, exFAT, vfat) show 0777 for everything and ignore `chmod`. When an open mode is seen, a temporary file or folder beside it shows if the disk keeps modes. If not, only the owner counts, with one log line |
| Clone of another user | A push removes it and starts a new one, like the v1 host. When that fails, or the new one belongs to someone else too, the push fails and names the folder and the owner. Reads show no commits and log one line |
| New clone | Written by TM itself (`HEAD`, `config`, folders), without `git init` and without a temp folder |
| Sign-in script | Checked for owner, mode and content, then handed to git as an open file |
| Lock | flock on `BACKUP_DIR/.git-push.lock`, the file v1 uses. Pushes and reset wait for it, reads wait 3 s and then read |
| Address | v1's pin (`http.curloptResolve`, `HostName`, `insteadOf`), proxy only for a name that does not resolve here, no redirects |
| Credentials | askpass for the exact scheme and host. Never in arguments, `.git/config` or errors. User info in the URL is hidden too, `.git/config` is 0600 |
| Process | `GIT_DIR` is always set (`/dev/null` without a clone), so a repository in or around the backup folder is never found. No hooks, no trace output, own process group, 30 s per command |
| Unreachable remote | Always an error. The commit stays in the clone and goes out with the next push |

## Rules in detail

| Case | Rule |
|---|---|
| Remote unreachable or refusing | Error, also at the next attempt |
| Host name that is not ASCII | Refused |
| Diff of a file name with non-ASCII characters or quotes | Real name and content |
| Large diffs | 300 files, 1 MiB per side, 8 MiB in total, `Cut` set |
| Stored token | Path must match (`SameRemote`) |
| Clone of another user with `safe.directory` in the git config | Replaced by a new clone, or refused when every file on that disk shows another owner |
| Clone that group or others can write to (umask 002, `chmod 777`) | Replaced once by a new clone |
| `git-repo` or `.git` is a link | Replaced by a new clone |
| Timeout | Failure with reason `timeout` |

## For the agent

| | |
|---|---|
| Two saves at once | flock and `Worker` |
| Command timeout | 30 s |
| Broken clone, or one of another user | Made again |
| Branch | `HEAD:refs/heads/<branch>` |
| Hidden in error texts | Token, URL user info, escaped forms |
| Certificate stores | The caller leaves them out of `Files` (`internal/backupsapi` does so by path and name) |
| Files | The caller builds `FileSet`; unreadable files go to `Keep` |
| Mode | `File.Exec` nil keeps the mode in the repository |
| User name for the token | `git` when empty |
| Content for a restore | `Runner.Read` gives the exact bytes |
| Identity `Traefik Manager Agent` | `gitbackup.Agent` |

## Tests

| File | |
|---|---|
| `testdata/vectors.json` from `testdata/gen.py` | v1 answers for 4,582 URLs (scheme, pin, unresolvable, askpass target), branch names, 43 proxy settings, redaction, text decoding, the askpass script |
| `push_test.go` | Real git against `git http-backend` on a local HTTP server, with a temporary `GIT_CONFIG_GLOBAL` |
| `clone_test.go` | Owners, links and exchanged folders. `TestRealOwners` needs root: run the test program in a container with git and `git http-backend`. `TestARealDiskWithoutModes` needs `TM_TEST_NO_MODES`, a folder on such a disk |
| `worker_test.go` | Queue |

`ssh://` was run by hand against an OpenSSH server (test and push). Not tested: `git://` against a real server. Only the pin arguments are compared with v1.
