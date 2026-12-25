# notifyapi

Notification routes served in Go. Storage and delivery are in `internal/notify`, the channel rules in `internal/channels` (shared with `internal/settingsapi`).

| Endpoint | Route |
|---|---|
| `api_notifications` | `GET /api/notifications` |
| `api_notifications_state` | `GET /api/notifications/state` |
| `api_notifications_log` | `POST /api/notifications/log` |
| `api_notifications_add` | `POST /api/notifications/add` |
| `api_notifications_update` | `POST /api/notifications/update` |
| `api_notifications_delete` | `POST /api/notifications/delete` |
| `api_notifications_clear` | `POST /api/notifications/clear` |
| `api_notifications_read` | `POST /api/notifications/read` |
| `api_notification_channels_list`, `_create` | `GET`, `POST /api/notifications/channels` |
| `api_notification_channels_update`, `_delete` | `PUT`, `DELETE /api/notifications/channels/<id>` |
| `api_notification_channels_test` | `POST /api/notifications/channels/<id>/test` |

## Odd requests

| Request | Answer |
|---|---|
| A body that is not an object, a `message` that is not text on `/add`, an infinite `id`, `NaN`, half a character | 400 |
| `delete` with a `ts` that is not text | Matches nothing |

## Rules

| Case | Rule | Test |
|---|---|---|
| A report whose delivery fails | Kept and tried again on every flush until its events are too old | `TestAReportThatCannotBeDeliveredIsTriedAgainUntilItIsTooOld` |
| Lock while a report is sent | Sent without the lock, then only the delivered events are removed | `TestTheLockIsFreeWhileAReportIsSent` |
| Two channel changes at once | Both stay, changed under the settings lock | `TestParallelChannelChangesAllStay` |
| Types and length on `/add` | Known types (any case), else `info`; 2,000 characters | Corpus `add-type-*`, `add-msg-*` |
| Channel with a secret under 8 characters | The text of the server is left out | `TestTheServerTextIsLeftOutWhenASecretIsShort` |
| Settings that cannot be read | The flush waits | `TestUnreadableSettingsKeepTheQueue` |
| Secrets in an error text | Removed first, then the text is cut. Also in their base64 and URL form | `TestASecretCutAtTheEndOfTheTextIsHidden`, `TestAServerThatEchoesTheRequestShowsNoSecret` |
| A stored text with an empty id | Shown as stored | `TestAnEmptyMessageIDDoesNotShowTheCatalogHeader` |

Line breaks in a channel name or answer are spaces in the log.

## Differences from v1

| Case | v1 | Go |
|---|---|---|
| A channel that cannot be reached | `requests` text with the address | Short reason, for example `connection refused` |
| Connection | A new one for every message | The same: a message is never lost on a connection the other side has just closed (`internal/notify` `TestEveryMessageUsesItsOwnConnection`) |

Tests: `testdata/gen.py` (1,847 answers of the real v1 views with logs, files after the request and every request a channel gets), `store_test.go`, `channels_test.go`; `internal/notify/testdata/flush_gen.py` for the flush, which no route uses: the monitor runs it.
