import functools
import hashlib
import os
import re
import threading

from core import agents_store, config, crypto, env, i18n, locks, monitoring_paths, settings_watch
from core.env import logger


def serialized(fn):
    @functools.wraps(fn)
    def wrapper(*args, **kwargs):
        with locks.file_lock(env.SETTINGS_PATH):
            _require_readable()
            return fn(*args, **kwargs)
    return wrapper


CARRIED = ('domains', 'cert_resolver', 'traefik_api_url', 'auth_enabled', 'password_hash', 'visible_tabs')


@serialized
def save_settings(*args, **kwargs):
    return _write_settings(*args, **kwargs)


@serialized
def update_settings(**changes):
    current = load_settings()
    fields  = {k: current.get(k) for k in CARRIED}
    fields.update(changes)
    return _write_settings(**fields)


@serialized
def bump_session_epoch(**changes):
    current = load_settings()
    fields  = {k: current.get(k) for k in CARRIED}
    fields.update(changes)
    fields['session_epoch'] = int(current.get('session_epoch') or 0) + 1
    _write_settings(**fields)
    return fields['session_epoch']


@serialized
def modify_settings(fn):
    current = load_settings()
    changes = fn(current)
    if not changes:
        return None
    fields = {k: current.get(k) for k in CARRIED}
    fields.update(changes)
    return _write_settings(**fields)


@serialized
def merge_settings_dicts(before: dict, **after):
    current = load_settings()
    fields  = {k: current.get(k) for k in CARRIED}
    for key, new in after.items():
        old    = before.get(key) or {}
        new    = new or {}
        merged = dict(current.get(key) or {})
        for k, v in new.items():
            if k not in old or old[k] != v:
                merged[k] = v
        for k in old:
            if k not in new:
                merged.pop(k, None)
        fields[key] = merged
    return _write_settings(**fields)

OPTIONAL_TABS = ['dashboard', 'routemap', 'docker', 'kubernetes', 'swarm', 'nomad', 'ecs', 'consulcatalog', 'redis', 'etcd', 'consul', 'zookeeper', 'http_provider', 'file_external', 'internal', 'certs', 'tls', 'crowdsec', 'plugins', 'logs', 'static']


UI_PREF_BOOLS = (
    'showStatCards', 'compactStatCards', 'showEntrypoints', 'showPqCard',
    'showDocsLink', 'showApiLink', 'showShortcutsBtn', 'showIpDiagBtn',
    'showTraefikBadge', 'showTmBadge', 'showRouteIcons', 'logsAutoRefresh',
    'showLangPicker',
)
UI_PREF_VIEWS = ('routeViewMode', 'mwViewMode', 'svcViewMode')
UI_PREF_SCOPES = ('statBarScope',)
UI_PREF_LAYOUTS = ('layoutMode',)
UI_PREF_DENSITY = ('dashPodDensity',)
UI_PREF_PLACEMENTS = ('staticPlacement',)
UI_PREF_LINES = ('logLines', 'pqLines')
STATIC_SECTION_KEYS = ('entrypoints', 'resolvers', 'providers', 'api', 'log', 'observability', 'system', 'plugins')
SETTINGS_SECTION_KEYS = ('connection', 'routes', 'system', 'auth', 'backups', 'ui',
                         'notifications', 'agents', 'agent-keys', 'about')
UI_PREF_SECTION_ALLOW = {
    'staticOpenSections': STATIC_SECTION_KEYS,
    'settingsOpenSections': SETTINGS_SECTION_KEYS,
}
UI_PREF_SECTION_LISTS = tuple(UI_PREF_SECTION_ALLOW)
UI_PREF_KEYS = (UI_PREF_BOOLS + UI_PREF_VIEWS + UI_PREF_SCOPES + UI_PREF_DENSITY
                + UI_PREF_LAYOUTS + UI_PREF_PLACEMENTS + UI_PREF_LINES + UI_PREF_SECTION_LISTS)


LOG_LINE_STEPS_DEFAULT = (100, 200, 500, 1000)
LOG_LINE_STEPS_COUNT = len(LOG_LINE_STEPS_DEFAULT)
LOG_LINE_MAX = 50000
LOG_LINE_FLOOR = 1000
_STEP_RE = re.compile(r'^[0-9]{1,6}$')


def parse_log_line_steps(value):
    if isinstance(value, str):
        items = [p.strip() for p in value.split(',')]
    elif isinstance(value, (list, tuple)):
        items = list(value)
    else:
        return None, 'count'
    if len(items) != LOG_LINE_STEPS_COUNT:
        return None, 'count'
    steps = []
    for item in items:
        if isinstance(item, bool):
            return None, 'range'
        if isinstance(item, int):
            n = item
        elif isinstance(item, str) and _STEP_RE.match(item.strip()):
            n = int(item.strip())
        else:
            return None, 'range'
        if n < 1 or n > LOG_LINE_MAX:
            return None, 'range'
        steps.append(n)
    if len(set(steps)) != len(steps):
        return None, 'duplicate'
    return sorted(steps), ''


def _env_log_line_steps() -> list:
    raw = os.environ.get('LOG_LINE_STEPS', '').strip()
    if raw:
        steps, err = parse_log_line_steps(raw)
        if steps:
            return steps
        logger.warning(f"LOG_LINE_STEPS ignored ({err}): give {LOG_LINE_STEPS_COUNT} different whole numbers from 1 to {LOG_LINE_MAX}, comma separated")
    return list(LOG_LINE_STEPS_DEFAULT)


def log_line_cap(settings: dict = None) -> int:
    steps = (settings if settings is not None else load_settings()).get('log_line_steps')
    steps, _err = parse_log_line_steps(steps)
    top = max(steps) if steps else max(LOG_LINE_STEPS_DEFAULT)
    return min(LOG_LINE_MAX, max(LOG_LINE_FLOOR, top))


