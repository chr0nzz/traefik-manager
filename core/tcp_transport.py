import re

from core import transport_tls

FORM_TLS = 'tcpBackendTls'
FORM_SNI = 'tcpBackendServerName'
FORM_INSECURE = 'tcpInsecureSkipVerify'
FORM_SANS = 'tcpPeerCertSans'
FORM_PROXY = 'tcpProxyProtocol'
FORM_TIMEOUTS = (
    ('dialTimeout', 'tcpDialTimeout'),
    ('dialKeepAlive', 'tcpDialKeepAlive'),
    ('terminationDelay', 'tcpTerminationDelay'),
)
TLS_KEYS = {'cipherSuites': 'tcpStCipherSuites', 'minVersion': 'tcpStMinVersion',
            'maxVersion': 'tcpStMaxVersion', 'curvePreferences': 'tcpStCurvePreferences'}

_DURATION = re.compile(r'^(\d+(\.\d+)?(ns|us|µs|ms|s|m|h))+$')
_NEGATIVE = re.compile(r'^-(\d+(\.\d+)?(ns|us|µs|ms|s|m|h))+$')
_SNI = re.compile(r'^(?=.{1,253}$)[A-Za-z0-9_*]([A-Za-z0-9_.-]*[A-Za-z0-9])?$')
_URI = re.compile(r'^[A-Za-z][A-Za-z0-9+.-]*:[^\s]{1,2000}$')


class Invalid(ValueError):
    def __init__(self, code: str, field: str = '', value: str = ''):
        super().__init__(code)
        self.code = code
        self.field = field
        self.value = value


def _duration(raw: str, field: str, negative_ok: bool):
    value = str(raw or '').strip()
    if not value:
        return None
    if value.isdigit():
        return int(value)
    if value == '-1' and negative_ok:
        return -1
    if _DURATION.match(value) or (negative_ok and _NEGATIVE.match(value)):
        return value
    raise Invalid('duration', field, value[:80])


def _sans(raw: str) -> list:
    out = []
    for line in str(raw or '').splitlines():
        value = line.strip()
        if not value:
            continue
        if ':' in value:
            if not _URI.match(value):
                raise Invalid('san', 'peerCertSANs', value[:80])
            entry = {'type': 'URI', 'value': value}
        else:
            if not _SNI.match(value):
                raise Invalid('san', 'peerCertSANs', value[:80])
            entry = {'type': 'DNSName', 'value': value}
        if entry not in out:
            out.append(entry)
    return out


def parse(form) -> dict:
    out = {}
    if FORM_TLS in form:
        tls = {'on': form.get(FORM_TLS) == 'true'}
        if tls['on']:
            sni = str(form.get(FORM_SNI, '') or '').strip()
            if sni and not _SNI.match(sni):
                raise Invalid('sni', 'serverName', sni[:80])
            tls['serverName'] = sni
            tls['insecureSkipVerify'] = form.get(FORM_INSECURE) == 'true'
            tls['peerCertSANs'] = _sans(form.get(FORM_SANS, ''))
            try:
                tls['fields'] = transport_tls.parse(form, TLS_KEYS)
            except transport_tls.Invalid as err:
                raise Invalid('tls_' + err.code, err.field, err.value)
        out['tls'] = tls
    if any(key in form for _f, key in FORM_TIMEOUTS):
        timeouts = {}
        for field, key in FORM_TIMEOUTS:
            value = _duration(form.get(key, ''), field, field == 'terminationDelay')
            if value is not None:
                timeouts[field] = value
        out['timeouts'] = timeouts
    if FORM_PROXY in form:
        raw = str(form.get(FORM_PROXY, '') or '').strip()
        if raw not in ('', '1', '2'):
            raise Invalid('proxy', 'proxyProtocol', raw[:20])
        out['proxy'] = int(raw) if raw else 0
    return out


