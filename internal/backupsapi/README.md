# backupsapi

Backups and git backup routes served in Go by the gate. Git itself is in `internal/gitbackup`.

| Endpoint | Route | Status |
|---|---|---|
| `api_backups` | `GET /api/backups` | Go |
| `api_backup_create`, `api_static_backup_create`, `api_backup_static_create_alias` | `POST /api/backup/create`, `/api/static/backup/create`, `/api/backup/static/create` | Go |
| `api_backup_delete` | `POST /api/backup/delete/<filename>` | Go |
| `api_restore` | `POST /api/restore/<filename>` | Go for config files, the static config and certificate stores |
| `api_git_backup_status`, `_commits`, `_diff`, `_reset`, `_test`, `_push` | `/api/backup/git/...` | Go, host and agents |
| `api_git_backup_restore` | `POST /api/backup/git/restore/<sha>` | Go, host and agents |

## Rules

| Rule | |
|---|---|
| Restore | Edit lock `config:local`, backup first, then an atomic write through links to the real file. In place only when the folder is not writable |
| Restore target | A configured config file or the static config. Never one of TM's own files |
| Certificate store | Its backup name comes from `acmestore.BackupKeys`, the stores from `internal/certsapi` `State` (`API.Certs`). Checked as JSON with a resolver map, then a restart slot is taken, then under the store lock: backup (0600), write in place, put back on a failure. Traefik restarts after it (`API.Control`). The slot is given back when Traefik was not restarted |
| Git restore | Edit lock `config:local` or `config:agent:<id>`. Files come from the commit as they are (`gitbackup.Runner.Read`): plain files only, no links, 16 MiB each, 64 MiB together |
| Git restore, Host | Only the config files in use and the static config, never TM's own files or a certificate store. Every target is checked and backed up before the first write |
| Git restore, agent | `GET /api/configs` first, then one `POST /api/configs` per file, read again before each one after the first. Only files the agent has, or all when it has none. `.json` names and subfolders are left out |
| Hand-off of a restore | Never. The locks are taken with the 3 s and 30 s rule, then 503 |
| Push files | Every config file under `dynamic/<key>`, the static config under `static/<name>`. Never TM's own files or a certificate store, also behind a link. A file that exists but cannot be read stops the push |
| Agent files | `GET /api/configs` and `GET /api/static` with `X-Api-Key`, 15 s, no redirects. Only `.yml`, `.yaml` and `.toml` names |
| Left out | A push and a restore answer with `skipped` (names) and `warning` (one line per warning). A push knows its files from `leftFiles`, git reports ignored and unusable names through `FileSet.Left`. The log lines stay |
| Automatic push | `AutoPush(action)` and `AutoPushAgent(id, action)`: same conditions, logs and notifications as v1 (`_git_push_if_enabled`, `_git_push_agent_if_enabled`). `internal/agentsapi` calls `AutoPushAgent` after a proxied write. `internal/routesapi` calls them after every edit. Call them after the edit lock is released |
| Shutdown | `WaitForPushes(ctx)`, called by the launcher |

## Odd requests

| Case | Answer |
|---|---|
| `manager.yml`, `static_config_path` or `acme_json_path` that cannot be used, a file or folder without permission | 409 with the reason, nothing written |
| A certificate store over 32 MiB or nested too deeply | 409 |
| Backup names with a line break | 400 "Invalid file name" |
| `agents.yml` nobody can read | 409 |

## Rules in detail

| Case | Rule | Test |
|---|---|---|
| Remote unreachable | 400 and "Git push failed" | `TestUnreachableRemoteIsNotASuccess`, contract `43-git` |
| `*.toml.*.bak`, names with `+` or other characters, names without a time stamp | Listed, can be restored and deleted | `TestListedBackupsCanBeRestoredAndDeleted` |
| Restored file that is not valid YAML | `warning` in the answer and a second notification | `TestRestoreWarnsAboutUnusableYAML` |
| Restore | Atomic | `TestRestoreReplacesTheFileInOneStep` |
| Certificate store backup that is not JSON with a resolver map | 400, nothing written | `TestStoreRestoreRefusesABackupThatIsNoStore`, contract `42-restore-store` |
| `CONFIG_PATHS` names `manager.yml` | 400 | `TestRestoreNeverWritesOwnFiles` |
| Git restore: last line break, CRLF, bytes that are not UTF-8 | Kept | `TestGitRestoreWritesTheExactBytesOfTheCommit`, contract `43-git` |
| Git restore: unknown commit, or one without any file used here | 404 | `TestGitRestoreThatFindsNothingChangesNothing`, contract `43-git` |
| Git restore: `CONFIG_PATHS` names `manager.yml` or a certificate store | Left out | `TestGitRestoreNeverWritesOwnFilesOrStores` |
| Git restore: link in the commit | Left out | corpus, `git-restore-link*` |
| Git restore: config file that is a link | The file behind it is written | corpus, `git-restore-link-target` |
| Agent restore: files deleted since the commit | Left out and named | `TestAgentRestoreDoesNotBringDeletedFilesBack` |
| Agent restore: empty file in the commit | Left out and named | corpus, `git-restore-agent-empty-*` |
| Agent restore: the only file of the agent is gone and the commit holds several | Sent to agents from 1.17.1 on, 409 for older agents | `TestAgentRestoreBringsTheOnlyFileBack`, `TestAnEmptyAgentGetsEveryFile` |
| Agent restore: file changed meanwhile | Stops and names the file | `TestAgentRestoreStopsAndSaysWhere` |
| Broken link in the backup folder | Skipped | `TestDanglingBackupLinkDoesNotBreakTheList` |
| Two backups of one file in the same second | Both kept: exclusive create, waits | `TestBackupsInOneSecondAreAllKept` |
| Repository URL that differs only in the case of its path | Another repository: the stored token is not sent | `TestStoredTokenStaysWithItsRepository` |
| Git test that takes over 30 s | 400 "Could not reach repository" | `TestHungRemoteTimesOutAndStopsGit` (`gitbackup`) |

## Tests

| File | |
|---|---|
| `testdata/views.json.gz` from `testdata/gen.py` | 1,275 answers from the real v1 views with every file after the request: lists, manual backups, restores and deletes on single file, two files, `CONFIG_DIR`, same-named files; git status, commits and diff on real clones (built with `git fast-import` on both sides); test and push with git replaced by a script on both sides, comparing the URL, credentials, branch, message and files handed to git; agents; callers, languages, the rate limit. Go equals v1, the cases in `testdata/views-differs.txt` differ on purpose, all of them git restores |
| `certs_test.go` | Certificate stores: refused backups, restart limit, store lock, failures, links and size |
| `gitrestore_test.go` | Git restores on real clones and a fake agent |
| `behaviour_test.go` | The table above, locks, and pushes to a local git server |
