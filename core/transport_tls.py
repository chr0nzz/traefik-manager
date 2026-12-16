import re

VERSIONS = ('VersionTLS10', 'VersionTLS11', 'VersionTLS12', 'VersionTLS13')

CIPHER_SUITES = (
    'TLS_RSA_WITH_RC4_128_SHA',
    'TLS_RSA_WITH_3DES_EDE_CBC_SHA',
    'TLS_RSA_WITH_AES_128_CBC_SHA',
    'TLS_RSA_WITH_AES_256_CBC_SHA',
    'TLS_RSA_WITH_AES_128_CBC_SHA256',
    'TLS_RSA_WITH_AES_128_GCM_SHA256',
    'TLS_RSA_WITH_AES_256_GCM_SHA384',
    'TLS_ECDHE_ECDSA_WITH_RC4_128_SHA',
    'TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA',
    'TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA',
    'TLS_ECDHE_RSA_WITH_RC4_128_SHA',
    'TLS_ECDHE_RSA_WITH_3DES_EDE_CBC_SHA',
    'TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA',
    'TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA',
    'TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA256',
    'TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA256',
    'TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256',
    'TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256',
    'TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384',
    'TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384',
    'TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305',
    'TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256',
    'TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305',
    'TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256',
    'TLS_AES_128_GCM_SHA256',
    'TLS_AES_256_GCM_SHA384',
    'TLS_CHACHA20_POLY1305_SHA256',
    'TLS_FALLBACK_SCSV',
)

POST_QUANTUM_CURVES = (
    'X25519MLKEM768', 'x25519mlkem768',
    'SecP256r1MLKEM768', 'secp256r1mlkem768',
    'SecP384r1MLKEM1024', 'secp384r1mlkem1024',
    'MLKEM1024', 'mlkem1024',
)

CURVES = (
    'X25519', 'x25519',
    'CurveP256', 'secp256r1',
    'CurveP384', 'secp384r1',
    'CurveP521', 'secp521r1',
) + POST_QUANTUM_CURVES

FIELDS = ('cipherSuites', 'minVersion', 'maxVersion', 'curvePreferences')

_SPLIT = re.compile(r'[\s,]+')


class Invalid(ValueError):
    def __init__(self, code: str, field: str, value: str = ''):
        super().__init__(code)
        self.code = code
        self.field = field
        self.value = value


def _list(raw, field: str, allowed) -> list:
    if raw is None:
        return []
    if isinstance(raw, str):
        items = _SPLIT.split(raw)
    elif isinstance(raw, list):
        items = []
        for item in raw:
            if not isinstance(item, str):
                raise Invalid('not_list', field)
            items.append(item)
    else:
        raise Invalid('not_list', field)
    out = []
    for item in items:
        value = item.strip()
        if not value:
            continue
        if value not in allowed:
            raise Invalid('unknown', field, value[:80])
        if value not in out:
            out.append(value)
    return out


def _version(raw, field: str) -> str:
    if raw is None:
        return ''
    if not isinstance(raw, str):
        raise Invalid('unknown', field, str(raw)[:80])
    value = raw.strip()
    if value and value not in VERSIONS:
        raise Invalid('unknown', field, value[:80])
    return value


def parse(source, keys: dict) -> dict:
    out = {}
    for field, key in keys.items():
        if key not in source:
            continue
        raw = source.get(key)
        if field in ('minVersion', 'maxVersion'):
            out[field] = _version(raw, field)
        else:
            out[field] = _list(raw, field, CIPHER_SUITES if field == 'cipherSuites' else CURVES)
    low, high = out.get('minVersion'), out.get('maxVersion')
    if low and high and VERSIONS.index(low) > VERSIONS.index(high):
        raise Invalid('min_above_max', 'minVersion', low)
    return out


def apply(target: dict, fields: dict) -> None:
    for field in FIELDS:
        if field not in fields:
            continue
        if fields[field]:
            target[field] = fields[field]
        else:
            target.pop(field, None)


def check_against(target: dict, fields: dict) -> None:
    if 'minVersion' not in fields and 'maxVersion' not in fields:
        return
    low = fields['minVersion'] if 'minVersion' in fields else target.get('minVersion')
    high = fields['maxVersion'] if 'maxVersion' in fields else target.get('maxVersion')
    if low in VERSIONS and high in VERSIONS and VERSIONS.index(low) > VERSIONS.index(high):
        raise Invalid('min_above_max', 'minVersion', low)