def apply(transport: dict, fields: dict) -> None:
    if 'timeouts' in fields:
        for field, _key in FORM_TIMEOUTS:
            if field in fields['timeouts']:
                transport[field] = fields['timeouts'][field]
            else:
                transport.pop(field, None)
    if 'proxy' in fields:
        if fields['proxy']:
            transport['proxyProtocol'] = {'version': fields['proxy']}
        else:
            transport.pop('proxyProtocol', None)
    if 'tls' in fields:
        tls_in = fields['tls']
        current = transport.get('tls') if isinstance(transport.get('tls'), dict) else None
        if not tls_in['on']:
            if current is not None:
                kept = {k: v for k, v in current.items() if k in ('certificates', 'rootCAs', 'spiffe')}
                if kept:
                    transport['tls'] = kept
                else:
                    transport.pop('tls', None)
            return
        tls = dict(current) if current is not None else {}
        if tls_in['serverName']:
            tls['serverName'] = tls_in['serverName']
        else:
            tls.pop('serverName', None)
        if tls_in['insecureSkipVerify']:
            tls['insecureSkipVerify'] = True
        else:
            tls.pop('insecureSkipVerify', None)
        if tls_in['peerCertSANs']:
            tls['peerCertSANs'] = tls_in['peerCertSANs']
        else:
            tls.pop('peerCertSANs', None)
        transport_tls.apply(tls, tls_in['fields'])
        transport['tls'] = tls


def check_against(transport: dict, fields: dict) -> None:
    tls_in = fields.get('tls')
    if not tls_in or not tls_in.get('on'):
        return
    current = transport.get('tls') if isinstance(transport, dict) and isinstance(transport.get('tls'), dict) else {}
    try:
        transport_tls.check_against(current, tls_in['fields'])
    except transport_tls.Invalid as err:
        raise Invalid('tls_' + err.code, err.field, err.value)


def _text(value) -> str:
    return '' if value is None else str(value)


def _list(value) -> list:
    return value if isinstance(value, list) else []


def ledger_key(transport_name: str, agent_id: str = '') -> str:
    key = f"tcptp::{transport_name}"
    return f"agent_{agent_id}::{key}" if agent_id else key


def row(transport) -> dict:
    tp = transport if isinstance(transport, dict) else {}
    tls = tp.get('tls') if isinstance(tp.get('tls'), dict) else None
    proxy = tp.get('proxyProtocol')
    version = ''
    if isinstance(proxy, dict):
        version = _text(proxy.get('version') or 2)
    out = {
        'tcpDialTimeout': _text(tp.get('dialTimeout')),
        'tcpDialKeepAlive': _text(tp.get('dialKeepAlive')),
        'tcpTerminationDelay': _text(tp.get('terminationDelay')),
        'tcpProxyProtocol': version,
        'tcpBackendTls': tls is not None,
        'tcpBackendServerName': '',
        'tcpInsecureSkipVerify': False,
        'tcpPeerCertSans': [],
        'tcpStMinVersion': '',
        'tcpStMaxVersion': '',
        'tcpStCipherSuites': [],
        'tcpStCurvePreferences': [],
        'tcpTransportFiles': False,
    }
    if tls is not None:
        sans = tls.get('peerCertSANs')
        out.update({
            'tcpBackendServerName': _text(tls.get('serverName')),
            'tcpInsecureSkipVerify': bool(tls.get('insecureSkipVerify')),
            'tcpPeerCertSans': [_text(s.get('value')) for s in (sans if isinstance(sans, list) else [])
                                if isinstance(s, dict) and s.get('value')],
            'tcpStMinVersion': _text(tls.get('minVersion')),
            'tcpStMaxVersion': _text(tls.get('maxVersion')),
            'tcpStCipherSuites': [v for v in _list(tls.get('cipherSuites')) if isinstance(v, str)],
            'tcpStCurvePreferences': [v for v in _list(tls.get('curvePreferences')) if isinstance(v, str)],
            'tcpTransportFiles': any(k in tls for k in ('certificates', 'rootCAs', 'spiffe')),
        })
    return out
