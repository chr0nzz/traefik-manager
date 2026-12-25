# authapi

`/api/auth/*` routes served in Go by the gate.

| Endpoint | Route | Status |
|---|---|---|
| `api_otp_status` | `GET /api/auth/otp/status` | Go |
| `api_apikey_status` | `GET /api/auth/apikey/status` | Go |
| `api_get_oidc` | `GET /api/auth/oidc` | Go |
| `api_auth_external_ack` | `POST /api/auth/external-ack` | Go |
| `api_revoke_sessions` | `POST /api/auth/sessions/revoke` | Go |
| `api_otp_setup` | `POST /api/auth/otp/setup` | Go. While 2FA is on: the confirmation and limits of `otp/disable`. The first setup asks nothing |
| `api_otp_enable` | `POST /api/auth/otp/enable` | Go. While 2FA is on, only a secret from a confirmed setup replaces the stored one, and only the one it was confirmed for |
| `api_apikey_revoke` | `POST /api/auth/apikey/revoke` | Go |
| `api_change_password` | `POST /api/auth/change-password` | Go, `10 per minute` per client address |
| `api_otp_disable` | `POST /api/auth/otp/disable` | Go, confirm limits |
| `api_auth_toggle` | `POST /api/auth/toggle` | Go, confirm limits |
| `api_apikey_generate` | `POST /api/auth/apikey/generate` | Go, `5 per hour` per address (counted on 200) and confirm limits |
| `api_save_oidc` | `POST /api/auth/oidc` | Go, confirm limits |
| `api_test_oidc` | `POST /api/auth/oidc/test` | Go, through `internal/reach`. Provider URLs outside the strict form are refused. Differences: transport error texts, JSON errors other than `Expecting value` |

Confirm limits, like v1: `5 per minute` per address (`confirm-failures`), `LOGIN_FAILURE_LIMIT` and `OTP_FAILURE_LIMIT` on the shared `account` key (`login-failures`, `otp-failures`), only when a confirmation was sent, counted on a wrong password or code, answered with `confirm_rate_limited`. Limits that count failures (the confirm limits, `apikey/generate`) reserve the attempt before the check and give it back when it was not a failure. Sequential results are those of v1.

## Odd requests

| Request | Answer |
|---|---|
| A body that is not an object, `NaN`, `Infinity`, half a character | 400 |
| A field of the wrong type where v1 answers 500 | 400 with its name |
| A discovery document that is not an object | `ok: false` with the reason |
| An https provider that names http addresses | `ok: false`, names the addresses, unless `allow_http` or the saved `oidc_allow_http` is on |

## Tests

| File | |
|---|---|
| `testdata/views.json.gz` from `testdata/gen.py` | 6,090 answers from the real v1 views (no stubs), frozen time, replayed random values. Go must give the same status, body, content type, `Vary`, session cookie, `manager.yml` (secrets compared decrypted, new bcrypt hashes checked against the password), notifications, rate store, log lines and random values used |
| `random_test.go` | Shapes of the real random values |

Record again: `python -I contract/tools/record.py authapi` ([contract/recorder](../../contract/recorder/README.md)).
