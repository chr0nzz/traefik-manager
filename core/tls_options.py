from core import transport_tls

CLIENT_AUTH_TYPES = ('NoClientCert', 'RequestClientCert', 'RequireAnyClientCert', 'VerifyClientCertIfGiven',
                     'RequireAndVerifyClientCert')

_LISTS = ('cipherSuites', 'curvePreferences', 'alpnProtocols')


def _texts(raw) -> list:
    out = []
    for item in [raw] if isinstance(raw, str) else raw if isinstance(raw, list) else []:
        text = item.strip() if isinstance(item, str) else ''
        if text and text not in out:
            out.append(text)
    return out


def _plain(value):
    if isinstance(value, dict):
        return {k: _plain(value[k]) for k in value}
    if isinstance(value, list):
        return [_plain(v) for v in value]
    return value


def _auth(profile) -> dict:
    block = profile.get('clientAuth')
    return block if isinstance(block, dict) else {}


def _set(target, key, value):
    if value:
        target[key] = value
    else:
        target.pop(key, None)


def _sent(data, checked) -> dict:
    out = {f: checked[f] for f in transport_tls.FIELDS if f in checked}
    if 'sniStrict' in data:
        out['sniStrict'] = bool(data['sniStrict'])
    if 'alpnProtocols' in data:
        out['alpnProtocols'] = _texts(data['alpnProtocols'])
    return out


def _shown(profile, field):
    raw = profile.get(field)
    if field in _LISTS:
        return _texts(raw)
    return bool(raw) if field == 'sniStrict' else str(raw or '')


def _edited_auth(auth, data):
    old_type, old_files = str(auth.get('clientAuthType') or ''), _texts(auth.get('caFiles'))
    new_type = str(data.get('clientAuthType') or '').strip() if 'clientAuthType' in data else old_type
    files = _texts(data['clientAuthCAs']) if 'clientAuthCAs' in data else old_files
    if (new_type, files) == (old_type, old_files):
        return auth
    if new_type == 'NoClientCert' or (not new_type and (old_type or not old_files)):
        return {}
    out = {k: auth[k] for k in auth}
    _set(out, 'clientAuthType', new_type)
    _set(out, 'caFiles', files)
    return out


def edited(profile, data, checked):
    profile = profile if isinstance(profile, dict) else {}
    transport_tls.check_against(profile, checked)
    changes = {f: v for f, v in _sent(data, checked).items() if v != _shown(profile, f)}
    auth = _auth(profile)
    new_auth = _edited_auth(auth, data)
    if not changes and new_auth is auth:
        return profile
    out = {k: profile[k] for k in profile}
    for field, value in changes.items():
        _set(out, field, value)
    if new_auth is not auth:
        _set(out, 'clientAuth', new_auth)
    return out


def plain_copy(profile):
    return _plain(profile) if isinstance(profile, dict) else {}
