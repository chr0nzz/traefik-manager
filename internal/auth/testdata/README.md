# testdata

| File | Made by |
|---|---|
| `python.json` | `gen.py`, from v1 |
| `cookie.json` | The script below, once, with Python's `cryptography`. It uses nothing of this repository, so it shows when the key, the layout or the version of the session cookie changes. Such a change signs everyone out |

Every key and value is made up.

```python
import base64, json, struct
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from cryptography.hazmat.primitives.hashes import SHA256
from cryptography.hazmat.primitives.kdf.hkdf import HKDF

secret, at = "made-up-secret-key-for-the-cookie-test-0123456789", 1766100000
values = '{"authenticated":true,"csrf_token":"made-up","epoch":4}'
key = HKDF(SHA256(), 32, None, b"traefik-manager session cookie").derive(secret.encode())
nonce, label = bytes(range(12)), b"\x02"
sealed = AESGCM(key).encrypt(nonce, struct.pack(">Q", at) + values.encode(), label)
cookie = base64.urlsafe_b64encode(label + nonce + sealed).rstrip(b"=").decode()
print(json.dumps({"secret_key": secret, "at": at, "values": values, "cookie": cookie}, indent=1))
```
