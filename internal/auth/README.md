# auth

Sign-in primitives. Keys, hashes, tokens, codes and counters are the same as in v1, so an upgrade and the way back keep them. The session cookie is not.

| Go | v1 equivalent |
|---|---|
| `CheckPassword`, `HashPassword` | `_check_password`, `_hash_password` (`bcrypt` 5, cost 12, `$2b$`) |
| `HashAPIKey`, `VerifyAPIKey` | `_hash_api_key`, `_verify_api_key` (`sha256:` and bcrypt) |
| `LoadSecretKey` | `_load_or_create_secret_key` (`SECRET_KEY`, `.secret_key`) |
| `Secrets.Fernet`, `Encrypt`, `Decrypt` | `crypto.get_otp_fernet`, `encrypt_secret`, `decrypt_secret` (`OTP_ENCRYPTION_KEY`, `.otp_key`) |
| `TOTPAt`, `VerifyTOTP`, `RandomBase32` | `pyotp.TOTP.at`, `verify(valid_window=1)`, `pyotp.random_base32` |
| `SessionCodec` | Own format, see below |
| `CSRFTokenFor`, `CSRFMatch` | `_get_csrf_token`, `_check_csrf` |
| `RateStore` | `rate_store.SharedStorage` (`.rate_limits.json`, same lock file) |

## Session cookie

| | |
|---|---|
| Name, flags, path, lifetime | As in v1: `session`, `HttpOnly`, `SameSite=Lax`, `Secure` with `COOKIE_SECURE`, `BASE_PATH`, 7 days |
| Content | base64url of a version byte (`2`), a random nonce, and AES-256-GCM over the time (8 bytes) and the values as JSON. The version is authenticated too |
| Key | HKDF-SHA256 of `SECRET_KEY` or `.secret_key` with the label `traefik-manager session cookie` |
| Refused | Changed, cut, another key or version, older than 7 days, from the future, over 4,000 letters. One answer for all: no session |
| Too large to send | The flash messages go first, then `otp_next`. Still too large: not sent, one warning |
| No compression | A size that depends on secret and foreign text together tells something about the secret |
| Cookies of v1 | Not read: one new sign-in after the upgrade, and after the way back |
| Valid | Until it expires or `session_epoch` goes up |

## Tests

| | |
|---|---|
| `testdata/python.json` from `testdata/gen.py` | Values of v1, read by `cross_test.go` |
| `testdata/cookie.json` | A cookie made with Python, read by `session_test.go` ([how](testdata/README.md)) |
| `session_test.go` | Every byte changed, every length, parts of two cookies, another key, expired, too long, types |
| `internal/gate/cookie_test.go` | A cookie nobody can read is a visitor and writes no log line |
| `internal/flaskcookie` | Reads the recorded cookies of v1, for tests only |
| `contract/upgrade/back_to_v1.py` | v1.17.1 on the files of the program, and with a cookie of the program |

Record again: `python -I contract/tools/record.py auth` ([contract/recorder](../../contract/recorder/README.md)).

`.secret_key` and `.otp_key` are created with a temp file and a hard link, never through a symlink.

## Differences from v1

| Area | v1 | Go |
|---|---|---|
| `.rate_limits.json` key order | Insertion order | Sorted |