def sanitize_visible_tabs(tabs) -> dict:
    if not isinstance(tabs, dict):
        return {}
    return {k: bool(v) for k, v in tabs.items() if k in OPTIONAL_TABS}


def sanitize_ui_prefs(prefs) -> dict:
    if not isinstance(prefs, dict):
        return {}
    out = {}
    for k in UI_PREF_BOOLS:
        if k in prefs:
            out[k] = bool(prefs[k])
    for k in UI_PREF_VIEWS:
        if k in prefs:
            v = str(prefs[k]).strip().lower()
            if v in ('grid', 'list'):
                out[k] = v
    for k in UI_PREF_SCOPES:
        if k in prefs:
            v = str(prefs[k]).strip().lower()
            if v in ('all', 'dashboard'):
                out[k] = v
    for k in UI_PREF_LAYOUTS:
        if k in prefs:
            v = str(prefs[k]).strip().lower()
            v = {'classic': 'fixed', 'modern': 'fluid'}.get(v, v)
            if v in ('fluid', 'fixed'):
                out[k] = v
    for k in UI_PREF_DENSITY:
        if k in prefs:
            v = str(prefs[k]).strip().lower()
            if v in ('list', 'icons'):
                out[k] = v
    for k in UI_PREF_PLACEMENTS:
        if k in prefs:
            v = str(prefs[k]).strip().lower()
            if v in ('off', 'settings', 'tab'):
                out[k] = v
    for k in UI_PREF_LINES:
        if k in prefs:
            v = prefs[k]
            if isinstance(v, str) and _STEP_RE.match(v.strip()):
                v = int(v.strip())
            if isinstance(v, int) and not isinstance(v, bool) and 1 <= v <= LOG_LINE_MAX:
                out[k] = v
    for k, allowed in UI_PREF_SECTION_ALLOW.items():
        if k in prefs and isinstance(prefs[k], list):
            seen = []
            for item in prefs[k]:
                s = str(item).strip()
                if s in allowed and s not in seen:
                    seen.append(s)
            out[k] = seen
    return out


CHANNEL_KINDS = ('discord', 'slack', 'ntfy', 'generic',
                 'gotify', 'pushover', 'pushbullet', 'telegram',
                 'unifiedpush')

CHANNEL_CATEGORIES = ('config', 'backup', 'security', 'traefik',
                      'certs', 'crowdsec', 'agent', 'update')

CHANNEL_SEVERITIES = ('info', 'success', 'warning', 'error')

CHANNEL_DIGESTS = ('immediate', 'hourly', 'daily')

_SECRET_KEEP = ('***',)


def _parse_channels(raw):
    out = []
    for item in raw or []:
        if not isinstance(item, dict):
            continue
        try:
            kind = str(item.get('kind', '')).strip().lower()
            if kind not in CHANNEL_KINDS:
                continue
            cats = [c for c in (item.get('categories') or []) if c in CHANNEL_CATEGORIES]
            sev = str(item.get('min_severity', 'info')).strip().lower()
            digest = str(item.get('digest', 'immediate')).strip().lower()
            out.append({
                'id':            str(item.get('id', '')).strip()[:40] or _new_channel_id(),
                'name':          str(item.get('name', '')).strip()[:60] or kind.title(),
                'kind':          kind,
                'enabled':       bool(item.get('enabled', True)),
                'url':           str(item.get('url', '')).strip()[:500],
                'token':         crypto.decrypt_secret(item.get('token', '')),
                'token2':        crypto.decrypt_secret(item.get('token2', '')),
                'username':      str(item.get('username', '')).strip()[:100],
                'password':      crypto.decrypt_secret(item.get('password', '')),
                'categories':    cats or list(CHANNEL_CATEGORIES),
                'min_severity':  sev if sev in CHANNEL_SEVERITIES else 'info',
                'digest':        digest if digest in CHANNEL_DIGESTS else 'immediate',
                'quiet_hours':   str(item.get('quiet_hours', '')).strip()[:11],
                'break_through': bool(item.get('break_through', False)),
            })
        except Exception:
            continue
    return out


def _dump_channels(channels):
    out = []
    for c in channels or []:
        if not isinstance(c, dict):
            continue
        out.append({
            'id':            str(c.get('id', '')),
            'name':          str(c.get('name', '')),
            'kind':          str(c.get('kind', '')),
            'enabled':       bool(c.get('enabled', True)),
            'url':           str(c.get('url', '')),
            'token':         crypto.encrypt_secret(c.get('token', '')) if c.get('token') else '',
            'token2':        crypto.encrypt_secret(c.get('token2', '')) if c.get('token2') else '',
            'username':      str(c.get('username', '')),
            'password':      crypto.encrypt_secret(c.get('password', '')) if c.get('password') else '',
            'categories':    list(c.get('categories') or []),
            'min_severity':  str(c.get('min_severity', 'info')),
            'digest':        str(c.get('digest', 'immediate')),
            'quiet_hours':   str(c.get('quiet_hours', '')),
            'break_through': bool(c.get('break_through', False)),
        })
    return out


def _env_bool(name: str, fallback: bool) -> bool:
    raw = os.environ.get(name, '').strip().lower()
    if raw in ('1', 'true', 'yes', 'on'):
        return True
    if raw in ('0', 'false', 'no', 'off'):
        return False
    return fallback


def _new_channel_id():
    import secrets as _s
    return 'ch_' + _s.token_hex(4)


RESTORE_OR_RESTART = 'Restore it, or restart Traefik Manager to use the file as it is'

_unreadable_reason = ''


