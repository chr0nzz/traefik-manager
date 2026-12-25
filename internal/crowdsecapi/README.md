# crowdsecapi

CrowdSec routes served in Go.

| Endpoint | Route |
|---|---|
| `api_cs_decisions` | `GET /api/crowdsec/decisions` |
| `api_cs_decisions_search` | `GET /api/crowdsec/decisions/search` |
| `api_cs_summary` | `GET /api/crowdsec/summary` |
| `api_cs_alerts` | `GET /api/crowdsec/alerts` |
| `api_cs_add_decision` | `POST /api/crowdsec/decisions` |
| `api_cs_unban` | `DELETE /api/crowdsec/decisions/<id>` |

## Odd requests

| Request | Answer |
|---|---|
| `manager.yml` nobody can read | 503 of the gate |
| Query strings with `;`, bad escapes or text that is not UTF-8 | Read like Werkzeug |
| A ban of something that is not an address or range | 400, nothing sent (`ranges_test.go`) |
| A list or text as body; `value`, `type`, `duration` or `reason` of another type | 400 |
| Odd LAPI answers | 502 with the reason, see `internal/crowdsec` |

## Differences from v1

| Case | v1 | Go |
|---|---|---|
| `X-CS-Stale` | English text | Same text, characters outside ASCII become `?`, line breaks become spaces, 1,000 characters at most. The full text is in `summary` |
| Range bans | Sent with scope `Ip` | Scope `Range`; `/32` and `/128` are sent as the plain address with scope `Ip`. Tests: `ranges_test.go`, `internal/crowdsec/scope_test.go` |
| Rows with a range and scope `Ip` | As stored | Read as `Range` in decisions, search, summary, `wide` and alerts. The cache files keep what LAPI sent |

## Tests

`testdata/views.json.gz` from `testdata/gen.py`: answers of the v1 views (the differences of the table above are in `views-v2.json`) with a scripted LAPI: status, body, headers, logs, every LAPI request, both cache files, notifications.