def _mark(reason: str) -> None:
    global _unreadable_reason
    if reason and not _unreadable_reason:
        logger.error("%s: %s - keeping the existing configuration locked instead of treating this "
                     "as a first run. Fix or restore the file, then reload.", env.SETTINGS_PATH, reason)
    _unreadable_reason = reason


def settings_unreadable() -> str:
    return _unreadable_reason


def unreadable_error() -> config.ConfigUnreadable:
    return config.ConfigUnreadable(env.SETTINGS_PATH, _unreadable_reason)


def _require_readable() -> None:
    _settings, reason = _load_state()
    if reason:
        raise config.ConfigUnreadable(env.SETTINGS_PATH, reason)


def load_settings(fresh: bool = False) -> dict:
    return _load_state(fresh)[0]


def _load_state(fresh: bool = False) -> tuple:
    settings, reason = _read_state(fresh)
    if reason:
        settings = dict(_defaults(), oidc_enabled=False, session_epoch=settings_watch.last_epoch())
    _mark(reason)
    return settings, reason


def _read_state(fresh: bool) -> tuple:
    blob, digest = config.read_for_cache(env.SETTINGS_PATH)
    if blob is None:
        try:
            os.lstat(env.SETTINGS_PATH)
        except FileNotFoundError:
            gone = settings_watch.missing()
            return _defaults(), gone and f'{gone}. {RESTORE_OR_RESTART}'
        except OSError:
            pass
        return _defaults(), 'the file exists but could not be read'
    _, agents_digest = config.read_for_cache(env.AGENTS_PATH)
    key = (digest, agents_digest)
    hit = None if fresh else config.cached_parse('settings', key)
    if hit is None:
        hit = config.store_parse('settings', key, _parse_settings(blob))
    settings, reason, held = hit
    if not reason:
        lost = settings_watch.accept(digest.hex(), held, settings['session_epoch'],
                                     set(settings) - {'agents', 'crowdsec_read_timeout'})
        reason = lost and f'{lost}. {RESTORE_OR_RESTART}'
    return settings, reason


def _settings_document(raw: str) -> dict:
    try:
        data = config.yaml_safe.load(raw) or {}
    except Exception as first:
        stripped = re.sub(r'(?m)^[-\.]{3}\s*$\n?', '', raw)
        try:
            data = config.yaml_safe.load(stripped) or {}
        except Exception:
            data = {}
            for part in re.split(r'(?m)^---\s*$', raw):
                try:
                    doc = config.yaml_safe.load(part.strip())
                except Exception:
                    raise first from None
                if isinstance(doc, dict):
                    data.update(doc)
    if not isinstance(data, dict):
        raise ValueError('it is not a map of settings')
    return data


def _defaults() -> dict:
    return {
        'domains':              config.parse_domains(os.environ.get('DOMAINS', 'example.com')) or ['example.com'],
        'cert_resolver':        os.environ.get('CERT_RESOLVER', 'cloudflare'),
        'traefik_api_url':      os.environ.get('TRAEFIK_API_URL', 'http://traefik:8080'),
        'auth_enabled':         True,
        'auth_external_ack':    False,
        'password_hash':        '',
        'visible_tabs':         {t: False for t in OPTIONAL_TABS},
        'must_change_password': False,
        'setup_password_reset': False,
        'setup_complete':       False,
        'session_epoch':        0,
        'admin_password_fp':    '',
        'otp_secret':           '',
        'otp_enabled':          False,
        'disabled_routes':      {},
        'managed_middlewares':  {},
        'api_keys':             [],
        'api_key_enabled':      False,
        'self_route':           {'domain': '', 'service_url': ''},
        'acme_json_path':       '',
        'access_log_path':      '',
        'static_config_path':   '',
        'oidc_enabled':         _env_bool('OIDC_ENABLED', False),
        'oidc_provider_url':    os.environ.get('OIDC_PROVIDER_URL', ''),
        'oidc_client_id':       os.environ.get('OIDC_CLIENT_ID', ''),
        'oidc_client_secret':   os.environ.get('OIDC_CLIENT_SECRET', ''),
        'oidc_display_name':    os.environ.get('OIDC_DISPLAY_NAME', 'OIDC'),
        'oidc_allowed_emails':  os.environ.get('OIDC_ALLOWED_EMAILS', ''),
        'oidc_allowed_groups':  os.environ.get('OIDC_ALLOWED_GROUPS', ''),
        'oidc_groups_claim':    os.environ.get('OIDC_GROUPS_CLAIM', 'groups'),
        'oidc_allow_any_authenticated': _env_bool('OIDC_ALLOW_ANY_AUTHENTICATED', False),
        'oidc_auto_login':      _env_bool('OIDC_AUTO_LOGIN', False),
        'default_theme':        'dark',
        'default_language':     '',
        'ui_prefs':             {},
        'geoip_enabled':        False,
        'geoip_db_path':        '',
        'route_check_enabled':  True,
        'route_check_interval': 300,
        'provider_tabs_seen':   [],
        'notification_channels': [],
        'notifications_read_until': 0,
        'webhook_url':          '',
        'webhook_type':         'discord',
        'webhook_username':     '',
        'webhook_password':     '',
        'crowdsec_lapi_url':    '',
        'crowdsec_api_key':     '',
        'crowdsec_machine_id':       '',
        'crowdsec_machine_password': '',
        'crowdsec_client_cert':      '',
        'crowdsec_client_key':       '',
        'crowdsec_ca_cert':          '',
        'crowdsec_read_timeout':     '',
        'crowdsec_alert_limit':      '',
        'traefik_api_user':          os.environ.get('TRAEFIK_API_USER', ''),
        'traefik_api_password':      os.environ.get('TRAEFIK_API_PASSWORD', ''),
        'git_backup_enabled':        False,
        'git_backup_repo':           '',
        'git_backup_branch':         'main',
        'git_backup_username':       '',
        'git_backup_token':          '',
        'git_backup_commit_message': 'traefik-manager: {action} at {timestamp}',
        'git_backup_auto_push':      True,
        'agents':                    [],
        'agent_api_rate_limit':      int(os.environ.get('AGENT_API_RATE_LIMIT', 30)),
        'backup_keep_count':         int(os.environ.get('BACKUP_KEEP_COUNT', 0)),
        'log_line_steps':            _env_log_line_steps(),
    }


def _parse_settings(blob) -> tuple:
    defaults = _defaults()
    try:
        data = _settings_document(blob.decode('utf-8'))
        merged = defaults.copy()
        if 'domains' in data and isinstance(data['domains'], list):
            merged['domains'] = config.parse_domains(data['domains'])
        if 'cert_resolver' in data:
            merged['cert_resolver'] = str(data['cert_resolver']).strip()
        if 'traefik_api_url' in data:
            merged['traefik_api_url'] = config.safe_api_url(str(data['traefik_api_url'])) or defaults['traefik_api_url']
        if 'auth_enabled' in data:
            merged['auth_enabled'] = bool(data['auth_enabled'])
        if 'auth_external_ack' in data:
            merged['auth_external_ack'] = bool(data['auth_external_ack'])
        if 'password_hash' in data:
            merged['password_hash'] = str(data['password_hash']).strip()
        if 'visible_tabs' in data and isinstance(data['visible_tabs'], dict):
            vt = {t: False for t in OPTIONAL_TABS}
            for t in OPTIONAL_TABS:
                if t in data['visible_tabs']:
                    vt[t] = bool(data['visible_tabs'][t])
            merged['visible_tabs'] = vt
        if 'must_change_password' in data:
            merged['must_change_password'] = bool(data['must_change_password'])
        if 'setup_password_reset' in data:
            merged['setup_password_reset'] = bool(data['setup_password_reset'])
        if 'setup_complete' in data:
            merged['setup_complete'] = bool(data['setup_complete'])
        if 'session_epoch' in data:
            try:
                merged['session_epoch'] = max(0, int(data['session_epoch']))
            except (TypeError, ValueError):
                merged['session_epoch'] = 0
        if 'admin_password_fp' in data:
            merged['admin_password_fp'] = str(data['admin_password_fp'] or '').strip()
        if 'otp_secret' in data:
            merged['otp_secret'] = crypto.decrypt_secret(str(data['otp_secret']).strip())
        if 'otp_enabled' in data:
            merged['otp_enabled'] = bool(data['otp_enabled'])
        else:
            if merged['password_hash']:
                merged['setup_complete'] = True
        if 'disabled_routes' in data and isinstance(data['disabled_routes'], dict):
            merged['disabled_routes'] = dict(data['disabled_routes'])
        if 'managed_middlewares' in data and isinstance(data['managed_middlewares'], dict):
            merged['managed_middlewares'] = dict(data['managed_middlewares'])
        if 'api_keys' in data and isinstance(data['api_keys'], list):
            keys = []
            seen = set()
            for k in data['api_keys']:
                if isinstance(k, dict) and k.get('name') and k.get('hash') and k.get('preview'):
                    key_id = api_key_id(k, seen)
                    seen.add(key_id)
                    keys.append({
                        'id':         key_id,
                        'name':       str(k['name'])[:50],
                        'hash':       str(k['hash']),
                        'preview':    str(k['preview']),
                        'created_at': str(k.get('created_at', '')),
                    })
            merged['api_keys'] = keys
        elif 'api_key_hash' in data and str(data['api_key_hash']).strip():
            merged['api_keys'] = [{
                'id':         api_key_id({'hash': str(data['api_key_hash']).strip()}, set()),
                'name':       'Default',
                'hash':       str(data['api_key_hash']).strip(),
                'preview':    str(data.get('api_key_preview', '')).strip(),
                'created_at': '',
            }]
        merged['api_key_enabled'] = len(merged['api_keys']) > 0
        if 'self_route' in data and isinstance(data['self_route'], dict):
            sr = data['self_route']
            merged['self_route'] = {
                'domain':      str(sr.get('domain', '')).strip(),
                'service_url': str(sr.get('service_url', '')).strip(),
                'router_name': str(sr.get('router_name', 'traefik-manager')).strip() or 'traefik-manager',
                'entry_point': str(sr.get('entry_point', '')).strip(),
            }
        if 'acme_json_path' in data:
            merged['acme_json_path'] = str(data['acme_json_path']).strip()
        if 'access_log_path' in data:
            merged['access_log_path'] = str(data['access_log_path']).strip()
        if 'static_config_path' in data:
            merged['static_config_path'] = str(data['static_config_path']).strip()
        if 'oidc_enabled' in data:
            merged['oidc_enabled'] = bool(data['oidc_enabled'])
        if 'oidc_provider_url' in data:
            merged['oidc_provider_url'] = str(data['oidc_provider_url']).strip()
        if 'oidc_client_id' in data:
            merged['oidc_client_id'] = str(data['oidc_client_id']).strip()
        if 'oidc_client_secret' in data:
            merged['oidc_client_secret'] = crypto.decrypt_secret(str(data['oidc_client_secret']).strip())
        if 'oidc_display_name' in data:
            merged['oidc_display_name'] = str(data['oidc_display_name']).strip()
        if 'oidc_allowed_emails' in data:
            merged['oidc_allowed_emails'] = str(data['oidc_allowed_emails']).strip()
        if 'oidc_allowed_groups' in data:
            merged['oidc_allowed_groups'] = str(data['oidc_allowed_groups']).strip()
        if 'oidc_allow_any_authenticated' in data:
            merged['oidc_allow_any_authenticated'] = bool(data['oidc_allow_any_authenticated'])
        if 'oidc_groups_claim' in data:
            merged['oidc_groups_claim'] = str(data['oidc_groups_claim']).strip()
        if 'oidc_auto_login' in data:
            merged['oidc_auto_login'] = bool(data['oidc_auto_login'])
        if 'default_theme' in data:
            _dt = str(data['default_theme']).strip().lower()
            merged['default_theme'] = _dt if _dt in ('dark', 'light', 'system') else 'dark'
        if 'default_language' in data:
            merged['default_language'] = i18n.normalize(data['default_language']) or ''
        if isinstance(data.get('ui_prefs'), dict):
            merged['ui_prefs'] = sanitize_ui_prefs(data['ui_prefs'])
        if 'geoip_enabled' in data:
            merged['geoip_enabled'] = bool(data['geoip_enabled'])
        if 'geoip_db_path' in data:
            merged['geoip_db_path'] = str(data['geoip_db_path']).strip()
        if 'route_check_enabled' in data:
            merged['route_check_enabled'] = bool(data['route_check_enabled'])
        if 'provider_tabs_seen' in data and isinstance(data['provider_tabs_seen'], list):
            merged['provider_tabs_seen'] = [str(t) for t in data['provider_tabs_seen'] if str(t) in OPTIONAL_TABS]
        if 'route_check_interval' in data:
            try:
                merged['route_check_interval'] = int(data['route_check_interval'])
            except (TypeError, ValueError):
                pass
        if 'notifications_read_until' in data:
            try:
                merged['notifications_read_until'] = max(0, int(data['notifications_read_until']))
            except (TypeError, ValueError):
                merged['notifications_read_until'] = 0
        if 'notification_channels' in data and isinstance(data['notification_channels'], list):
            merged['notification_channels'] = _parse_channels(data['notification_channels'])
        elif str(data.get('webhook_url', '')).strip():
            merged['notification_channels'] = _parse_channels([{
                'id':       'legacy',
                'name':     'Webhook',
                'kind':     str(data.get('webhook_type', 'discord')).strip() or 'discord',
                'enabled':  True,
                'url':      str(data.get('webhook_url', '')).strip(),
                'username': str(data.get('webhook_username', '')).strip(),
                'password': data.get('webhook_password', ''),
            }])
        if 'webhook_url' in data:
            merged['webhook_url'] = str(data['webhook_url']).strip()
        if 'webhook_type' in data:
            merged['webhook_type'] = str(data['webhook_type']).strip()
        if 'webhook_username' in data:
            merged['webhook_username'] = str(data['webhook_username']).strip()
        if 'webhook_password' in data:
            merged['webhook_password'] = crypto.decrypt_secret(str(data['webhook_password']))
        if 'crowdsec_lapi_url' in data:
            merged['crowdsec_lapi_url'] = str(data['crowdsec_lapi_url']).strip()
        if 'crowdsec_api_key' in data:
            merged['crowdsec_api_key'] = crypto.decrypt_secret(str(data['crowdsec_api_key']))
        if 'crowdsec_machine_id' in data:
            merged['crowdsec_machine_id'] = str(data['crowdsec_machine_id']).strip()
        if 'crowdsec_machine_password' in data:
            merged['crowdsec_machine_password'] = crypto.decrypt_secret(str(data['crowdsec_machine_password']))
        for _ck in ('crowdsec_client_cert', 'crowdsec_client_key', 'crowdsec_ca_cert',
                    'crowdsec_read_timeout', 'crowdsec_alert_limit'):
            if _ck in data:
                merged[_ck] = str(data[_ck]).strip()
        if 'traefik_api_user' in data:
            merged['traefik_api_user'] = str(data['traefik_api_user']).strip()
        if 'traefik_api_password' in data:
            merged['traefik_api_password'] = crypto.decrypt_secret(str(data['traefik_api_password']))
        if 'git_backup_enabled' in data:
            merged['git_backup_enabled'] = bool(data['git_backup_enabled'])
        if 'git_backup_repo' in data:
            merged['git_backup_repo'] = str(data['git_backup_repo']).strip()
        if 'git_backup_branch' in data:
            merged['git_backup_branch'] = str(data['git_backup_branch']).strip() or 'main'
        if 'git_backup_username' in data:
            merged['git_backup_username'] = str(data['git_backup_username']).strip()
        if 'git_backup_token' in data:
            merged['git_backup_token'] = crypto.decrypt_secret(str(data['git_backup_token']))
        if 'git_backup_commit_message' in data:
            merged['git_backup_commit_message'] = str(data['git_backup_commit_message']).strip() or 'traefik-manager: {action} at {timestamp}'
        if 'git_backup_auto_push' in data:
            merged['git_backup_auto_push'] = bool(data['git_backup_auto_push'])
        merged['agents'] = agents_store.load_agents()
        if 'agent_api_rate_limit' in data:
            try:
                merged['agent_api_rate_limit'] = max(1, int(data['agent_api_rate_limit']))
            except Exception:
                pass
        if 'backup_keep_count' in data:
            try:
                merged['backup_keep_count'] = max(0, int(data['backup_keep_count']))
            except Exception:
                pass
        if 'log_line_steps' in data:
            steps, _err = parse_log_line_steps(data['log_line_steps'])
            if steps:
                merged['log_line_steps'] = steps
        return merged, '', settings_watch.held_in(data)
    except Exception as e:
        return defaults, config._parse_error_line(e) or type(e).__name__, None

def _write_settings(domains, cert_resolver, traefik_api_url,
                  auth_enabled=True, auth_external_ack=None, password_hash='', visible_tabs=None,
                  must_change_password=None, setup_password_reset=None, setup_complete=None,
                  session_epoch=None, admin_password_fp=None,
                  otp_secret=None, otp_enabled=None,
                  api_keys=None,
                  disabled_routes=None,
                  managed_middlewares=None,
                  self_route=None,
                  acme_json_path=None,
                  access_log_path=None,
                  static_config_path=None,
                  oidc_enabled=None, oidc_provider_url=None, oidc_client_id=None,
                  oidc_client_secret=None, oidc_display_name=None,
                  oidc_allowed_emails=None, oidc_allowed_groups=None,
                  oidc_allow_any_authenticated=None,
                  oidc_auto_login=None,
                  notification_channels=None, notifications_read_until=None,
                  oidc_groups_claim=None, webhook_url=None, webhook_type=None,
                  webhook_username=None, webhook_password=None,
                  crowdsec_lapi_url=None, crowdsec_api_key=None, crowdsec_alert_limit=None,
                  crowdsec_machine_id=None, crowdsec_machine_password=None,
                  crowdsec_client_cert=None, crowdsec_client_key=None,
                  crowdsec_ca_cert=None,
                  traefik_api_user=None, traefik_api_password=None,
                  git_backup_enabled=None, git_backup_repo=None,
                  git_backup_branch=None, git_backup_username=None,
                  git_backup_token=None, git_backup_commit_message=None,
                  git_backup_auto_push=None,
                  agent_api_rate_limit=None, backup_keep_count=None,
                  default_theme=None, default_language=None, ui_prefs=None,
                  geoip_enabled=None, geoip_db_path=None,
                  route_check_enabled=None, route_check_interval=None,
                  provider_tabs_seen=None, log_line_steps=None):
    if visible_tabs is None:
        visible_tabs = {t: False for t in OPTIONAL_TABS}
    _cur = load_settings()
    if auth_external_ack is None:
        auth_external_ack = _cur.get('auth_external_ack', False)
    if must_change_password is None:
        must_change_password = _cur.get('must_change_password', False)
    if setup_password_reset is None:
        setup_password_reset = _cur.get('setup_password_reset', False)
    if setup_complete is None:
        setup_complete = _cur.get('setup_complete', False)
    if session_epoch is None:
        session_epoch = _cur.get('session_epoch', 0)
    if admin_password_fp is None:
        admin_password_fp = _cur.get('admin_password_fp', '')
    if otp_secret is None:
        otp_secret = _cur.get('otp_secret', '')
    if otp_enabled is None:
        otp_enabled = _cur.get('otp_enabled', False)
    if api_keys is None:
        api_keys = _cur.get('api_keys', [])
    if self_route is None:
        self_route = _cur.get('self_route', {'domain': '', 'service_url': ''})
    if disabled_routes is None:
        disabled_routes = _cur.get('disabled_routes', {})
    if managed_middlewares is None:
        managed_middlewares = _cur.get('managed_middlewares', {})
    if acme_json_path is None:
        acme_json_path = _cur.get('acme_json_path', '')
    if ui_prefs is None:
        ui_prefs = _cur.get('ui_prefs', {})
    ui_prefs = sanitize_ui_prefs(ui_prefs)
    if default_theme is None:
        default_theme = _cur.get('default_theme', 'dark')
    default_theme = str(default_theme).strip().lower()
    if default_theme not in ('dark', 'light', 'system'):
        default_theme = 'dark'
    if default_language is None:
        default_language = _cur.get('default_language', '')
    default_language = i18n.normalize(default_language) or ''
    if geoip_enabled is None:
        geoip_enabled = _cur.get('geoip_enabled', False)
    if geoip_db_path is None:
        geoip_db_path = _cur.get('geoip_db_path', '')
    if route_check_enabled is None:
        route_check_enabled = _cur.get('route_check_enabled', True)
    if route_check_interval is None:
        route_check_interval = _cur.get('route_check_interval', 300)
    if provider_tabs_seen is None:
        provider_tabs_seen = _cur.get('provider_tabs_seen', [])
    if access_log_path is None:
        access_log_path = _cur.get('access_log_path', '')
    if static_config_path is None:
        static_config_path = _cur.get('static_config_path', '')
    if oidc_enabled is None:
        oidc_enabled = _cur.get('oidc_enabled', False)
    if oidc_provider_url is None:
        oidc_provider_url = _cur.get('oidc_provider_url', '')
    if oidc_client_id is None:
        oidc_client_id = _cur.get('oidc_client_id', '')
    if oidc_client_secret is None:
        oidc_client_secret = _cur.get('oidc_client_secret', '')
    if oidc_display_name is None:
        oidc_display_name = _cur.get('oidc_display_name', 'OIDC')
    if oidc_allowed_emails is None:
        oidc_allowed_emails = _cur.get('oidc_allowed_emails', '')
    if oidc_allowed_groups is None:
        oidc_allowed_groups = _cur.get('oidc_allowed_groups', '')
    if oidc_allow_any_authenticated is None:
        oidc_allow_any_authenticated = _cur.get('oidc_allow_any_authenticated', False)
    if oidc_groups_claim is None:
        oidc_groups_claim = _cur.get('oidc_groups_claim', 'groups')
    if oidc_auto_login is None:
        oidc_auto_login = _cur.get('oidc_auto_login', False)
    if notification_channels is None:
        notification_channels = _cur.get('notification_channels', [])
    if notifications_read_until is None:
        notifications_read_until = _cur.get('notifications_read_until', 0)
    if webhook_url is None:
        webhook_url = _cur.get('webhook_url', '')
    if webhook_type is None:
        webhook_type = _cur.get('webhook_type', 'discord')
    if webhook_username is None:
        webhook_username = _cur.get('webhook_username', '')
    if webhook_password is None:
        webhook_password = _cur.get('webhook_password', '')
    if crowdsec_lapi_url is None:
        crowdsec_lapi_url = _cur.get('crowdsec_lapi_url', '')
    if crowdsec_api_key is None:
        crowdsec_api_key = _cur.get('crowdsec_api_key', '')
    if crowdsec_alert_limit is None:
        crowdsec_alert_limit = _cur.get('crowdsec_alert_limit', '')
    if crowdsec_machine_id is None:
        crowdsec_machine_id = _cur.get('crowdsec_machine_id', '')
    if crowdsec_machine_password is None:
        crowdsec_machine_password = _cur.get('crowdsec_machine_password', '')
    if crowdsec_client_cert is None:
        crowdsec_client_cert = _cur.get('crowdsec_client_cert', '')
    if crowdsec_client_key is None:
        crowdsec_client_key = _cur.get('crowdsec_client_key', '')
    if crowdsec_ca_cert is None:
        crowdsec_ca_cert = _cur.get('crowdsec_ca_cert', '')
    if traefik_api_user is None:
        traefik_api_user = _cur.get('traefik_api_user', '')
    if traefik_api_password is None:
        traefik_api_password = _cur.get('traefik_api_password', '')
    if git_backup_enabled is None:
        git_backup_enabled = _cur.get('git_backup_enabled', False)
    if git_backup_repo is None:
        git_backup_repo = _cur.get('git_backup_repo', '')
    if git_backup_branch is None:
        git_backup_branch = _cur.get('git_backup_branch', 'main')
    if git_backup_username is None:
        git_backup_username = _cur.get('git_backup_username', '')
    if git_backup_token is None:
        git_backup_token = _cur.get('git_backup_token', '')
    if git_backup_commit_message is None:
        git_backup_commit_message = _cur.get('git_backup_commit_message', 'traefik-manager: {action} at {timestamp}')
    if git_backup_auto_push is None:
        git_backup_auto_push = _cur.get('git_backup_auto_push', True)
    if agent_api_rate_limit is None:
        agent_api_rate_limit = _cur.get('agent_api_rate_limit', int(os.environ.get('AGENT_API_RATE_LIMIT', 30)))
    if backup_keep_count is None:
        backup_keep_count = _cur.get('backup_keep_count', int(os.environ.get('BACKUP_KEEP_COUNT', 0)))
    if log_line_steps is None:
        log_line_steps = _cur.get('log_line_steps')
    log_line_steps, _err = parse_log_line_steps(log_line_steps)
    if not log_line_steps:
        log_line_steps = _cur.get('log_line_steps') or list(LOG_LINE_STEPS_DEFAULT)
    otp_secret = crypto.encrypt_secret(otp_secret)
    oidc_client_secret_enc = crypto.encrypt_secret(oidc_client_secret) if oidc_client_secret else ''
    os.makedirs(os.path.dirname(env.SETTINGS_PATH), exist_ok=True)
    import json as _json
    def _plain(v):
        try:
            return _json.loads(_json.dumps(v, default=str))
        except Exception:
            return v
    tmp = f"{env.SETTINGS_PATH}.tmp.{os.getpid()}.{threading.get_ident()}"
    _doc = _plain({
        'domains':              domains,
        'cert_resolver':        cert_resolver,
        'traefik_api_url':      traefik_api_url,
        'auth_enabled':         auth_enabled,
        'auth_external_ack':    auth_external_ack,
        'password_hash':        password_hash,
        'visible_tabs':         visible_tabs,
        'must_change_password': must_change_password,
        'setup_password_reset': bool(setup_password_reset),
        'setup_complete':       setup_complete,
        'session_epoch':        int(session_epoch or 0),
        'admin_password_fp':    str(admin_password_fp or ''),
        'otp_secret':           otp_secret,
        'otp_enabled':          otp_enabled,
        'disabled_routes':      disabled_routes,
        'managed_middlewares':  managed_middlewares,
        'api_keys':             api_keys,
        'api_key_enabled':      len(list(api_keys)) > 0,
        'self_route':           self_route,
        'acme_json_path':       acme_json_path,
        'access_log_path':      access_log_path,
        'static_config_path':   static_config_path,
        'oidc_enabled':         oidc_enabled,
        'oidc_provider_url':    oidc_provider_url,
        'oidc_client_id':       oidc_client_id,
        'oidc_client_secret':   oidc_client_secret_enc,
        'oidc_display_name':    oidc_display_name,
        'oidc_allowed_emails':  oidc_allowed_emails,
        'oidc_allowed_groups':  oidc_allowed_groups,
        'oidc_allow_any_authenticated': bool(oidc_allow_any_authenticated),
        'oidc_auto_login':      bool(oidc_auto_login),
        'default_theme':        default_theme,
        'default_language':     default_language,
        'ui_prefs':             ui_prefs,
        'geoip_enabled':        bool(geoip_enabled),
        'geoip_db_path':        str(geoip_db_path or '').strip(),
        'route_check_enabled':  bool(route_check_enabled),
        'route_check_interval': int(route_check_interval or 300),
        'provider_tabs_seen':   [str(t) for t in (provider_tabs_seen or []) if str(t) in OPTIONAL_TABS],
        'oidc_groups_claim':    oidc_groups_claim,
        'notification_channels': _dump_channels(notification_channels),
        'notifications_read_until': int(notifications_read_until or 0),
        'webhook_url':          webhook_url,
        'webhook_type':         webhook_type,
        'webhook_username':     webhook_username,
        'webhook_password':     crypto.encrypt_secret(webhook_password) if webhook_password else '',
        'crowdsec_lapi_url':    crowdsec_lapi_url,
        'crowdsec_api_key':     crypto.encrypt_secret(crowdsec_api_key) if crowdsec_api_key else '',
        'crowdsec_alert_limit':  str(crowdsec_alert_limit or '').strip(),
        'crowdsec_machine_id':       crowdsec_machine_id,
        'crowdsec_machine_password': crypto.encrypt_secret(crowdsec_machine_password) if crowdsec_machine_password else '',
        'crowdsec_client_cert':      str(crowdsec_client_cert).strip(),
        'crowdsec_client_key':       str(crowdsec_client_key).strip(),
        'crowdsec_ca_cert':          str(crowdsec_ca_cert).strip(),
        'traefik_api_user':          traefik_api_user,
        'traefik_api_password':      crypto.encrypt_secret(traefik_api_password) if traefik_api_password else '',
        'git_backup_enabled':        git_backup_enabled,
        'git_backup_repo':           git_backup_repo,
        'git_backup_branch':         git_backup_branch,
        'git_backup_username':       git_backup_username,
        'git_backup_token':          crypto.encrypt_secret(git_backup_token) if git_backup_token else '',
        'git_backup_commit_message': git_backup_commit_message,
        'git_backup_auto_push':      git_backup_auto_push,
        'agent_api_rate_limit':      agent_api_rate_limit,
        'backup_keep_count':         backup_keep_count,
        'log_line_steps':            [int(n) for n in log_line_steps],
    })
    try:
        with config.open_private(tmp, env.SETTINGS_PATH) as f:
            config.yaml.dump(_doc, f)
        os.replace(tmp, env.SETTINGS_PATH)
    finally:
        if os.path.exists(tmp):
            try:
                os.unlink(tmp)
            except OSError:
                pass
    settings_watch.forget()
    _load_state()
    logger.info("Manager settings saved")


_PATH_FIELDS = {
    'acme':   ('acme_json_path', 'ACME_JSON_PATH', '/app/acme.json'),
    'log':    ('access_log_path', 'ACCESS_LOG_PATH', '/app/logs/access.log'),
    'static': ('static_config_path', 'STATIC_CONFIG_PATH', ''),
    'geoip':  ('geoip_db_path', 'GEOIP_DB_PATH', ''),
}
_refused = {}
_refused_logged = set()


def saved_path_problem(kind: str, value: str) -> str:
    _field, env_name, _default = _PATH_FIELDS[kind]
    value = str(value or '').strip()
    if not value or value == os.environ.get(env_name, '').strip():
        return ''
    found = config.settings_path_problem(kind, value)
    if found or kind not in ('log', 'geoip'):
        return found
    saved = load_settings()
    return monitoring_paths.problem(
        kind, value,
        acme=[saved.get('acme_json_path'), os.environ.get('ACME_JSON_PATH', _PATH_FIELDS['acme'][2])],
        static_path=saved.get('static_config_path') or os.environ.get('STATIC_CONFIG_PATH', '').strip(),
        own_files=[saved.get(f'crowdsec_{name}') or os.environ.get(f'CROWDSEC_{name.upper()}')
                   for name in ('client_cert', 'client_key', 'ca_cert')])


def refused_path(kind: str) -> str:
    return _refused.get(kind, '')


def _saved_path(kind: str) -> tuple:
    field   = _PATH_FIELDS[kind][0]
    saved   = str(load_settings().get(field, '') or '').strip()
    problem = saved_path_problem(kind, saved)
    if problem and (kind, saved) not in _refused_logged and len(_refused_logged) < 100:
        _refused_logged.add((kind, saved))
        logger.warning(f"Ignoring {field} from manager.yml: {problem}")
    return saved, problem


def get_geoip_db_path() -> str:
    saved, problem = _saved_path('geoip')
    return ('' if problem else saved) or os.environ.get('GEOIP_DB_PATH', '').strip()


def _configured_path(kind: str) -> str:
    _field, env_name, default = _PATH_FIELDS[kind]
    saved, problem = _saved_path(kind)
    if problem:
        _refused[kind] = problem
        env.set_settings_paths(kind, '')
        return ''
    _refused.pop(kind, None)
    path = saved or os.environ.get(env_name, default)
    env.set_settings_paths(kind, path)
    return path


def _get_acme_json_path() -> str:
    return _configured_path('acme')


def get_acme_json_paths() -> list:
    raw = _get_acme_json_path()
    out = []
    for part in (p.strip() for p in raw.split(',')):
        if not part:
            continue
        if os.path.isdir(part):
            try:
                for name in sorted(os.listdir(part)):
                    if name.endswith('.json'):
                        full = os.path.join(part, name)
                        if os.path.isfile(full) and full not in out:
                            out.append(full)
            except OSError as e:
                logger.warning(f"Could not list acme directory {part!r}: {e}")
        elif part not in out:
            out.append(part)
    return out

def _get_access_log_path() -> str:
    return _configured_path('log')

def _get_static_config_path() -> str:
    return _configured_path('static')

API_KEY_ID_RE = re.compile(r'^[A-Za-z0-9_-]{8,64}$')


def api_key_id(entry: dict, taken: set) -> str:
    current = str(entry.get('id') or '')
    if API_KEY_ID_RE.match(current) and current not in taken:
        return current
    seed = str(entry.get('hash', ''))
    n = 0
    while True:
        candidate = 'k' + hashlib.sha256(f'{seed}#{n}'.encode()).hexdigest()[:16]
        if candidate not in taken:
            return candidate
        n += 1


def _get_restart_method() -> str:
    return os.environ.get('RESTART_METHOD', 'proxy').lower()
