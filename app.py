import errno
import fcntl
import copy
import json
import os
import re
import time
import math
import base64
import hashlib
import hmac
from urllib.parse import quote, urlparse, urlsplit, urlunsplit
import shutil
import stat
import secrets
import threading
import ipaddress
import requests
import urllib3
urllib3.disable_warnings(urllib3.exceptions.InsecureRequestWarning)
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timezone, timedelta
import click
from flask import (Flask, render_template, request, redirect,
                   url_for, flash, jsonify, abort, session, send_file, g, has_request_context)
from functools import wraps
from werkzeug.middleware.proxy_fix import ProxyFix
from ruamel.yaml.comments import CommentedMap
from ruamel.yaml.nodes import MappingNode
from ruamel.yaml import YAML
from ruamel.yaml import YAML as SafeYAML
from ruamel.yaml.scalarstring import DoubleQuotedScalarString
from io import StringIO

from core import http_ua
from core import env
from core.env import GITHUB_REPO, APP_VERSION, logger, PROXY_FIX_HOPS
from core import crypto

from core import config as _cfg
yaml                   = _cfg.yaml
_yaml_safe             = _cfg.yaml_safe
_safe_file_path        = _cfg.safe_file_path
_readable_config_path  = _cfg.readable_config_path
_is_safe_path          = _cfg.is_safe_path
_resolve_config_path   = _cfg.resolve_config_path
_safe_api_url          = _cfg.safe_api_url
_same_api_origin       = _cfg.same_api_origin
_sanitize_go_templates = _cfg.sanitize_go_templates
_restore_go_templates  = _cfg.restore_go_templates
load_config            = _cfg.load_config
_strip_empty_sections  = _cfg.strip_empty_sections
save_config            = _cfg.save_config
_svc_key               = _cfg.svc_key
_as_dict               = _cfg.as_dict
_load_config_display         = _cfg._load_config_display
_get_config_parse_errors     = _cfg._get_config_parse_errors
from core import agents_store as _ag
from core import settings as _settings
from core import log_tail as _log_tail
OPTIONAL_TABS     = _settings.OPTIONAL_TABS
load_settings     = _settings.load_settings
save_settings     = _settings.save_settings
update_settings   = _settings.update_settings
_get_acme_json_path      = _settings._get_acme_json_path
_get_access_log_path     = _settings._get_access_log_path
_get_static_config_path  = _settings._get_static_config_path
_get_restart_method      = _settings._get_restart_method
load_agents       = _ag.load_agents
save_agents_file  = _ag.save_agents_file
_save_agents      = _ag.encrypt_agents
_parse_agent_dict = _ag.parse_agent_dict
from core import backups as _back
from core import notifications as _noti
from core import notify_providers as _notify_providers
from core import monitor as _monitor
from core import reachability as _reach
from core import net_guard as _net_guard
from core import names as _naming
from core import providers as _providers
from core import cert_usage as _cert_usage
from core import locks as _locks
from core import acme_store as _acme
from core import route_health as _rh
from core import oidc_tokens as _oidc_tokens
from core import updates as _updates
from core import traefik as _trae
from core import agents_http as _agen
from core import agent_errors as _agent_err
from core import git as _git
from core import auth as _auth
from core import confirm as _confirm
from core import routes_build as _rb
from flask_babel import gettext
from core import i18n as _i18n
from core import crowdsec as _crowd
from core import certs as _certs
from core import docker_api as _docker_api
_parse_cert_expiry           = _certs._parse_cert_expiry
_certs_from_tls_configs      = _certs._certs_from_tls_configs
from core import self_route as _self_r
_self_route_path             = _self_r._self_route_path
_detect_self_route_domain    = _self_r._detect_self_route_domain
_detect_self_route_from_own_labels = _self_r._detect_self_route_from_own_labels
_find_existing_self_route    = _self_r._find_existing_self_route
_write_self_route            = _self_r._write_self_route
_delete_self_route           = _self_r._delete_self_route
SELF_ROUTE_FILENAME          = _self_r.SELF_ROUTE_FILENAME
_cs_lapi_url               = _crowd._cs_lapi_url
_cs_api_key                = _crowd._cs_api_key
_cs_machine_id             = _crowd._cs_machine_id
_cs_machine_password       = _crowd._cs_machine_password
_cs_has_machine            = _crowd._cs_has_machine
_cs_has_cert               = _crowd._cs_has_cert
_cs_tls_kwargs             = _crowd._cs_tls_kwargs
cs_timeout                 = _crowd.cs_timeout
cs_alert_limit             = _crowd.cs_alert_limit
_cs_request                = _crowd._cs_request
_cs_request_strict         = _crowd._cs_request_strict
CrowdSecUnavailable        = _crowd.CrowdSecUnavailable
_cs_jwt_cache              = _crowd._cs_jwt_cache
_cs_jwt                    = _crowd._cs_jwt
_cs_machine_request        = _crowd._cs_machine_request
from core import geoip as _geoip
_geoip_enabled             = _geoip._geoip_enabled
_geoip_db_path             = _geoip._geoip_db_path
_geoip_reader              = _geoip._geoip_reader
_geoip_lookup              = _geoip._geoip_lookup
_geoip_status              = _geoip._geoip_status
_geoip_download            = _geoip._geoip_download
_DBIP_URL                  = _geoip._DBIP_URL
_GEOIP_SENTINEL            = _geoip._GEOIP_SENTINEL
_geoip_cache               = _geoip._geoip_cache
_geoip_lock                = _geoip._geoip_lock
_geoip_state               = _geoip._geoip_state
_trusted_ip_key                = _rb._trusted_ip_key
_merge_trusted_ips             = _rb._merge_trusted_ips
_apply_managed_keys            = _rb._apply_managed_keys
_merge_router                  = _rb._merge_router
_merge_service                 = _rb._merge_service
from core import composite_services as _composite
from core import service_ownership as _svc_own
from core import transport_tls as _tp_tls
from core import tls_options as _tls_opts
from core import tcp_transport as _tcp_tp


def _router_resolves_to_composite(router_name: str, agent=None) -> bool:
    if not router_name:
        return False
    try:
        configs = list(_agent_load_configs(agent).values()) if agent else [
            load_config(p) for p in env.CONFIG_PATHS]
    except Exception:
        return False
    for cfg in configs:
        for section in ('http', 'tcp', 'udp'):
            routers = (cfg.get(section) or {}).get('routers') or {}
            router = routers.get(router_name)
            if not isinstance(router, dict):
                continue
            svc = str(router.get('service') or '').split('@')[0]
            svc_def = ((cfg.get(section) or {}).get('services') or {}).get(svc)
            if _svc_own.composite_type(svc_def):
                return True
    return False


def _route_name_taken(name: str, protocol: str, agent=None, agent_id: str = '',
                      extra_path=None, skip_disabled_key: str = '') -> bool:
    if agent:
        configs = list(_agent_load_configs(agent).values())
    else:
        env.refresh_config_paths()
        paths = list(env.CONFIG_PATHS)
        if extra_path and extra_path not in paths:
            paths.append(extra_path)
        configs = [load_config(p) for p in paths]
    for cfg in configs:
        routers = ((cfg.get(protocol) or {}) if isinstance(cfg, dict) else {}).get('routers') or {}
        if isinstance(routers, dict) and name in routers:
            return True
    prefix = f"agent_{agent_id}::" if agent else ''
    for key, snap in (load_settings().get('disabled_routes') or {}).items():
        if key == skip_disabled_key or not isinstance(snap, dict):
            continue
        if agent:
            if not key.startswith(prefix):
                continue
            key = key[len(prefix):]
        elif key.startswith('agent_'):
            continue
        rname = key.split('::', 1)[1] if '::' in key else key
        snap_proto = snap.get('protocol', 'http')
        if snap_proto not in ('http', 'tcp'):
            snap_proto = 'udp'
        if rname == name and snap_proto == protocol:
            return True
    return False


def _entry_in_files(name: str, scope: str, kind: str, agent=None, extra_path=None) -> bool:
    if agent:
        configs = _agent_load_configs(agent).values()
    else:
        env.refresh_config_paths()
        paths   = list(env.CONFIG_PATHS) + ([extra_path] if extra_path and extra_path not in env.CONFIG_PATHS else [])
        configs = [load_config(p) for p in paths]
    return any(name in _definition_section(cfg, scope, kind) for cfg in configs)


def _svc_ledger_key(name, agent_id=''):
    return _svc_own.ledger_key(name, agent_id)
_json_plain                    = _rb._json_plain
_headers_preset_defaults       = _rb._headers_preset_defaults
_build_permissions_policy      = _rb._build_permissions_policy
_build_headers_middleware      = _rb._build_headers_middleware
_parse_permissions_policy      = _rb._parse_permissions_policy
_decode_headers_middleware     = _rb._decode_headers_middleware
_to_list                       = _rb._to_list
_service_type                  = _rb._service_type
_build_apps                    = _rb._build_apps
_build_middlewares             = _rb._build_middlewares
_traefik_router_ep_map         = _rb._traefik_router_ep_map
_traefik_service_url_map       = _rb._traefik_service_url_map
_build_external_routes         = _rb._build_external_routes
_entrypoint_mw_map             = _rb._entrypoint_mw_map
_build_all_apps                = _rb._build_all_apps
HEADERS_PRESET_FEATURES        = _rb.HEADERS_PRESET_FEATURES
HEADERS_PRESET_HSTS_SECONDS    = _rb.HEADERS_PRESET_HSTS_SECONDS
HEADERS_PRESET_REFERRER_DEFAULT = _rb.HEADERS_PRESET_REFERRER_DEFAULT
HEADERS_PRESET_REFERRER_VALUES = _rb.HEADERS_PRESET_REFERRER_VALUES
HEADERS_PRESET_SELF_DEFAULT    = _rb.HEADERS_PRESET_SELF_DEFAULT
_HEADERS_PRESET_KEYS           = _rb._HEADERS_PRESET_KEYS
_PERM_TOKEN_TO_VALUE           = _rb._PERM_TOKEN_TO_VALUE
_PERM_VALUE_TO_TOKEN           = _rb._PERM_VALUE_TO_TOKEN
_auth_enabled          = _auth._auth_enabled
_oidc_active           = _auth._oidc_active
_auth_required         = _auth._auth_required
_get_csrf_token        = _auth._get_csrf_token
_check_csrf            = _auth._check_csrf
csrf_protect           = _auth.csrf_protect
_check_password        = _auth._check_password
_verify_api_key        = _auth._verify_api_key
_is_authenticated      = _auth._is_authenticated
_check_inactivity      = _auth._check_inactivity
_check_api_key         = _auth._check_api_key
login_required         = _auth.login_required
session_only           = _auth.session_only
_CsrfError = _auth._CsrfError
_git_repo_dir              = _git._git_repo_dir
_valid_git_url             = _git._valid_git_url
_safe_git_branch           = _git._safe_git_branch
_git_askpass_path          = _git._git_askpass_path
_git_run                   = _git._git_run
_git_ensure_repo_at        = _git._git_ensure_repo_at
_git_ensure_repo           = _git._git_ensure_repo
_git_lock                  = _git._git_lock
_git_push_configs          = _git._git_push_configs
_git_push_if_enabled       = _git._git_push_if_enabled
_git_agent_repo_dir        = _git._git_agent_repo_dir
_agent_git_branch          = _git._agent_git_branch
_git_push_agent_configs    = _git._git_push_agent_configs
_git_push_agent_if_enabled = _git._git_push_agent_if_enabled
_git_show_first            = _git._git_show_first
_GIT_ALLOWED_SCHEMES = _git._GIT_ALLOWED_SCHEMES
_GIT_PROTO_HARDENING = _git._GIT_PROTO_HARDENING
ensure_backup_dir            = _back.ensure_backup_dir
_backup_keep_count           = _back._backup_keep_count
_prune_backups               = _back._prune_backups
create_backup                = _back.create_backup
_send_webhook                = _noti._send_webhook
_fire_webhook                = _noti._fire_webhook
_load_notifications          = _noti._load_notifications
get_notifications            = _noti.get_notifications
delete_notification          = _noti.delete_notification
clear_notifications          = _noti.clear_notifications
add_notification             = _noti.add_notification
_traefik_verify              = _trae._traefik_verify
traefik_api_get              = _trae.traefik_api_get
traefik_api_get_all          = _trae.traefik_api_get_all
_fetch_traefik_routers_and_services = _trae._fetch_traefik_routers_and_services
_agent_by_id                 = _agen._agent_by_id
_agent_request               = _agen._agent_request
_agent_load_configs          = _agen._agent_load_configs
_agent_parsed_configs        = _agen._agent_parsed_configs
_agent_write_config          = _agen._agent_write_config
_agent_config_for_write      = _agen._agent_config_for_write
_agent_target_name           = _agen._agent_target_name
_agent_write_target          = _agen._agent_write_target
_notifications = _noti._notifications
_notif_lock    = _noti._notif_lock

class _BasePathMiddleware:
    def __init__(self, wsgi_app, prefix):
        self.wsgi_app = wsgi_app
        self.prefix = prefix

    def __call__(self, environ, start_response):
        path = environ.get('PATH_INFO', '')
        if path == self.prefix or path.startswith(self.prefix + '/'):
            environ['PATH_INFO'] = path[len(self.prefix):] or '/'
        environ['SCRIPT_NAME'] = self.prefix
        return self.wsgi_app(environ, start_response)


class _TrustedProxyFix:
    def __init__(self, wsgi_app, hops):
        self.raw = wsgi_app
        self.fixed = ProxyFix(self._checked, x_for=hops, x_proto=1, x_host=1)
        self.warned = False

    def _checked(self, environ, start_response):
        if not env.is_ip_address(environ.get('REMOTE_ADDR')):
            peer = (environ.get('werkzeug.proxy_fix.orig') or {}).get('REMOTE_ADDR')
            if not self.warned:
                self.warned = True
                logger.warning(f"X-Forwarded-For from {peer} is not an IP address, using the proxy address instead")
            environ['REMOTE_ADDR'] = peer
        return self.raw(environ, start_response)

    def __call__(self, environ, start_response):
        if env.peer_is_trusted(environ.get('REMOTE_ADDR')):
            return self.fixed(environ, start_response)
        return self.raw(environ, start_response)


app = Flask(__name__)
app.wsgi_app = _i18n.LocalePrefixMiddleware(app.wsgi_app)
app.wsgi_app = _TrustedProxyFix(app.wsgi_app, PROXY_FIX_HOPS)
if env.BASE_PATH:
    app.wsgi_app = _BasePathMiddleware(app.wsgi_app, env.BASE_PATH)
    app.config['APPLICATION_ROOT'] = env.BASE_PATH

_CONFIG_DIR      = os.path.dirname(os.environ.get('SETTINGS_PATH', '/app/config/manager.yml'))
_SECRET_KEY_PATH = os.path.join(_CONFIG_DIR, '.secret_key')

def _load_or_create_secret_key() -> bytes:
    env_key = os.environ.get('SECRET_KEY', '').strip()
    if env_key:
        if len(env_key) < 32:
            raise SystemExit("SECRET_KEY must be at least 32 characters. Generate one with: python3 -c \"import secrets; print(secrets.token_hex(32))\"")
        return env_key.encode()
    if os.path.exists(_SECRET_KEY_PATH):
        key = open(_SECRET_KEY_PATH, 'rb').read().strip()
        if len(key) >= 32:
            return key
    key = secrets.token_hex(32).encode()
    key_dir = os.path.dirname(_SECRET_KEY_PATH)
    os.makedirs(key_dir, exist_ok=True)
    tmp = os.path.join(key_dir, '.secret_key.%d.tmp' % os.getpid())
    with _locks.open_new(tmp, 'wb') as f:
        try:
            os.fchmod(f.fileno(), 0o600)
        except OSError:
            pass
        f.write(key)
    try:
        os.link(tmp, _SECRET_KEY_PATH)
    except FileExistsError:
        existing = open(_SECRET_KEY_PATH, 'rb').read().strip()
        if len(existing) >= 32:
            key = existing
    except OSError:
        with open(_SECRET_KEY_PATH, 'wb') as f:
            f.write(key)
    finally:
        try:
            os.unlink(tmp)
        except OSError:
            pass
    return key

app.secret_key = _load_or_create_secret_key()

_OTP_KEY_PATH        = env.OTP_KEY_PATH
_get_otp_fernet      = crypto.get_otp_fernet
_encrypt_otp_secret  = crypto.encrypt_secret
_decrypt_otp_secret  = crypto.decrypt_secret


def _templates_for_write() -> list:
    try:
        with open(TEMPLATES_PATH, 'r') as f:
            raw = _yaml_safe.load(f) or {}
    except FileNotFoundError:
        return []
    except OSError as e:
        raise _cfg.ConfigUnreadable(TEMPLATES_PATH, e.strerror or type(e).__name__) from e
    except Exception as e:
        raise _cfg.ConfigUnreadable(TEMPLATES_PATH, _cfg._parse_error_line(e)) from e
    listed = (raw.get('templates') or []) if isinstance(raw, dict) else None
    if not isinstance(listed, list):
        raise _cfg.ConfigUnreadable(TEMPLATES_PATH)
    return [
        {'id': str(t['id']), 'name': str(t.get('name', ''))[:100], 'yaml': str(t.get('yaml', ''))}
        for t in listed
        if isinstance(t, dict) and t.get('id') and t.get('name')
    ]


def load_templates() -> list:
    try:
        return _templates_for_write()
    except _cfg.ConfigUnreadable as e:
        logger.warning(f"Could not load templates.yml: {e}")
        return []


def save_templates_file(templates: list):
    import json as _json
    os.makedirs(os.path.dirname(TEMPLATES_PATH), exist_ok=True)
    tmp = f"{TEMPLATES_PATH}.tmp.{os.getpid()}.{threading.get_ident()}"
    safe = [{'id': t['id'], 'name': t['name'], 'yaml': t['yaml']} for t in templates]
    try:
        with _locks.open_new(tmp, 'w') as f:
            yaml.dump({'templates': _json.loads(_json.dumps(safe))}, f)
        os.replace(tmp, TEMPLATES_PATH)
    finally:
        if os.path.exists(tmp):
            try:
                os.unlink(tmp)
            except OSError:
                pass


app.config['PERMANENT_SESSION_LIFETIME'] = timedelta(days=7)
app.config['SESSION_COOKIE_HTTPONLY']    = True
app.config['SESSION_COOKIE_SAMESITE']    = 'Lax'


app.config['SESSION_COOKIE_SECURE']      = os.environ.get('COOKIE_SECURE', 'false').lower() == 'true'


INACTIVITY_TIMEOUT = _auth.INACTIVITY_TIMEOUT

from flask_limiter import Limiter
from flask_limiter.util import get_remote_address
from core import rate_store as _rate_store
from limits.strategies import STRATEGIES as _RATE_STRATEGIES
from limits.strategies import FixedWindowRateLimiter as _FixedWindowRateLimiter


class _ReservingFixedWindow(_FixedWindowRateLimiter):
    def test(self, item, *identifiers, cost=1):
        reserve = getattr(self.storage, 'incr_expires', None)
        if reserve is None or not has_request_context():
            return super().test(item, *identifiers, cost=cost)
        key = item.key_for(*identifiers)
        count, expires = reserve(key, item.get_expiry(), cost)
        g.setdefault('rate_reservations', []).append((key, expires, cost))
        return count <= item.amount

    def hit(self, item, *identifiers, cost=1):
        if has_request_context() and g.get('rate_settling'):
            key = item.key_for(*identifiers)
            held = g.get('rate_reservations') or []
            for i, entry in enumerate(held):
                if entry[0] == key and entry[2] == cost:
                    del held[i]
                    return True
        return super().hit(item, *identifiers, cost=cost)


_RATE_STRATEGIES['tm-fixed-window'] = _ReservingFixedWindow
limiter = Limiter(get_remote_address, app=app, default_limits=[], storage_uri=_rate_store.SCHEME,
                  strategy='tm-fixed-window')


@app.after_request
def _rate_settle(response):
    g.rate_settling = True
    return response


@app.teardown_request
def _rate_release(_exc=None):
    held = g.pop('rate_reservations', None)
    release = getattr(limiter.limiter.storage, 'release', None)
    if not held or release is None:
        return
    for key, expires, cost in held:
        for _ in range(cost):
            try:
                release(key, expires)
            except Exception as e:
                logger.debug(f"Rate limit reservation not released: {e}")


def _failed_sign_in(response):
    return response.status_code == 200


_login_failure_limit = limiter.shared_limit(
    lambda: env.LOGIN_FAILURE_LIMIT or env.DEFAULT_LOGIN_FAILURE_LIMIT, scope='login-failures',
    key_func=lambda: 'account', methods=['POST'], deduct_when=_failed_sign_in,
    exempt_when=lambda: not env.LOGIN_FAILURE_LIMIT,
    error_message=lambda: gettext('Too many failed sign-in attempts. Try again later.'))

_otp_failure_limit = limiter.shared_limit(
    lambda: env.OTP_FAILURE_LIMIT or env.DEFAULT_OTP_FAILURE_LIMIT, scope='otp-failures',
    key_func=lambda: 'account', methods=['POST'],
    deduct_when=lambda response: _failed_sign_in(response) or bool(g.get('wrong_code')),
    exempt_when=lambda: not env.OTP_FAILURE_LIMIT,
    error_message=lambda: gettext('Too many failed two-factor codes. Try again later.'))


_confirm_attempt_limit = limiter.shared_limit(
    '5 per minute', scope='confirm-failures', key_func=get_remote_address,
    deduct_when=lambda response: _confirm.failed(),
    exempt_when=lambda: not _confirm.sent(),
    on_breach=_confirm.rate_limited)

_confirm_password_limit = limiter.shared_limit(
    lambda: env.LOGIN_FAILURE_LIMIT or env.DEFAULT_LOGIN_FAILURE_LIMIT, scope='login-failures',
    key_func=lambda: 'account', deduct_when=lambda response: _confirm.failed('password'),
    exempt_when=lambda: not env.LOGIN_FAILURE_LIMIT or not _confirm.sent(),
    on_breach=_confirm.rate_limited)

_confirm_otp_limit = limiter.shared_limit(
    lambda: env.OTP_FAILURE_LIMIT or env.DEFAULT_OTP_FAILURE_LIMIT, scope='otp-failures',
    key_func=lambda: 'account', deduct_when=lambda response: _confirm.failed('otp'),
    exempt_when=lambda: not env.OTP_FAILURE_LIMIT or not _confirm.sent(),
    on_breach=_confirm.rate_limited)


def _confirm_limited(f):
    return _confirm_attempt_limit(_confirm_password_limit(_confirm_otp_limit(f)))


def _setup_reset_settings():
    if request.method != 'POST':
        return None
    try:
        s = load_settings()
    except Exception:
        return None
    return s if s.get('setup_password_reset') else None


def _setup_checks_a_code() -> bool:
    s = _setup_reset_settings()
    return bool(s and s.get('otp_enabled') and s.get('otp_secret'))


_setup_reset_failure_limit = limiter.shared_limit(
    lambda: env.LOGIN_FAILURE_LIMIT or env.DEFAULT_LOGIN_FAILURE_LIMIT, scope='login-failures',
    key_func=lambda: 'account', methods=['POST'], deduct_when=_failed_sign_in,
    exempt_when=lambda: not env.LOGIN_FAILURE_LIMIT or _setup_reset_settings() is None,
    error_message=lambda: gettext('Too many failed sign-in attempts. Try again later.'))


_setup_otp_failure_limit = limiter.shared_limit(
    lambda: env.OTP_FAILURE_LIMIT or env.DEFAULT_OTP_FAILURE_LIMIT, scope='otp-failures',
    key_func=lambda: 'account', methods=['POST'], deduct_when=_failed_sign_in,
    exempt_when=lambda: not env.OTP_FAILURE_LIMIT or not _setup_checks_a_code(),
    error_message=lambda: gettext('Too many failed two-factor codes. Try again later.'))


BACKUP_DIR         = env.BACKUP_DIR
SETTINGS_PATH      = env.SETTINGS_PATH
_CONFIG_DIR        = env.CONFIG_DIR
GROUPS_CACHE_DIR   = env.GROUPS_CACHE_DIR
GEOIP_DIR          = env.GEOIP_DIR
GROUPS_CONFIG_FILE = env.GROUPS_CONFIG_FILE
NOTIFICATIONS_PATH = env.NOTIFICATIONS_PATH
AGENTS_PATH        = env.AGENTS_PATH
TEMPLATES_PATH     = env.TEMPLATES_PATH


ACTIVE_CONFIG_DIR = env.ACTIVE_CONFIG_DIR
_ALLOWED_API_SCHEMES = env.ALLOWED_API_SCHEMES


def _ssrf_ok(url: str) -> bool:
    return _reach.ssrf_ok(url)


_EDIT_DICTS = ('managed_middlewares', 'disabled_routes')


def _edit_agent_id() -> str:
    agent_id = (request.form.get('agent_id', '') or request.args.get('agent_id', '')
                or request.args.get('server', ''))
    if not agent_id:
        body = request.get_json(force=True, silent=True)
        if isinstance(body, dict):
            agent_id = body.get('agent_id') or body.get('server') or ''
    return str(agent_id or '').strip()


def _edit_scope() -> str:
    agent_id = _edit_agent_id()
    return f'config:agent:{agent_id}' if agent_id else 'config:local'


def _edit_for_unknown_agent():
    agent_id = _edit_agent_id()
    if not agent_id or _agent_by_id(agent_id):
        return None
    _ag.require_writable()
    logger.warning(f"Edit for an unknown agent refused from {request.remote_addr}")
    message = gettext('Agent not found')
    if _is_fetch() or request.is_json or request.path.startswith('/api/'):
        return jsonify({'ok': False, 'error': message, 'message': message}), 404
    flash(message, 'error')
    return redirect(url_for('index'))


def _config_edit(fn):
    @wraps(fn)
    def inner(*args, **kwargs):
        refused = _edit_for_unknown_agent()
        if refused:
            return refused
        scope = _edit_scope()
        with _locks.config_edit_lock(scope):
            if scope == 'config:local':
                env.refresh_config_paths(force=True)
            owner = 'edit_base' not in g
            if owner:
                current = load_settings()
                g.edit_base = {k: copy.deepcopy(current.get(k) or {}) for k in _EDIT_DICTS}
            try:
                return fn(*args, **kwargs)
            finally:
                if owner:
                    g.pop('edit_base', None)
    return inner


def _save_edit_dicts(**after):
    base = g.get('edit_base') if has_request_context() else None
    if base is None:
        return update_settings(**after)
    _settings.merge_settings_dicts({k: base.get(k) or {} for k in after}, **after)
    for k, v in after.items():
        base[k] = copy.deepcopy(v or {})


def _agents_locked(fn):
    @wraps(fn)
    def inner(*args, **kwargs):
        with _locks.file_lock(env.AGENTS_PATH):
            _ag.require_writable()
            return fn(*args, **kwargs)
    return inner


def _register_config_path(path: str):
    env.register_config_path(path)


GEOIP_CHECK_INTERVAL = 86400


def _geoip_autoupdate_loop():
    lock_path = os.path.join(env.CONFIG_DIR, '.geoip.lock')
    while True:
        fh = None
        try:
            fh = open(lock_path, 'a+')
            fcntl.flock(fh.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
            _geoip_maybe_autoupdate()
        except (OSError, BlockingIOError):
            pass
        except Exception:
            logger.exception("GeoIP auto-update check failed")
        finally:
            if fh is not None:
                try:
                    fh.close()
                except Exception:
                    pass
        time.sleep(GEOIP_CHECK_INTERVAL)


def _geoip_maybe_autoupdate():
    try:
        if not _geoip_enabled():
            return
        path = _geoip_db_path()
        stale = True
        if os.path.exists(path):
            try:
                stale = (time.time() - os.path.getmtime(path)) > 35 * 86400
            except OSError:
                stale = True
        if stale:
            _geoip_download()
    except Exception:
        logger.exception("GeoIP auto-update failed")

def _get_traefik_container() -> str:
    return os.environ.get('TRAEFIK_CONTAINER', 'traefik')

def _get_signal_file_path() -> str:
    return os.environ.get('SIGNAL_FILE_PATH', '/signals/restart.sig')


def _best_entrypoint() -> str:
    eps = traefik_api_get_all('/api/entrypoints') or []
    for ep in eps:
        addr = ep.get('address', '')
        if ':443' in addr or '/443' in addr:
            return ep.get('name', 'websecure')
    if eps:
        return eps[0].get('name', 'websecure')
    return 'websecure'


def _detect_provider_tabs() -> list:
    try:
        return sorted(_providers.tabs_from_overview(traefik_api_get('/api/overview')))
    except Exception:
        logger.debug("Could not read the Traefik providers for the setup wizard")
        return []


def _detect_setup_self_route() -> tuple[str, str]:
    settings = load_settings()
    saved = settings.get('self_route', {})
    if saved.get('domain'):
        return saved['domain'], saved.get('service_url', 'http://traefik-manager:5000')
    domain = _detect_self_route_domain()
    if domain:
        return domain, 'http://traefik-manager:5000'
    return _detect_self_route_from_own_labels()


def _password_error(pw: str, new: bool = False) -> str | None:
    if len(pw) < 8:
        if new:
            return gettext('New password must be at least 8 characters.')
        return gettext('Password must be at least 8 characters.')
    if len(pw.encode('utf-8')) > 72:
        if new:
            return gettext('New password must be 72 bytes or fewer, which is the bcrypt limit. '
                           'Accented and non-Latin characters take more than one byte each.')
        return gettext('Password must be 72 bytes or fewer, which is the bcrypt limit. '
                       'Accented and non-Latin characters take more than one byte each.')
    return None


def _hash_password(plaintext: str) -> str:
    import bcrypt
    return bcrypt.hashpw(plaintext.encode(), bcrypt.gensalt(rounds=12)).decode()


def _ensure_password() -> bool:
    if os.environ.get('ADMIN_PASSWORD', '').strip():
        return False
    if load_settings().get('password_hash', '') or _settings.settings_unreadable():
        return False
    made = []

    def generate(current):
        if current.get('password_hash', ''):
            return None
        made.append(True)
        password = secrets.token_urlsafe(16)
        logger.warning("=" * 60)
        logger.warning("  TRAEFIK MANAGER - AUTO-GENERATED PASSWORD")
        logger.warning(f"  Password: {password}")
        logger.warning("  Log in with this password, complete setup, then")
        logger.warning("  you will be prompted to set a permanent password.")
        logger.warning("=" * 60)
        return {
            'password_hash': _hash_password(password),
            'must_change_password': True,
            'setup_complete': bool(current.get('setup_complete', False)),
        }

    _settings.modify_settings(generate)
    return bool(made)


def _sync_admin_password_fingerprint():
    admin_pw = os.environ.get('ADMIN_PASSWORD', '').strip()
    if not admin_pw:
        return
    key = app.secret_key if isinstance(app.secret_key, bytes) else str(app.secret_key).encode()
    fingerprint = hmac.new(key, admin_pw.encode(), hashlib.sha256).hexdigest()
    try:
        stored = load_settings().get('admin_password_fp', '')
        if _settings.settings_unreadable():
            return
        if stored and hmac.compare_digest(stored, fingerprint):
            return
        if stored:
            _settings.bump_session_epoch(admin_password_fp=fingerprint)
            logger.warning("ADMIN_PASSWORD changed since the last start, so every browser session was signed out")
        else:
            update_settings(admin_password_fp=fingerprint)
    except Exception:
        logger.exception("Could not record the ADMIN_PASSWORD fingerprint")


def _read_traefik_labels():
    try:
        client = _docker_api.client()
        container_name = os.environ.get('TRAEFIK_CONTAINER', 'traefik')
        for c in client.containers.list():
            labels = c.labels or {}
            if labels.get('traefik-manager.role') == 'traefik' or c.name == container_name:
                if not os.environ.get('RESTART_METHOD') and labels.get('traefik-manager.restart-method'):
                    os.environ['RESTART_METHOD'] = labels['traefik-manager.restart-method']
                if not os.environ.get('STATIC_CONFIG_PATH') and labels.get('traefik-manager.static-config'):
                    os.environ['STATIC_CONFIG_PATH'] = labels['traefik-manager.static-config']
                if not os.environ.get('TRAEFIK_CONTAINER'):
                    os.environ['TRAEFIK_CONTAINER'] = c.name
                logger.info(f"Static config: read labels from Traefik container {c.name!r}")
                break
    except Exception as e:
        if _docker_api.refused(e):
            _docker_api.log_labels_unreadable()

_read_traefik_labels()
_docker_api.warn_if_proxy_too_open()

def _mask_url_credentials(url) -> str:
    url = str(url or '')
    try:
        parts = urlsplit(url)
    except ValueError:
        return '***' if url else url
    if '@' not in parts.netloc:
        return url
    if parts.scheme.lower() in ('ssh', 'git') and ':' not in parts.netloc.rpartition('@')[0]:
        return url
    return urlunsplit((parts.scheme, '***@' + parts.netloc.rpartition('@')[2], parts.path, parts.query, parts.fragment))


_s = load_settings()
_static_path  = _get_static_config_path()
_restart_meth = _get_restart_method()
logger.info("===========================================")
logger.info(f"Traefik Manager v{APP_VERSION}")
if env.MULTI_CONFIG:
    for _cp in env.CONFIG_PATHS:
        logger.info(f"Config File:    {_cp}")
elif ACTIVE_CONFIG_DIR:
    logger.info(f"Config Dir:     {ACTIVE_CONFIG_DIR}")
else:
    logger.info(f"Config Path:    {env.CONFIG_PATH}")
logger.info(f"Settings Path:  {SETTINGS_PATH}")
logger.info(f"Backup Dir:     {BACKUP_DIR}")
logger.info(f"Traefik API:    {_mask_url_credentials(_s['traefik_api_url'])}")
logger.info(f"Restart Method: {_restart_meth}")
logger.info(f"Trusted Hops:   {PROXY_FIX_HOPS}")
logger.info(f"Trusted Proxies: {', '.join(env.trusted_proxies_list())}")
logger.info(f"Static Config:  {_static_path if _static_path else 'not configured'}")
logger.info(f"Domains:        {_s['domains']}")
logger.info(f"Cert Resolver:  {_s['cert_resolver'] or 'not set'}")
logger.info(f"Auth Enabled:   {_auth_enabled()}")
if _s.get('oidc_enabled'):
    logger.info(f"OIDC:           enabled ({_mask_url_credentials(_s.get('oidc_provider_url', ''))})")
if not _auth_enabled() and not _s.get('oidc_enabled'):
    if _s.get('auth_external_ack'):
        logger.info("Auth:           delegated to an external provider (acknowledged in Settings)")
    else:
        logger.warning("SECURITY: no authentication is active - the web UI is publicly accessible. Enable a password or OIDC.")
if _s.get('oidc_enabled') and not _s.get('oidc_allowed_emails', '').strip() and not _s.get('oidc_allowed_groups', '').strip() and not _s.get('oidc_allow_any_authenticated'):
    logger.warning("SECURITY: OIDC is enabled with no allowed emails/groups - logins are denied until you set an allowlist or enable 'Allow any authenticated account'.")
logger.info("===========================================")

_first_password_made = _ensure_password()
_sync_admin_password_fingerprint()


_i18n.init_app(app, lambda: load_settings().get('default_language', ''))


@app.context_processor
def _inject_theme():
    try:
        return {'default_theme': load_settings().get('default_theme', 'dark')}
    except Exception:
        return {'default_theme': 'dark'}


@app.errorhandler(_CsrfError)
def _handle_csrf_error(e):
    return jsonify({'ok': False, 'message': gettext('Session expired - please refresh the page.')}), 403


@app.errorhandler(_agen.AgentRedirect)
def _handle_agent_redirect(e):
    return jsonify({'ok': False, 'error': _agen.redirect_error(e.status)}), 502


@app.errorhandler(_cfg.ConfigUnreadable)
def _handle_config_unreadable(e):
    return jsonify({'ok': False, 'error': e.message, 'message': e.message}), 409


@app.errorhandler(401)
def _handle_unauthorized(e):
    if request.path.startswith('/api/'):
        return jsonify({'ok': False, 'error': gettext('Not authenticated'), 'auth_required': True}), 401
    return redirect(url_for('login', next=request.path))


@app.context_processor
def inject_csrf():
    return {'csrf_token': _get_csrf_token()}


def _static_build_stamp() -> str:
    newest = 0.0
    static_dir = os.path.join(os.path.dirname(os.path.abspath(__file__)), 'static')
    for sub in ('css', 'js'):
        root = os.path.join(static_dir, sub)
        for dirpath, _dirs, files in os.walk(root):
            for name in files:
                try:
                    newest = max(newest, os.path.getmtime(os.path.join(dirpath, name)))
                except OSError:
                    pass
    return str(int(newest))


ASSET_VERSION = f"{APP_VERSION}-{_static_build_stamp()}"


@app.context_processor
def inject_asset_version():
    return {'asset_version': ASSET_VERSION}

@app.context_processor
def inject_base_path():
    return {'base_path': env.BASE_PATH}


def _hash_api_key(key: str) -> str:
    import hashlib
    return 'sha256:' + hashlib.sha256(key.encode()).hexdigest()

_CONTROL_CHARS_RE = re.compile(r'[\x00-\x1f\x7f]')


def _safe_next(next_url: str) -> str:
    nu = _CONTROL_CHARS_RE.sub('', (next_url or '')).strip()
    if nu.startswith('/') and not nu.startswith('//') and not nu.startswith('/\\'):
        root = request.script_root
        if root and nu != root and not nu.startswith(root + '/'):
            return root + nu
        return nu
    return url_for('index')


def _has_password_set() -> bool:

    if os.environ.get('ADMIN_PASSWORD', '').strip():
        return True
    if _settings.settings_unreadable():
        return True
    return bool(load_settings().get('password_hash', ''))

def _get_effective_hash() -> str:
    admin_pw = os.environ.get('ADMIN_PASSWORD', '').strip()
    if admin_pw:

        return _hash_password(admin_pw)
    return load_settings().get('password_hash', '')


_load_notifications()

threading.Thread(target=_geoip_autoupdate_loop, daemon=True).start()

_monitor.register('crowdsec', _crowd.CS_ALERT_INTERVAL,
                  lambda: _crowd.check_local_alerts(_crowd.CS_ALERT_WINDOW))
_monitor.register('updates', _updates.UPDATE_INTERVAL, _updates.check_updates)
_monitor.register('notify-flush', _noti.FLUSH_INTERVAL, _noti.flush_due)


def _route_health_sources():
    out = []
    try:
        apps, _mws = _build_all_apps(include_external=True, include_internal=True)
        out.append((_monitor.HOST_SERVER, '', apps,
                    {'http': traefik_api_get_all('/api/http/services') or []}))
    except Exception:
        logger.exception("Route check could not list the host routes")
    for server, name, agent in _monitor._agent_servers():
        try:
            if not _monitor._agent_usable(agent):
                continue
            payload = _agent_routes_payload(agent, server)
            out.append((server, name, payload['apps'], payload.get('traefikServices') or {}))
        except Exception:
            logger.exception(f"Route check could not list routes for agent {name}")
    return out


_monitor.register('routes', _rh.TICK, lambda: _rh.check(
    _route_health_sources, overrides_for=lambda server: _read_groups_config(server)['route_overrides']))


def _reencrypt_file(name, read, write):
    crypto.clear_plaintext_seen()
    content = read()
    if not crypto.plaintext_secrets_seen():
        return False
    crypto.clear_plaintext_seen()
    try:
        write(content)
    except Exception:
        logger.exception(f"Could not re-encrypt the secrets in {name}")
        return False
    logger.info(f"Secrets written in plain text were re-encrypted in {name}")
    return True


def _reencrypt_plaintext_secrets():
    rewritten = []
    if _reencrypt_file('manager.yml', lambda: load_settings(fresh=True), lambda s: save_settings(
            domains=s['domains'], cert_resolver=s['cert_resolver'],
            traefik_api_url=s['traefik_api_url'], auth_enabled=s['auth_enabled'],
            password_hash=s['password_hash'], visible_tabs=s['visible_tabs'])):
        rewritten.append('manager.yml')
    if _reencrypt_file('agents.yml', lambda: _ag.load_agents(fresh=True), _ag.save_agents_file):
        rewritten.append('agents.yml')
    crypto.clear_plaintext_seen()
    return rewritten


_reencrypted = _reencrypt_plaintext_secrets()
if _reencrypted:
    add_notification(
        'warning',
        _i18n.lazy_gettext('A secret was written to %(files)s in plain text. It has been encrypted '
                           'in place and is no longer stored in the clear',
                           files=', '.join(_reencrypted)),
        category='security')

for _label, _path, _err in env.unwritable_storage():
    logger.error(f"{_label} storage at {_path} is not writable ({_err}). "
                 f"Settings, backups and scheduled checks will not survive a restart. "
                 f"Check the volume or bind mount for this path.")

_cfg.tighten_secret_files(env.SETTINGS_PATH, env.AGENTS_PATH, env.OTP_KEY_PATH)

if not os.environ.get('TRUSTED_PROXIES', '').strip():
    logger.info(
        "TRUSTED_PROXIES is not set, so forwarding headers are accepted from %s. Any host in "
        "those ranges - another container on the same docker network, or any machine on the "
        "LAN - can choose the client IP used for rate limits and the audit log, and the host "
        "used to build the OIDC redirect_uri. Set TRUSTED_PROXIES to your proxy's address, "
        "and OIDC_REDIRECT_URI to the URL registered with your provider.",
        ', '.join(env.trusted_proxies_list()))

_monitor.start()

_SILENT_PREFIXES = (
    '/static/',
    '/api/notifications',
    '/api/traefik/',
    '/api/routes',
    '/api/dashboard/',
    '/api/manager/version',
    '/api/configs',
    '/api/settings/tabs',
    '/api/ping',
    '/api/health',
)

@app.before_request
def log_request_info():
    path = request.path
    method = request.method
    if method == 'GET':
        if request.remote_addr == '127.0.0.1':
            return
        if any(path.startswith(p) for p in _SILENT_PREFIXES):
            logger.debug(f"{request.remote_addr} → {method} {path}")
            return
    logger.info(f"{request.remote_addr} → {method} {path}")


_WITHOUT_SETTINGS = {
    'login', 'login_otp', 'logout', 'static', 'static_manifest', 'api_docs', 'openapi_yaml', 'api_health',
    'api_htpasswd', 'api_digestauth', 'api_client_ip_diagnostic',
}
_SETUP_PAGES = {
    'setup', 'setup_test_crowdsec', 'setup_test_git', 'api_setup_test_connection', 'force_change_password',
    'oidc_callback',
}


def _setup_locked_text() -> str:
    return gettext('Traefik Manager cannot read its configuration file, so it cannot tell '
                   'whether this is a new install. Setup is disabled until the file is '
                   'fixed or restored from a backup. See the container log for the path '
                   'and the reason.')


@app.before_request
def _wait_for_settings():
    if request.endpoint is None or request.endpoint in _WITHOUT_SETTINGS:
        return None
    load_settings()
    if not _settings.settings_unreadable():
        return None
    if request.endpoint == 'oidc_login':
        return redirect(url_for('login', auto='0'))
    if request.endpoint in _SETUP_PAGES:
        text = _setup_locked_text()
    else:
        _auth._check_inactivity()
        if not _auth._is_authenticated():
            return None
        text = _settings.unreadable_error().message.shown()
    if (request.path.startswith('/api/') or request.is_json
            or request.headers.get('X-Requested-With') == 'fetch'):
        return jsonify({'ok': False, 'error': text, 'message': text, 'code': 'settings_unreadable'}), 503
    return text, 503, {'Content-Type': 'text/plain; charset=utf-8'}


@app.after_request
def set_security_headers(response):
    response.headers['X-Content-Type-Options'] = 'nosniff'
    response.headers['X-Frame-Options']         = 'DENY'
    response.headers['Referrer-Policy']          = 'strict-origin-when-cross-origin'
    response.headers['X-XSS-Protection']         = '1; mode=block'
    response.headers['Permissions-Policy']       = 'camera=(), microphone=(), geolocation=()'
    if not request.path.startswith('/static/') and 'Cache-Control' not in response.headers:
        response.headers['Cache-Control'] = 'no-store, no-cache, must-revalidate'
        response.headers['Pragma']        = 'no-cache'
        response.headers['Expires']       = '0'
    if app.config.get('SESSION_COOKIE_SECURE'):
        response.headers['Strict-Transport-Security'] = 'max-age=31536000; includeSubDomains'
    return response


def _close_reset_window(settings):
    if not settings.get('setup_password_reset'):
        return
    update_settings(setup_password_reset=False)
    logger.warning("Password reset window closed after a successful sign-in")


def _start_session(remember=False, extra=None, notify=True, note=None):
    values = {'authenticated': True,
              'last_active': time.time(),
              'login_time': datetime.now(timezone.utc).isoformat()}
    values.update(extra or {})
    session.clear()
    session.update(values)
    session.permanent = bool(remember)
    _auth._stamp_session()
    if notify:
        add_notification('info', note or _i18n.lazy_gettext('Login from %(ip)s', ip=request.remote_addr),
                         category='security')
    _close_reset_window(load_settings())


_PASSWORD_CHANGE_EXEMPT = {
    'static', 'login', 'login_otp', 'logout', 'setup', 'force_change_password',
    'api_change_password', 'api_health', 'oidc_login', 'oidc_callback',
    'setup_test_git', 'setup_test_crowdsec', 'api_setup_test_connection',
}


@app.before_request
def _require_password_change():
    if request.endpoint is None or request.endpoint in _PASSWORD_CHANGE_EXEMPT:
        return None
    if request.headers.get('X-Api-Key') and _check_api_key():
        return None
    _auth._drop_stale_session()
    if not session.get('authenticated') or os.environ.get('ADMIN_PASSWORD', '').strip():
        return None
    if session.get('auth_method') == 'oidc' or not _auth_enabled():
        return None
    settings = load_settings()
    if not settings.get('must_change_password'):
        return None
    if request.path.startswith('/api/'):
        return jsonify({'error': gettext('password change required')}), 403
    return redirect(url_for('force_change_password') if settings.get('setup_complete') else url_for('setup'))


@app.route('/login', methods=['GET', 'POST'])
@limiter.limit("5 per minute", methods=["POST"])
@_login_failure_limit
def login():

    if not _auth_required():
        return redirect(url_for('index'))

    if session.get('authenticated'):
        return redirect(url_for('index'))

    settings = load_settings()
    local_auth = _auth_enabled()
    temp_password_hint = (
        settings.get('must_change_password', False)
        and not os.environ.get('ADMIN_PASSWORD', '').strip()
    )

    error = None
    if request.method == 'POST':
        _check_csrf()
        if not local_auth:
            error = gettext('Local password login is disabled. Sign in with your identity provider.')
            return render_template('login.html', error=error, next=request.args.get('next', ''),
                                   csrf_token=_get_csrf_token(), temp_password_hint=False,
                                   local_auth_enabled=False,
                                   oidc_enabled=settings.get('oidc_enabled', False),
                                   oidc_display_name=settings.get('oidc_display_name', 'OIDC'))
        password = request.form.get('password', '')
        pw_hash  = settings.get('password_hash', '')
        admin_pw = os.environ.get('ADMIN_PASSWORD', '').strip()

        if admin_pw:
            ok = _confirm.same_text(password, admin_pw)
        else:
            ok = bool(pw_hash) and _check_password(password, pw_hash)

        if ok:
            remember = request.form.get('remember') == 'on'

            if settings.get('otp_enabled') and not settings.get('otp_secret') and not admin_pw:
                logger.error("Login refused for the admin from %s - two-factor is enabled but "
                             "its secret could not be decrypted. Restore %s or "
                             "OTP_ENCRYPTION_KEY, or set ADMIN_PASSWORD to get back in.",
                             request.remote_addr, env.OTP_KEY_PATH)
                session.clear()
                return render_template(
                    'login.html',
                    error=gettext(
                        'Two-factor authentication is switched on for this account, but its '
                        'secret cannot be read, so the code cannot be checked. Signing in with '
                        'only a password is refused. Restore the secret encryption key, or set '
                        'ADMIN_PASSWORD to recover access. See the server log for details.'),
                    next=request.form.get('next', ''),
                    csrf_token=_get_csrf_token(), temp_password_hint=False,
                    local_auth_enabled=local_auth,
                    oidc_enabled=settings.get('oidc_enabled', False),
                    oidc_display_name=settings.get('oidc_display_name', 'OIDC'))

            if settings.get('otp_enabled') and settings.get('otp_secret') and not admin_pw:
                session.clear()
                session['otp_pending']  = True
                session['otp_remember'] = bool(remember)
                session['otp_next']     = request.form.get('next') or ''
                session['otp_must_change'] = settings.get('must_change_password', False)
                session['otp_setup_complete'] = settings.get('setup_complete', False)
                session['otp_epoch'] = int(settings.get('session_epoch') or 0)
                _auth.start_otp_attempt()
                logger.info(f"OTP step required for login from {request.remote_addr}")
                return redirect(url_for('login_otp'))

            _start_session(remember)
            logger.info(f"Successful login from {request.remote_addr}")

            if settings.get('must_change_password', False) and not admin_pw:
                if not settings.get('setup_complete', False):
                    return redirect(url_for('setup'))
                else:
                    return redirect(url_for('force_change_password'))

            return redirect(_safe_next(request.form.get('next')))
        else:
            error = gettext('Incorrect password.')
            logger.warning(f"Failed login attempt from {request.remote_addr}")

    next_url = request.args.get('next', '')
    if (request.method == 'GET'
            and settings.get('oidc_enabled')
            and settings.get('oidc_auto_login')
            and request.args.get('auto') != '0'
            and not session.get('oidc_auto_tried')):
        return redirect(url_for('oidc_login', silent='1'))
    return render_template('login.html', error=error, next=next_url,
                           csrf_token=_get_csrf_token(),
                           temp_password_hint=temp_password_hint,
                           local_auth_enabled=local_auth,
                           oidc_enabled=settings.get('oidc_enabled', False),
                           oidc_display_name=settings.get('oidc_display_name', 'OIDC'))


@app.route('/setup', methods=['GET', 'POST'])
@limiter.limit("5 per minute", methods=["POST"])
@_setup_otp_failure_limit
@_setup_reset_failure_limit
def setup():
    if not _auth_required():
        return redirect(url_for('index'))

    unreadable = _settings.settings_unreadable()
    if unreadable:
        logger.error("Refusing to serve the setup page - %s", unreadable)
        return _setup_locked_text(), 503, {'Content-Type': 'text/plain; charset=utf-8'}

    _auth._check_inactivity()
    current = load_settings()

    reset_mode = bool(current.get('setup_password_reset', False))
    otp_required = bool(current.get('otp_enabled') and current.get('otp_secret'))

    if not reset_mode:
        if current.get('setup_complete', False):
            if current.get('must_change_password', False):
                return redirect(url_for('force_change_password'))
            return redirect(url_for('index'))

        if _has_password_set() and not session.get('authenticated'):
            return redirect(url_for('login'))

    if reset_mode and request.method == 'POST':
        _check_csrf()
        refusal = shown = None
        if os.environ.get('ADMIN_PASSWORD', '').strip():
            refusal = 'ADMIN_PASSWORD is set, so a password saved here would never be used. Change that variable and restart instead.'
            shown = gettext('ADMIN_PASSWORD is set, so a password saved here would never be used. Change that variable and restart instead.')
        elif not _auth_enabled():
            refusal = 'Local password login is turned off. Sign in with your identity provider.'
            shown = gettext('Local password login is turned off. Sign in with your identity provider.')
        if refusal:
            update_settings(setup_password_reset=False)
            logger.warning(f"Password reset refused from {request.remote_addr}: {refusal}")
            flash(shown, 'error')
            return redirect(url_for('login'))
        temp_pw = request.form.get('current', '')
        new_pw  = request.form.get('password', '')
        confirm = request.form.get('confirm', '')
        err = None
        if not temp_pw or not _check_password(temp_pw, current.get('password_hash', '')):
            err = gettext('Enter the temporary password printed by the reset command.')
            logger.warning(f"Password reset with a wrong temporary password from {request.remote_addr}")
        if not err:
            err = _password_error(new_pw)
        if not err and new_pw != confirm:
            err = gettext('Passwords do not match.')
        if not err and otp_required:
            code = request.form.get('code', '').strip()
            try:
                import pyotp
                code_ok = bool(code) and pyotp.TOTP(current['otp_secret']).verify(code, valid_window=1)
            except Exception:
                logger.exception("OTP verify error during a password reset")
                code_ok = False
            if not code_ok:
                err = gettext('Enter the current code from your authenticator app.')
                logger.warning(f"Password reset with a wrong two-factor code from {request.remote_addr}")
        if err:
            return render_template('login.html', setup_mode=True, reset_mode=True,
                                   error=err, csrf_token=_get_csrf_token(),
                                   defaults={'domains': current['domains'],
                                             'cert_resolver': current['cert_resolver'],
                                             'traefik_api_url': current['traefik_api_url']},
                                   temp_password_mode=False, otp_required=otp_required,
                                   detected_self_domain='', detected_self_svc='',
                                   detected_self_entry_point='')
        new_hash = _hash_password(new_pw)
        if not _finish_setup(current, lambda now: {
                'password_hash': new_hash, 'must_change_password': False, 'setup_password_reset': False,
                'session_epoch': int(now.get('session_epoch') or 0) + 1}):
            return _setup_too_late()
        _start_session(False, notify=False)
        logger.warning(f"Password reset completed from {request.remote_addr}")
        return redirect(url_for('index'))

    temp_password_mode = current.get('must_change_password', False) and bool(current.get('password_hash', ''))

    defaults = {
        'domains':         current['domains'],
        'cert_resolver':   current['cert_resolver'],
        'traefik_api_url': current['traefik_api_url'],
    }

    error = None
    if request.method == 'POST':
        _check_csrf()

        domains_raw         = request.form.get('domains', '').strip()
        cert_resolver       = request.form.get('cert_resolver', '').strip()
        traefik_api_url     = request.form.get('traefik_api_url', '').strip()
        traefik_api_user    = request.form.get('traefik_api_user', '').strip()
        traefik_api_password = request.form.get('traefik_api_password', '')
        visible_tabs_raw    = request.form.get('visible_tabs', '{}')
        pw                  = request.form.get('password', '')
        confirm             = request.form.get('confirm', '')
        self_route_domain   = request.form.get('self_route_domain', '').strip()
        self_route_svc      = request.form.get('self_route_service', '').strip() or 'http://traefik-manager:5000'
        self_route_ep       = request.form.get('self_route_entry_point', '').strip() or _best_entrypoint()
        notify_kind         = request.form.get('notify_kind', '').strip().lower()
        notify_fields       = {f: request.form.get('notify_' + f, '').strip()
                               for f in ('url', 'token', 'token2', 'username', 'password')}
        notify_wanted       = any(notify_fields.values())
        notify_missing      = [f for f in _notify_providers.required_fields(notify_kind)
                               if not notify_fields[f]]

        domains = _cfg.parse_domains(domains_raw)
        pw_error = None if temp_password_mode else _password_error(pw)

        if not domains:
            error = gettext('Enter at least one domain.')
        elif not traefik_api_url:
            error = gettext('Enter the Traefik API URL.')
        elif not _safe_api_url(traefik_api_url):
            error = gettext('Traefik API URL must start with http:// or https://')
        elif pw_error:
            error = pw_error
        elif not temp_password_mode and pw != confirm:
            error = gettext('Passwords do not match.')
        elif notify_wanted and notify_kind not in _settings.CHANNEL_KINDS:
            error = gettext('Choose a notification destination.')
        elif notify_wanted and notify_missing:
            error = gettext('Complete every notification field, or clear them to skip notifications.')
        else:
            import json as _json
            try:
                vt_raw = _json.loads(visible_tabs_raw)
                visible_tabs = {t: bool(vt_raw.get(t, False)) for t in OPTIONAL_TABS}
            except Exception:
                visible_tabs = {t: False for t in OPTIONAL_TABS}

            pw_hash = current['password_hash'] if temp_password_mode else _hash_password(pw)
            resolver = cert_resolver if cert_resolver.lower() not in ('none', '') else ''
            sr = {'domain': '', 'service_url': ''}
            if self_route_domain:
                sr = {'domain': self_route_domain, 'service_url': self_route_svc, 'entry_point': self_route_ep}
            cs_url  = request.form.get('crowdsec_lapi_url', '').strip()
            git_repo = request.form.get('git_backup_repo', '').strip()
            extra = {}
            if cs_url:
                extra.update(
                    crowdsec_lapi_url=cs_url,
                    crowdsec_api_key=request.form.get('crowdsec_api_key', '').strip(),
                    crowdsec_machine_id=request.form.get('crowdsec_machine_id', '').strip(),
                    crowdsec_machine_password=request.form.get('crowdsec_machine_password', '').strip(),
                )
            if git_repo:
                extra.update(
                    git_backup_enabled=True,
                    git_backup_repo=git_repo,
                    git_backup_branch=request.form.get('git_backup_branch', '').strip() or 'main',
                    git_backup_username=request.form.get('git_backup_username', '').strip(),
                    git_backup_token=request.form.get('git_backup_token', '').strip(),
                    git_backup_auto_push=request.form.get('git_backup_auto_push', '') == 'on',
                )
            if notify_wanted:
                channel = _blank_channel()
                channel.update(kind=notify_kind, name=notify_kind.title(), **notify_fields)
                extra['notification_channels'] = list(current.get('notification_channels') or []) + [channel]
            if request.form.get('geoip_enabled', '') == 'on':
                extra['geoip_enabled'] = True
            theme = request.form.get('default_theme', '').strip().lower()
            if theme in ('dark', 'light', 'system'):
                extra['default_theme'] = theme
            if 'default_language' in request.form:
                extra['default_language'] = _i18n.normalize(request.form.get('default_language', '')) or ''

            def wizard(_now):
                if self_route_domain:
                    _write_self_route(self_route_domain, self_route_svc, resolver, entry_point=self_route_ep)
                return dict(
                    domains=domains,
                    cert_resolver=resolver,
                    traefik_api_url=traefik_api_url,
                    traefik_api_user=traefik_api_user,
                    traefik_api_password=traefik_api_password,
                    auth_enabled=True,
                    password_hash=pw_hash,
                    visible_tabs=visible_tabs,
                    must_change_password=current.get('must_change_password', False),
                    setup_complete=True,
                    self_route=sr,
                    **extra,
                )

            try:
                if not _finish_setup(current, wizard):
                    return _setup_too_late()
            except _cfg.ConfigUnreadable as e:
                error = _i18n.shown(e.message)
            if not error:
                logger.info(f"Setup wizard completed from {request.remote_addr}")

                if temp_password_mode:
                    return redirect(url_for('force_change_password'))

                _start_session(True, notify=False)
                return redirect(url_for('index'))

    detected_domain, detected_svc = _detect_setup_self_route()
    detected_entry_point = load_settings().get('self_route', {}).get('entry_point', '') or _best_entrypoint()
    return render_template('login.html', setup_mode=True, error=error,
                           reset_mode=reset_mode, otp_required=otp_required,
                           defaults=defaults, csrf_token=_get_csrf_token(),
                           temp_password_mode=temp_password_mode,
                           detected_self_domain=detected_domain,
                           detected_self_svc=detected_svc,
                           detected_self_entry_point=detected_entry_point,
                           detected_tabs=_detect_provider_tabs())


_SETUP_DECIDES = ('setup_complete', 'setup_password_reset', 'must_change_password', 'password_hash', 'otp_enabled',
                  'otp_secret', 'auth_enabled', 'oidc_enabled', 'session_epoch')


def _finish_setup(seen: dict, change) -> bool:
    saved = []

    def finish(current):
        if any(current.get(k) != seen.get(k) for k in _SETUP_DECIDES):
            return None
        saved.append(change(current))
        return saved[0]

    with _locks.config_edit_lock('config:local'):
        _settings.modify_settings(finish)
    return bool(saved)


def _setup_too_late():
    logger.warning(f"Setup from {request.remote_addr} was not saved, the settings changed while it was sent")
    return redirect(url_for('setup'))


def _setup_open() -> bool:
    return not load_settings().get('setup_complete', False)


def _setup_probe_allowed() -> bool:
    _auth._check_inactivity()
    if not _auth_required() or not _has_password_set():
        return True
    return bool(session.get('authenticated'))


@app.route('/setup/test-crowdsec', methods=['POST'])
@limiter.limit("10 per minute")
def setup_test_crowdsec():
    if not _setup_open() or not _setup_probe_allowed():
        abort(404)
    _check_csrf()
    data = request.get_json(silent=True) or {}
    url  = str(data.get('url', '')).strip()
    key  = str(data.get('key', '')).strip()
    if not url or not url.startswith(('http://', 'https://')):
        return jsonify({'ok': False, 'error': gettext('Enter an http:// or https:// URL')}), 400
    if not _ssrf_ok(url):
        return jsonify({'ok': False, 'error': gettext('Target address not allowed')}), 400
    try:
        resp = http_ua.guarded_get(f"{url.rstrip('/')}/v1/decisions",
                           headers={'X-Api-Key': key, 'Accept': 'application/json'},
                           timeout=5, allow_redirects=False)
        if resp.status_code in (401, 403):
            return jsonify({'ok': False, 'error': gettext('Reached the LAPI, but the key was refused')})
        resp.raise_for_status()
        return jsonify({'ok': True})
    except Exception as e:
        return jsonify({'ok': False, 'error': str(e)[:120]})


@app.route('/setup/test-git', methods=['POST'])
@limiter.limit("10 per minute")
def setup_test_git():
    if not _setup_open() or not _setup_probe_allowed():
        abort(404)
    _check_csrf()
    data     = request.get_json(silent=True) or {}
    repo_url = str(data.get('repo_url', '')).strip()
    token    = str(data.get('token', '')).strip()
    if not repo_url:
        return jsonify({'ok': False, 'error': gettext('No repository URL')}), 400
    if not _valid_git_url(repo_url):
        return jsonify({'ok': False, 'error': gettext('Unsupported URL - use https://, http://, ssh:// or git://')}), 400
    if not _ssrf_ok(repo_url):
        return jsonify({'ok': False, 'error': gettext('Target address not allowed')}), 400
    creds = {'username': str(data.get('username', '')).strip(), 'token': token, 'url': repo_url} if token else None
    import tempfile
    with tempfile.TemporaryDirectory() as tmpdir:
        _, err, rc = _git_run(['ls-remote', '--quiet', '--', repo_url], cwd=tmpdir, credentials=creds,
                              extra_config=['http.followRedirects=false'], pin_url=repo_url)
    if rc == _git.PIN_REFUSED:
        return jsonify({'ok': False, 'error': gettext('Target address not allowed')}), 400
    if rc == 0:
        return jsonify({'ok': True})
    safe = err.replace(token, '***') if token else err
    return jsonify({'ok': False, 'error': safe[:160] if safe else gettext('Could not reach repository')})


@app.route('/logout', methods=['POST'])
@csrf_protect
def logout():
    session.clear()
    session['oidc_auto_tried'] = True
    logger.info(f"User logged out from {request.remote_addr}")
    return redirect(url_for('login'))


@app.route('/force-change-password', methods=['GET', 'POST'])
@login_required
@session_only
def force_change_password():
    settings = load_settings()
    if not settings.get('must_change_password', False):
        return redirect(url_for('index'))

    error = None
    if request.method == 'POST':
        _check_csrf()
        new_pw  = request.form.get('new_password', '')
        confirm = request.form.get('confirm_password', '')
        error = _password_error(new_pw)
        if not error and new_pw != confirm:
            error = gettext('Passwords do not match.')
        if not error:
            _settings.bump_session_epoch(
                password_hash=_hash_password(new_pw),
                must_change_password=False,
                setup_password_reset=False,
                setup_complete=True,
            )
            _auth._stamp_session()
            logger.info(f"Forced password change completed from {request.remote_addr}")
            return redirect(url_for('index'))

    return render_template('login.html', force_change_mode=True, error=error,
                           csrf_token=_get_csrf_token())


@app.cli.command('reset-password')
@click.option('--disable-otp', is_flag=True, default=False,
              help='Also disable two-factor authentication (use if TOTP app is lost).')
@click.option('--prompt', 'prompt_pw', is_flag=True, default=False,
              help='Ask for the new password twice instead of generating a temporary one.')
@click.option('--stdin', 'from_stdin', is_flag=True, default=False,
              help='Read the new password from standard input.')
@click.option('--password', 'password_opt', default=None,
              help='Set the new password directly. Prefer --stdin for scripts.')
def reset_password_cli(disable_otp, prompt_pw, from_stdin, password_opt):
    click.get_current_context().call_on_close(env.give_new_files_to_owner)
    given = [name for name, used in (('--prompt', prompt_pw),
                                     ('--stdin', from_stdin),
                                     ('--password', password_opt is not None)) if used]
    if len(given) > 1:
        raise click.ClickException('Use only one of %s.' % ', '.join(given))

    explicit = bool(given)
    if prompt_pw:
        password = click.prompt('New password', hide_input=True, confirmation_prompt=True,
                                default='', show_default=False)
    elif from_stdin:
        try:
            raw = click.get_binary_stream('stdin').readline().decode('utf-8-sig')
        except UnicodeDecodeError:
            raise click.ClickException('The password on standard input is not valid UTF-8.')
        password = raw.split('\n', 1)[0].rstrip('\r')
    elif password_opt is not None:
        click.echo('Warning: --password is visible in ps output and shell history. '
                   'Use --stdin instead for scripts.', err=True)
        password = password_opt
    else:
        password = secrets.token_urlsafe(16)

    if explicit:
        if not password:
            raise click.ClickException('Password must not be empty.')
        pw_error = _password_error(password)
        if pw_error:
            raise click.ClickException(pw_error)
        if os.environ.get('ADMIN_PASSWORD', '').strip():
            raise click.ClickException(
                'ADMIN_PASSWORD is set, and it overrides the stored password. '
                'Change or unset that variable instead, or this password will not work.')

    settings = load_settings()
    if _settings.settings_unreadable():
        raise click.ClickException(str(_settings.unreadable_error()))
    _settings.bump_session_epoch(
        password_hash=_hash_password(password),
        must_change_password=False if explicit else True,
        setup_password_reset=False if explicit else True,
        setup_complete=settings.get('setup_complete', True),
        otp_secret='' if disable_otp else None,
        otp_enabled=False if disable_otp else None,
    )
    print("=" * 60)
    print("TRAEFIK MANAGER - PASSWORD RESET")
    if explicit:
        print("New password set. It is not shown here.")
    else:
        print(f"New temporary password: {password}")
    if disable_otp:
        print("Two-factor authentication has been DISABLED.")
    if not explicit:
        print("You will be required to change it on next login.")
    if _first_password_made:
        print("manager.yml had no password. What was missing in it has its default value now.")
        print("Restart Traefik Manager if it is running, or this password does not work.")
    print("=" * 60)


@app.route('/api/auth/change-password', methods=['POST'])
@limiter.limit("10 per minute")
@csrf_protect
@login_required
def api_change_password():

    data        = request.get_json()
    current_pw  = (data or {}).get('current_password', '')
    new_pw      = (data or {}).get('new_password', '')
    confirm_pw  = (data or {}).get('confirm_password', '')

    pw_error = _password_error(new_pw, new=True)
    if pw_error:
        return jsonify({'error': pw_error}), 400
    if new_pw != confirm_pw:
        return jsonify({'error': gettext('Passwords do not match.')}), 400

    settings   = load_settings()
    pw_hash    = settings.get('password_hash', '')
    admin_pw   = os.environ.get('ADMIN_PASSWORD', '').strip()

    if admin_pw:
        ok = _confirm.same_text(current_pw, admin_pw)
    else:
        ok = bool(pw_hash) and _check_password(current_pw, pw_hash)

    if not ok:
        logger.warning(f"Failed password change attempt from {request.remote_addr}")
        return jsonify({'error': gettext('Current password is incorrect.')}), 403

    _settings.bump_session_epoch(password_hash=_hash_password(new_pw),
                                 must_change_password=False, setup_password_reset=False)
    if session.get('authenticated'):
        _auth._stamp_session()
    logger.info(f"Password changed successfully from {request.remote_addr}")
    return jsonify({'success': True})


@app.route('/api/auth/toggle', methods=['POST'])
@_confirm_limited
@csrf_protect
@login_required
@session_only
def api_auth_toggle():

    data    = request.get_json()
    enabled = bool((data or {}).get('auth_enabled', True))
    if not enabled:
        refusal = _confirm.check('auth_disable')
        if refusal:
            return refusal
    settings = load_settings()
    save_settings(
        domains=settings['domains'],
        cert_resolver=settings['cert_resolver'],
        traefik_api_url=settings['traefik_api_url'],
        auth_enabled=enabled,
        password_hash=settings['password_hash'],
        visible_tabs=settings['visible_tabs'],
    )
    logger.info(f"auth_enabled set to {enabled} by {request.remote_addr}")
    reauth = _auth_required() and not session.get('authenticated')
    return jsonify({'success': True, 'auth_enabled': enabled, 'reauth_required': reauth})


@app.route('/api/auth/external-ack', methods=['POST'])
@csrf_protect
@login_required
@session_only
def api_auth_external_ack():
    data = request.get_json(silent=True) or {}
    ack  = bool(data.get('auth_external_ack'))
    if ack and _auth_required():
        return jsonify({'error': gettext('Built-in authentication or OIDC is active, so there is nothing to acknowledge')}), 400
    update_settings(auth_external_ack=ack)
    logger.warning(f"auth_external_ack set to {ack} by {request.remote_addr} - "
                   f"the operator asserts this instance is protected by an external provider"
                   if ack else f"auth_external_ack cleared by {request.remote_addr}")
    return jsonify({'success': True, 'auth_external_ack': ack})


@app.route('/login/otp', methods=['GET', 'POST'])
@limiter.limit("5 per minute", methods=["POST"])
@_otp_failure_limit
def login_otp():
    if not session.get('otp_pending'):
        return redirect(url_for('login'))
    if _auth.otp_attempt_expired():
        session.clear()
        flash(gettext('Your sign-in expired. Enter your password again.'), 'error')
        return redirect(url_for('login'))

    error = None
    if request.method == 'POST':
        _check_csrf()
        import pyotp
        code     = request.form.get('code', '').strip()
        settings = load_settings()
        secret   = settings.get('otp_secret', '')
        try:
            otp_valid = secret and pyotp.TOTP(secret).verify(code, valid_window=1)
        except Exception:
            logger.exception("OTP verify error - secret may be corrupt")
            otp_valid = False
        if otp_valid and int(session.get('otp_epoch') or 0) != int(settings.get('session_epoch') or 0):
            session.clear()
            logger.warning(f"OTP sign-in from {request.remote_addr} abandoned, the password changed after the password step")
            flash(gettext('Your password was changed while you were signing in. Sign in again.'), 'error')
            return redirect(url_for('login'))
        if otp_valid:
            remember       = session.get('otp_remember', True)
            must_change    = session.get('otp_must_change', False)
            setup_complete = session.get('otp_setup_complete', False)
            next_url       = session.get('otp_next', '') or url_for('index')
            _auth.forget_otp_attempt()
            _start_session(remember)
            logger.info(f"Successful OTP login from {request.remote_addr}")
            if must_change:
                if not setup_complete:
                    return redirect(url_for('setup'))
                return redirect(url_for('force_change_password'))
            return redirect(_safe_next(next_url))
        else:
            logger.warning(f"Failed OTP attempt from {request.remote_addr}")
            g.wrong_code = True
            if _auth.record_otp_failure() >= _auth.OTP_MAX_ATTEMPTS:
                session.clear()
                flash(gettext('Too many wrong codes. Enter your password again.'), 'error')
                return redirect(url_for('login'))
            error = gettext('Invalid code. Please try again.')

    return render_template('login.html', otp_mode=True, error=error,
                           csrf_token=_get_csrf_token())


OTP_CLOCK_SEARCH = 20

def _otp_replaces(settings: dict) -> str:
    return hashlib.sha256(('otp_pending_replaces\0' + settings.get('otp_secret', '')).encode()).hexdigest()


@app.route('/api/auth/otp/setup', methods=['POST'])
@_confirm_limited
@csrf_protect
@login_required
@session_only
def api_otp_setup():
    import pyotp
    settings = load_settings()
    session.pop('otp_pending_replaces', None)
    if settings.get('otp_enabled'):
        refusal = _confirm.check(_confirm.REPLACE_OTP)
        if refusal:
            return refusal
        session['otp_pending_replaces'] = _otp_replaces(settings)
    secret = pyotp.random_base32()
    uri    = pyotp.TOTP(secret).provisioning_uri(
        name='Traefik Manager',
        issuer_name='traefik-manager'
    )
    session['otp_pending_secret'] = secret
    session['otp_pending_since'] = int(time.time())
    return jsonify({'secret': secret, 'uri': uri})


@app.route('/api/auth/otp/enable', methods=['POST'])
@csrf_protect
@login_required
@session_only
def api_otp_enable():
    import pyotp
    code   = (request.get_json() or {}).get('code', '').strip()
    secret = session.get('otp_pending_secret', '')
    replaces = session.get('otp_pending_replaces', '')
    saved = []

    def refused(reason, message):
        logger.warning(f"Two-factor setup from {request.remote_addr} refused: {reason}")
        return jsonify({'error': message}), 400

    def forget():
        for key in ('otp_pending_secret', 'otp_pending_replaces', 'otp_pending_since'):
            session.pop(key, None)

    if secret and time.time() - session.get('otp_pending_since', time.time()) > _auth.OTP_PENDING_SECONDS:
        forget()
        return refused('the setup is older than 10 minutes',
                       gettext('This setup is no longer valid. Start again to get a new QR code.'))
    if not secret:
        return refused('no setup is open', gettext('This setup is no longer valid. Start again to get a new QR code.'))
    totp = pyotp.TOTP(secret)
    if not totp.verify(code, valid_window=1):
        if totp.verify(code, valid_window=OTP_CLOCK_SEARCH):
            return refused('the clocks of the server and the device differ',
                           gettext('The clocks of this server and your device differ. Correct the time and enter a new code.'))
        return refused('wrong code', gettext('Invalid code - please try again.'))

    def enable(current):
        if current.get('otp_enabled') and replaces != _otp_replaces(current):
            return None
        saved.append(True)
        return {'otp_secret': secret, 'otp_enabled': True}

    _settings.modify_settings(enable)
    forget()
    if not saved:
        logger.warning(f"A new two-factor secret from {request.remote_addr} was not saved, "
                       "two-factor authentication is on and the change was not confirmed")
        return jsonify({'error': gettext('This setup is no longer valid. Start again to get a new QR code.')}), 400
    logger.info(f"OTP enabled by {request.remote_addr}")
    return jsonify({'success': True})


@app.route('/api/auth/otp/disable', methods=['POST'])
@_confirm_limited
@csrf_protect
@login_required
def api_otp_disable():
    refusal = _confirm.check('otp_disable')
    if refusal:
        return refusal
    _settings.bump_session_epoch(otp_secret='', otp_enabled=False)
    if session.get('authenticated'):
        _auth._stamp_session()
    logger.info(f"OTP disabled by {request.remote_addr}")
    return jsonify({'success': True})


@app.route('/api/auth/sessions/revoke', methods=['POST'])
@csrf_protect
@login_required
def api_revoke_sessions():
    _settings.bump_session_epoch()
    if session.get('authenticated'):
        _auth._stamp_session()
    logger.warning(f"Every other session was signed out from {request.remote_addr}")
    add_notification('warning', _i18n.lazy_gettext('Every other session was signed out from %(ip)s',
                                                   ip=request.remote_addr), category='security')
    return jsonify({'success': True})


@app.route('/api/auth/otp/status')
@login_required
def api_otp_status():
    settings = load_settings()
    enabled = bool(settings.get('otp_enabled', False))
    unusable = bool(enabled and not settings.get('otp_secret', ''))
    return jsonify({'otp_enabled': enabled,
                    'otp_secret_unreadable': unusable})


@app.route('/api/auth/apikey/generate', methods=['POST'])
@limiter.limit("5 per hour", deduct_when=lambda response: response.status_code == 200)
@_confirm_limited
@csrf_protect
@login_required
def api_apikey_generate():
    data = request.get_json(silent=True) or {}
    device_name = str(data.get('device_name', '')).strip()[:50]
    if not device_name:
        return jsonify({'ok': False, 'error': gettext('device_name is required')}), 400
    refusal = _confirm.check('apikey_create')
    if refusal:
        return refusal
    settings = load_settings()
    api_keys = settings.get('api_keys', [])
    if len(api_keys) >= 10:
        return jsonify({'ok': False, 'error': gettext('Maximum of 10 API keys reached')}), 400
    key = secrets.token_urlsafe(32)
    preview = key[:8] + '...' + key[-4:]
    api_keys.append({
        'id':         _settings.api_key_id({'hash': secrets.token_hex(16)}, {k.get('id') for k in api_keys}),
        'name':       device_name,
        'hash':       _hash_api_key(key),
        'preview':    preview,
        'created_at': datetime.now(timezone.utc).strftime('%Y-%m-%d %H:%M'),
    })
    update_settings(otp_secret=settings['otp_secret'],
                    otp_enabled=settings['otp_enabled'],
                    api_keys=api_keys)
    logger.info(f"API key '{device_name}' generated by {request.remote_addr}")
    return jsonify({'ok': True, 'key': key})


@app.route('/api/auth/apikey/revoke', methods=['POST'])
@csrf_protect
@login_required
def api_apikey_revoke():
    data = request.get_json(silent=True)
    if not isinstance(data, dict):
        data = {}
    key_id = str(data.get('id', '') or '').strip()
    preview = str(data.get('preview', '') or '').strip()
    if not key_id and not preview:
        return jsonify({'ok': False, 'error': gettext('id is required')}), 400
    settings = load_settings()
    current = settings.get('api_keys', [])
    if key_id:
        matched = [k for k in current if k.get('id') == key_id]
        if not matched:
            return jsonify({'ok': False, 'error': gettext('Key not found')}), 404
    else:
        matched = [k for k in current if k.get('preview') == preview]
        if len(matched) > 1:
            return jsonify({'ok': False, 'error': gettext('More than one key has this preview, revoke it by id')}), 409
    api_keys = [k for k in current if k not in matched]
    update_settings(otp_secret=settings['otp_secret'],
                    otp_enabled=settings['otp_enabled'],
                    api_keys=api_keys)
    for k in matched:
        logger.info(f"API key {k.get('name', '')!r} revoked by {request.remote_addr}")
    return jsonify({'ok': True})


@app.route('/api/auth/apikey/status')
@login_required
def api_apikey_status():
    settings = load_settings()
    api_keys = settings.get('api_keys', [])
    return jsonify({
        'enabled': len(api_keys) > 0,
        'keys': [{'id': k.get('id', ''), 'name': k['name'], 'preview': k['preview'], 'created_at': k.get('created_at', '')}
                 for k in api_keys],
        'count': len(api_keys),
        'confirm': _confirm.capability(settings=settings),
    })


if not os.environ.get('REQUESTS_CA_BUNDLE'):
    _SYSTEM_CA_BUNDLE = '/etc/ssl/certs/ca-certificates.crt'
    if os.path.exists(_SYSTEM_CA_BUNDLE):
        os.environ['REQUESTS_CA_BUNDLE'] = _SYSTEM_CA_BUNDLE


@app.route('/api/traefik/overview')
@login_required
def api_overview():
    return jsonify(traefik_api_get('/api/overview') or {})

def _traefik_proto_payload(kind):
    fetched  = {}
    complete = []
    for proto in ('http', 'tcp', 'udp'):
        fetched[proto] = traefik_api_get_all(f'/api/{proto}/{kind}', complete)
    out = {p: (v or []) for p, v in fetched.items()}
    out['reachable'] = any(v is not None for v in fetched.values())
    out['complete']  = all(v is not None for v in fetched.values()) and not complete
    return out


@app.route('/api/traefik/routers')
@login_required
def api_routers():
    return jsonify(_traefik_proto_payload('routers'))

@app.route('/api/services/<path:name>/ownership', methods=['POST'])
@csrf_protect
@login_required
@_config_edit
def api_service_ownership(name):
    data   = request.get_json(silent=True) or {}
    adopt  = bool(data.get('adopt'))
    bare   = _naming.own_name(name)
    agent_id, agent, err = _svc_agent_ctx()
    if err:
        return err
    if agent:
        pairs = [(fname, cfg) for fname, cfg in _agent_load_configs(agent).items()]
    else:
        pairs = [(os.path.basename(p), load_config(p)) for p in env.CONFIG_PATHS]
    svc_def, cfg_file = None, ''
    for fname, cfg in pairs:
        found = ((cfg.get('http') or {}).get('services') or {}).get(bare)
        if isinstance(found, dict):
            svc_def, cfg_file = found, fname
            break
    if svc_def is None:
        return jsonify({'ok': False, 'error': gettext('Service not found')}), 404
    if adopt and not _svc_own.composite_type(svc_def):
        return jsonify({'ok': False,
                        'error': gettext('Only weighted, mirroring, failover and highestRandomWeight services can be managed here')}), 400
    settings = load_settings()
    ledger   = dict(settings.get('managed_middlewares') or {})
    key      = _svc_own.ledger_key(bare, agent_id)
    if adopt:
        ledger[key] = _svc_own.ledger_entry(svc_def, cfg_file)
    elif key in ledger:
        del ledger[key]
    else:
        return jsonify({'ok': True, 'owned': False})
    _save_edit_dicts(managed_middlewares=ledger)
    logger.info(f"Service {bare!r} {'adopted' if adopt else 'released'} by {request.remote_addr}")
    return jsonify({'ok': True, 'owned': adopt})


def _disabled_router_name(key: str) -> str:
    return key.split('::', 1)[1] if '::' in key else key


def _switched_off_routes(protocols, agent_id: str = ''):
    prefix = f'agent_{agent_id}::' if agent_id else ''
    for key, snap in (load_settings().get('disabled_routes') or {}).items():
        mine = key.startswith(prefix) if prefix else not key.startswith('agent_')
        if mine and isinstance(snap, dict) and isinstance(snap.get('router'), dict) \
                and snap.get('protocol', 'http') in protocols:
            yield _disabled_router_name(key[len(prefix):]), snap


def _service_routers_using(configs, name: str, agent_id: str = '') -> list:
    out = [rname for cfg in configs for rname, rdata in _definition_section(cfg, 'http', 'routers').items()
           if isinstance(rdata, dict) and _naming.refers_to(rdata.get('service'), name)]
    out += [rname for rname, snap in _switched_off_routes(('http',), agent_id)
            if any(_naming.refers_to(ref, name)
                   for ref in [snap['router'].get('service')] + _svc_own.child_names(snap.get('service')))]
    return out


def _stream_service_proto(name: str) -> str:
    bare = str(name or '').split('@')[0]
    if not bare:
        return ''
    for path in env.CONFIG_PATHS:
        config = load_config(path)
        for section, label in (('tcp', 'TCP'), ('udp', 'UDP')):
            if bare in ((config.get(section) or {}).get('services') or {}):
                return label
    return ''


def _drop_owned_children(section, parents, keep, ledger, agent_id, used) -> list:
    gone = [child for child in _svc_own.owned_children(ledger, parents, agent_id)
            if child in section and child not in keep and not used(child)]
    for child in gone:
        del section[child]
        ledger.pop(_svc_ledger_key(child, agent_id), None)
    return gone


def _remove_router(config, sec, name, ledger, agent_id='', others=(), child_others=(), within='', rest=()):
    s = config.get(sec) or {}
    routers = s.get('routers') or {}
    if name not in routers:
        return False
    svc = str((routers[name] or {}).get('service') or '').strip()
    del routers[name]
    if svc and 'services' in s and svc in s['services'] and not _service_shared(config, svc, name, others, within=within):
        _tcp_link = ''
        if sec == 'tcp':
            _tcp_link = str(_cfg.as_dict(_cfg.as_dict(s['services'][svc]).get('loadBalancer')).get('serversTransport') or '')
        link = _service_transport_link(s['services'][svc]) if sec == 'http' else ''
        del s['services'][svc]
        _drop_owned_transport(config, svc if sec == 'http' else '', ledger, agent_id, name=f"{svc}-transport", rest=rest)
        if link and link != f"{svc}-transport":
            _drop_owned_transport(config, svc, ledger, agent_id, name=link, rest=rest)
        if _tcp_link:
            _drop_owned_tcp_transport(config, _tcp_link, ledger, agent_id, rest)
        if sec == 'http':
            _drop_owned_children(s['services'], {svc, name, f'{name}-service'}, (), ledger, agent_id,
                                 lambda child: _service_shared(config, child, name, child_others or others))
            ledger.pop(_svc_ledger_key(svc, agent_id), None)
    return True


def _strip_service_child(config, parent, child):
    sdef = ((config.get('http') or {}).get('services') or {}).get(parent)
    if not isinstance(sdef, dict):
        return ''
    hit = False
    for kind in ('weighted', 'mirroring', 'failover', 'highestRandomWeight'):
        block = sdef.get(kind)
        if not isinstance(block, dict):
            continue
        for key in ('services', 'mirrors'):
            lst = block.get(key)
            if isinstance(lst, list):
                kept = [c for c in lst if not (isinstance(c, dict)
                                               and _naming.refers_to(c.get('name'), child))]
                if len(kept) != len(lst):
                    hit = True
                    block[key] = kept
        for key in ('service', 'fallback'):
            if _naming.refers_to(block.get(key), child):
                hit = True
                block.pop(key, None)
    if not hit:
        return ''
    return 'emptied' if not _svc_own.child_names(sdef) else 'stripped'


def _service_referenced_by(configs, name: str) -> list:
    out = []
    for cfg in configs:
        for sname, sdef in ((cfg.get('http') or {}).get('services') or {}).items():
            if sname == name:
                continue
            if any(_naming.refers_to(child, name) for child in _svc_own.child_names(sdef)):
                out.append(sname)
    return out


def _service_middlewares_using(configs, name: str) -> list:
    return sorted({mw for cfg in configs for mw in _svc_own.middlewares_using(cfg, name)})


def _service_home_path(name: str) -> str:
    bare = str(name or '').split('@')[0]
    if not bare:
        return ''
    for path in env.CONFIG_PATHS:
        if bare in ((load_config(path).get('http') or {}).get('services') or {}):
            return path
    return ''


def _children_claimed_by_another(ledger, parent: str, original: str = ''):
    prefix = f'{parent}-backend-'
    for key, value in (ledger or {}).items():
        if not (isinstance(key, str) and isinstance(value, dict)):
            continue
        bare = key.split('svc::', 1)[-1]
        if not bare.startswith(prefix) or not value.get('child'):
            continue
        owner = value.get('parent')
        if owner and owner not in (parent, original):
            return (bare, owner)
    return None


def _children_still_in_use(configs, parent: str, children, agent_id: str = '') -> list:
    blocked = []
    for child in children:
        users = _service_routers_using(configs, child, agent_id)
        users += [o for o in _service_referenced_by(configs, child) if o != parent]
        users += _service_middlewares_using(configs, child)
        if users:
            blocked.append((child, sorted(set(users))))
    return blocked


def _in_use_error(blocked):
    child, users = blocked[0]
    return jsonify({'ok': False,
                    'error': gettext('%(child)s is still used by %(users)s', child=child, users=_name_list(users))}), 409


def _in_use_by_middleware_error(name, middlewares):
    return jsonify({'ok': False, 'middlewares': middlewares,
                    'error': gettext('%(child)s is still used by %(users)s', child=name,
                                     users=_name_list(middlewares))}), 409


def _error_param(exc):
    args = getattr(exc, 'args', ())
    if len(args) == 1 and isinstance(args[0], _i18n.Message):
        return args[0]
    return str(exc)


def _name_list(names, limit: int = 5) -> str:
    names = list(names or [])
    shown = ', '.join(str(n) for n in names[:limit])
    return f'{shown} (+{len(names) - limit})' if len(names) > limit else shown


def _agent_service_home(agent_configs: dict, name: str) -> str:
    bare = str(name or '').split('@')[0]
    if not bare:
        return ''
    for fname, cfg in (agent_configs or {}).items():
        if bare in (((cfg or {}).get('http') or {}).get('services') or {}):
            return fname
    return ''


def _svc_agent_ctx():
    agent_id = _edit_agent_id()
    if not agent_id:
        return '', None, None
    agent = _agent_by_id(agent_id)
    if not agent:
        return agent_id, None, (jsonify({'ok': False, 'error': gettext('Agent not found')}), 404)
    return agent_id, agent, None


@app.route('/api/services', methods=['POST'])
@csrf_protect
@login_required
@_config_edit
def api_service_save():
    data      = request.get_json(silent=True) or {}
    name      = str(data.get('name') or '').strip()
    kind      = str(data.get('type') or '').strip()
    original  = str(data.get('originalName') or '').strip()
    cfg_raw   = str(data.get('configFile') or '').strip()
    children  = data.get('children') or []
    name_err = _naming.name_error(name)
    if name_err:
        return jsonify({'ok': False, 'error': name_err}), 400
    if kind not in _composite.TYPES + ('loadBalancer',):
        return jsonify({'ok': False,
                        'error': gettext('Choose load balancer, weighted, mirroring or failover')}), 400
    if kind == 'failover' and len(_composite.normalise_children(children)) > 2:
        return jsonify({'ok': False,
                        'error': gettext('Failover takes two backends: the one that serves and the one that takes over')}), 400
    hc_sent  = 'healthCheck' in data and kind == 'loadBalancer'
    lb_extra = {'healthCheck': _healthcheck_block(data.get('healthCheck'))} if hc_sent else None
    block, owned, _names = _composite.build(name, kind, children, lb_extra=lb_extra)
    stream_sent = 'streamBody' in data and kind == 'mirroring'
    if block and stream_sent and data.get('streamBody'):
        block['mirroring']['streamBody'] = True
    if not block:
        return jsonify({'ok': False, 'error': gettext('Add at least one backend')}), 400
    clash = _stream_service_proto(name) or (_stream_service_proto(original) if original else '')
    if clash:
        return jsonify({'ok': False,
                        'error': gettext('That name belongs to a %(clash)s service, and only HTTP services can be edited here', clash=clash)}), 400

    agent_id, agent, err = _svc_agent_ctx()
    if err:
        return err

    if agent:
        agent_configs = _agent_load_configs(agent)
        cfg_filename = _agent_service_home(agent_configs, original or name) \
            or (cfg_raw if cfg_raw in agent_configs else next(iter(agent_configs), 'dynamic.yml'))
        config = _agent_config_for_write(agent_configs, cfg_filename)
        target_path = None
    else:
        target_path = _service_home_path(original or name) \
            or (_resolve_config_path(cfg_raw) if cfg_raw else env.CONFIG_PATH)
        if not target_path:
            return jsonify({'ok': False, 'error': gettext("Cannot write to '%(config_file)s'", config_file=cfg_raw)}), 400
        cfg_filename = os.path.basename(target_path)
        config       = load_config(target_path)
    section = config.setdefault('http', {}).setdefault('services', {})

    settings = load_settings()
    ledger   = dict(settings.get('managed_middlewares') or {})
    existing = section.get(name)
    updates  = 'originalName' not in data and isinstance(existing, dict) and kind in existing \
        and (kind == 'loadBalancer' or _svc_own.is_owned(name, existing, ledger, agent_id))
    if name != original and not updates and _entry_in_files(name, 'http', 'services', agent, target_path):
        return jsonify({'ok': False, 'error': gettext("A service named '%(name)s' already exists", name=name)}), 409
    if original and original != name:
        _orig_def = section.get(original)
        if not _svc_own.is_owned(original, _orig_def, ledger, agent_id) \
                and not (isinstance(_orig_def, dict) and 'loadBalancer' in _orig_def):
            return jsonify({'ok': False, 'error': gettext('That service is not managed here')}), 403
        section[name] = section.pop(original)
        _retarget_service(config, original, name)
        ledger.pop(_svc_ledger_key(original, agent_id), None)

    listed   = _svc_own.child_names(section.get(name))
    known    = _svc_own.owned_children(ledger, (name, original), agent_id)
    stale    = [c for c in known if c not in _names]
    configs  = list(agent_configs.values()) if agent \
        else [config] + [load_config(p) for p in env.CONFIG_PATHS if p != target_path]
    blocked  = _children_still_in_use(configs, name, stale, agent_id)
    if blocked:
        return _in_use_error(blocked)

    claimed = _children_claimed_by_another(ledger, name, original)
    if claimed:
        return jsonify({'ok': False,
                        'error': gettext('%(claimed)s already belongs to %(claimed2)s. Pick a different name', claimed=claimed[0], claimed2=claimed[1])}), 409

    for child in owned:
        if child not in known and child not in listed and _entry_in_files(child, 'http', 'services', agent, target_path):
            return jsonify({'ok': False, 'error': gettext("A service named '%(name)s' already exists", name=child)}), 409

    _loop = _composite.find_cycle(section, name, children)
    if _loop:
        return jsonify({'ok': False,
                        'error': (gettext('%(name)s cannot use itself as a backend', name=name) if _loop == name
                                  else gettext('%(loop)s already routes back to %(name)s, which would make a cycle Traefik cannot load', loop=_loop, name=name))}), 400

    if hc_sent:
        _prev_def = section.get(name)
        _prev_hc  = (_prev_def.get('loadBalancer') or {}).get('healthCheck') \
            if isinstance(_prev_def, dict) and isinstance(_prev_def.get('loadBalancer'), dict) else None
        _new_hc   = (block.get('loadBalancer') or {}).get('healthCheck')
        if isinstance(_prev_hc, dict) and isinstance(_new_hc, dict):
            for _k, _v in _prev_hc.items():
                if _k not in _HC_KNOWN:
                    _new_hc.setdefault(_k, _v)
    _composite.merge_into(section, name, block, owned,
                          extra_authored=(('healthCheck',) if hc_sent else ())
                          + (('streamBody',) if stream_sent else ()))
    _drop_owned_children(section, (name, original), _names, ledger, agent_id, lambda child: False)
    if kind in _composite.TYPES:
        ledger.update(_composite.ledger_entries(name, block, owned, cfg_filename, agent_id))
    else:
        ledger.pop(_svc_ledger_key(name, agent_id), None)

    if agent:
        _agent_write_config(agent, cfg_filename, config)
    else:
        create_backup(target_path)
        save_config(_strip_empty_sections(config), target_path)
    if original and original != name:
        _cascade_across_configs(agent, lambda c: _retarget_service(c, original, name),
                                already=cfg_filename if agent else target_path)
    _save_edit_dicts(managed_middlewares=ledger)
    logger.info(f"Service {name!r} saved by {request.remote_addr}")
    add_notification('success', _i18n.lazy_gettext('Service %(name)s saved', name=name), category='config')
    if agent:
        threading.Thread(target=lambda: _git_push_agent_if_enabled(agent, 'service save'),
                         daemon=True).start()
    else:
        threading.Thread(target=lambda: _git_push_if_enabled('service save'), daemon=True).start()
    return jsonify({'ok': True, 'name': name})


@app.route('/api/services/<path:name>', methods=['DELETE'])
@csrf_protect
@login_required
@_config_edit
def api_service_delete(name):
    bare     = _naming.own_name(name)
    agent_id, agent, err = _svc_agent_ctx()
    if err:
        return err
    if not bare:
        return jsonify({'ok': False, 'error': gettext('Service not found')}), 404
    agent_configs = _agent_load_configs(agent) if agent else {}
    configs  = list(agent_configs.values()) if agent else [load_config(p) for p in env.CONFIG_PATHS]
    force    = str(request.args.get('force') or '').strip().lower() in ('1', 'true', 'yes')
    mw_users = _service_middlewares_using(configs, bare)
    if mw_users:
        return _in_use_by_middleware_error(bare, mw_users)
    used_by  = sorted(set(_service_routers_using(configs, bare, agent_id)))
    parents  = sorted(set(_service_referenced_by(configs, bare)))
    if (used_by or parents) and not force:
        if used_by and parents:
            error = gettext('%(child)s is still used by %(users)s and is still a backend of %(parents)s',
                            child=bare, users=_name_list(used_by), parents=_name_list(parents))
        elif used_by:
            error = gettext('%(child)s is still used by %(users)s', child=bare, users=_name_list(used_by))
        else:
            error = gettext('%(child)s is still a backend of %(parents)s', child=bare, parents=_name_list(parents))
        return jsonify({'ok': False, 'error': error, 'inUseBy': used_by, 'parents': parents}), 409

    settings = load_settings()
    ledger   = dict(settings.get('managed_middlewares') or {})
    targets = ([(fname, cfg) for fname, cfg in agent_configs.items()] if agent
               else [(path, load_config(path)) for path in env.CONFIG_PATHS])
    home = None
    for idx, (where, config) in enumerate(targets):
        section = (config.get('http') or {}).get('services') or {}
        if bare in section:
            home = idx
            _def = section.get(bare)
            if not _svc_own.is_owned(bare, _def, ledger, agent_id) \
                    and not (isinstance(_def, dict) and 'loadBalancer' in _def):
                return jsonify({'ok': False, 'error': gettext('That service is not managed here')}), 403
            break
    if home is None:
        return jsonify({'ok': False, 'error': gettext('Service not found')}), 404
    if not force:
        child_users = _children_still_in_use(configs, bare, _svc_own.owned_children(ledger, (bare,), agent_id), agent_id)
        if child_users:
            return _in_use_error(child_users)

    touched = set()
    deleted_routers, deleted_services = [], []
    victims, frontier = {bare}, [bare]
    while frontier:
        victim = frontier.pop()
        for idx, (where, config) in enumerate(targets):
            for rname, rd in list(_definition_section(config, 'http', 'routers').items()):
                if isinstance(rd, dict) and _naming.refers_to(rd.get('service'), victim) \
                        and _remove_router(config, 'http', rname, ledger, agent_id,
                                           child_others=[c for _w, c in targets if c is not config],
                                           rest=[c for _w, c in targets if c is not config]):
                    deleted_routers.append(rname)
                    touched.add(idx)
            for pname in list(((config.get('http') or {}).get('services') or {})):
                if pname in victims:
                    continue
                res = _strip_service_child(config, pname, victim)
                if res:
                    touched.add(idx)
                if res == 'emptied':
                    mw_users = _service_middlewares_using(configs, pname)
                    if mw_users:
                        return _in_use_by_middleware_error(pname, mw_users)
                    victims.add(pname)
                    frontier.append(pname)
    for victim in victims:
        for idx, (where, config) in enumerate(targets):
            section = (config.get('http') or {}).get('services') or {}
            if victim not in section:
                continue
            section.pop(victim, None)
            _drop_owned_children(section, (victim,), (), ledger, agent_id,
                                 lambda child: _children_still_in_use([cfg for _w, cfg in targets], '', [child], agent_id))
            ledger.pop(_svc_ledger_key(victim, agent_id), None)
            deleted_services.append(victim)
            touched.add(idx)
    for idx in sorted(touched):
        where, config = targets[idx]
        if agent:
            _agent_write_config(agent, where, config)
        else:
            create_backup(where)
            save_config(_strip_empty_sections(config), where)
    _save_edit_dicts(managed_middlewares=ledger)
    logger.info(f"Service {bare!r} deleted by {request.remote_addr}")
    add_notification('warning', _i18n.lazy_gettext('Service %(name)s deleted', name=bare), category='config')
    if agent:
        threading.Thread(target=lambda: _git_push_agent_if_enabled(agent, 'service delete'),
                         daemon=True).start()
    else:
        threading.Thread(target=lambda: _git_push_if_enabled('service delete'), daemon=True).start()
    return jsonify({'ok': True, 'deleted': {'routers': sorted(set(deleted_routers)),
                                            'services': sorted(set(deleted_services))}})


def _owned_child_services(agent_id: str = '') -> list:
    prefix = f'agent_{agent_id}::svc::' if agent_id else 'svc::'
    ledger = load_settings().get('managed_middlewares') or {}
    return sorted(
        key[len(prefix):] for key, value in ledger.items()
        if isinstance(key, str) and key.startswith(prefix)
        and isinstance(value, dict) and value.get('kind') == _svc_own.LEDGER_KIND
        and value.get('child') is True)


def _owned_parent_services(agent_id: str = '') -> list:
    prefix = f'agent_{agent_id}::svc::' if agent_id else 'svc::'
    ledger = load_settings().get('managed_middlewares') or {}
    return sorted(
        key[len(prefix):] for key, value in ledger.items()
        if isinstance(key, str) and key.startswith(prefix)
        and isinstance(value, dict) and value.get('kind') == _svc_own.LEDGER_KIND
        and value.get('child') is not True)


def _prune_service_ledger(agent_id: str = ''):
    ledger = load_settings().get('managed_middlewares') or {}
    if not any(isinstance(k, str) and 'svc::' in k for k in ledger):
        return
    with _locks.config_edit_lock(f'config:agent:{agent_id}' if agent_id else 'config:local'):
        if _get_config_parse_errors():
            return
        configs = [load_config(p) for p in env.CONFIG_PATHS]
        if not any(cfg for cfg in configs):
            return

        def prune(current):
            kept, dropped = _svc_own.prune(current.get('managed_middlewares') or {}, configs, agent_id)
            return {'managed_middlewares': kept} if dropped else None

        _settings.modify_settings(prune)


@app.route('/api/traefik/services')
@login_required
def api_services():
    agent_id, agent, err = _svc_agent_ctx()
    if err:
        return err
    if agent:
        resp = _agent_request(agent, 'GET', '/api/traefik/services')
        payload = resp.json() if resp.ok else {'http': [], 'tcp': [], 'udp': [],
                                               'reachable': False}
    else:
        payload = _traefik_proto_payload('services')
        _prune_service_ledger()
    payload['ownedChildren'] = _owned_child_services(agent_id)
    payload['ownedServices'] = _owned_parent_services(agent_id)
    return jsonify(payload)

@app.route('/api/traefik/middlewares')
@login_required
def api_middlewares():
    http_mws = traefik_api_get_all('/api/http/middlewares')
    tcp_mws  = traefik_api_get_all('/api/tcp/middlewares')
    if http_mws is None and tcp_mws is None:
        return jsonify({'error': gettext('Traefik API unreachable')}), 502
    return jsonify({
        'http': http_mws or [],
        'tcp':  tcp_mws  or [],
    })

@app.route('/api/manager/router-names')
@login_required
def api_manager_router_names():
    server = str(request.args.get('server', '')).strip()
    if server:
        agent = _agent_by_id(server)
        if not agent:
            return jsonify({'error': gettext('Unknown server')}), 404
        configs = list(_agent_load_configs(agent).values())
    else:
        configs = [load_config()]
    names = set()
    for config in configs:
        for proto in ('http', 'tcp', 'udp'):
            names.update(((config or {}).get(proto) or {}).get('routers', {}).keys())
    return jsonify(list(names))


@app.route('/api/traefik/entrypoints')
@login_required
def api_entrypoints():
    eps = traefik_api_get_all('/api/entrypoints')
    if eps is None:
        return jsonify({'error': gettext('Traefik API unreachable')}), 502
    return jsonify(eps)

@app.route('/api/traefik/version')
@login_required
def api_version():
    return jsonify(traefik_api_get('/api/version') or {})


CS_PAGE_SIZE = 1000
CS_MAX_PAGES = 200


def _cs_stale_note(seconds: int, why: str) -> str:
    if seconds >= 86400:
        return _i18n.lazy_ngettext('CrowdSec has not answered for %(num)d day, so these decisions are the last ones '
                                   'read and may be out of date. %(reason)s',
                                   'CrowdSec has not answered for %(num)d days, so these decisions are the last ones '
                                   'read and may be out of date. %(reason)s', seconds // 86400, reason=why)
    if seconds >= 3600:
        return _i18n.lazy_ngettext('CrowdSec has not answered for %(num)d hour, so these decisions are the last ones '
                                   'read and may be out of date. %(reason)s',
                                   'CrowdSec has not answered for %(num)d hours, so these decisions are the last '
                                   'ones read and may be out of date. %(reason)s', seconds // 3600, reason=why)
    return _i18n.lazy_ngettext('CrowdSec has not answered for %(num)d minute, so these decisions are the last ones '
                               'read and may be out of date. %(reason)s',
                               'CrowdSec has not answered for %(num)d minutes, so these decisions are the last ones '
                               'read and may be out of date. %(reason)s', max(1, seconds // 60), reason=why)


def _cs_decisions_gate():
    lapi = _cs_lapi_url()
    key  = _cs_api_key()
    if not lapi:
        return jsonify({'error': gettext('CrowdSec not configured')}), 503
    if not key and not _cs_has_cert():
        return jsonify({'error': gettext('No bouncer API key or client certificate. CrowdSec only accepts a bouncer key or a TLS client certificate on /v1/decisions, the machine token is refused there')}), 503
    return None


def _cs_active_decisions(force_full: bool = False):
    lapi = _cs_lapi_url()
    key  = _cs_api_key()
    all_decisions = None
    stale_note = ''
    if _crowd._cs_stream_cache.get('streamable', True):
        try:
            all_decisions, _mode = _crowd.cs_decisions_stream(force_full=force_full)
            if str(_mode).startswith('stale:'):
                _, _age, _why = str(_mode).split(':', 2)
                stale_note = _cs_stale_note(int(getattr(_mode, 'age', _age)), getattr(_mode, 'reason', _why))
        except CrowdSecUnavailable as e:
            if 'HTTP 404' in str(e) or 'HTTP 405' in str(e):
                logger.info("CrowdSec LAPI has no /v1/decisions/stream, falling back to the paged walk")
                _crowd._cs_stream_cache['streamable'] = False
                all_decisions = None
            else:
                raise
    if all_decisions is None:
        all_decisions = []
        cursor = 0
        for _page in range(CS_MAX_PAGES):
            try:
                chunk = _cs_request_strict('GET', f'/v1/decisions?limit={CS_PAGE_SIZE}&id_gt={cursor}',
                                           lapi=lapi, key=key)
            except CrowdSecUnavailable:
                if all_decisions:
                    logger.warning(f"CrowdSec decisions walk failed at page {_page + 1}, "
                                   f"returning the {len(all_decisions)} rows already read")
                    break
                raise
            if not isinstance(chunk, list) or not chunk:
                break
            all_decisions.extend(chunk)
            ids = [d.get('id') for d in chunk if isinstance(d.get('id'), int)]
            if not ids:
                break
            cursor = max(ids)
            if len(chunk) < CS_PAGE_SIZE:
                break
    now = datetime.now(timezone.utc)
    active = []
    for d in all_decisions:
        until = d.get('until')
        if until:
            try:
                exp = datetime.fromisoformat(until.replace('Z', '+00:00'))
                if exp < now:
                    continue
            except Exception:
                pass
        active.append(d)
    return active, stale_note


def _cs_origin_key(d: dict) -> str:
    return str(d.get('origin') or '').strip().lower()


def _cs_is_subscribed(d: dict) -> bool:
    return _cs_origin_key(d) in ('capi', 'lists')


def _cs_is_own(d: dict) -> bool:
    return not _cs_is_subscribed(d)


def _cs_is_byhand(d: dict) -> bool:
    return _cs_origin_key(d) in ('cscli', 'manual')


@app.route('/api/crowdsec/decisions')
@login_required
def api_cs_decisions():
    gate = _cs_decisions_gate()
    if gate:
        return gate
    force_full = request.args.get('full') in ('1', 'true', 'yes')
    try:
        active, stale_note = _cs_active_decisions(force_full)
        if stale_note:
            logger.warning(f"CrowdSec decisions served from a stale cache: {stale_note}")
            resp = jsonify(active)
            resp.headers['X-CS-Stale'] = stale_note
            return resp
        return jsonify(active)
    except CrowdSecUnavailable as e:
        return jsonify({'error': _i18n.shown_error(e)}), 502
    except Exception as e:
        logger.exception("CrowdSec decisions error")
        return jsonify({'error': _i18n.shown_error(e)}), 500

CS_SEARCH_PER_DEFAULT = 20
CS_SEARCH_PER_MAX = 200


@app.route('/api/crowdsec/decisions/search')
@login_required
def api_cs_decisions_search():
    gate = _cs_decisions_gate()
    if gate:
        return gate
    try:
        active, stale_note = _cs_active_decisions()
    except CrowdSecUnavailable as e:
        return jsonify({'error': _i18n.shown_error(e)}), 502
    except Exception as e:
        logger.exception("CrowdSec decisions search error")
        return jsonify({'error': _i18n.shown_error(e)}), 500

    q          = request.args.get('q', '').strip().lower()
    origin_f   = request.args.get('origin', '').strip()
    type_f     = request.args.get('type', '').strip().lower()
    ip_f       = request.args.get('ip', '').strip()
    scenario_f = request.args.get('scenario', '').strip()
    try:
        page = int(request.args.get('page', 1))
    except ValueError:
        page = 1
    page = max(1, page)
    try:
        per = int(request.args.get('per', CS_SEARCH_PER_DEFAULT))
    except ValueError:
        per = CS_SEARCH_PER_DEFAULT
    per = max(1, min(CS_SEARCH_PER_MAX, per))

    def _match(d, use_origin=True, use_type=True, use_ip=True, use_scenario=True, use_q=True):
        if use_origin and origin_f:
            if origin_f == 'subscribed':
                ok = _cs_is_subscribed(d)
            elif origin_f == 'own':
                ok = _cs_is_own(d)
            elif origin_f == 'byhand':
                ok = _cs_is_byhand(d)
            else:
                ok = _cs_origin_key(d) == origin_f.strip().lower()
            if not ok:
                return False
        if use_type and type_f and str(d.get('type') or '').strip().lower() != type_f:
            return False
        if use_ip and ip_f and d.get('value') != ip_f:
            return False
        if use_scenario and scenario_f and d.get('scenario') != scenario_f:
            return False
        if use_q and q:
            hay = ' '.join([str(d.get('value') or ''), str(d.get('scenario') or ''), _cs_origin_key(d),
                            str(d.get('scope') or ''), str(d.get('type') or '')]).lower()
            if q not in hay:
                return False
        return True

    rows = [d for d in active if _match(d)]
    rows.sort(key=lambda d: (0 if _cs_is_own(d) else 1, -(d.get('id') or 0)))
    total = len(rows)
    per_pages = -(-total // per) if total else 0
    pages = max(1, per_pages)
    page  = min(page, pages)
    start = (page - 1) * per
    page_rows = rows[start:start + per]
    facet_totals = {
        'origin': sum(1 for d in active if _match(d, use_type=False, use_ip=False, use_scenario=False)),
        'type': sum(1 for d in active if _match(d, use_origin=False, use_ip=False, use_scenario=False)),
    }
    resp = jsonify({'rows': page_rows, 'total': total, 'page': page, 'pages': pages,
                    'per': per, 'facet_totals': facet_totals})
    if stale_note:
        resp.headers['X-CS-Stale'] = stale_note
    return resp

CS_SUMMARY_ROW_CAP = 500
CS_SUMMARY_ALERT_KEYS = ('id', 'uuid', 'scenario', 'scenario_version', 'events_count', 'capacity',
                         'leakspeed', 'simulated', 'machine_id', 'message', 'start_at', 'stop_at',
                         'created_at', 'source', 'meta')


@app.route('/api/crowdsec/summary')
@login_required
def api_cs_summary():
    lapi = _cs_lapi_url()
    if not lapi:
        return jsonify({'error': gettext('CrowdSec not configured')}), 503
    force_full = request.args.get('full') in ('1', 'true', 'yes')
    key = _cs_api_key()

    decisions_block = {'ok': True, 'error': '', 'stale': '', 'total': 0, 'own': 0, 'subscribed': 0,
                       'wide': 0, 'origins': {}, 'types': {}, 'rows': [], 'rows_more': 0}
    active = []
    if not key and not _cs_has_cert():
        decisions_block['ok'] = False
        decisions_block['error'] = gettext('No bouncer API key or client certificate. CrowdSec only accepts a bouncer key or a TLS client certificate on /v1/decisions, the machine token is refused there')
    else:
        try:
            active, stale_note = _cs_active_decisions(force_full)
            decisions_block['stale'] = _i18n.shown(stale_note)
        except CrowdSecUnavailable as e:
            decisions_block['ok'] = False
            decisions_block['error'] = _i18n.shown_error(e)
        except Exception as e:
            logger.exception("CrowdSec summary decisions error")
            decisions_block['ok'] = False
            decisions_block['error'] = _i18n.shown_error(e)

    if decisions_block['ok']:
        origins   = {}
        types     = {}
        own_rows  = []
        own_count = 0
        subscribed_count = 0
        wide_count = 0
        for d in active:
            okey = _cs_origin_key(d)
            origins[okey] = origins.get(okey, 0) + 1
            tkey = str(d.get('type') or '').strip().lower()
            types[tkey] = types.get(tkey, 0) + 1
            if _cs_is_subscribed(d):
                subscribed_count += 1
            else:
                own_count += 1
                if okey != 'crowdsec':
                    own_rows.append(d)
            if str(d.get('scope') or '') != 'Ip':
                wide_count += 1
        own_rows.sort(key=lambda d: -(d.get('id') or 0))
        decisions_block['total'] = len(active)
        decisions_block['own'] = own_count
        decisions_block['subscribed'] = subscribed_count
        decisions_block['wide'] = wide_count
        decisions_block['origins'] = origins
        decisions_block['types'] = types
        decisions_block['rows'] = own_rows[:CS_SUMMARY_ROW_CAP]
        decisions_block['rows_more'] = max(0, len(own_rows) - CS_SUMMARY_ROW_CAP)

    alert_limit = cs_alert_limit()
    alerts_block = {'ok': True, 'error': '', 'status': 200, 'limit': alert_limit, 'capped': False, 'rows': []}
    alert_rows_raw = []
    try:
        alert_rows_raw, _mode = _crowd.cs_alerts(alert_limit, force_full=force_full)
        alerts_block['capped'] = bool(alert_limit and len(alert_rows_raw) >= alert_limit)
    except CrowdSecUnavailable as e:
        alerts_block['ok'] = False
        alerts_block['error'] = _i18n.shown_error(e)
        alerts_block['status'] = getattr(e, 'status', 0) or 0
    except Exception as e:
        logger.exception("CrowdSec summary alerts error")
        alerts_block['ok'] = False
        alerts_block['error'] = _i18n.shown_error(e)
        alerts_block['status'] = 0

    if alerts_block['ok']:
        handled_values = set()
        if decisions_block['ok']:
            handled_values = {d.get('value') for d in active if d.get('scope') in ('Ip', 'Range')}
        trimmed = []
        for a in alert_rows_raw:
            row = {k: a[k] for k in CS_SUMMARY_ALERT_KEYS if k in a}
            if decisions_block['ok']:
                src = a.get('source') or {}
                row['handled'] = (src.get('ip') or src.get('value')) in handled_values
            trimmed.append(row)
        trimmed.sort(key=lambda r: -(r.get('id') or 0))
        alerts_block['rows'] = trimmed

    dec_ids = sorted({d.get('id') for d in active if isinstance(d.get('id'), int)}) if decisions_block['ok'] else []
    alert_ids = (sorted({a.get('id') for a in alert_rows_raw if isinstance(a.get('id'), int)})
                if alerts_block['ok'] else [])
    raw = (','.join(str(i) for i in dec_ids) + '|' + ','.join(str(i) for i in alert_ids) + '|' +
          ('1' if decisions_block['ok'] else '0') + ('1' if alerts_block['ok'] else '0'))
    version = hashlib.sha1(raw.encode('utf-8')).hexdigest()[:16]

    req_version = request.args.get('version', '')
    if req_version and req_version == version:
        return jsonify({'version': version, 'unchanged': True})
    return jsonify({'version': version, 'decisions': decisions_block, 'alerts': alerts_block})

@app.route('/api/crowdsec/alerts')
@login_required
def api_cs_alerts():
    lapi = _cs_lapi_url()
    if not (lapi and (_cs_api_key() or _cs_has_machine())):
        return jsonify({'error': gettext('CrowdSec not configured')}), 503
    force_full = request.args.get('full') in ('1', 'true', 'yes')
    _limit = cs_alert_limit()
    try:
        alerts, _mode = _crowd.cs_alerts(_limit, force_full=force_full)
    except CrowdSecUnavailable as e:
        status = getattr(e, 'status', 0) or 0
        return jsonify({'error': _i18n.shown_error(e)}), (status if status >= 400 else 502)
    except Exception as e:
        logger.exception("CrowdSec alerts error")
        return jsonify({'error': _i18n.shown_error(e)}), 500
    out = jsonify(alerts)
    out.headers['X-CS-Alert-Limit'] = str(_limit)
    out.headers['X-CS-Alert-Capped'] = '1' if (_limit and len(alerts) >= _limit) else '0'
    return out

def _ban_target(value: str):
    try:
        if '/' not in value:
            return (value, 'Ip') if '%' not in value and ipaddress.ip_address(value) else None
        if not re.fullmatch(r'[^/%]+/(0|[1-9][0-9]{0,2})', value):
            return None
        network = ipaddress.ip_network(value, strict=False)
    except ValueError:
        return None
    return (value.split('/')[0], 'Ip') if network.prefixlen == network.max_prefixlen else (value, 'Range')


@app.route('/api/crowdsec/decisions', methods=['POST'])
@csrf_protect
@login_required
def api_cs_add_decision():
    lapi = _cs_lapi_url()
    key  = _cs_api_key()
    if not (lapi and (key or _cs_has_machine())):
        return jsonify({'error': gettext('CrowdSec not configured')}), 503
    data     = request.get_json() or {}
    ip       = data.get('value', '').strip()
    dtype    = data.get('type', 'ban').strip()
    duration = data.get('duration', '24h').strip()
    reason   = (data.get('reason', '') or '').strip() or 'manual ban from Traefik Manager'
    if not ip:
        return jsonify({'error': gettext('IP/Range is required')}), 400
    if dtype not in ('ban', 'captcha', 'bypass'):
        return jsonify({'error': gettext('Invalid type')}), 400
    target = _ban_target(ip)
    if not target:
        return jsonify({'error': _agent_err.MESSAGES['ban_value_invalid']({})}), 400
    ip, scope = target
    now = datetime.now(timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ')
    payload = [{
        'capacity': 0,
        'decisions': [{'duration': duration, 'origin': 'manual', 'scenario': reason,
                       'scope': scope, 'type': dtype, 'value': ip, 'simulated': False}],
        'events': [], 'events_count': 1, 'labels': None, 'leakspeed': '0',
        'message': reason, 'scenario': reason, 'scenario_hash': '', 'scenario_version': '',
        'simulated': False,
        'source': {'ip': ip, 'scope': scope, 'value': ip},
        'start_at': now, 'stop_at': now,
    }]
    if _cs_has_machine():
        result = _cs_machine_request('POST', '/v1/alerts', json=payload)
    else:
        result = _cs_request('POST', '/v1/alerts', lapi=lapi, key=key, json=payload)
    if result is None:
        return jsonify({'error': gettext('Failed to add decision - check LAPI permissions')}), 502
    _crowd.cs_stream_reset()
    _crowd.cs_alerts_reset()
    return jsonify({'ok': True})

@app.route('/api/crowdsec/decisions/<int:decision_id>', methods=['DELETE'])
@csrf_protect
@login_required
def api_cs_unban(decision_id):
    if not (_cs_lapi_url() and (_cs_api_key() or _cs_has_machine())):
        return jsonify({'error': gettext('CrowdSec not configured')}), 503
    if _cs_has_machine():
        result = _cs_machine_request('DELETE', f'/v1/decisions/{decision_id}')
    else:
        result = _cs_request('DELETE', f'/v1/decisions/{decision_id}')
    if result is None:
        return jsonify({'error': gettext('Failed to delete decision')}), 500
    _crowd.cs_stream_reset()
    add_notification('success', _i18n.lazy_gettext('Decision %(id)s deleted (IP unbanned)', id=decision_id),
                     category='crowdsec')
    return jsonify({'ok': True})


@app.route('/api/ping')
@login_required
def api_route_ping():
    from urllib.parse import urlparse
    url      = request.args.get('url', '').strip()
    fallback = request.args.get('fallback', '').strip()
    if not url or not url.startswith(('http://', 'https://')):
        return jsonify({'ok': False, 'error': gettext('Invalid URL')}), 400
    if not _ssrf_ok(url):
        return jsonify({'ok': False, 'error': gettext('Target address not allowed')}), 400
    host = urlparse(url).hostname or ''
    tm_host = request.host.split(':')[0].lower()
    if host.lower() == tm_host:
        return jsonify({'ok': True, 'latency_ms': 0, 'status_code': 200, 'self': True})
    settings = load_settings()
    self_domain = (settings.get('self_route') or {}).get('domain', '').strip().lower()
    if self_domain and host.lower() == self_domain:
        return jsonify({'ok': True, 'latency_ms': 0, 'status_code': 200, 'self': True})
    pool = _reach.pool_health(request.args.getlist('servers'), ssrf=_ssrf_ok, head=http_ua.guarded_health_head, get=http_ua.guarded_health_get)
    if pool:
        return jsonify(_reach.pool_result(pool))
    return jsonify(_reach.probe(url, fallback, ssrf=_ssrf_ok, head=http_ua.guarded_health_head, get=http_ua.guarded_health_get))

def _apr1_hash(password: str, salt: str) -> str:
    import hashlib
    pw  = password.encode('latin-1')
    sl  = salt.encode('ascii')
    mgc = b'$apr1$'
    a   = hashlib.md5(pw + mgc + sl)
    b   = hashlib.md5(pw + sl + pw).digest()
    plen = len(pw)
    ndig, nrem = divmod(plen, 16)
    for n in ndig * [16] + [nrem]:
        a.update(b[:n])
    i = plen
    while i:
        a.update(b'\x00' if (i & 1) else pw[:1])
        i >>= 1
    a = a.digest()
    for i in range(1000):
        c = hashlib.md5()
        c.update(pw if (i & 1) else a)
        if i % 3: c.update(sl)
        if i % 7: c.update(pw)
        c.update(a if (i & 1) else pw)
        a = c.digest()
    t64 = './0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz'
    def to64(v, n):
        r = ''
        for _ in range(n):
            r += t64[v & 0x3f]; v >>= 6
        return r
    enc  = to64((a[0]<<16)|(a[6]<<8)|a[12], 4)
    enc += to64((a[1]<<16)|(a[7]<<8)|a[13], 4)
    enc += to64((a[2]<<16)|(a[8]<<8)|a[14], 4)
    enc += to64((a[3]<<16)|(a[9]<<8)|a[15], 4)
    enc += to64((a[4]<<16)|(a[10]<<8)|a[5], 4)
    enc += to64(a[11], 2)
    return f'$apr1${salt}${enc}'


@app.route('/api/traefik/ping')
@login_required
def api_ping():
    import time as _t
    settings = load_settings()
    u = settings.get('traefik_api_user', '')
    p = settings.get('traefik_api_password', '')
    auth = (u, p) if u and p else None
    try:
        t0   = _t.monotonic()
        resp = http_ua.get(f"{settings['traefik_api_url']}/ping", timeout=3, auth=auth, verify=_traefik_verify(), allow_redirects=False)
        ms   = round((_t.monotonic() - t0) * 1000)
        if resp.status_code == 200:
            return jsonify({'ok': True, 'latency_ms': ms})
    except Exception as e:
        logger.debug(f"Ping failed: {e}")
    return jsonify({'ok': False, 'latency_ms': None}), 503

@app.route('/api/manager/version')
@login_required
def api_manager_version():
    mgr = _updates.release_info(GITHUB_REPO)
    tfk = _updates.release_info(_updates.TRAEFIK_REPO)
    return jsonify({
        "version": APP_VERSION,
        "repo": GITHUB_REPO,
        "static_config_configured": bool(_get_static_config_path()),
        "latest": mgr.get('tag', ''),
        "release_url": mgr.get('url', ''),
        "release_notes": mgr.get('notes', ''),
        "release_error": _i18n.shown(mgr.get('error', '')),
        "traefik_latest": tfk.get('tag', ''),
        "traefik_release_url": tfk.get('url', ''),
        "traefik_running": _updates.running_traefik_version(),
    })

@app.route('/static/manifest.json')
def static_manifest():
    body = render_template('manifest.json')
    return app.response_class(body, mimetype='application/manifest+json')

_storage_probe_cache = {'at': 0.0, 'problems': []}
STORAGE_PROBE_TTL = 30


@app.route('/api/storage/status')
@login_required
def api_storage_status():
    now = time.time()
    if now - _storage_probe_cache['at'] >= STORAGE_PROBE_TTL:
        _storage_probe_cache['problems'] = [
            {'label': label, 'path': path, 'error': err}
            for label, path, err in env.unwritable_storage()
        ]
        _storage_probe_cache['at'] = now
    return jsonify({'problems': _storage_probe_cache['problems']})

@app.route('/api/health')
def api_health():
    return jsonify({"ok": True}), 200


@app.route('/api')
def api_docs():
    from flask import send_from_directory
    return send_from_directory('static', 'api.html')


@app.route('/openapi.yaml')
def openapi_yaml():
    import re as _re
    try:
        with open(os.path.join(app.static_folder, 'openapi.yaml'), 'r') as f:
            spec = f.read()
        spec = _re.sub(r'(?m)^(\s*version:\s*).*$', rf'\g<1>{APP_VERSION}', spec, count=1)
        return spec, 200, {'Content-Type': 'application/yaml'}
    except Exception:
        from flask import send_from_directory
        return send_from_directory('static', 'openapi.yaml')


def _restart_via_docker() -> str:
    try:
        _docker_api.restart(_get_traefik_container())
        logger.info(f"Restarted Traefik container: {_get_traefik_container()!r}")
        return ''
    except Exception as e:
        logger.error(f"Docker restart failed: {e}")
        if _docker_api.refused(e):
            return gettext('Docker restart failed: %(detail)s', detail=gettext(
                'the Docker socket proxy refused the restart, set ALLOW_RESTARTS=1 and POST=1 on it'))
        return gettext('Docker restart failed - check DOCKER_HOST and TRAEFIK_CONTAINER (%(container)s)',
                       container=repr(_get_traefik_container()))

def _restart_via_signal_file() -> bool:
    try:
        sig_path = _get_signal_file_path()
        os.makedirs(os.path.dirname(sig_path), exist_ok=True)
        fd = os.open(sig_path, os.O_WRONLY | os.O_CREAT | os.O_NOFOLLOW | os.O_NONBLOCK, 0o666)
        try:
            if not stat.S_ISREG(os.fstat(fd).st_mode):
                raise OSError('a signal file must be a regular file')
            os.ftruncate(fd, 0)
            os.utime(fd)
        finally:
            os.close(fd)
        logger.info(f"Restart signal written: {sig_path}")
        return True
    except Exception as e:
        logger.error(f"Signal file write failed: {e}")
        return False

def trigger_traefik_restart() -> tuple:
    method = _get_restart_method()
    if method in ('proxy', 'socket'):
        err = _restart_via_docker()
        return not err, err
    if method == 'poison-pill':
        ok = _restart_via_signal_file()
        return ok, ('' if ok else gettext('Signal file write failed - check SIGNAL_FILE_PATH (%(path)s)',
                                          path=repr(_get_signal_file_path())))
    return False, gettext('Unknown RESTART_METHOD: %(method)s', method=repr(method))


_EP_ADDRESS_RE = re.compile(r'^(?:(\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9._-]*):)?(\d{1,5})(?:/(tcp|udp))?$', re.IGNORECASE)


def _normalize_ep_address(addr: str):
    m = _EP_ADDRESS_RE.match(addr)
    if not m or not 1 <= int(m.group(2)) <= 65535:
        return None
    host = m.group(1) or ''
    proto = f'/{m.group(3).lower()}' if m.group(3) else ''
    return f'{host}:{int(m.group(2))}{proto}'


@app.route('/api/static/available')
@login_required
def api_static_available():
    path = _get_static_config_path()
    return jsonify({'available': bool(path and os.path.exists(path))})

@app.route('/api/static/config')
@login_required
def api_static_config_get():
    server = (request.args.get('server') or '').strip()
    if server:
        agent = _agent_by_id(server)
        if not agent:
            return jsonify({'error': gettext('Agent not found')}), 404
        try:
            resp = _agent_request(agent, 'GET', '/api/static')
        except requests.exceptions.RequestException as e:
            return jsonify({'error': gettext('Cannot reach agent: %(error)s', error=e)}), 502
        if resp.status_code != 200:
            try:
                msg = _agent_err.localize(resp.json() or {}).get('error', '')
            except Exception:
                msg = ''
            return jsonify({'error': msg or gettext('Static config not available on this agent')}), resp.status_code
        body = resp.json() or {}
        raw = body.get('content', '')
        try:
            _y = SafeYAML(typ='safe')
            parsed = _y.load(raw) or {}
        except Exception as e:
            return jsonify({'error': gettext('Agent static config is not valid YAML: %(error)s', error=e)}), 500
        return jsonify({'raw': raw, 'parsed': parsed, 'path': body.get('path', '')})
    path = _readable_config_path(_get_static_config_path())
    if not path or not os.path.exists(path):
        refused = _settings.refused_path('static')
        if refused:
            return jsonify({'error': gettext('Static config path refused: %(refused)s', refused=_i18n.shown(refused))}), 404
        return jsonify({'error': gettext('Static config not found or STATIC_CONFIG_PATH not set')}), 404
    try:
        with open(path, 'r') as f:
            raw = f.read()
        _y = SafeYAML(typ='safe')
        parsed = _y.load(raw) or {}
        return jsonify({'raw': raw, 'parsed': parsed, 'path': path})
    except Exception as e:
        logger.exception("Failed to read static config")
        return jsonify({'error': str(e)}), 500

@app.route('/api/static/config', methods=['POST'])
@csrf_protect
@login_required
@_config_edit
def api_static_config_save():
    agent_id = _edit_agent_id()
    if agent_id:
        proxied = f'/api/agents/proxy/{agent_id}/api/static'
        return jsonify({'error': gettext('This saves the static config of the Host only. Save the file of an agent through %(path)s',
                                         path=proxied)}), 400
    path = _get_static_config_path()
    if not path:
        refused = _settings.refused_path('static')
        if refused:
            return jsonify({'error': gettext('Static config path refused: %(refused)s', refused=_i18n.shown(refused))}), 400
        return jsonify({'error': gettext('STATIC_CONFIG_PATH not configured')}), 400
    safe_path = _safe_file_path(path)
    if not safe_path:
        return jsonify({'error': gettext('Static config path is outside allowed directories')}), 403
    data = request.get_json(silent=True) or {}
    content = (data.get('content') or data.get('raw') or '').strip()
    if not content:
        return jsonify({'error': gettext('No content provided')}), 400
    try:
        _y = SafeYAML(typ='safe')
        _new_doc = _y.load(content)
    except Exception as e:
        return jsonify({'error': gettext('Invalid YAML: %(error)s', error=e)}), 400
    _before = {}
    try:
        if os.path.exists(safe_path):
            with open(safe_path) as _fh:
                _before = SafeYAML(typ='safe').load(_fh.read()) or {}
    except Exception:
        _before = {}
    _renames, _gone = _plugin_diff(_static_plugins(_before), _static_plugins(_new_doc))
    _dyn = [load_config(_p) for _p in env.CONFIG_PATHS]
    for _name in _gone:
        _users = _middlewares_using_plugin(_dyn, _name)
        if _users:
            return jsonify({'error': gettext('%(name)s is still used by %(users)s. Delete those middlewares first', name=_name, users=_name_list(_users)),
                            'inUseBy': _users}), 409
    try:
        create_backup(safe_path)
        with open(safe_path, 'w') as f:
            f.write(content)
        for _old, _new in _renames.items():
            _cascade_across_configs(None, lambda c, o=_old, n=_new: _retarget_plugin(c, o, n))
        logger.info(f"Static config saved by {request.remote_addr}: {safe_path}")
        add_notification('success', _i18n.lazy_gettext('Static config saved'))
        threading.Thread(target=lambda: _git_push_if_enabled('static config save'), daemon=True).start()
        _warnings = _static_save_warnings(_new_doc)
        if _warnings:
            return jsonify({'ok': True, 'warnings': _warnings})
        return jsonify({'ok': True})
    except Exception as e:
        logger.exception("Failed to write static config")
        return jsonify({'error': str(e)}), 500

def _restart_limits(text: str):
    from limits import parse_many
    try:
        return parse_many(text) if text else []
    except Exception:
        return []


def _restart_keys(scope: str):
    caller = get_remote_address()
    for text, key in ((env.RESTART_LIMIT, f"{caller}/{scope}"), (env.RESTART_TOTAL_LIMIT, f"all/{scope}")):
        for item in _restart_limits(text):
            yield item, key


def _restart_take(scope: str):
    taken, wait = [], 0
    with _restart_lock:
        for item, key in _restart_keys(scope):
            try:
                ok = limiter.limiter.hit(item, 'traefik-restart', key)
            except Exception as e:
                logger.debug(f"Restart limit check skipped: {e}")
                continue
            try:
                expires = limiter.limiter.storage.get_expiry(item.key_for('traefik-restart', key))
            except Exception:
                expires = None
            taken.append((item, key, expires))
            if not ok:
                reset, _left = limiter.limiter.get_window_stats(item, 'traefik-restart', key)
                wait = max(wait, max(1, int(math.ceil(reset - time.time()))))
        if wait:
            _restart_give_back(taken)
            return None, wait
    return taken, 0


def _restart_note(scope: str):
    with _restart_lock:
        for item, key in _restart_keys(scope):
            try:
                limiter.limiter.hit(item, 'traefik-restart', key)
            except Exception as e:
                logger.debug(f"Restart not counted: {e}")


def _restart_give_back(taken):
    give_back = getattr(limiter.limiter.storage, 'give_back', None)
    if give_back is None:
        return
    for item, key, expires in taken or []:
        if expires is None:
            continue
        try:
            give_back(item.key_for('traefik-restart', key), expires)
        except Exception as e:
            logger.debug(f"Restart limit not released: {e}")


def _restart_release(taken):
    if not taken:
        return
    with _restart_lock:
        _restart_give_back(taken)


_restart_lock = threading.Lock()


def _agent_restarted(resp) -> bool:
    import json as _json
    try:
        body = _json.loads(resp.content or b'{}')
    except (TypeError, ValueError):
        return False
    return isinstance(body, dict) and body.get('restarted') is True


def _restart_refused(wait: int):
    logger.warning(f"Traefik restart refused for {request.remote_addr}: restart limit reached, retry in {wait}s")
    resp = jsonify({'ok': False, 'code': 'restart_rate_limited', 'retry_after': wait,
                    'error': gettext('Traefik was restarted several times in a row. Try again in %(seconds)s s.',
                                     seconds=wait)})
    resp.headers['Retry-After'] = str(wait)
    return resp, 429


@app.route('/api/static/restart', methods=['POST'])
@csrf_protect
@login_required
def api_static_restart():
    taken, wait = _restart_take('host')
    if wait:
        return _restart_refused(wait)
    try:
        ok, err = trigger_traefik_restart()
    except BaseException:
        _restart_release(taken)
        raise
    if ok:
        logger.info(f"Traefik restarted via static config by {request.remote_addr}")
        add_notification('warning', _i18n.lazy_gettext('Traefik restarted'), category='traefik')
        return jsonify({'ok': True})
    _restart_release(taken)
    logger.error(f"Traefik restart failed for {request.remote_addr} (RESTART_METHOD {_get_restart_method()!r})")
    return jsonify({'ok': False, 'error': err}), 500

@app.route('/api/static/status')
@login_required
def api_static_status():
    data = traefik_api_get('/api/overview')
    method = _get_restart_method()
    return jsonify({
        'up':                data is not None,
        'configured':        bool(_get_static_config_path()),
        'path':              _get_static_config_path() or '',
        'restart_method':    method,
        'traefik_container': _get_traefik_container(),
        'proxy_too_open':    _docker_api.proxy_too_open() if method in ('proxy', 'socket') else False,
        'restart_error':     '',
    })

@app.route('/api/traefik/runtime')
@login_required
def api_traefik_runtime():
    method = _get_restart_method()
    container = _get_traefik_container()
    if method in ('proxy', 'socket'):
        return jsonify({'method': method, 'runtime': 'docker', 'container': container,
                        'proxy_too_open': _docker_api.proxy_too_open()})
    if method == 'poison-pill':
        try:
            _docker_api.client().containers.get(container)
            return jsonify({'method': method, 'runtime': 'docker', 'container': container})
        except Exception as e:
            if _docker_api.refused(e):
                return jsonify({'method': method, 'runtime': 'docker', 'container': container})
            return jsonify({'method': method, 'runtime': 'native', 'container': None})
    return jsonify({'method': method, 'runtime': 'unknown', 'container': None})

def _plugin_entry(previous, module_name, version='', local=False):
    entry = previous if isinstance(previous, dict) else {}
    if entry.get('moduleName') != module_name or entry.get('version', '') != version:
        entry.pop('hash', None)
    entry['moduleName'] = module_name
    if local:
        entry.pop('version', None)
    else:
        entry['version'] = version
    return entry


@app.route('/api/static/section', methods=['POST'])
@csrf_protect
@login_required
def api_static_section_update():
    req      = request.get_json(silent=True) or {}
    path     = _get_static_config_path()
    if not req.get('current_raw') and (not path or not os.path.exists(path)):
        return jsonify({'error': gettext('Static config not found')}), 404
    action   = req.get('action', '')
    section  = req.get('section', '')
    name     = str(req.get('name', '')).strip()
    old_name = str(req.get('old_name', name)).strip()
    payload  = req.get('data', {})
    if not action or not section or (action not in ('set', 'remove') and not name):
        return jsonify({'error': gettext('Missing required fields')}), 400
    current_raw = req.get('current_raw', '')
    try:
        _y = YAML()
        _y.preserve_quotes = True
        if current_raw:
            config = _y.load(StringIO(current_raw)) or {}
        else:
            with open(path, 'r') as f:
                config = _y.load(f) or {}
        if section == 'entrypoints':
            eps = config.setdefault('entryPoints', {})
            if action == 'remove':
                eps.pop(name, None)
            else:
                if action == 'edit' and old_name != name:
                    if name in eps:
                        return jsonify({'error': gettext('An entry point named %(name)s already exists', name=name)}), 409
                    eps[name] = eps.pop(old_name, None)
                ep = eps.get(name)
                if not isinstance(ep, dict):
                    ep = {}
                addr = str(payload.get('address', '')).strip()
                if addr:
                    norm = _normalize_ep_address(addr)
                    if norm is None:
                        return jsonify({'error': gettext('Entrypoint address must be a port such as :443, optionally with a host and /tcp or /udp, got %(value)s', value=repr(addr))}), 400
                    ep['address'] = DoubleQuotedScalarString(norm)
                elif 'address' not in ep:
                    ep['address'] = ''
                http_blk = ep.get('http') if isinstance(ep.get('http'), dict) else {}
                redirect_to = str(payload.get('redirect_to', '')).strip()
                if redirect_to:
                    http_blk['redirections'] = {'entryPoint': {'to': redirect_to, 'scheme': 'https', 'permanent': True}}
                else:
                    http_blk.pop('redirections', None)
                uhs = str(payload.get('underscore_headers', '')).strip().lower()
                hdr_key = str(payload.get('headers_strategy_key', '')).strip()
                if hdr_key not in ('aliasHeadersStrategy', 'underscoreHeadersStrategy'):
                    if 'aliasHeadersStrategy' in http_blk:
                        hdr_key = 'aliasHeadersStrategy'
                        uhs = uhs or str(http_blk['aliasHeadersStrategy']).strip().lower()
                    else:
                        hdr_key = 'underscoreHeadersStrategy'
                http_blk.pop('aliasHeadersStrategy', None)
                http_blk.pop('underscoreHeadersStrategy', None)
                if uhs in ('keep', 'delete', 'reject'):
                    http_blk[hdr_key] = uhs
                mws = [m for m in re.split(r'[\s,]+', str(payload.get('middlewares', ''))) if m]
                if mws:
                    http_blk['middlewares'] = mws
                else:
                    http_blk.pop('middlewares', None)
                if payload.get('tls_enabled'):
                    tls_blk = http_blk.get('tls') if isinstance(http_blk.get('tls'), dict) else {}
                    cr = str(payload.get('tls_cert_resolver', '')).strip()
                    if cr:
                        tls_blk['certResolver'] = cr
                    else:
                        tls_blk.pop('certResolver', None)
                    topt = str(payload.get('tls_options', '')).strip()
                    if topt:
                        tls_blk['options'] = topt
                    else:
                        tls_blk.pop('options', None)
                    http_blk['tls'] = tls_blk
                else:
                    http_blk.pop('tls', None)
                if http_blk:
                    ep['http'] = http_blk
                else:
                    ep.pop('http', None)
                if payload.get('http3'):
                    h3_blk = ep.get('http3') if isinstance(ep.get('http3'), dict) else {}
                    if 'http3_advertised_port' in payload:
                        h3_port = str(payload.get('http3_advertised_port') or '').strip()
                        if h3_port:
                            if not (h3_port.isascii() and h3_port.isdigit() and 1 <= int(h3_port) <= 65535):
                                return jsonify({'error': gettext('HTTP/3 advertised port must be a whole number from 1 to 65535, got %(value)s', value=repr(h3_port))}), 400
                            h3_blk['advertisedPort'] = int(h3_port)
                        else:
                            h3_blk.pop('advertisedPort', None)
                    ep['http3'] = h3_blk
                else:
                    ep.pop('http3', None)
                if payload.get('as_default'):
                    ep['asDefault'] = True
                else:
                    ep.pop('asDefault', None)
                tr  = ep.get('transport') if isinstance(ep.get('transport'), dict) else {}
                rts = tr.get('respondingTimeouts') if isinstance(tr.get('respondingTimeouts'), dict) else {}
                for yaml_key, pay_key in (('readTimeout', 'read_timeout'), ('writeTimeout', 'write_timeout'), ('idleTimeout', 'idle_timeout')):
                    v = str(payload.get(pay_key, '')).strip()
                    if v:
                        if not _is_valid_duration(v):
                            return jsonify({'error': gettext('Invalid duration for %(yaml_key)s: %(value)s - use forms like 30, 30s, 1m30s', yaml_key=yaml_key, value=repr(v))}), 400
                        rts[yaml_key] = int(v) if v.isdigit() else v
                    else:
                        rts.pop(yaml_key, None)
                if rts:
                    tr['respondingTimeouts'] = rts
                else:
                    tr.pop('respondingTimeouts', None)
                if tr:
                    ep['transport'] = tr
                else:
                    ep.pop('transport', None)
                fwd_ips = _parse_cidr_input(payload.get('trusted_ips'))
                pp_ips  = _parse_cidr_input(payload.get('proxy_trusted_ips'))
                bad = [c for c in fwd_ips + pp_ips if not _is_valid_cidr(c)]
                if bad:
                    return jsonify({'error': gettext('Invalid IP/CIDR: %(bad)s', bad=', '.join(bad))}), 400
                fh = ep.get('forwardedHeaders') if isinstance(ep.get('forwardedHeaders'), dict) else {}
                if fwd_ips:
                    fh['trustedIPs'] = fwd_ips
                else:
                    fh.pop('trustedIPs', None)
                if payload.get('forwarded_insecure'):
                    fh['insecure'] = True
                else:
                    fh.pop('insecure', None)
                if fh:
                    ep['forwardedHeaders'] = fh
                else:
                    ep.pop('forwardedHeaders', None)
                pp = ep.get('proxyProtocol') if isinstance(ep.get('proxyProtocol'), dict) else {}
                if pp_ips:
                    pp['trustedIPs'] = pp_ips
                else:
                    pp.pop('trustedIPs', None)
                if payload.get('proxy_insecure'):
                    pp['insecure'] = True
                else:
                    pp.pop('insecure', None)
                if pp:
                    ep['proxyProtocol'] = pp
                else:
                    ep.pop('proxyProtocol', None)
                eps[name] = ep
                clashes = _http3_udp_clashes(eps, name)
                if clashes:
                    return jsonify({'error': _http3_udp_clash_text(clashes[0])}), 400
        elif section == 'resolvers':
            resolvers = config.setdefault('certificatesResolvers', {})
            if action == 'remove':
                resolvers.pop(name, None)
            else:
                if action == 'edit' and old_name != name:
                    if name in resolvers:
                        return jsonify({'error': gettext('A certificate resolver named %(name)s already exists', name=name)}), 409
                    existing_res = resolvers.pop(old_name, None)
                else:
                    existing_res = resolvers.get(name)
                if not isinstance(existing_res, dict):
                    existing_res = {}
                acme = existing_res.get('acme') if isinstance(existing_res.get('acme'), dict) else {}
                acme['email']   = payload.get('email', '')
                acme['storage'] = payload.get('storage', '/acme.json')
                ct = payload.get('challenge_type', 'dnsChallenge')
                if ct == 'dnsChallenge':
                    dns = acme.get('dnsChallenge') if isinstance(acme.get('dnsChallenge'), dict) else {}
                    dns['provider'] = payload.get('provider', '')
                    dns_res = [r for r in re.split(r'[\s,]+', str(payload.get('dns_resolvers', ''))) if r]
                    if dns_res:
                        dns['resolvers'] = dns_res
                    else:
                        dns.pop('resolvers', None)
                    prop  = dns.get('propagation') if isinstance(dns.get('propagation'), dict) else {}
                    delay = str(payload.get('dns_delay', '')).strip()
                    if delay:
                        if not _is_valid_duration(delay):
                            return jsonify({'error': gettext('Invalid propagation delay: %(delay)s - use forms like 30, 30s, 2m', delay=repr(delay))}), 400
                        prop['delayBeforeChecks'] = int(delay) if delay.isdigit() else delay
                    else:
                        prop.pop('delayBeforeChecks', None)
                    if payload.get('dns_disable_checks'):
                        prop['disableChecks'] = True
                    else:
                        prop.pop('disableChecks', None)
                    if prop:
                        dns['propagation'] = prop
                    else:
                        dns.pop('propagation', None)
                    acme['dnsChallenge'] = dns
                    acme.pop('httpChallenge', None)
                    acme.pop('tlsChallenge', None)
                elif ct == 'httpChallenge':
                    http_ch = acme.get('httpChallenge') if isinstance(acme.get('httpChallenge'), dict) else {}
                    http_ch['entryPoint'] = payload.get('http_entrypoint', 'web')
                    acme['httpChallenge'] = http_ch
                    acme.pop('dnsChallenge', None)
                    acme.pop('tlsChallenge', None)
                else:
                    acme.setdefault('tlsChallenge', {})
                    acme.pop('dnsChallenge', None)
                    acme.pop('httpChallenge', None)
                ca = str(payload.get('ca_server', '')).strip()
                if ca:
                    acme['caServer'] = ca
                else:
                    acme.pop('caServer', None)
                kt = str(payload.get('key_type', '')).strip()
                if kt:
                    acme['keyType'] = kt
                else:
                    acme.pop('keyType', None)
                eab_kid  = str(payload.get('eab_kid', '')).strip()
                eab_hmac = str(payload.get('eab_hmac', '')).strip()
                if eab_kid and eab_hmac:
                    acme['eab'] = {'kid': eab_kid, 'hmacEncoded': eab_hmac}
                elif eab_kid or eab_hmac:
                    return jsonify({'error': gettext('EAB needs both the key ID and the HMAC')}), 400
                else:
                    acme.pop('eab', None)
                if 'reuse_private_key' in payload:
                    if payload.get('reuse_private_key'):
                        acme.pop('reusePrivateKey', None)
                    else:
                        acme['reusePrivateKey'] = False
                existing_res['acme'] = acme
                resolvers[name] = existing_res
        elif section == 'plugins':
            exp = config.setdefault('experimental', {})
            plugins = exp.get('plugins') if isinstance(exp.get('plugins'), dict) else {}
            local   = exp.get('localPlugins') if isinstance(exp.get('localPlugins'), dict) else {}
            if action == 'remove':
                plugins.pop(name, None)
                local.pop(name, None)
            else:
                previous = None
                if action == 'edit':
                    previous = plugins.get(old_name)
                    if not isinstance(previous, dict):
                        previous = local.get(old_name)
                    if old_name != name:
                        if name in plugins or name in local:
                            return jsonify({'error': gettext('A plugin named %(name)s already exists', name=name)}), 409
                        plugins.pop(old_name, None)
                        local.pop(old_name, None)
                is_local = bool(payload.get('local'))
                (plugins if is_local else local).pop(name, None)
                (local if is_local else plugins)[name] = _plugin_entry(
                    previous, payload.get('moduleName', ''), '' if is_local else payload.get('version', ''), is_local)
            if plugins:
                exp['plugins'] = plugins
            else:
                exp.pop('plugins', None)
            if local:
                exp['localPlugins'] = local
            else:
                exp.pop('localPlugins', None)
            if not exp:
                config.pop('experimental', None)
        elif section == 'api' and action == 'set':
            if payload.get('enabled', True):
                api_cfg = config.get('api')
                if not isinstance(api_cfg, dict):
                    api_cfg = {}
                if not payload.get('dashboard', True):
                    api_cfg['dashboard'] = False
                elif 'dashboard' in api_cfg:
                    api_cfg['dashboard'] = True
                if payload.get('insecure'):
                    api_cfg['insecure'] = True
                elif 'insecure' in api_cfg:
                    api_cfg['insecure'] = False
                if payload.get('debug'):
                    api_cfg['debug'] = True
                else:
                    api_cfg.pop('debug', None)
                config['api'] = api_cfg
            else:
                config.pop('api', None)
        elif section == 'log' and action == 'set':
            log_blk = config.get('log') if isinstance(config.get('log'), dict) else {}
            level = str(payload.get('level', 'ERROR')).upper()
            if level and level != 'ERROR':
                log_blk['level'] = level
            else:
                log_blk.pop('level', None)
            if str(payload.get('log_format', '')).strip() == 'json':
                log_blk['format'] = 'json'
            else:
                log_blk.pop('format', None)
            log_file = str(payload.get('log_file', '')).strip()
            if log_file:
                log_blk['filePath'] = log_file
            else:
                log_blk.pop('filePath', None)
            for yaml_key, pay_key in (('maxSize', 'log_max_size'), ('maxBackups', 'log_max_backups'), ('maxAge', 'log_max_age')):
                v = str(payload.get(pay_key, '')).strip()
                if v and log_file:
                    if not v.isdigit():
                        return jsonify({'error': gettext('Rotation %(yaml_key)s must be a whole number, got %(value)s', yaml_key=yaml_key, value=repr(v))}), 400
                    log_blk[yaml_key] = int(v)
                else:
                    log_blk.pop(yaml_key, None)
            if payload.get('log_compress') and log_file:
                log_blk['compress'] = True
            else:
                log_blk.pop('compress', None)
            if log_blk:
                config['log'] = log_blk
            else:
                config.pop('log', None)
            if payload.get('accessLog'):
                al = config.get('accessLog') if isinstance(config.get('accessLog'), dict) else {}
                al_path = str(payload.get('accessLogPath', '')).strip()
                if al_path:
                    al['filePath'] = al_path
                else:
                    al.pop('filePath', None)
                if str(payload.get('al_format', '')).strip() == 'json':
                    al['format'] = 'json'
                else:
                    al.pop('format', None)
                buf = str(payload.get('al_buffering', '')).strip()
                if buf:
                    if not buf.isdigit():
                        return jsonify({'error': gettext('Buffering must be a whole number of lines, got %(buffer)s', buffer=repr(buf))}), 400
                    al['bufferingSize'] = int(buf)
                else:
                    al.pop('bufferingSize', None)
                filters = al.get('filters') if isinstance(al.get('filters'), dict) else {}
                codes = [c for c in re.split(r'[\s,]+', str(payload.get('al_status_codes', ''))) if c]
                if codes:
                    bad_codes = [c for c in codes if not re.match(r'^\d{3}(-\d{3})?$', c)]
                    if bad_codes:
                        return jsonify({'error': gettext('Invalid status code filter: %(bad_codes)s', bad_codes=', '.join(bad_codes))}), 400
                    filters['statusCodes'] = codes
                else:
                    filters.pop('statusCodes', None)
                if payload.get('al_retry'):
                    filters['retryAttempts'] = True
                else:
                    filters.pop('retryAttempts', None)
                min_dur = str(payload.get('al_min_duration', '')).strip()
                if min_dur:
                    if not _is_valid_duration(min_dur):
                        return jsonify({'error': gettext('Invalid min duration: %(min_dur)s - use forms like 200ms, 1s', min_dur=repr(min_dur))}), 400
                    filters['minDuration'] = int(min_dur) if min_dur.isdigit() else min_dur
                else:
                    filters.pop('minDuration', None)
                if filters:
                    al['filters'] = filters
                else:
                    al.pop('filters', None)
                hdr_mode = str(payload.get('al_headers_mode', '')).strip()
                fields = al.get('fields') if isinstance(al.get('fields'), dict) else {}
                hdrs = fields.get('headers') if isinstance(fields.get('headers'), dict) else {}
                if hdr_mode in ('keep', 'redact'):
                    hdrs['defaultMode'] = hdr_mode
                else:
                    hdrs.pop('defaultMode', None)
                if hdrs:
                    fields['headers'] = hdrs
                else:
                    fields.pop('headers', None)
                if fields:
                    al['fields'] = fields
                else:
                    al.pop('fields', None)
                config['accessLog'] = al
            else:
                config.pop('accessLog', None)
        elif section == 'providers' and action == 'set':
            providers = config.setdefault('providers', {})
            if payload.get('docker'):
                _existing = providers.get('docker')
                docker_cfg = _existing if isinstance(_existing, dict) else {}
                endpoint = str(payload.get('dockerEndpoint', '')).strip()
                if endpoint and endpoint != 'unix:///var/run/docker.sock':
                    docker_cfg['endpoint'] = endpoint
                else:
                    docker_cfg.pop('endpoint', None)
                if not payload.get('dockerExposedByDefault', True):
                    docker_cfg['exposedByDefault'] = False
                else:
                    docker_cfg.pop('exposedByDefault', None)
                if not payload.get('dockerWatch', True):
                    docker_cfg['watch'] = False
                else:
                    docker_cfg.pop('watch', None)
                providers['docker'] = docker_cfg
            else:
                providers.pop('docker', None)
            if payload.get('file'):
                _existing = providers.get('file')
                file_cfg = _existing if isinstance(_existing, dict) else {}
                directory = str(payload.get('fileDirectory', '')).strip()
                if directory:
                    file_cfg['directory'] = directory
                else:
                    file_cfg.pop('directory', None)
                if not payload.get('fileWatch', True):
                    file_cfg['watch'] = False
                else:
                    file_cfg.pop('watch', None)
                providers['file'] = file_cfg
            else:
                providers.pop('file', None)
            throttle = str(payload.get('providers_throttle', '')).strip()
            if throttle:
                if not _is_valid_duration(throttle):
                    return jsonify({'error': gettext('Invalid providers throttle: %(throttle)s - use forms like 2s, 500ms', throttle=repr(throttle))}), 400
                providers['providersThrottleDuration'] = int(throttle) if throttle.isdigit() else throttle
            else:
                providers.pop('providersThrottleDuration', None)
            if not providers:
                config.pop('providers', None)
        elif section == 'providers' and action in ('add', 'edit', 'remove'):
            providers = config.setdefault('providers', {})
            if action == 'remove':
                providers.pop(name, None)
            else:
                if action == 'edit' and old_name and old_name != name:
                    if name in providers:
                        return jsonify({'error': gettext('A provider named %(name)s already exists', name=name)}), 409
                    providers.pop(old_name, None)
                prov_cfg = {}
                yaml_config = str(payload.get('yaml_config', '')).strip()
                if yaml_config:
                    try:
                        parsed = SafeYAML(typ='safe').load(yaml_config)
                    except Exception as e:
                        return jsonify({'error': gettext('Invalid YAML: %(error)s', error=e)}), 400
                    if parsed is not None and not isinstance(parsed, dict):
                        return jsonify({'error': gettext('Provider settings must be a YAML mapping')}), 400
                    prov_cfg = parsed or {}
                providers[name] = prov_cfg
            if not providers:
                config.pop('providers', None)
        elif section == 'observability' and action == 'set':
            if payload.get('ping'):
                if not isinstance(config.get('ping'), dict):
                    config['ping'] = {}
            else:
                config.pop('ping', None)
            metrics = config.get('metrics') if isinstance(config.get('metrics'), dict) else {}
            if payload.get('prometheus'):
                prom = metrics.get('prometheus') if isinstance(metrics.get('prometheus'), dict) else {}
                if payload.get('prom_ep_labels', True):
                    prom.pop('addEntryPointsLabels', None)
                else:
                    prom['addEntryPointsLabels'] = False
                if payload.get('prom_router_labels'):
                    prom['addRoutersLabels'] = True
                else:
                    prom.pop('addRoutersLabels', None)
                if payload.get('prom_svc_labels', True):
                    prom.pop('addServicesLabels', None)
                else:
                    prom['addServicesLabels'] = False
                metrics['prometheus'] = prom
            else:
                metrics.pop('prometheus', None)
            if metrics:
                config['metrics'] = metrics
            else:
                config.pop('metrics', None)
            if payload.get('tracing'):
                tr_blk = config.get('tracing') if isinstance(config.get('tracing'), dict) else {}
                svc = str(payload.get('trace_service', '')).strip()
                if svc:
                    tr_blk['serviceName'] = svc
                else:
                    tr_blk.pop('serviceName', None)
                sr = str(payload.get('trace_sample', '')).strip()
                if sr:
                    try:
                        srf = float(sr)
                        if not 0 <= srf <= 1:
                            raise ValueError
                    except ValueError:
                        return jsonify({'error': gettext('Sample rate must be a number between 0 and 1, got %(route)s', route=repr(sr))}), 400
                    tr_blk['sampleRate'] = srf
                else:
                    tr_blk.pop('sampleRate', None)
                ep_url = str(payload.get('trace_endpoint', '')).strip()
                otlp = tr_blk.get('otlp') if isinstance(tr_blk.get('otlp'), dict) else {}
                if ep_url:
                    oh = otlp.get('http') if isinstance(otlp.get('http'), dict) else {}
                    oh['endpoint'] = ep_url
                    otlp['http'] = oh
                else:
                    oh = otlp.get('http') if isinstance(otlp.get('http'), dict) else None
                    if oh is not None:
                        oh.pop('endpoint', None)
                        if not oh:
                            otlp.pop('http', None)
                if otlp:
                    tr_blk['otlp'] = otlp
                else:
                    tr_blk.pop('otlp', None)
                config['tracing'] = tr_blk
            else:
                config.pop('tracing', None)
        elif section == 'system' and action == 'set':
            g_blk = config.get('global') if isinstance(config.get('global'), dict) else {}
            if payload.get('check_new_version', True):
                g_blk.pop('checkNewVersion', None)
            else:
                g_blk['checkNewVersion'] = False
            if payload.get('send_usage'):
                g_blk['sendAnonymousUsage'] = True
            else:
                g_blk.pop('sendAnonymousUsage', None)
            if 'global_alias_headers' in payload:
                global_alias = str(payload.get('global_alias_headers') or '').strip().lower()
                if global_alias not in ('', 'keep', 'delete', 'reject'):
                    return jsonify({'error': gettext('Alias Headers must be keep, delete or reject, got %(value)s', value=global_alias)}), 400
                if global_alias:
                    g_blk['aliasHeadersStrategy'] = global_alias
                else:
                    g_blk.pop('aliasHeadersStrategy', None)
            if g_blk:
                config['global'] = g_blk
            else:
                config.pop('global', None)
            if 'plugin_runtime' in payload:
                runtime = str(payload.get('plugin_runtime') or '').strip().lower()
                if runtime not in ('', 'v1', 'v2'):
                    return jsonify({'error': gettext('Plugin engine must be v1 or v2, got %(value)s', value=runtime)}), 400
                exp_blk = config.get('experimental') if isinstance(config.get('experimental'), dict) else {}
                if runtime == 'v2':
                    exp_blk['defaultRuntimeVersion'] = 'v2'
                else:
                    exp_blk.pop('defaultRuntimeVersion', None)
                if exp_blk:
                    config['experimental'] = exp_blk
                else:
                    config.pop('experimental', None)
            try:
                st_tls = _tp_tls.parse(payload, _STATIC_TP_TLS_KEYS['st'])
                tcp_st_tls = _tp_tls.parse(payload, _STATIC_TP_TLS_KEYS['tcp_st'])
            except _tp_tls.Invalid as tls_err:
                return jsonify({'error': _tp_tls_message(tls_err)}), 400
            core_blk = config.get('core') if isinstance(config.get('core'), dict) else {}
            if str(payload.get('rule_syntax', '')).strip() == 'v2':
                core_blk['defaultRuleSyntax'] = 'v2'
            else:
                core_blk.pop('defaultRuleSyntax', None)
            if 'strict_http_st' in payload:
                if payload.get('strict_http_st') is True:
                    core_blk['strictHTTPServersTransport'] = True
                else:
                    core_blk.pop('strictHTTPServersTransport', None)
            if core_blk:
                config['core'] = core_blk
            else:
                config.pop('core', None)
            st = config.get('serversTransport') if isinstance(config.get('serversTransport'), dict) else {}
            if payload.get('st_insecure'):
                st['insecureSkipVerify'] = True
            else:
                st.pop('insecureSkipVerify', None)
            cas = [c for c in re.split(r'[\s,]+', str(payload.get('st_root_cas', ''))) if c]
            if cas:
                st['rootCAs'] = cas
            else:
                st.pop('rootCAs', None)
            max_idle = str(payload.get('st_max_idle', '')).strip()
            if max_idle:
                if not max_idle.isdigit():
                    return jsonify({'error': gettext('Max idle conns must be a whole number, got %(max_idle)s', max_idle=repr(max_idle))}), 400
                st['maxIdleConnsPerHost'] = int(max_idle)
            else:
                st.pop('maxIdleConnsPerHost', None)
            fwd_t = st.get('forwardingTimeouts') if isinstance(st.get('forwardingTimeouts'), dict) else {}
            for yaml_key, pay_key in (('dialTimeout', 'st_dial'), ('responseHeaderTimeout', 'st_resp_header'), ('idleConnTimeout', 'st_idle_conn')):
                v = str(payload.get(pay_key, '')).strip()
                if v:
                    if not _is_valid_duration(v):
                        return jsonify({'error': gettext('Invalid duration for %(yaml_key)s: %(value)s', yaml_key=yaml_key, value=repr(v))}), 400
                    fwd_t[yaml_key] = int(v) if v.isdigit() else v
                else:
                    fwd_t.pop(yaml_key, None)
            if fwd_t:
                st['forwardingTimeouts'] = fwd_t
            else:
                st.pop('forwardingTimeouts', None)
            try:
                _tp_tls.check_against(st, st_tls)
            except _tp_tls.Invalid as tls_err:
                return jsonify({'error': _tp_tls_message(tls_err)}), 400
            _tp_tls.apply(st, st_tls)
            if st:
                config['serversTransport'] = st
            else:
                config.pop('serversTransport', None)
            if tcp_st_tls:
                tcp_st = config.get('tcpServersTransport') if isinstance(config.get('tcpServersTransport'), dict) else {}
                tcp_tls = tcp_st.get('tls') if isinstance(tcp_st.get('tls'), dict) else {}
                try:
                    _tp_tls.check_against(tcp_tls, tcp_st_tls)
                except _tp_tls.Invalid as tls_err:
                    return jsonify({'error': _tp_tls_message(tls_err)}), 400
                tcp_before = dict(tcp_tls)
                _tp_tls.apply(tcp_tls, tcp_st_tls)
                if tcp_tls != tcp_before:
                    if tcp_tls:
                        tcp_st['tls'] = tcp_tls
                    else:
                        tcp_st.pop('tls', None)
                    if tcp_st:
                        config['tcpServersTransport'] = tcp_st
                    else:
                        config.pop('tcpServersTransport', None)
        else:
            return jsonify({'error': gettext('Unknown section: %(section)s', section=repr(section))}), 400
        stream = StringIO()
        _y.dump(config, stream)
        new_raw = stream.getvalue()
        _y2 = SafeYAML(typ='safe')
        parsed = _y2.load(new_raw) or {}
        return jsonify({'ok': True, 'raw': new_raw, 'parsed': parsed})
    except Exception as e:
        logger.exception("Static section update failed")
        return jsonify({'error': str(e)}), 500


_CLOUDFLARE_IPS_CAPTURED = '2026-07-23'
_CLOUDFLARE_IPS_V4 = [
    '173.245.48.0/20', '103.21.244.0/22', '103.22.200.0/22', '103.31.4.0/22',
    '141.101.64.0/18', '108.162.192.0/18', '190.93.240.0/20', '188.114.96.0/20',
    '197.234.240.0/22', '198.41.128.0/17', '162.158.0.0/15', '104.16.0.0/13',
    '104.24.0.0/14', '172.64.0.0/13', '131.0.72.0/22',
]
_CLOUDFLARE_IPS_V6 = [
    '2400:cb00::/32', '2606:4700::/32', '2803:f800::/32', '2405:b500::/32',
    '2405:8100::/32', '2a06:98c0::/29', '2c0f:f248::/32',
]
_PRIVATE_IP_RANGES = ['10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16', 'fc00::/7']


_DURATION_RE = re.compile(r'^(\d+(\.\d+)?(ns|us|µs|ms|s|m|h))+$')


def _is_valid_duration(v: str) -> bool:
    v = str(v).strip()
    return bool(v) and (v.isdigit() or bool(_DURATION_RE.match(v)))


def _is_valid_cidr(cidr: str) -> bool:
    try:
        ipaddress.ip_network(str(cidr).strip(), strict=False)
        return True
    except ValueError:
        return False


_WILDCARD_HOSTS = ('', '0.0.0.0', '::')


def _ep_listen(ep) -> tuple | None:
    if not isinstance(ep, dict):
        return None
    m = _EP_ADDRESS_RE.match(str(ep.get('address') or '').strip())
    if not m:
        return None
    host = (m.group(1) or '').strip('[]').lower()
    try:
        host = ipaddress.ip_address(host).compressed
    except ValueError:
        pass
    return host, int(m.group(2)), (m.group(3) or 'tcp').lower()


def _http3_udp_clashes(entry_points, name: str | None = None) -> list:
    if not isinstance(entry_points, dict):
        return []
    h3, udp = [], []
    for ep_name, ep in entry_points.items():
        listen = _ep_listen(ep)
        if not listen:
            continue
        if listen[2] == 'udp':
            udp.append((str(ep_name), listen))
        elif isinstance(ep.get('http3'), dict):
            h3.append((str(ep_name), listen))
    return [(h_name, u_name, h_listen[1])
            for h_name, h_listen in h3 for u_name, u_listen in udp
            if h_listen[1] == u_listen[1]
            and (h_listen[0] in _WILDCARD_HOSTS or u_listen[0] in _WILDCARD_HOSTS or h_listen[0] == u_listen[0])
            and (name is None or name in (h_name, u_name))]


def _http3_udp_clash_text(clash) -> str:
    h3_name, udp_name, port = clash
    return gettext('%(h3)s serves HTTP/3 on UDP port %(port)s, which the UDP entrypoint %(udp)s also listens on, '
                   'so Traefik would not start. Change one of the ports or turn off HTTP/3 on %(h3)s.',
                   h3=h3_name, udp=udp_name, port=port)


def _static_save_warnings(doc) -> list:
    if not isinstance(doc, dict):
        return []
    eps = doc.get('entryPoints', doc.get('entrypoints'))
    return [_http3_udp_clash_text(c) for c in _http3_udp_clashes(eps)]


def _with_static_warnings(reply: bytes, sent) -> bytes:
    import json as _json
    content = sent.get('content') if isinstance(sent, dict) else None
    if not isinstance(content, str):
        return reply
    try:
        warnings = _static_save_warnings(SafeYAML(typ='safe').load(content))
        body = _json.loads(reply)
    except Exception:
        return reply
    if not warnings or not isinstance(body, dict) or body.get('ok') is not True:
        return reply
    return _json.dumps({**body, 'warnings': warnings}).encode()


def _parse_cidr_input(raw) -> list:
    if isinstance(raw, list):
        parts = [str(x) for x in raw]
    else:
        parts = re.split(r'[\s,]+', str(raw or ''))
    return [p.strip() for p in parts if p.strip()]


@app.route('/api/static/trusted-ips/preview', methods=['POST'])
@csrf_protect
@login_required
def api_static_trusted_ips_preview():
    req = request.get_json(silent=True) or {}
    current_raw = req.get('current_raw', '')
    entrypoint  = str(req.get('entrypoint', '')).strip()
    try:
        _y = YAML()
        _y.preserve_quotes = True
        if current_raw:
            config = _y.load(StringIO(current_raw)) or {}
        else:
            path = _get_static_config_path()
            if not path or not os.path.exists(path):
                return jsonify({'error': gettext('Static config not found')}), 404
            with open(path, 'r') as f:
                config = _y.load(f) or {}
        if not isinstance(config, dict):
            return jsonify({'error': gettext('Static config is not a mapping')}), 400
        ep_key = 'entryPoints' if 'entryPoints' in config else ('entrypoints' if 'entrypoints' in config else 'entryPoints')
        eps = config.get(ep_key)
        summary = []
        if isinstance(eps, dict):
            for nm, cfg in eps.items():
                cur = []
                addr = ''
                if isinstance(cfg, dict):
                    addr = str(cfg.get('address', ''))
                    fh = cfg.get('forwardedHeaders')
                    if isinstance(fh, dict) and isinstance(fh.get('trustedIPs'), list):
                        cur = [str(x) for x in fh['trustedIPs']]
                summary.append({'name': str(nm), 'address': addr, 'trusted_ips': cur})
        resp = {
            'ok': True,
            'entrypoints': summary,
            'cloudflare_captured': _CLOUDFLARE_IPS_CAPTURED,
            'cloudflare_ranges': _CLOUDFLARE_IPS_V4 + _CLOUDFLARE_IPS_V6,
            'private_ranges': _PRIVATE_IP_RANGES,
        }
        if not entrypoint:
            return jsonify(resp)
        if not isinstance(eps, dict) or entrypoint not in eps:
            return jsonify({'error': gettext('Entrypoint "%(entrypoint)s" not found in static config', entrypoint=entrypoint)}), 400
        custom  = _parse_cidr_input(req.get('custom_cidrs', []))
        invalid = [c for c in custom if not _is_valid_cidr(c)]
        additions = []
        if req.get('cloudflare'):
            additions += _CLOUDFLARE_IPS_V4 + _CLOUDFLARE_IPS_V6
        if req.get('private'):
            additions += _PRIVATE_IP_RANGES
        additions += [c for c in custom if _is_valid_cidr(c)]
        ep = eps.get(entrypoint)
        if not isinstance(ep, dict):
            ep = {}
        fh = ep.get('forwardedHeaders') if isinstance(ep.get('forwardedHeaders'), dict) else {}
        cur_seq = fh.get('trustedIPs')
        existing = [str(x) for x in cur_seq] if isinstance(cur_seq, list) else []
        final, added = _merge_trusted_ips(existing, additions)
        if isinstance(cur_seq, list):
            for c in added:
                cur_seq.append(DoubleQuotedScalarString(c))
        else:
            fh['trustedIPs'] = [DoubleQuotedScalarString(c) for c in final]
        ep['forwardedHeaders'] = fh
        eps[entrypoint] = ep
        stream = StringIO()
        _y.dump(config, stream)
        new_raw = stream.getvalue()
        parsed = SafeYAML(typ='safe').load(new_raw) or {}
        resp.update({
            'entrypoint': entrypoint,
            'existing': existing,
            'added': added,
            'final': final,
            'invalid': invalid,
            'raw': new_raw,
            'parsed': parsed,
        })
        return jsonify(resp)
    except Exception as e:
        logger.exception("Trusted IPs preview failed")
        return jsonify({'error': str(e)}), 500


@app.route('/api/tools/digestauth', methods=['POST'])
@csrf_protect
@login_required
def api_digestauth():
    import hashlib
    data     = request.get_json(silent=True) or {}
    username = data.get('username', '').strip()
    realm    = data.get('realm', '').strip()
    password = data.get('password', '')
    if not username or not realm or not password:
        return jsonify({'ok': False, 'error': gettext('username, realm and password required')}), 400
    h = hashlib.md5(f'{username}:{realm}:{password}'.encode()).hexdigest()
    return jsonify({'ok': True, 'hash': f'{username}:{realm}:{h}'})

@app.route('/api/tools/htpasswd', methods=['POST'])
@csrf_protect
@login_required
def api_htpasswd():
    import random, string
    data     = request.get_json(silent=True) or {}
    username = data.get('username', '').strip()
    password = data.get('password', '')
    if not username or not password:
        return jsonify({'ok': False, 'error': gettext('username and password required')}), 400
    salt = ''.join(random.choices(string.ascii_letters + string.digits + './', k=8))
    h    = _apr1_hash(password, salt)
    return jsonify({'ok': True, 'hash': f'{username}:{h}'})

@app.route('/api/geoip/status')
@login_required
def api_geoip_status():
    return jsonify(_geoip_status())

@app.route('/api/geoip/lookup', methods=['POST'])
@csrf_protect
@login_required
def api_geoip_lookup():
    if not _geoip_enabled():
        return jsonify({'enabled': False, 'available': False, 'results': {}})
    data = request.get_json(silent=True) or {}
    ips  = data.get('ips') or []
    if not isinstance(ips, list):
        ips = []
    reader = _geoip_reader()
    available = reader is not None
    aggregate = bool(data.get('aggregate'))
    results = {}
    counts = {}
    codes = {}
    if available:
        seen = set()
        for raw in ips:
            ip = str(raw).strip()
            if not ip or ip in seen:
                continue
            seen.add(ip)
            geo = _geoip_lookup(ip, reader)
            if not geo:
                continue
            if aggregate:
                cc = geo.get('country_code')
                if cc:
                    entry = counts.setdefault(cc, {'count': 0, 'country': geo.get('country')})
                    entry['count'] += 1
                    codes[ip] = cc
            else:
                results[ip] = geo
    payload = {'enabled': True, 'available': available}
    if aggregate:
        payload['counts'] = counts
        payload['codes'] = codes
    else:
        payload['results'] = results
    return jsonify(payload)

@app.route('/api/geoip/update', methods=['POST'])
@csrf_protect
@login_required
@limiter.limit("6 per hour")
def api_geoip_update():
    ok, info = _geoip_download()
    if ok:
        add_notification('success', _i18n.lazy_gettext('GeoIP database updated (DB-IP %(db_month)s)', db_month=info),
                         category='update')
        return jsonify({'success': True, 'db_month': info, 'status': _geoip_status()})
    return jsonify({'success': False, 'error': gettext('Download failed: %(info)s', info=info)}), 502

def _traefik_api_unreachable_error(exc, url):
    verify = _reach.cert_verify_reason(exc)
    if verify:
        return gettext('TLS verification failed - the API certificate is not trusted. Mount your CA into /etc/ssl/certs/ca-certificates.crt or set TRAEFIK_INSECURE_SKIP_VERIFY=true. (%(error)s)', error=verify)
    reason = _reach.failure_reason(exc, url) or str(exc)[:120]
    return _i18n.lazy_gettext('Connection error - check the URL and network. (%(error)s)', error=reason)


@app.route('/api/setup/test-connection', methods=['POST'])
@csrf_protect
@login_required
def api_setup_test_connection():
    settings = load_settings()
    if settings.get('setup_complete', False):
        return jsonify({'ok': False, 'error': gettext('Setup already complete')}), 403
    data    = request.get_json(silent=True) or {}
    raw_url = str(data.get('url', '')).strip()
    url     = _safe_api_url(raw_url)
    if not url:
        return jsonify({'ok': False, 'error': gettext('Invalid URL')}), 400
    if not _ssrf_ok(url):
        return jsonify({'ok': False, 'error': gettext('Target address not allowed')}), 400
    u = str(data.get('user', '')).strip()
    p = str(data.get('password', '')).strip()
    auth = (u, p) if u and p else None
    try:
        resp = http_ua.guarded_get(f"{url}/api/version", timeout=4, auth=auth,
                                   verify=_traefik_verify(), allow_redirects=False)
        if resp.status_code == 200:
            info = resp.json()
            return jsonify({'ok': True, 'version': info.get('Version', '?')})
        if resp.status_code in (401, 403):
            return jsonify({'ok': False, 'error': gettext('HTTP %(status_code)s - check the API username and password', status_code=resp.status_code)})
        return jsonify({'ok': False, 'error': gettext('HTTP %(status_code)s from %(url)s/api/version', status_code=resp.status_code, url=url)})
    except requests.exceptions.SSLError as e:
        return jsonify({'ok': False, 'error': _traefik_api_unreachable_error(e, url)})
    except requests.exceptions.Timeout:
        return jsonify({'ok': False, 'error': gettext('Connection timed out - the API URL may be unreachable from the container')})
    except requests.exceptions.ConnectionError as e:
        return jsonify({'ok': False, 'error': _traefik_api_unreachable_error(e, url)})
    except http_ua.CredentialEncodingError as e:
        return jsonify({'ok': False, 'error': _i18n.shown(_reach.failure_reason(e, url))})
    except Exception as e:
        return jsonify({'ok': False, 'error': str(e)[:160]})


@app.route('/api/traefik/router/<protocol>/<path:name>')
@login_required
def api_router_detail(protocol, name):
    proto = {'http': 'http', 'tcp': 'tcp', 'udp': 'udp'}.get(protocol.lower(), 'http')
    if name in ('.', '..'):
        return jsonify({'ok': False, 'error': gettext('Invalid router name')}), 400
    return jsonify(traefik_api_get(f"/api/{proto}/routers/{quote(name, safe='@')}") or {})

@app.route('/api/traefik/plugins')
@login_required
def api_plugins():
    static_path = _get_static_config_path()
    if not os.path.exists(static_path):
        return jsonify({'plugins': [], 'error': gettext('Static config not found at %(static_path)s. Set STATIC_CONFIG_PATH env var or configure the path in Settings.', static_path=static_path)})
    try:
        with open(static_path, 'r') as f:
            static = yaml.load(f) or {}
        raw = (static.get('experimental') or {}).get('plugins') or {}
        plugins = [
            {'name': n, 'moduleName': i.get('moduleName',''), 'version': i.get('version',''), 'settings': i.get('settings')}
            for n, i in raw.items() if isinstance(i, dict)
        ]
        return jsonify({'plugins': plugins})
    except Exception as e:
        logger.exception("Error reading static config")
        return jsonify({'plugins': [], 'error': str(e)})

_PLUGIN_CATALOG = {'ts': 0.0, 'map': {}}


@app.route('/api/plugins/catalog')
@login_required
def api_plugin_catalog():
    now = time.time()
    if now - _PLUGIN_CATALOG['ts'] > 86400:
        try:
            r = http_ua.get('https://plugins.traefik.io/api/services/plugins', timeout=8)
            r.raise_for_status()
            items = r.json()
            catalog = {}
            for item in items if isinstance(items, list) else []:
                mod = str(item.get('import') or '').strip().lower()
                ver = str(item.get('latestVersion') or '').strip()
                if mod and ver:
                    catalog[mod] = ver
            if catalog:
                _PLUGIN_CATALOG['map'] = catalog
                _PLUGIN_CATALOG['ts'] = now
            else:
                _PLUGIN_CATALOG['ts'] = now - 86400 + 900
        except Exception:
            _PLUGIN_CATALOG['ts'] = now - 86400 + 900
    return jsonify({'plugins': _PLUGIN_CATALOG['map']})


def _has_template(text: str) -> bool:
    try:
        parsed = SafeYAML(typ='safe').load(text)
    except Exception:
        parsed = None
    todo, seen = [text, parsed], set()
    while todo:
        value = todo.pop()
        if isinstance(value, str) and any(m in value for m in ('{{', '__TM_TEMPLATE_', '__TM_TPL_')):
            return True
        if isinstance(value, (dict, list, tuple, set)) and id(value) not in seen:
            seen.add(id(value))
            todo.extend(value)
            todo.extend(value.values() if isinstance(value, dict) else ())
    return False


def _snippet_middlewares(text: str) -> dict:
    block = SafeYAML(typ='safe').load(text)
    if isinstance(block, dict) and isinstance(block.get('http'), dict):
        block = block['http']
    found = (block.get('middlewares') or {}) if isinstance(block, dict) else block
    if found is not None and not isinstance(found, dict):
        raise ValueError('Expected a YAML mapping')
    return found or {}


def _plugin_middleware_file(chosen: str, middlewares: dict, agent) -> tuple:
    if agent:
        name = os.path.basename(chosen)
        if '..' in name:
            raise ValueError(gettext('invalid middleware file name'))
        if name and not name.endswith(('.yml', '.yaml')):
            name += '.yml'
        configs  = _agent_load_configs(agent)
        target   = _agent_write_target(configs, name, 'plugin-middlewares.yml')
        existing = _agent_config_for_write(configs, target)
    else:
        target = _resolve_config_path(chosen) if chosen else os.path.join(ACTIVE_CONFIG_DIR, 'plugin-middlewares.yml')
        if not target:
            raise ValueError(gettext('middleware file not allowed: %(file)s', file=repr(chosen)))
        existing = load_config(target)
    existing.setdefault('http', {}).setdefault('middlewares', {}).update(middlewares)
    return target, (_cfg.dump_config_text if agent else _cfg.render_config)(existing, target)


@app.route('/api/plugins/install', methods=['POST'])
@csrf_protect
@login_required
@_config_edit
def api_plugins_install():
    data = request.get_json(silent=True) or {}
    static_yaml = (data.get('static_yaml') or '').strip()
    middleware_yaml = (data.get('middleware_yaml') or '').strip()
    if not static_yaml:
        return jsonify({'ok': False, 'error': gettext('Paste the static config snippet')}), 400
    try:
        _ys = SafeYAML(typ='safe')
        parsed_static = _ys.load(static_yaml) or {}
    except Exception as e:
        return jsonify({'ok': False, 'error': gettext('Invalid static config YAML: %(error)s', error=e)}), 400
    plugins_block = None
    if isinstance(parsed_static.get('experimental'), dict):
        plugins_block = parsed_static['experimental'].get('plugins')
    if not plugins_block and 'plugins' in parsed_static:
        plugins_block = parsed_static['plugins']
    if not plugins_block or not isinstance(plugins_block, dict):
        return jsonify({'ok': False, 'error': gettext('Could not find plugins block - paste the experimental.plugins YAML from the Traefik plugin page')}), 400
    agent = None
    static_path = None
    server = _edit_agent_id()
    if server:
        agent = _agent_by_id(server)
        if not agent:
            return jsonify({'ok': False, 'error': gettext('Agent not found')}), 404
        try:
            resp = _agent_request(agent, 'GET', '/api/static')
        except requests.exceptions.RequestException as e:
            return jsonify({'ok': False, 'error': gettext('Cannot reach agent: %(error)s', error=e)}), 502
        if resp.status_code != 200:
            return jsonify({'ok': False, 'error': gettext('Static config not available on this agent')}), 404
        source_raw = (resp.json() or {}).get('content', '')
    else:
        static_path = _get_static_config_path()
        if not static_path or not os.path.exists(static_path):
            return jsonify({'ok': False, 'error': gettext('Static config not found')}), 404
        with open(static_path, 'r') as f:
            source_raw = f.read()
    mw_file = mw_text = None
    if middleware_yaml and (agent or ACTIVE_CONFIG_DIR):
        if _has_template(middleware_yaml):
            return jsonify({'ok': False, 'error': gettext('The middleware snippet contains template placeholders (%(example)s) that must be replaced with real values before saving. Edit the middleware in the editor and replace all %(marker)s placeholders.', example='{{ ... }}', marker='{{ }}')}), 400
        try:
            middlewares = _snippet_middlewares(middleware_yaml)
        except Exception as e:
            return jsonify({'ok': False, 'error': gettext('Invalid YAML: %(error)s', error=e)}), 400
        for taken in middlewares:
            if _entry_in_files(taken, 'http', 'middlewares', agent):
                return jsonify({'ok': False, 'error': gettext('A middleware named %(name)s already exists', name=taken)}), 409
        try:
            if middlewares:
                mw_file, mw_text = _plugin_middleware_file(str(data.get('middleware_file') or '').strip(), middlewares, agent)
        except _cfg.ConfigUnreadable as e:
            return jsonify({'ok': False, 'error': e.message}), 409
        except ValueError as e:
            return jsonify({'ok': False, 'error': str(e)}), 400
    try:
        _ry = YAML()
        _ry.preserve_quotes = True
        config = _ry.load(StringIO(source_raw)) or {}
        if 'experimental' not in config:
            config['experimental'] = {}
        if 'plugins' not in config['experimental']:
            config['experimental']['plugins'] = {}
        for plugin_name, plugin_data in plugins_block.items():
            entry = _plugin_entry(config['experimental']['plugins'].get(plugin_name),
                                  plugin_data.get('moduleName', ''), plugin_data.get('version', ''))
            for key in ('settings', 'hash'):
                if plugin_data.get(key):
                    entry[key] = plugin_data[key]
            config['experimental']['plugins'][plugin_name] = entry
        stream = StringIO()
        _ry.dump(config, stream)
        if agent:
            wresp = _agent_request(agent, 'POST', '/api/static', json={'content': stream.getvalue()})
            if wresp.status_code != 200:
                return jsonify({'ok': False, 'error': gettext('Agent rejected the static config write')}), 502
        else:
            create_backup(static_path)
            with open(static_path, 'w') as f:
                f.write(stream.getvalue())
    except requests.exceptions.RequestException as e:
        return jsonify({'ok': False, 'error': gettext('Cannot reach agent: %(error)s', error=e)}), 502
    except Exception as e:
        logger.exception("Failed to save plugin to static config")
        return jsonify({'ok': False, 'error': str(e)}), 500
    warning = None
    mw_written = None
    if middleware_yaml and not agent and not ACTIVE_CONFIG_DIR:
        warning = gettext('Plugin saved, but the middleware was not written - no config directory is configured, so there is no file to write it to')
    if mw_text is not None:
        try:
            if agent:
                mresp = _agent_request(agent, 'POST', '/api/configs', json={'name': mw_file, 'content': mw_text})
                if mresp.status_code != 200:
                    raise RuntimeError(_i18n.Message('agent rejected the middleware file write',
                                                     lambda: gettext('agent rejected the middleware file write')))
            else:
                if os.path.exists(mw_file):
                    create_backup(mw_file)
                _cfg.write_config_text(mw_text, mw_file)
            mw_written = os.path.basename(mw_file)
        except Exception as e:
            logger.exception("Failed to save middleware")
            warning = gettext('Plugin saved but middleware could not be written: %(error)s',
                              error=_i18n.shown_error(e))
    plugin_names = list(plugins_block.keys())
    add_notification('success', _i18n.lazy_gettext('Plugin installed: %(names)s', names=', '.join(plugin_names)))
    result = {'ok': True, 'plugins': plugin_names}
    if mw_written:
        result['middleware_file'] = mw_written
    if warning:
        result['warning'] = warning
    return jsonify(result)


def _acme_certs_from_paths(acme_paths):
    import json as _json
    certs  = []
    errors = []
    found_any = False
    for configured in acme_paths:
        acme_path = _readable_config_path(configured)
        if not (acme_path and os.path.exists(acme_path)):
            errors.append(f'acme.json not found at {configured}.')
            continue
        found_any = True
        try:
            with open(acme_path, 'r') as f:
                raw = f.read().strip()
            acme_data = _json.loads(raw) if raw else {}
            for resolver_name, resolver_data in acme_data.items():
                if not isinstance(resolver_data, dict):
                    continue
                for c in (resolver_data.get('Certificates') or resolver_data.get('certificates') or []):
                    domain    = c.get('domain', {})
                    not_after = _parse_cert_expiry(c.get('certificate', ''))
                    certs.append({'resolver': resolver_name, 'main': domain.get('main', ''),
                                  'sans': domain.get('sans', []) or [], 'not_after': not_after,
                                  'source': os.path.basename(acme_path)})
        except PermissionError:
            errors.append(f'Permission denied reading {acme_path}. Run Traefik Manager as the user that owns it, do not chmod it.')
        except Exception as e:
            logger.exception("Error reading acme.json")
            errors.append(f'{os.path.basename(acme_path)}: {e}')
    return certs, errors, found_any


def _host_cert_resolvers():
    path = _get_static_config_path()
    if not path or not os.path.exists(path):
        return None
    try:
        with open(path, 'r') as f:
            data = _yaml_safe.load(f) or {}
    except Exception:
        logger.debug("Failed to read certificatesResolvers from static config", exc_info=True)
        return None
    resolvers = data.get('certificatesResolvers')
    if not isinstance(resolvers, dict) or not resolvers:
        return None
    return [str(k).strip() for k in resolvers if str(k).strip()]


def _agent_cert_resolvers_or_none(agent):
    try:
        resp = _agent_request(agent, 'GET', '/api/static')
        if resp.status_code != 200:
            return None
        data = _yaml_safe.load((resp.json() or {}).get('content', '')) or {}
    except Exception:
        logger.debug("Failed to read agent certificatesResolvers", exc_info=True)
        return None
    resolvers = data.get('certificatesResolvers')
    if not isinstance(resolvers, dict) or not resolvers:
        return None
    return [str(k).strip() for k in resolvers if str(k).strip()]


@app.route('/api/certs/usage')
@login_required
def api_certs_usage():
    server  = str(request.args.get('server', '')).strip()
    exclude = [str(i).strip() for i in request.args.getlist('exclude') if str(i).strip()][:500]
    if server:
        agent = _agent_by_id(server)
        if not agent:
            return jsonify({'error': gettext('Unknown server')}), 404
        try:
            resp  = _agent_request(agent, 'GET', '/api/traefik/certs')
            certs = (resp.json() or {}).get('certs') or [] if resp.ok else []
        except Exception:
            certs = []
        payload   = _agent_routes_payload(agent, server)
        apps      = payload.get('apps') or []
        configs   = list(_agent_load_configs(agent).values())
        resolvers = _agent_cert_resolvers_or_none(agent)
        ok        = not payload.get('configErrors')
        result    = _cert_usage.analyze(certs, apps, configs, resolvers, routers_ok=ok, configs_ok=ok,
                                        exclude_ids=exclude)
        return jsonify(result)

    certs, _errors, _found = _acme_certs_from_paths(_settings.get_acme_json_paths())
    certs.extend(_certs_from_tls_configs())
    complete = []
    apps, _mws = _build_all_apps(include_external=True, include_internal=True, complete=complete)
    configs  = [_cfg._load_config_display(p) for p in env.CONFIG_PATHS]
    ok       = not complete
    result   = _cert_usage.analyze(certs, apps, configs, _host_cert_resolvers(),
                                   routers_ok=ok, configs_ok=not _get_config_parse_errors(),
                                   exclude_ids=exclude)
    return jsonify(result)


def _host_cert_manage_state():
    paths    = _settings.get_acme_json_paths()
    resolved = [p for p in (_readable_config_path(x) for x in paths) if p and os.path.isfile(p)]
    writable = bool(resolved) and all(_acme.writable(p) for p in resolved)
    method   = _get_restart_method()
    restart  = method in ('proxy', 'socket', 'poison-pill')
    if not resolved:
        _acme_refused = _settings.refused_path('acme')
        reason = (gettext('acme.json path refused: %(refused)s', refused=_i18n.shown(_acme_refused)) if _acme_refused
                  else gettext('acme.json is not mounted'))
    elif not writable:
        reason = gettext('acme.json is mounted read only')
    elif not restart:
        reason = gettext('no restart method is configured, and Traefik only reads acme.json at startup')
    else:
        reason = ''
    return {'available': writable and restart, 'writable': writable,
            'restart_method': method if restart else '', 'reason': reason, 'paths': resolved}


@app.route('/api/certs/manage')
@login_required
def api_certs_manage():
    server = str(request.args.get('server', '')).strip()
    if not server:
        return jsonify(_host_cert_manage_state())
    agent = _agent_by_id(server)
    if not agent:
        return jsonify({'error': gettext('Unknown server')}), 404
    unavailable = {'available': False, 'writable': False, 'restart_method': '', 'paths': []}
    try:
        resp = _agent_request(agent, 'GET', '/api/traefik/certs/status')
    except Exception as e:
        return jsonify({**unavailable, 'reason': gettext('Cannot reach agent: %(error)s', error=e)})
    if resp.status_code == 404:
        return jsonify({**unavailable, 'reason': gettext('this agent is too old to manage certificates')})
    if resp.status_code == 401:
        return jsonify({**unavailable, 'reason': gettext('The agent refused the API key')})
    if resp.status_code != 200:
        try:
            body = _agent_err.localize(resp.json() or {})
            detail = body.get('error') if isinstance(body, dict) else ''
        except Exception:
            detail = ''
        if not isinstance(detail, str) or not detail:
            detail = gettext('the agent answered HTTP %(status)s', status=resp.status_code)
        return jsonify({**unavailable, 'reason': detail})
    try:
        state = _agent_err.localize(resp.json() or {})
    except Exception:
        return jsonify({**unavailable, 'reason': gettext('the agent answered HTTP %(status)s', status=resp.status_code)})
    if not isinstance(state, dict):
        return jsonify({**unavailable, 'reason': gettext('the agent answered HTTP %(status)s', status=resp.status_code)})
    state['available'] = bool(state.get('available'))
    return jsonify(state)


@app.route('/api/certs/delete', methods=['POST'])
@csrf_protect
@login_required
def api_certs_delete():
    data   = request.get_json(silent=True) or {}
    server = str(data.get('server', '')).strip()
    wanted = [(str(c.get('resolver', '')), str(c.get('main', '')))
              for c in (data.get('certs') or []) if isinstance(c, dict) and c.get('main')]
    if not wanted:
        return jsonify({'error': gettext('Nothing was selected')}), 400
    if server:
        agent = _agent_by_id(server)
        if not agent:
            return jsonify({'error': gettext('Unknown server')}), 404
        taken, wait = _restart_take(f"agent/{agent.get('id', server)}")
        if wait:
            return _restart_refused(wait)
        try:
            resp = _agent_request(agent, 'POST', '/api/traefik/certs/delete',
                                  json={'certs': [{'resolver': r, 'main': m} for r, m in wanted]})
        except Exception as e:
            _restart_release(taken)
            return jsonify({'error': str(e)}), 502
        except BaseException:
            _restart_release(taken)
            raise
        if not _agent_restarted(resp):
            _restart_release(taken)
        try:
            return jsonify(_agent_err.localize(resp.json() or {})), resp.status_code
        except Exception as e:
            return jsonify({'error': str(e)}), 502

    state = _host_cert_manage_state()
    if not state['available']:
        return jsonify({'error': state['reason'] or gettext('Certificates cannot be edited here')}), 403

    taken, wait = _restart_take('host')
    if wait:
        return _restart_refused(wait)
    try:
        removed, saved = _acme.remove_many(state['paths'], wanted)
    except _acme.AcmeStorePartial as e:
        ok, err = trigger_traefik_restart()
        if not ok:
            _restart_release(taken)
        logger.error(f"Certificate removal stopped partway: {e}")
        add_notification('error', _i18n.lazy_gettext('Certificate removal stopped partway: %(error)s',
                                                 error=_error_param(e)), category='traefik')
        return jsonify({'error': e.shown(), 'removed': e.removed, 'partial': True,
                        'backup': os.path.basename(e.backup or ''),
                        'restarted': ok, 'restart_error': '' if ok else err}), 500
    except _acme.AcmeStoreError as e:
        _restart_release(taken)
        return jsonify({'error': e.shown()}), e.status
    except OSError as e:
        _restart_release(taken)
        logger.exception("acme.json write failed")
        return jsonify({'error': gettext('Could not write acme.json: %(error)s', error=e)}), 500
    except BaseException:
        _restart_release(taken)
        raise
    if not removed:
        _restart_release(taken)
        return jsonify({'error': gettext('No matching certificate was found')}), 404

    ok, err = trigger_traefik_restart()
    if not ok:
        _restart_release(taken)
    logger.info(f"Removed {removed} certificate(s) from acme.json, backup at {saved}")
    add_notification('warning', _i18n.lazy_ngettext('%(num)d certificate removed from acme.json',
                                                    '%(num)d certificates removed from acme.json', removed),
                     category='traefik')
    return jsonify({'ok': True, 'removed': removed, 'backup': os.path.basename(saved or ''),
                    'restarted': ok, 'restart_error': '' if ok else err})


@app.route('/api/traefik/certs')
@login_required
def api_certs():
    certs = []
    errors = []

    acme_paths = _settings.get_acme_json_paths()
    certs, errors, found_any = _acme_certs_from_paths(acme_paths)
    if not acme_paths or not found_any:
        errors.append('Set ACME_JSON_PATH env var or configure the path in Settings. '
                      'Several files can be given comma-separated, or point it at a directory.')

    certs.extend(_certs_from_tls_configs())

    if not certs and errors:
        return jsonify({'certs': [], 'error': ' | '.join(errors)})
    return jsonify({'certs': certs})

@app.route('/api/traefik/logs')
@login_required
def api_logs():
    try:
        lines_req = int(request.args.get('lines', 100))
    except (TypeError, ValueError):
        return jsonify({'error': gettext('Invalid lines parameter')}), 400
    if lines_req < 1:
        return jsonify({'error': gettext('Invalid lines parameter')}), 400
    lines_req = min(lines_req, _settings.log_line_cap())
    log_path = _readable_config_path(_get_access_log_path())
    if not log_path or not os.path.exists(log_path):
        refused = _settings.refused_path('log')
        if refused:
            return jsonify({'error': gettext('Access log path refused: %(refused)s', refused=_i18n.shown(refused)), 'lines': []})
        return jsonify({'error': gettext('Access log not found. Set ACCESS_LOG_PATH env var or configure the path in Settings.'), 'lines': []})
    try:
        return jsonify({'lines': _log_tail.tail_lines(log_path, lines_req)})
    except Exception as e:
        return jsonify({'error': str(e), 'lines': []})


def list_backups():
    ensure_backup_dir()
    static_path = _get_static_config_path()
    static_base = os.path.basename(static_path) if static_path else None
    acme_paths  = _host_cert_manage_state()['paths']
    acme_bases  = (set(_acme.backup_keys(acme_paths).values())
                   | {os.path.basename(p) for p in acme_paths}
                   | {os.path.basename(p) for p in _settings.get_acme_json_paths()})
    _name_re    = re.compile(r'^(.+)\.(\d{8}_\d{6})\.bak$')
    backups = []
    for f in os.listdir(BACKUP_DIR):
        if f.endswith('.bak'):
            path = os.path.join(BACKUP_DIR, f)
            st   = os.lstat(path)
            m    = _name_re.match(f)
            orig   = m.group(1) if m else ''
            ts_str = m.group(2) if m else ''
            if orig in acme_bases:
                kind = 'certs'
            elif static_base and orig == static_base:
                kind = 'static'
            else:
                kind = 'routes'
            backups.append({
                'name':     f,
                'size':     st.st_size,
                'modified': time.strftime("%Y-%m-%d %H:%M:%S", time.localtime(st.st_mtime)),
                'sort_key': ts_str or str(st.st_mtime),
                'kind':     kind,
            })
    backups.sort(key=lambda b: b['sort_key'], reverse=True)
    for b in backups:
        del b['sort_key']
    return backups

_BACKUP_RE = re.compile(r'^[a-zA-Z0-9._ -]+\.(yml|yaml|json)\.\d{8}_\d{6}\.bak$')

def _validated_backup_path(filename: str) -> str:
    if not _BACKUP_RE.match(filename):
        logger.warning(f"Invalid backup filename rejected: {filename!r}")
        abort(400)
    return os.path.join(BACKUP_DIR, filename)


def _git_req_agent():
    agent_id = (request.args.get('agent_id') or '').strip()
    if not agent_id:
        return None, False
    return _agent_by_id(agent_id), True

@app.route('/api/backup/git/status')
@login_required
def api_git_backup_status():
    agent, wanted = _git_req_agent()
    if wanted and not agent:
        return jsonify({'error': gettext('Agent not found')}), 404
    s          = load_settings()
    configured = bool(s.get('git_backup_repo', '').strip())
    repo_dir   = _git_agent_repo_dir(agent['id']) if agent else _git_repo_dir()
    result     = {'enabled': bool(s.get('git_backup_enabled')), 'configured': configured, 'last_sha': None, 'last_push': None}
    if agent:
        result['branch'] = _agent_git_branch(agent)
    if configured and os.path.exists(os.path.join(repo_dir, '.git')):
        out, _, rc = _git_run(['log', '-1', '--format=%H|%ci|%s'], cwd=repo_dir)
        if rc == 0 and '|' in out:
            parts = out.split('|', 2)
            result['last_sha']  = parts[0][:8]
            result['last_push'] = parts[1].strip() if len(parts) > 1 else None
    return jsonify(result)

@app.route('/api/backup/git/push', methods=['POST'])
@csrf_protect
@login_required
def api_git_backup_push():
    agent, wanted = _git_req_agent()
    if wanted and not agent:
        return jsonify({'error': gettext('Agent not found')}), 404
    data    = request.get_json(silent=True) or {}
    message = str(data.get('message', '')).strip()
    if agent:
        ok, err = _git_push_agent_configs(agent, 'manual', custom_message=message or None)
    else:
        ok, err = _git_push_configs('manual', custom_message=message or None)
    if ok:
        add_notification('success', _i18n.lazy_gettext('Git backup pushed (%(agent)s)', agent=agent['name'])
                         if agent else _i18n.lazy_gettext('Git backup pushed'), category='backup')
        return jsonify({'ok': True})
    add_notification('error', _i18n.lazy_gettext('Git push failed: %(error)s', error=err), category='backup')
    return jsonify({'ok': False, 'error': _i18n.shown(err)}), 400

def _same_git_remote(a: str, b: str) -> bool:
    a, b = (a or '').strip().rstrip('/'), (b or '').strip().rstrip('/')
    return bool(a) and bool(b) and a.lower() == b.lower()


@app.route('/api/backup/git/test', methods=['POST'])
@csrf_protect
@login_required
def api_git_backup_test():
    body     = request.get_json(silent=True) or {}
    s        = load_settings()
    repo_url = (body.get('repo_url') or s.get('git_backup_repo', '')).strip()
    if '***' in repo_url:
        repo_url, bad = _kept_url(repo_url, s.get('git_backup_repo', ''),
                                  _mask_url_credentials(s.get('git_backup_repo', '')))
        if bad:
            return jsonify({'ok': False, 'error': gettext('Type the full URL, or leave the masked one unchanged')}), 400
    username = (body.get('username') or s.get('git_backup_username', '')).strip()
    token    = (body.get('token') or '').strip()
    if not token and _same_git_remote(repo_url, s.get('git_backup_repo', '')):
        token = str(s.get('git_backup_token', '')).strip()
    if not repo_url:
        return jsonify({'ok': False, 'error': gettext('No repository URL configured')}), 400
    if not _valid_git_url(repo_url):
        return jsonify({'ok': False, 'error': gettext('Unsupported URL - use https://, http://, ssh:// or git://')}), 400
    if not _ssrf_ok(repo_url):
        return jsonify({'ok': False, 'error': gettext('Target address not allowed')}), 400
    creds = {'username': username, 'token': token, 'url': repo_url} if token else None
    import tempfile
    with tempfile.TemporaryDirectory() as tmpdir:
        _, err, rc = _git_run(['ls-remote', '--quiet', '--', repo_url], cwd=tmpdir, credentials=creds,
                              extra_config=['http.followRedirects=false'], pin_url=repo_url)
    if rc == _git.PIN_REFUSED:
        return jsonify({'ok': False, 'error': gettext('Target address not allowed')}), 400
    if rc == 0:
        return jsonify({'ok': True})
    safe_err = err.replace(token, '***') if token else err
    userinfo = urlsplit(repo_url).netloc.rpartition('@')[0] if '://' in repo_url else ''
    if userinfo:
        safe_err = safe_err.replace(userinfo, '***')
    return jsonify({'ok': False, 'error': safe_err or gettext('Could not reach repository')}), 400

@app.route('/api/backup/git/commits')
@login_required
def api_git_backup_commits():
    agent, wanted = _git_req_agent()
    if wanted and not agent:
        return jsonify([])
    repo_dir = _git_agent_repo_dir(agent['id']) if agent else _git_repo_dir()
    if not os.path.exists(os.path.join(repo_dir, '.git')):
        return jsonify([])
    out, _, rc = _git_run(['log', '--format=%H|%ci|%s', '-50'], cwd=repo_dir)
    if rc != 0:
        return jsonify([])
    commits = []
    for line in out.splitlines():
        parts = line.split('|', 2)
        if len(parts) == 3:
            commits.append({'sha': parts[0], 'sha_short': parts[0][:8], 'timestamp': parts[1].strip(), 'message': parts[2].strip()})
    return jsonify(commits)

@app.route('/api/backup/git/commit/<sha>/diff')
@login_required
def api_git_backup_diff(sha):
    if not re.match(r'^[0-9a-f]{7,40}$', sha):
        abort(400)
    agent, wanted = _git_req_agent()
    if wanted and not agent:
        return jsonify({'stat': '', 'files': []})
    repo_dir = _git_agent_repo_dir(agent['id']) if agent else _git_repo_dir()
    if not os.path.exists(os.path.join(repo_dir, '.git')):
        return jsonify({'stat': '', 'files': []})
    try:
        stat, _, _ = _git_run(['show', '--stat', '--format=', sha], cwd=repo_dir)
        changed, _, rc = _git_run(['diff-tree', '--no-commit-id', '-r', '--name-status', sha], cwd=repo_dir)
        files = []
        for line in changed.splitlines():
            line = line.strip()
            if not line:
                continue
            parts = line.split('\t', 1)
            if len(parts) != 2:
                continue
            status, filename = parts[0].strip(), parts[1].strip()
            new_content, _, new_rc = _git_run(['show', f'{sha}:{filename}'], cwd=repo_dir)
            old_content, _, old_rc = _git_run(['show', f'{sha}^:{filename}'], cwd=repo_dir)
            files.append({
                'filename': filename,
                'status':   status,
                'old':      old_content if old_rc == 0 else '',
                'new':      new_content if new_rc == 0 else '',
            })
        return jsonify({'stat': stat, 'files': files})
    except Exception as e:
        logger.exception("Git diff error")
        return jsonify({'error': str(e)}), 500


def _write_restored(path, content):
    tmp = f"{path}.tmp.{os.getpid()}.{threading.get_ident()}"
    try:
        with _locks.open_new(tmp, 'w', instead_of=path) as f:
            f.write(content)
        _cfg._replace_or_copy(tmp, path)
    finally:
        if os.path.exists(tmp):
            os.unlink(tmp)


def _left_out_text(names):
    return _i18n.lazy_gettext("Cannot write to '%(config_file)s'", config_file=', '.join(names))


def _git_restored(names):
    if not names:
        return jsonify({'ok': True})
    text = _left_out_text(names)
    add_notification('warning', text, category='backup')
    return jsonify({'ok': True, 'skipped': names, 'warning': _i18n.shown(text)})


@app.route('/api/backup/git/restore/<sha>', methods=['POST'])
@csrf_protect
@login_required
@_config_edit
def api_git_backup_restore(sha):
    if not re.match(r'^[0-9a-f]{7,40}$', sha):
        abort(400)
    agent, wanted = _git_req_agent()
    if wanted and not agent:
        return jsonify({'error': gettext('Agent not found')}), 404
    repo_dir = _git_agent_repo_dir(agent['id']) if agent else _git_repo_dir()
    if not os.path.exists(os.path.join(repo_dir, '.git')):
        return jsonify({'error': gettext('Git repo not initialized')}), 400
    try:
        if agent:
            out, _, rc = _git_run(['ls-tree', '-r', sha, 'dynamic/'], cwd=repo_dir)
            if rc != 0:
                return jsonify({'error': gettext('Commit not found')}), 404
            restored, refused, gone, misplaced = 0, None, False, ''
            try:
                only = _agen._agent_only_file(agent)
            except requests.exceptions.HTTPError as e:
                if e.response is None or e.response.status_code != 404:
                    raise
                only, gone = '', True
            plain    = _git._git_plain_files(out)
            left_out = [os.path.basename(line.split('\t', 1)[1].strip()) for line in out.splitlines()
                        if '\t' in line and line.split('\t', 1)[1].strip() not in plain]
            for fpath in plain:
                if not fpath or (only and os.path.basename(fpath) != only):
                    left_out.append(os.path.basename(fpath))
                    continue
                content, _, src = _git_run(['show', f'{sha}:{fpath}'], cwd=repo_dir)
                if src == 0:
                    resp = _agent_request(agent, 'POST', '/api/configs', json={'name': os.path.basename(fpath), 'content': content})
                    if _agen.refused_other_file(resp) or _agen.refused_file_name(resp):
                        refused = resp
                        left_out.append(os.path.basename(fpath))
                        continue
                    resp.raise_for_status()
                    restored += 1
                    if gone:
                        gone, only = False, _agen._agent_only_file(agent)
                        misplaced  = os.path.basename(fpath) if only not in ('', os.path.basename(fpath)) else ''
                    elif misplaced:
                        left_out.append(misplaced)
                        restored, misplaced = restored - 1, ''
            if refused is not None and not restored:
                refused.raise_for_status()
            if only and not restored:
                return jsonify({'error': gettext('The commit holds no config files for this agent')}), 404
            add_notification('warning', _i18n.lazy_ngettext('Restored %(agent)s from git commit %(sha)s (%(num)d file)',
                                                            'Restored %(agent)s from git commit %(sha)s (%(num)d files)',
                                                            restored, agent=agent['name'], sha=sha[:8]),
                             category='backup')
            return _git_restored(sorted(left_out))
        targets, left_out = [], []
        sp      = _get_static_config_path()
        for p in env.CONFIG_PATHS + ([sp] if sp else []):
            if _cfg.restorable(p, _settings.get_acme_json_paths()):
                targets.append(p)
                create_backup(p)
            else:
                logger.warning(f"Git restore leaves out {os.path.basename(p)}: it is a certificate store or a file of Traefik Manager")
        keys  = _back.config_keys()
        bases = [os.path.basename(p) for p in env.CONFIG_PATHS]
        wanted = []
        for p in env.CONFIG_PATHS:
            base       = os.path.basename(p)
            candidates = [f'dynamic/{keys[p]}']
            if keys[p] == base and bases.count(base) == 1:
                candidates.append(base)
            wanted.append((p, candidates))
        if sp:
            base = os.path.basename(sp)
            wanted.append((sp, [f'static/{base}', base]))
        for p, candidates in wanted:
            content = _git_show_first(repo_dir, sha, candidates) if p in targets else None
            if content:
                _write_restored(p, content)
            elif _git._git_holds(repo_dir, sha, candidates):
                left_out.append(os.path.basename(p))
        if not targets:
            return jsonify({'error': _i18n.shown(_left_out_text(left_out)) if left_out else gettext('Invalid config file'),
                            'skipped': sorted(left_out)}), 400
        add_notification('warning', _i18n.lazy_gettext('Restored from git commit %(sha)s', sha=sha[:8]),
                         category='backup')
        return _git_restored(sorted(left_out))
    except Exception as e:
        logger.exception("Git restore error")
        add_notification('error', _i18n.lazy_gettext('Git restore failed: %(error)s', error=_error_param(e)),
                         category='backup')
        return jsonify({'error': str(e)}), 500


@app.route('/api/backup/git/repo', methods=['DELETE'])
@csrf_protect
@login_required
def api_git_backup_reset():
    agent, wanted = _git_req_agent()
    if wanted and not agent:
        return jsonify({'error': gettext('Agent not found')}), 404
    repo_dir = _git_agent_repo_dir(agent['id']) if agent else _git_repo_dir()
    try:
        if os.path.exists(repo_dir):
            shutil.rmtree(repo_dir)
        logger.info("Git repo directory reset by user")
        add_notification('warning', _i18n.lazy_gettext('Git repository reset - re-initialize by pushing again'),
                         category='backup')
        return jsonify({'ok': True})
    except Exception as e:
        logger.exception("Git repo reset error")
        return jsonify({'error': str(e)}), 500


@app.route('/api/notifications')
@login_required
def api_notifications():
    return jsonify(_noti.shown_entries(get_notifications()))

@app.route('/api/notifications/log', methods=['POST'])
@csrf_protect
@login_required
def api_notifications_log():
    data = request.get_json(silent=True) or {}
    msg = str(data.get('message', ''))[:300].strip()
    type_ = str(data.get('type', 'info')).lower()
    if type_ not in ('info', 'success', 'warning', 'error'):
        type_ = 'info'
    if not msg:
        return jsonify({'ok': False}), 400
    category = str(data.get('category', '')).strip().lower()
    if category not in _settings.CHANNEL_CATEGORIES:
        category = 'config'
    stored = add_notification(type_, msg, category=category, webhook=False)
    return jsonify({'ok': True, 'stored': stored})


@app.route('/api/notifications/delete', methods=['POST'])
@csrf_protect
@login_required
def api_notifications_delete():
    data = request.get_json(silent=True) or {}
    if 'id' in data:
        if not _noti.delete_notification_by_id(data.get('id')):
            return jsonify({'ok': False, 'message': gettext('Notification not found')}), 404
        return jsonify({'ok': True})
    ts = data.get('ts', '')
    if not ts:
        return jsonify({'ok': False, 'message': gettext('Missing id or ts')}), 400
    if not delete_notification(ts):
        return jsonify({'ok': False}), 503
    return jsonify({'ok': True})


@app.route('/api/notifications/read', methods=['POST'])
@csrf_protect
@login_required
def api_notifications_read():
    data = request.get_json(silent=True) or {}
    if data.get('all'):
        marker = _noti.highest_id()
    else:
        try:
            marker = int(data.get('id'))
        except (TypeError, ValueError):
            return jsonify({'ok': False, 'message': gettext('Missing id or all')}), 400
    update_settings(notifications_read_until=max(0, marker))
    return jsonify({'ok': True, 'read_until': max(0, marker)})


@app.route('/api/notifications/state')
@login_required
def api_notifications_state():
    entries = _noti.get_notifications()
    marker  = int(load_settings().get('notifications_read_until', 0) or 0)
    unread  = sum(1 for e in entries if int(e.get('id', 0) or 0) > marker)
    return jsonify({'read_until': marker, 'count': len(entries), 'unread': unread})

@app.route('/api/notifications/clear', methods=['POST'])
@csrf_protect
@login_required
def api_notifications_clear():
    if not clear_notifications():
        return jsonify({'ok': False}), 503
    return jsonify({'ok': True})

@app.route('/api/notifications/add', methods=['POST'])
@csrf_protect
@login_required
def api_notifications_add():
    data = request.get_json(silent=True) or {}
    type_ = data.get('type', 'info')
    msg   = (data.get('message') or '').strip()
    if not msg:
        return jsonify({'ok': False, 'error': gettext('message required')}), 400
    category = str(data.get('category', '')).strip().lower()
    if category not in _settings.CHANNEL_CATEGORIES:
        category = 'config'
    add_notification(type_, msg, category=category)
    return jsonify({'ok': True})

@app.route('/api/notifications/update', methods=['POST'])
@csrf_protect
@login_required
def api_notifications_update():
    data    = request.get_json(silent=True) or {}
    version = data.get('version', '')
    product = 'Traefik Manager' if data.get('product') == 'manager' else 'Traefik'
    if version:
        add_notification('info', _i18n.lazy_gettext('%(product)s v%(version)s is available - update now',
                                                    product=product, version=version), category='update')
    return jsonify({'ok': True})


_CHANNEL_SECRETS = ('token', 'token2', 'password')

_CHANNEL_SECRET_URL_KINDS = _notify_providers.SECRET_URL_KINDS

_CHANNEL_URL_KINDS = tuple(k for k, fields in _notify_providers.REQUIRED_FIELDS.items() if 'url' in fields)


def _mask_channel_url(kind: str, url: str) -> str:
    if not url:
        return url
    try:
        parts = urlsplit(url)
        host = parts.netloc.rpartition('@')[2]
        if kind in _CHANNEL_SECRET_URL_KINDS:
            if not parts.scheme or not parts.netloc:
                return '***'
            return f'{parts.scheme}://{host}/***'
        netloc = '***@' + host if '@' in parts.netloc else parts.netloc
        query = '***' if parts.query else ''
        fragment = '***' if parts.fragment else ''
        if (netloc, query, fragment) == (parts.netloc, parts.query, parts.fragment):
            return url
        return urlunsplit((parts.scheme, netloc, parts.path, query, fragment))
    except Exception:
        return '***'


_CREDENTIAL_URL_FIELDS = ('traefik_api_url', 'git_backup_repo', 'crowdsec_lapi_url', 'oidc_provider_url')


def _kept_url(incoming, stored, masked):
    incoming = str(incoming or '').strip()
    if '***' not in incoming:
        return incoming, False
    return (str(stored or '').strip(), False) if incoming == masked else (incoming, True)


def _same_url(a, b) -> bool:
    a, b = str(a or '').strip(), str(b or '').strip()
    if any(ord(c) < 32 or ord(c) == 127 for c in a + b):
        return a == b
    try:
        left, right = urlsplit(a), urlsplit(b)
        return ((left.scheme.lower(), left.netloc.lower(), left.path.rstrip('/'), left.query, left.fragment)
                == (right.scheme.lower(), right.netloc.lower(), right.path.rstrip('/'), right.query, right.fragment))
    except ValueError:
        return a == b

_QUIET_HOURS_RE = re.compile(r'^(?:[01]\d|2[0-3]):[0-5]\d-(?:[01]\d|2[0-3]):[0-5]\d$')


def _redact_channel(c: dict) -> dict:
    out = dict(c)
    for field in _CHANNEL_SECRETS:
        out[field] = '***' if out.get(field) else ''
    out['url'] = _mask_channel_url(out.get('kind', ''), out.get('url', ''))
    return out


def _blank_channel() -> dict:
    return {
        'id':            _settings._new_channel_id(),
        'name':          '',
        'kind':          '',
        'enabled':       True,
        'url':           '',
        'token':         '',
        'token2':        '',
        'username':      '',
        'password':      '',
        'categories':    list(_settings.CHANNEL_CATEGORIES),
        'min_severity':  'info',
        'digest':        'immediate',
        'quiet_hours':   '',
        'break_through': False,
    }


def _apply_channel_fields(data, base, require_kind):
    ch = dict(base)
    if require_kind or 'kind' in data:
        kind = str(data.get('kind', '')).strip().lower()
        if kind not in _settings.CHANNEL_KINDS:
            return None, gettext('kind must be one of: %(channel_kinds)s', channel_kinds=', '.join(_settings.CHANNEL_KINDS))
        ch['kind'] = kind
    if 'categories' in data:
        raw = data.get('categories')
        if not isinstance(raw, list):
            return None, gettext('categories must be a list')
        unknown = [str(c) for c in raw if c not in _settings.CHANNEL_CATEGORIES]
        if unknown:
            return None, gettext('unknown categories: %(unknown)s', unknown=', '.join(unknown))
        ch['categories'] = list(raw)
    if 'min_severity' in data:
        sev = str(data.get('min_severity', '')).strip().lower()
        if sev not in _settings.CHANNEL_SEVERITIES:
            return None, gettext('min_severity must be one of: %(channel_severities)s', channel_severities=', '.join(_settings.CHANNEL_SEVERITIES))
        ch['min_severity'] = sev
    if 'digest' in data:
        digest = str(data.get('digest', '')).strip().lower()
        if digest not in _settings.CHANNEL_DIGESTS:
            return None, gettext('digest must be one of: %(channel_digests)s', channel_digests=', '.join(_settings.CHANNEL_DIGESTS))
        ch['digest'] = digest
    if 'quiet_hours' in data:
        window = str(data.get('quiet_hours', '')).strip()
        if window and not _QUIET_HOURS_RE.match(window):
            return None, gettext('quiet_hours must be HH:MM-HH:MM, for example 23:00-07:00')
        ch['quiet_hours'] = window
    if 'name' in data:
        ch['name'] = str(data.get('name', '')).strip()[:60]
    if 'url' in data:
        incoming_url = str(data.get('url', '')).strip()[:500]
        if '***' not in incoming_url:
            ch['url'] = incoming_url
        elif incoming_url != _mask_channel_url(str(base.get('kind', '')), base.get('url', '')):
            return None, gettext('Type the full URL, or leave the masked one unchanged')
    if 'username' in data:
        ch['username'] = str(data.get('username', '')).strip()[:100]
    if 'enabled' in data:
        ch['enabled'] = bool(data.get('enabled'))
    if 'break_through' in data:
        ch['break_through'] = bool(data.get('break_through'))
    for field in _CHANNEL_SECRETS:
        if field in data and str(data[field]) != '***':
            ch[field] = str(data[field])
    kept = any(base.get(f) and ch.get(f) == base.get(f) and not (f in data and str(data[f]) not in ('', '***'))
               for f in _CHANNEL_SECRETS)
    url_kept = not ('url' in data and '***' not in str(data.get('url', '')))
    if base.get('kind') and _channel_moved(ch, base, url_kept, kept):
        return None, gettext('Re-enter the channel secrets when changing its URL or type')
    return ch, ''


def _save_channels(settings, channels):
    update_settings(notification_channels=channels)


def _stored_channel(channel_id, fallback):
    channels = load_settings().get('notification_channels', [])
    return next((c for c in channels if c.get('id') == channel_id), fallback)


@app.route('/api/notifications/channels', methods=['GET'])
@login_required
def api_notification_channels_list():
    channels = load_settings().get('notification_channels', [])
    return jsonify({'channels': [_redact_channel(c) for c in channels]})


@app.route('/api/notifications/channels', methods=['POST'])
@csrf_protect
@login_required
def api_notification_channels_create():
    data     = request.get_json(silent=True) or {}
    settings = load_settings()
    channel, err = _apply_channel_fields(data, _blank_channel(), True)
    if err:
        return jsonify({'ok': False, 'error': err}), 400
    channel['name'] = channel['name'] or channel['kind'].title()
    channels = list(settings.get('notification_channels', []))
    channels.append(channel)
    _save_channels(settings, channels)
    logger.info(f"Notification channel '{channel['name']}' ({channel['kind']}) created by {request.remote_addr}")
    return jsonify({'ok': True, 'channel': _redact_channel(_stored_channel(channel['id'], channel))})


@app.route('/api/notifications/channels/<channel_id>', methods=['PUT'])
@csrf_protect
@login_required
def api_notification_channels_update(channel_id):
    data     = request.get_json(silent=True) or {}
    settings = load_settings()
    channels = list(settings.get('notification_channels', []))
    idx = next((i for i, c in enumerate(channels) if c.get('id') == channel_id), None)
    if idx is None:
        return jsonify({'ok': False, 'error': gettext('Channel not found')}), 404
    channel, err = _apply_channel_fields(data, channels[idx], False)
    if err:
        return jsonify({'ok': False, 'error': err}), 400
    channel['id'] = channel_id
    channels[idx] = channel
    _save_channels(settings, channels)
    return jsonify({'ok': True, 'channel': _redact_channel(_stored_channel(channel_id, channel))})


@app.route('/api/notifications/channels/<channel_id>', methods=['DELETE'])
@csrf_protect
@login_required
def api_notification_channels_delete(channel_id):
    settings = load_settings()
    current  = settings.get('notification_channels', [])
    channels = [c for c in current if c.get('id') != channel_id]
    if len(channels) == len(current):
        return jsonify({'ok': False, 'error': gettext('Channel not found')}), 404
    _save_channels(settings, channels)
    logger.info(f"Notification channel {channel_id} deleted by {request.remote_addr}")
    return jsonify({'ok': True})


@app.route('/api/notifications/channels/<channel_id>/test', methods=['POST'])
@csrf_protect
@login_required
def api_notification_channels_test(channel_id):
    channels = load_settings().get('notification_channels', [])
    channel  = next((c for c in channels if c.get('id') == channel_id), None)
    if channel is None:
        return jsonify({'ok': False, 'error': gettext('Channel not found')}), 404
    missing = _notify_providers.missing_fields(channel)
    if missing:
        return jsonify({'ok': False, 'error': gettext('Channel is missing %(missing)s', missing=', '.join(missing))}), 400
    ts = time.strftime("%Y-%m-%d %H:%M:%S")
    ok, detail = _notify_providers.send(channel, 'info', 'Traefik Manager',
                                        'Traefik Manager test notification', ts)
    if not ok:
        return jsonify({'ok': False, 'error': detail[:200]})
    return jsonify({'ok': True, 'detail': detail[:200]})


def _tls_opt_sources(server):
    agent = _agent_by_id(server) if server else None
    if agent:
        cfgs = _agent_load_configs(agent)
        return [(name, cfg, name) for name, cfg in cfgs.items()], True
    out = []
    for p in env.refresh_config_paths():
        short = os.path.basename(p) if (env.MULTI_CONFIG or ACTIVE_CONFIG_DIR) else ''
        out.append((short, _load_config_display(p), p))
    return out, False


@app.route('/api/tls-options')
@login_required
def api_tls_options_list():
    opts = []
    sources, _is_agent = _tls_opt_sources(request.args.get('server', ''))
    for short, config, p in sources:
        for name, data in (config.get('tls') or {}).get('options', {}).items():
            data = data or {}
            buf = StringIO()
            yaml.dump({'tls': {'options': {name: data}}}, buf)
            ca = data.get('clientAuth') or {}
            opts.append({
                'name': name,
                'configFile': short,
                'configFilePath': p,
                'minVersion': data.get('minVersion', ''),
                'maxVersion': data.get('maxVersion', ''),
                'sniStrict': bool(data.get('sniStrict', False)),
                'cipherSuites': data.get('cipherSuites', []),
                'curvePreferences': data.get('curvePreferences', []),
                'alpnProtocols': data.get('alpnProtocols', []),
                'clientAuthType': ca.get('clientAuthType', ''),
                'clientAuthCAs': ca.get('caFiles', []),
                'yaml': buf.getvalue(),
            })
    return jsonify(opts)


def _uses_default_profile(router) -> bool:
    tls = router.get('tls') if isinstance(router, dict) else None
    if not isinstance(tls, dict):
        return bool(tls)
    return not tls.get('passthrough') and str(tls.get('options') or '').strip() in ('', 'default', 'default@file')


def _default_profile_question(profile, agent=None):
    configs = _agent_load_configs(agent).values() if agent else [load_config(p) for p in env.CONFIG_PATHS]
    routes  = {name for cfg in configs for scope in ('http', 'tcp')
               for name, router in _definition_section(cfg, scope, 'routers').items() if _uses_default_profile(router)}
    prefix  = f"agent_{agent['id']}::" if agent else ''
    for key, snap in (load_settings().get('disabled_routes') or {}).items():
        mine = key.startswith(prefix) if agent else not key.startswith('agent_')
        if mine and isinstance(snap, dict) and _uses_default_profile(snap.get('router')):
            routes.add(_disabled_router_name(key))
    auth = _cfg.as_dict(_cfg.as_dict(profile).get('clientAuth'))
    kind = str(auth.get('clientAuthType') or '')
    asks = kind != 'NoClientCert' if kind else bool(auth.get('caFiles'))
    if not routes and not asks:
        return None
    routes = sorted(routes)
    return jsonify({'ok': False, 'needsConfirm': True, 'inUseBy': routes, 'covers': routes, 'clientCertificates': asks,
                    'message': gettext('%(child)s is still used by %(users)s', child='default',
                                       users=_name_list(routes) if routes else 'Traefik')}), 409


def _tls_option_elsewhere(server, current, name):
    for _short, config, path in _tls_opt_sources(server)[0]:
        profile = _definition_section(config, 'tls', 'options').get(name) if path != current else None
        if profile is not None:
            return _tls_opts.plain_copy(profile)
    return None


@app.route('/api/tls-options', methods=['POST'])
@csrf_protect
@login_required
@_config_edit
def api_tls_options_save():
    data = request.get_json(silent=True) or {}
    name = data.get('name', '').strip()
    config_file = data.get('configFile', '').strip()
    if not name:
        return jsonify({'ok': False, 'message': gettext('Profile name is required')}), 400
    try:
        checked = _tp_tls.parse(data, {f: f for f in _tp_tls.FIELDS})
    except _tp_tls.Invalid as tls_err:
        return jsonify({'ok': False, 'message': _tp_tls_message(tls_err)}), 400
    ca_type = str(data.get('clientAuthType') or '').strip()
    if ca_type and ca_type not in _tls_opts.CLIENT_AUTH_TYPES:
        return jsonify({'ok': False, 'message': gettext('Unknown client auth type: %(value)s', value=ca_type[:80])}), 400
    server = _edit_agent_id()
    agent = _agent_by_id(server) if server else None
    if agent:
        cfgs = _agent_load_configs(agent)
        cfg_name = _agent_write_target(cfgs, config_file, next(iter(cfgs), 'dynamic.yml'))
        config = _agent_config_for_write(cfgs, cfg_name)
        target_path = None
    else:
        env.refresh_config_paths()
        target_path = _resolve_config_path(config_file) or env.CONFIG_PATH
        config = load_config(target_path)
    original = str(data.get('originalName') or '').strip()
    if 'originalName' in data and name != original and _entry_in_files(name, 'tls', 'options', agent, target_path):
        return jsonify({'ok': False, 'message': gettext('A TLS profile named %(name)s already exists', name=name)}), 409
    before = _definition_section(config, 'tls', 'options').get(original or name)
    if before is None and original:
        before = _tls_option_elsewhere(server, cfg_name if agent else target_path, original)
    if original == 'default' and name != original and before is not None and not data.get('force'):
        asked = _default_profile_question(before, agent)
        if asked:
            return asked
    try:
        opts = _tls_opts.edited(before, data, checked)
    except _tp_tls.Invalid as tls_err:
        return jsonify({'ok': False, 'message': _tp_tls_message(tls_err)}), 400
    if original and original != name:
        (config.get('tls') or {}).get('options', {}).pop(original, None)
        _retarget_tls_option(config, original, name)
    config.setdefault('tls', {}).setdefault('options', {})[name] = opts
    if agent:
        _agent_write_config(agent, cfg_name, config)
    else:
        create_backup(target_path)
        save_config(_strip_empty_sections(config), target_path)
        _register_config_path(target_path)
    if original and original != name:
        _cascade_across_configs(agent, lambda c: _retarget_tls_option(c, original, name),
                                already=cfg_name if agent else target_path)
    add_notification('success', _i18n.lazy_gettext("TLS profile '%(name)s' saved", name=name))
    return jsonify({'ok': True})


@app.route('/api/tls-options/<name>', methods=['DELETE'])
@csrf_protect
@login_required
@_config_edit
def api_tls_options_delete(name):
    config_file = request.args.get('configFile', '').strip()
    server = _edit_agent_id()
    agent = _agent_by_id(server) if server else None
    if agent:
        cfgs = _agent_load_configs(agent)
        cfg_name = _agent_write_target(cfgs, config_file, next(iter(cfgs), 'dynamic.yml'))
        config = cfgs.get(cfg_name, {})
        target_path = None
    else:
        env.refresh_config_paths()
        target_path = _resolve_config_path(config_file) or env.CONFIG_PATH
        config = load_config(target_path)
    tls_opts = (config.get('tls') or {}).get('options', {})
    if name not in tls_opts:
        return jsonify({'ok': False, 'message': gettext('Profile not found')}), 404
    _tls_all = (list(cfgs.values()) if agent else [load_config(_p) for _p in env.CONFIG_PATHS])
    _tls_users = _tls_option_routers_using(_tls_all, name, server if agent else '') if name != 'default' else []
    if name == 'default' and request.args.get('force', '').strip().lower() not in ('1', 'true', 'yes'):
        asked = _default_profile_question(tls_opts[name], agent)
        if asked:
            return asked
    if _tls_users:
        return jsonify({'ok': False,
                        'message': gettext('%(child)s is still used by %(users)s', child=name, users=_name_list(_tls_users)),
                        'inUseBy': _tls_users}), 409
    del tls_opts[name]
    if agent:
        _agent_write_config(agent, cfg_name, _strip_empty_sections(config))
    else:
        create_backup(target_path)
        save_config(_strip_empty_sections(config), target_path)
    add_notification('success', _i18n.lazy_gettext("TLS profile '%(name)s' deleted", name=name))
    return jsonify({'ok': True})


@app.route('/api/backups')
@login_required
def api_backups():
    return jsonify(list_backups())

@app.route('/api/restore/<filename>', methods=['POST'])
@limiter.limit("10 per minute")
@csrf_protect
@login_required
@_config_edit
def api_restore(filename):
    try:
        path = _validated_backup_path(filename)
        if os.path.islink(path) or not os.path.isfile(path):
            return jsonify({'error': gettext('Backup not found')}), 404
        stamped = re.match(r'^(.+)\.\d{8}_\d{6}\.bak$', filename)
        orig = stamped.group(1) if stamped else ''
        keys    = _back.config_keys()
        by_stem = [p for p in env.CONFIG_PATHS if _back.backup_stem(keys[p]) == orig]
        by_base = [p for p in env.CONFIG_PATHS if os.path.basename(p) == orig]
        if orig and not by_stem and len(by_base) > 1:
            return jsonify({'error': gettext('%(original)s matches more than one config file, so this backup cannot be restored safely', original=orig)}), 409
        target_path = (by_stem or by_base or [None])[0]
        if target_path is None:
            static_path = _get_static_config_path()
            if static_path and os.path.basename(static_path) == orig:
                target_path = static_path
        acme_target = None
        acme_key = None
        if target_path is None and orig:
            store_paths = _host_cert_manage_state()['paths']
            for store_path, key in _acme.backup_keys(store_paths).items():
                if key == orig:
                    acme_target, acme_key = store_path, key
                    break
            if acme_target is None and sum(1 for p in store_paths if os.path.basename(p) == orig) > 1:
                return jsonify({'error': gettext('%(original)s matches more than one certificate store, so this backup cannot be restored safely', original=orig)}), 409
        if acme_target:
            state = _host_cert_manage_state()
            if not state['available']:
                return jsonify({'error': state['reason'] or gettext('acme.json cannot be written here')}), 403
            with open(path, 'rb') as fh:
                body = fh.read()
            try:
                _acme.check(acme_target, body)
            except _acme.AcmeStoreError as e:
                return jsonify({'error': e.shown()}), 400
            taken, wait = _restart_take('host')
            if wait:
                return _restart_refused(wait)
            try:
                with _acme.store_lock():
                    current = _acme.snapshot(acme_target)
                    _acme.backup(acme_target, current, acme_key)
                    _acme.write_bytes_in_place(acme_target, body, restore=current)
                ok, err = trigger_traefik_restart()
            except BaseException:
                _restart_release(taken)
                raise
            if not ok:
                _restart_release(taken)
            logger.info(f"Restored: {filename} -> {acme_target}")
            add_notification('warning', _i18n.lazy_gettext('Certificate store restored: %(file)s', file=filename),
                             category='backup')
            return jsonify({'success': True, 'restarted': ok, 'restart_error': '' if ok else err})
        if target_path is None:
            return jsonify({'error': gettext('No config file matches %(filename)s', filename=repr(filename))}), 400
        real = os.path.realpath(target_path)
        if not _cfg.restorable(real, _settings.get_acme_json_paths()) or (os.path.islink(target_path) and not os.path.isfile(real)):
            logger.warning(f"Not restoring {filename}: {target_path} is a certificate store, a file of Traefik Manager or a link without a file")
            return jsonify({'error': gettext('Invalid config file')}), 400
        with open(path, 'rb') as fh:
            restored = fh.read()
        create_backup(target_path)
        with open(real, 'wb', opener=lambda p, flags: os.open(p, flags | os.O_NOFOLLOW, 0o666)) as fh:
            fh.write(restored)
        logger.info(f"Restored: {filename} → {target_path}")
        add_notification('warning', _i18n.lazy_gettext('Backup restored: %(file)s', file=filename), category='backup')
        return jsonify({'success': True})
    except _acme.AcmeStoreError as e:
        return jsonify({'error': e.shown()}), e.status
    except Exception as e:
        logger.exception("Restore error")
        return jsonify({'error': str(e)}), 500

@app.route('/api/backup/create', methods=['POST'])
@csrf_protect
@login_required
def api_backup_create():
    try:
        created = []
        for p in env.CONFIG_PATHS:
            dest = create_backup(p)
            if dest:
                created.append(os.path.basename(dest))
        if created:
            add_notification('success', _i18n.lazy_ngettext('Backup created (%(num)d file)',
                                                            'Backup created (%(num)d files)', len(created)),
                             category='backup')
            return jsonify({'success': True, 'names': created, 'count': len(created)})
        return jsonify({'error': gettext('No config files found to backup')}), 400
    except Exception as e:
        logger.exception("Backup create error")
        return jsonify({'error': str(e)}), 500

@app.route('/api/static/backup/create', methods=['POST'])
@csrf_protect
@login_required
def api_static_backup_create():
    path = _get_static_config_path()
    if not path:
        return jsonify({'error': gettext('STATIC_CONFIG_PATH not configured')}), 400
    try:
        dest = create_backup(path)
        if dest:
            add_notification('success', _i18n.lazy_gettext('Static config backup created'), category='backup')
            return jsonify({'success': True, 'name': os.path.basename(dest)})
        return jsonify({'error': gettext('Static config file not found')}), 400
    except Exception as e:
        logger.exception("Static backup create error")
        return jsonify({'error': str(e)}), 500

@app.route('/api/backup/static/create', methods=['POST'])
@csrf_protect
@login_required
def api_backup_static_create_alias():
    return api_static_backup_create()


@app.route('/api/backup/delete/<filename>', methods=['POST'])
@csrf_protect
@login_required
def api_backup_delete(filename):
    try:
        path = _validated_backup_path(filename)
        if os.path.lexists(path):
            os.remove(path)
        add_notification('warning', _i18n.lazy_gettext('Backup deleted: %(file)s', file=filename), category='backup')
        return jsonify({'success': True})
    except Exception as e:
        logger.exception("Backup delete error")
        return jsonify({'error': str(e)}), 500


def _redact_channels(channels) -> list:
    return [_redact_channel(c) for c in (channels or []) if isinstance(c, dict)]


def _channel_moved(new: dict, old: dict, url_kept: bool, secrets_kept: bool) -> bool:
    old_kind = str(old.get('kind', '')).strip().lower()
    new_kind = str(new.get('kind', '')).strip().lower()
    url_secret_kept = url_kept and old_kind in _CHANNEL_SECRET_URL_KINDS and bool(old.get('url'))
    if url_secret_kept and new_kind != old_kind:
        return True
    if not secrets_kept:
        return False
    if new_kind != old_kind:
        return True
    return new_kind in _CHANNEL_URL_KINDS and not _same_url(new.get('url', ''), old.get('url', ''))


def _merge_channel_secrets(incoming, existing):
    by_id = {str(c.get('id', '')): c for c in (existing or []) if isinstance(c, dict)}
    out   = []
    moved = False
    for item in (incoming or []):
        if not isinstance(item, dict):
            continue
        c   = dict(item)
        old = by_id.get(str(c.get('id', '')), {})
        url_kept = '***' in str(c.get('url', ''))
        if url_kept:
            if str(c.get('url', '')).strip() != _mask_channel_url(str(old.get('kind', '')), old.get('url', '')):
                moved = True
            c['url'] = old.get('url', '')
        kept = False
        for field in _CHANNEL_SECRETS:
            if str(c.get(field, '')) in ('', '***'):
                c[field] = old.get(field, '')
                kept = kept or bool(old.get(field))
        if old and _channel_moved(c, old, url_kept, kept):
            moved = True
        out.append(c)
    return out, moved


def _secret_moved(sent, stored_secret, new_destination, old_destination, same=None) -> bool:
    same = same or _same_url
    return (not sent and bool(stored_secret) and bool(str(new_destination or '').strip())
            and not same(new_destination, old_destination))


@app.route('/api/settings', methods=['GET'])
@login_required
def api_get_settings():
    s = load_settings()

    s.pop('password_hash', None)
    s.pop('oidc_client_secret', None)
    s.pop('webhook_password', None)
    s.pop('crowdsec_api_key', None)
    s.pop('crowdsec_machine_password', None)
    s.pop('traefik_api_password', None)
    s.pop('otp_secret', None)
    s.pop('agents', None)
    s.pop('api_keys', None)
    s.pop('api_key_hash', None)
    s.pop('admin_password_fp', None)
    s['traefik_api_password_set'] = bool(load_settings().get('traefik_api_password', ''))
    s['auth_enabled']             = _auth_enabled()
    s['oidc_active']            = _oidc_active()
    s['no_auth']                = not _auth_required()
    s['auth_external_ack']      = bool(s.get('auth_external_ack'))
    s['has_password']           = _has_password_set()
    s['auth_env_forced']        = os.environ.get('AUTH_ENABLED', '').strip().lower() in ('false', '0', 'no')
    s['oidc_client_secret_set'] = bool(load_settings().get('oidc_client_secret', ''))
    s['crowdsec_api_key_set']   = bool(_cs_api_key())
    s['crowdsec_machine_password_set'] = bool(_cs_machine_password())
    s['crowdsec_enabled']       = bool(_cs_lapi_url() and (_cs_api_key() or _cs_has_machine()))
    s['git_backup_token_set']   = bool(s.get('git_backup_token', ''))
    s.pop('git_backup_token', None)
    s['notification_channels'] = _redact_channels(s.get('notification_channels'))
    s['webhook_url']            = _mask_channel_url('generic', s.get('webhook_url', ''))
    for _k in _CREDENTIAL_URL_FIELDS:
        s[_k] = _mask_url_credentials(s.get(_k, ''))
    s['available_languages']    = _i18n.language_options()
    return jsonify(s)

@app.route('/api/settings', methods=['POST'])
@csrf_protect
@login_required
def api_save_settings():
    try:
        data        = request.get_json()
        domains_raw = data.get('domains', '')
        domains     = _cfg.parse_domains(domains_raw)
        if not domains:
            return jsonify({'error': gettext('At least one domain is required')}), 400
        cert_resolver   = str(data.get('cert_resolver', 'cloudflare')).strip()
        traefik_api_url = _safe_api_url(str(data.get('traefik_api_url', 'http://traefik:8080')))
        if not traefik_api_url:
            return jsonify({'error': gettext('Invalid traefik_api_url - must start with http:// or https://')}), 400
        acme_json_path    = str(data.get('acme_json_path', '')).strip()
        access_log_path   = str(data.get('access_log_path', '')).strip()
        static_config_path = str(data.get('static_config_path', '')).strip()
        _path_errors = {
            'static': lambda p: gettext('Static config path: %(problem)s', problem=p),
            'log':    lambda p: gettext('Access log path: %(problem)s', problem=p),
            'acme':   lambda p: gettext('acme.json path: %(problem)s', problem=p),
        }
        for _kind, _value in (('static', static_config_path), ('log', access_log_path),
                              ('acme', acme_json_path)):
            if _kind == 'log' and _value == load_settings().get('access_log_path'):
                continue
            _problem = _settings.saved_path_problem(_kind, _value)
            if _problem:
                return jsonify({'error': _path_errors[_kind](_i18n.shown(_problem))}), 400
        webhook_url          = str(data.get('webhook_url', '')).strip()
        webhook_type         = str(data.get('webhook_type', 'discord')).strip()
        webhook_username     = str(data.get('webhook_username', '')).strip()
        webhook_password     = str(data.get('webhook_password', ''))
        crowdsec_lapi_url    = str(data.get('crowdsec_lapi_url', '')).strip()
        crowdsec_api_key     = str(data.get('crowdsec_api_key', ''))
        crowdsec_alert_limit = str(data.get('crowdsec_alert_limit', '')).strip()
        if crowdsec_alert_limit:
            try:
                _lim = int(crowdsec_alert_limit)
                if _lim < 0 or _lim > 100000:
                    return jsonify({'error': gettext('Alert limit must be between 0 and 100000')}), 400
                crowdsec_alert_limit = str(_lim)
            except ValueError:
                return jsonify({'error': gettext('Alert limit must be a whole number')}), 400
        crowdsec_machine_id       = str(data.get('crowdsec_machine_id', '')).strip()
        crowdsec_machine_password = str(data.get('crowdsec_machine_password', ''))
        crowdsec_client_cert      = str(data.get('crowdsec_client_cert', '')).strip()
        crowdsec_client_key       = str(data.get('crowdsec_client_key', '')).strip()
        crowdsec_ca_cert          = str(data.get('crowdsec_ca_cert', '')).strip()
        traefik_api_user          = str(data.get('traefik_api_user', '')).strip()
        traefik_api_password      = str(data.get('traefik_api_password', ''))
        git_backup_enabled        = bool(data['git_backup_enabled'])        if 'git_backup_enabled'        in data else None
        git_backup_repo           = str(data['git_backup_repo']).strip()   if 'git_backup_repo'           in data else None
        if git_backup_repo and not _valid_git_url(git_backup_repo):
            return jsonify({'error': gettext('Invalid git repository URL - must start with https://, http://, ssh:// or git://')}), 400
        git_backup_branch         = (str(data['git_backup_branch']).strip() or 'main') if 'git_backup_branch' in data else None
        git_backup_username       = str(data['git_backup_username']).strip() if 'git_backup_username'      in data else None
        git_backup_token          = str(data.get('git_backup_token', ''))
        git_backup_commit_message = (str(data['git_backup_commit_message']).strip() or 'traefik-manager: {action} at {timestamp}') if 'git_backup_commit_message' in data else None
        git_backup_auto_push      = bool(data['git_backup_auto_push'])     if 'git_backup_auto_push'      in data else None
        backup_keep_count         = max(0, int(data['backup_keep_count'])) if str(data.get('backup_keep_count', '')).strip() != '' else None
        default_theme             = str(data['default_theme']).strip().lower() if 'default_theme' in data else None
        existing = load_settings()
        notification_channels = None
        if 'notification_channels' in data and isinstance(data['notification_channels'], list):
            notification_channels, moved = _merge_channel_secrets(data['notification_channels'],
                                                                  existing.get('notification_channels', []))
            if moved:
                return jsonify({'error': gettext('Re-enter the channel secrets when changing its URL or type')}), 400
        partial = False
        webhook_url, bad = _kept_url(webhook_url, existing.get('webhook_url', ''),
                                     _mask_channel_url('generic', existing.get('webhook_url', '')))
        partial = partial or bad
        traefik_api_url, bad = _kept_url(traefik_api_url, existing.get('traefik_api_url', ''),
                                         _mask_url_credentials(existing.get('traefik_api_url', '')))
        partial = partial or bad
        crowdsec_lapi_url, bad = _kept_url(crowdsec_lapi_url, existing.get('crowdsec_lapi_url', ''),
                                           _mask_url_credentials(existing.get('crowdsec_lapi_url', '')))
        partial = partial or bad
        if git_backup_repo is not None:
            git_backup_repo, bad = _kept_url(git_backup_repo, existing.get('git_backup_repo', ''),
                                             _mask_url_credentials(existing.get('git_backup_repo', '')))
            partial = partial or bad
        if partial:
            return jsonify({'error': gettext('Type the full URL, or leave the masked one unchanged')}), 400
        webhook_moved = (webhook_type.lower() != str(existing.get('webhook_type', '')).strip().lower()
                         or not _same_url(webhook_url, existing.get('webhook_url', '')))
        if not webhook_password and not webhook_moved:
            webhook_password = existing.get('webhook_password', '')
        env_lapi = os.environ.get('CROWDSEC_LAPI_URL', '').strip()
        new_lapi = crowdsec_lapi_url or env_lapi
        lapi_moved = bool(new_lapi) and not _same_url(new_lapi, _cs_lapi_url())
        to_env_lapi = bool(env_lapi) and _same_url(new_lapi, env_lapi)
        if lapi_moved and not to_env_lapi and (
                (not crowdsec_api_key and os.environ.get('CROWDSEC_API_KEY', '').strip())
                or (not crowdsec_machine_password and os.environ.get('CROWDSEC_MACHINE_PASSWORD', '').strip())):
            return jsonify({'error': gettext('Re-enter the CrowdSec credentials when changing the LAPI URL')}), 400
        if not crowdsec_api_key and not lapi_moved:
            crowdsec_api_key = existing.get('crowdsec_api_key', '')
        if not crowdsec_machine_password and not lapi_moved:
            crowdsec_machine_password = existing.get('crowdsec_machine_password', '')
        if not traefik_api_password:
            if (existing.get('traefik_api_password')
                    and not _same_api_origin(traefik_api_url, existing.get('traefik_api_url', ''))):
                return jsonify({'error': gettext('Re-enter the Traefik API password when changing the API URL')}), 400
            traefik_api_password = existing.get('traefik_api_password', '')
        repo_moved = (git_backup_repo is not None and bool(git_backup_repo)
                      and not _same_git_remote(git_backup_repo, existing.get('git_backup_repo', '')))
        if not git_backup_token and not repo_moved:
            git_backup_token = existing.get('git_backup_token', '')
        save_settings(domains, cert_resolver, traefik_api_url,
                      auth_enabled=existing['auth_enabled'],
                      password_hash=existing['password_hash'],
                      visible_tabs=existing['visible_tabs'],
                      acme_json_path=acme_json_path,
                      access_log_path=access_log_path,
                      static_config_path=static_config_path,
                      webhook_url=webhook_url,
                      webhook_type=webhook_type,
                      webhook_username=webhook_username,
                      webhook_password=webhook_password,
                      crowdsec_lapi_url=crowdsec_lapi_url,
                      crowdsec_api_key=crowdsec_api_key,
                      crowdsec_alert_limit=crowdsec_alert_limit,
                      crowdsec_machine_id=crowdsec_machine_id,
                      crowdsec_machine_password=crowdsec_machine_password,
                      crowdsec_client_cert=crowdsec_client_cert,
                      crowdsec_client_key=crowdsec_client_key,
                      crowdsec_ca_cert=crowdsec_ca_cert,
                      traefik_api_user=traefik_api_user,
                      traefik_api_password=traefik_api_password,
                      git_backup_enabled=git_backup_enabled,
                      git_backup_repo=git_backup_repo,
                      git_backup_branch=git_backup_branch,
                      git_backup_username=git_backup_username,
                      git_backup_token=git_backup_token,
                      git_backup_commit_message=git_backup_commit_message,
                      git_backup_auto_push=git_backup_auto_push,
                      backup_keep_count=backup_keep_count,
                      notification_channels=notification_channels,
                      default_theme=default_theme)
        result = load_settings()
        for _k in ('password_hash', 'oidc_client_secret', 'crowdsec_api_key',
                   'crowdsec_machine_password', 'traefik_api_password', 'git_backup_token',
                   'webhook_password', 'otp_secret', 'agents', 'api_keys', 'api_key_hash',
                   'admin_password_fp'):
            result.pop(_k, None)
        result['notification_channels'] = _redact_channels(result.get('notification_channels'))
        result['webhook_url'] = _mask_channel_url('generic', result.get('webhook_url', ''))
        for _k in _CREDENTIAL_URL_FIELDS:
            result[_k] = _mask_url_credentials(result.get(_k, ''))
        return jsonify({'success': True, 'settings': result})
    except Exception as e:
        logger.exception("Settings save error")
        return jsonify({'error': str(e)}), 500


@app.route('/api/settings/webhook-test', methods=['POST'])
@csrf_protect
@login_required
def api_webhook_test():
    data     = request.get_json(silent=True) or {}
    url      = str(data.get('url', '')).strip()
    wtype    = str(data.get('webhook_type', 'discord')).strip()
    username = str(data.get('username', '')).strip()
    password = str(data.get('password', ''))
    if '***' in url:
        stored = load_settings()
        saved_url = str(stored.get('webhook_url', '')).strip()
        url, bad = _kept_url(url, saved_url, _mask_channel_url('generic', saved_url))
        if bad:
            return jsonify({'ok': False, 'error': gettext('Type the full URL, or leave the masked one unchanged')}), 400
        if not password and wtype.lower() == str(stored.get('webhook_type', '')).strip().lower():
            password = str(stored.get('webhook_password', ''))
            username = username or str(stored.get('webhook_username', '')).strip()
    if not url or not url.startswith(('http://', 'https://')):
        return jsonify({'ok': False, 'error': gettext('Invalid URL')}), 400
    if not _ssrf_ok(url):
        return jsonify({'ok': False, 'error': gettext('Target address not allowed')}), 400
    ts = time.strftime("%Y-%m-%d %H:%M:%S")
    try:
        with _net_guard.guarded():
            _send_webhook(url, wtype, 'info', 'Traefik Manager webhook test', ts, username, password)
        return jsonify({'ok': True})
    except Exception as e:
        reason = str(_i18n.shown(_reach.failure_reason(e, url)))
        shown = _notify_providers.scrub({'kind': 'generic', 'url': url, 'password': password}, reason)
        return jsonify({'ok': False, 'error': shown[:120]})

@app.route('/api/settings/test-connection', methods=['POST'])
@csrf_protect
@login_required
def api_settings_test_connection():
    data    = request.get_json(silent=True) or {}
    raw_url = str(data.get('url', '')).strip()
    if '***' in raw_url:
        saved = load_settings().get('traefik_api_url', '')
        raw_url, bad = _kept_url(raw_url, saved, _mask_url_credentials(saved))
        if bad:
            return jsonify({'ok': False, 'error': gettext('Type the full URL, or leave the masked one unchanged')}), 400
    url     = _safe_api_url(raw_url)
    if not url:
        return jsonify({'ok': False, 'error': gettext('Invalid URL')}), 400
    if not _ssrf_ok(url):
        return jsonify({'ok': False, 'error': gettext('Target address not allowed')}), 400
    u = str(data.get('user', '')).strip()
    p = str(data.get('password', '')).strip()
    withheld = False
    if not p:
        stored = load_settings()
        if _same_api_origin(url, stored.get('traefik_api_url', '')):
            if not u:
                u = stored.get('traefik_api_user', '')
            p = stored.get('traefik_api_password', '')
        else:
            withheld = bool(stored.get('traefik_api_password'))
    auth = (u, p) if u and p else None
    userinfo = urlsplit(url).netloc.rpartition('@')[0]

    def clean(msg):
        return str(msg).replace(userinfo, '***') if userinfo else msg

    logger.info(f"Connection test to {_mask_url_credentials(url)!r} by {request.remote_addr}")
    try:
        resp = http_ua.guarded_get(f"{url}/api/version", timeout=4, auth=auth,
                                   verify=_traefik_verify(), allow_redirects=False)
        if resp.status_code == 200:
            info = resp.json()
            return jsonify({'ok': True, 'version': info.get('Version', '?')})
        if resp.status_code in (401, 403):
            if withheld:
                err = gettext('HTTP %(status_code)s - the saved password is only sent to the saved API URL, '
                              'enter it to test this one', status_code=resp.status_code)
            else:
                err = gettext('HTTP %(status_code)s - check the API username and password',
                              status_code=resp.status_code)
            return jsonify({'ok': False, 'error': err})
        return jsonify({'ok': False, 'error': gettext('HTTP %(status_code)s from %(url)s/api/version', status_code=resp.status_code, url=_mask_url_credentials(url))})
    except requests.exceptions.SSLError as e:
        return jsonify({'ok': False, 'error': clean(_traefik_api_unreachable_error(e, url))})
    except requests.exceptions.Timeout:
        return jsonify({'ok': False, 'error': gettext('Connection timed out - the API URL may be unreachable from the container')})
    except requests.exceptions.ConnectionError as e:
        return jsonify({'ok': False, 'error': clean(_traefik_api_unreachable_error(e, url))})
    except http_ua.CredentialEncodingError as e:
        return jsonify({'ok': False, 'error': _i18n.shown(_reach.failure_reason(e, url))})
    except Exception as e:
        return jsonify({'ok': False, 'error': clean(str(e))[:160]})


@app.route('/api/settings/tabs', methods=['POST'])
@csrf_protect
@login_required
def api_save_tabs():
    try:
        data     = request.get_json() or {}
        existing = load_settings()
        vt       = existing['visible_tabs'].copy()
        for t in OPTIONAL_TABS:
            if t in data:
                vt[t] = bool(data[t])
        save_settings(
            domains=existing['domains'],
            cert_resolver=existing['cert_resolver'],
            traefik_api_url=existing['traefik_api_url'],
            auth_enabled=existing['auth_enabled'],
            password_hash=existing['password_hash'],
            visible_tabs=vt,
        )
        logger.info(f"Tab visibility updated by {request.remote_addr}: {vt}")
        return jsonify({'success': True, 'visible_tabs': vt})
    except Exception as e:
        logger.exception("Tab settings save error")
        return jsonify({'error': str(e)}), 500


@app.route('/api/settings/ui', methods=['GET', 'POST'])
@csrf_protect
@login_required
def api_ui_prefs():
    existing = load_settings()
    if request.method == 'GET':
        steps, _err = _settings.parse_log_line_steps(existing.get('log_line_steps'))
        return jsonify({'ok': True, 'ui_prefs': existing.get('ui_prefs', {}),
                        'log_line_steps': steps or list(_settings.LOG_LINE_STEPS_DEFAULT)})
    data = request.get_json(silent=True) or {}
    incoming = data.get('ui_prefs', data)
    if not isinstance(incoming, dict):
        return jsonify({'ok': False, 'message': gettext('ui_prefs must be an object')}), 400
    merged = dict(existing.get('ui_prefs', {}))
    merged.update(_settings.sanitize_ui_prefs(incoming))
    update_settings(ui_prefs=merged)
    return jsonify({'ok': True, 'ui_prefs': merged})


@app.route('/api/settings/language', methods=['POST'])
@csrf_protect
@login_required
def api_save_language():
    try:
        data  = request.get_json(silent=True) or {}
        raw   = str(data.get('default_language', '')).strip()
        tag   = _i18n.normalize(raw)
        if raw and not tag:
            return jsonify({'success': False, 'error': gettext('Unknown language')}), 400
        update_settings(default_language=tag or '')
        return jsonify({'success': True, 'default_language': tag or ''})
    except Exception:
        logger.exception("Language save error")
        return jsonify({'success': False, 'error': gettext('Save failed')}), 500


@app.route('/api/settings/theme', methods=['POST'])
@csrf_protect
@login_required
def api_save_theme():
    try:
        data  = request.get_json(silent=True) or {}
        theme = str(data.get('default_theme', '')).strip().lower()
        if theme not in ('dark', 'light', 'system'):
            return jsonify({'success': False, 'error': gettext('Invalid theme')}), 400
        update_settings(default_theme=theme)
        return jsonify({'success': True, 'default_theme': theme})
    except Exception:
        logger.exception("Theme save error")
        return jsonify({'success': False, 'error': gettext('Save failed')}), 500


@app.route('/api/settings/geoip', methods=['POST'])
@csrf_protect
@login_required
def api_save_geoip():
    try:
        data     = request.get_json(silent=True) or {}
        existing = load_settings()
        enabled  = bool(data['geoip_enabled']) if 'geoip_enabled' in data else existing.get('geoip_enabled', False)
        db_path  = str(data.get('geoip_db_path', existing.get('geoip_db_path', ''))).strip()
        problem  = _settings.saved_path_problem('geoip', db_path) if db_path != existing.get('geoip_db_path', '') else ''
        if problem:
            return jsonify({'success': False, 'error': gettext('GeoIP database path: %(problem)s',
                                                               problem=_i18n.shown(problem))}), 400
        update_settings(geoip_enabled=enabled,
                        geoip_db_path=db_path)
        return jsonify({'success': True, 'status': _geoip_status()})
    except Exception:
        logger.exception("GeoIP settings save error")
        return jsonify({'success': False, 'error': gettext('Save failed')}), 500


@app.route('/api/routes/health')
@login_required
def api_routes_health():
    agent_id = request.args.get('agent_id', '').strip()
    if agent_id and not _agent_by_id(agent_id):
        return jsonify({'error': gettext('Agent not found')}), 404
    return jsonify(_rh.snapshot(agent_id or _monitor.HOST_SERVER))


@app.route('/api/settings/route-health', methods=['POST'])
@csrf_protect
@login_required
def api_save_route_health():
    data     = request.get_json(silent=True) or {}
    if not isinstance(data, dict):
        return jsonify({'error': gettext('Invalid request body')}), 400
    existing = load_settings()
    enabled  = bool(data['enabled']) if 'enabled' in data else existing.get('route_check_enabled', True)
    try:
        interval = int(data.get('interval', existing.get('route_check_interval', _rh.DEFAULT_INTERVAL)))
    except (TypeError, ValueError):
        return jsonify({'error': gettext('Interval must be a number of seconds')}), 400
    if interval not in _rh.INTERVALS:
        return jsonify({'error': gettext('Interval must be one of %(intervals)s seconds',
                                         intervals=', '.join(str(i) for i in _rh.INTERVALS))}), 400
    update_settings(route_check_enabled=enabled,
                    route_check_interval=interval)
    return jsonify({'ok': True, 'enabled': enabled, 'interval': interval})



@app.route('/api/settings/log-lines', methods=['POST'])
@csrf_protect
@login_required
def api_save_log_lines():
    data  = request.get_json(silent=True)
    if not isinstance(data, dict):
        data = {}
    steps, err = _settings.parse_log_line_steps(data.get('steps'))
    if not steps:
        if err == 'duplicate':
            msg = gettext('Each line count must be different')
        elif err == 'range':
            msg = gettext('Each line count must be a whole number from 1 to %(max)s', max=_settings.LOG_LINE_MAX)
        else:
            msg = gettext('Give %(count)s line counts', count=_settings.LOG_LINE_STEPS_COUNT)
        return jsonify({'ok': False, 'error': msg}), 400
    update_settings(log_line_steps=steps)
    return jsonify({'ok': True, 'steps': steps})

_CGNAT_NETWORK = ipaddress.ip_network('100.64.0.0/10')

def _classify_ip(ip: str) -> str:
    try:
        addr = ipaddress.ip_address((ip or '').strip())
    except ValueError:
        return 'unknown'
    if addr.is_loopback:
        return 'loopback'
    if addr.is_link_local:
        return 'link-local'
    if addr.version == 4 and addr in _CGNAT_NETWORK:
        return 'cgnat'
    if addr.is_private:
        return 'private'
    return 'public'


@app.route('/api/diagnostics/client-ip')
@login_required
def api_client_ip_diagnostic():
    orig        = request.environ.get('werkzeug.proxy_fix.orig') or {}
    socket_peer = orig.get('REMOTE_ADDR', '') or request.environ.get('REMOTE_ADDR', '') or ''
    headers     = {
        'X-Forwarded-For':   request.headers.get('X-Forwarded-For', ''),
        'X-Real-IP':         request.headers.get('X-Real-IP', ''),
        'CF-Connecting-IP':  request.headers.get('CF-Connecting-IP', ''),
        'X-Forwarded-Proto': request.headers.get('X-Forwarded-Proto', ''),
        'X-Forwarded-Host':  request.headers.get('X-Forwarded-Host', ''),
    }
    xff_chain = [p.strip() for p in headers['X-Forwarded-For'].split(',') if p.strip()]
    effective = request.remote_addr or ''
    seen      = [ip for ip in [effective, socket_peer, *xff_chain] if ip]
    classes   = {ip: _classify_ip(ip) for ip in seen}
    return jsonify({
        'effective_ip':        effective,
        'effective_class':     _classify_ip(effective),
        'socket_peer':         socket_peer,
        'socket_peer_class':   _classify_ip(socket_peer),
        'headers':             headers,
        'forwarded_for_chain': xff_chain,
        'proxy_hops':          PROXY_FIX_HOPS,
        'proxy_trusted':       env.peer_is_trusted(socket_peer),
        'trusted_proxies':     env.trusted_proxies_list(),
        'classes':             classes,
    })


@app.route('/api/settings/backup-retention', methods=['POST'])
@csrf_protect
@login_required
def api_save_backup_retention():
    try:
        data     = request.get_json() or {}
        keep     = max(0, int(data.get('backup_keep_count', 0)))
        update_settings(backup_keep_count=keep)
        return jsonify({'success': True, 'backup_keep_count': keep})
    except (ValueError, TypeError):
        return jsonify({'error': gettext('Invalid keep count')}), 400
    except Exception as e:
        logger.exception("Backup retention save error")
        return jsonify({'error': str(e)}), 500


@app.route('/api/settings/self-route', methods=['GET'])
@login_required
def api_get_self_route():
    settings = load_settings()
    sr = settings.get('self_route', {'domain': '', 'service_url': ''})
    default_ep = _best_entrypoint()
    if not sr.get('domain'):
        hostname = request.args.get('hostname', '').strip().lower()
        if hostname:
            found = _find_existing_self_route(hostname)
            if found:
                return jsonify({**found, 'default_entry_point': default_ep})
    return jsonify({**sr, 'default_entry_point': default_ep})

@app.route('/api/settings/self-route', methods=['POST'])
@csrf_protect
@login_required
def api_save_self_route():
    data = request.get_json(silent=True) or {}
    domain      = str(data.get('domain', '')).strip()
    service_url = str(data.get('service_url', '')).strip() or 'http://traefik-manager:5000'
    router_name = str(data.get('router_name', 'traefik-manager')).strip() or 'traefik-manager'
    entry_point = str(data.get('entry_point', '')).strip() or _best_entrypoint()
    settings = load_settings()
    if domain:
        _write_self_route(domain, service_url, settings.get('cert_resolver', 'cloudflare'), router_name, entry_point)
        sr = {'domain': domain, 'service_url': service_url, 'router_name': router_name, 'entry_point': entry_point}
    else:
        _delete_self_route()
        sr = {'domain': '', 'service_url': ''}
    update_settings(self_route=sr)
    return jsonify({'ok': True})


def _file_template_map(path):
    if path and os.path.exists(path):
        with open(path, 'r') as f:
            _, mapping = _sanitize_go_templates(f.read())
        return mapping
    return {}


def _parse_backends_json(raw):
    import json as _json
    if not raw:
        return None
    try:
        data = _json.loads(raw)
    except (ValueError, TypeError):
        return None
    return data if isinstance(data, dict) else None


def _clean_priority(value):
    try:
        n = int(value)
    except (TypeError, ValueError):
        return None
    return n if n != 0 else None


def _clean_duration(value):
    v = str(value or '').strip()
    if not v:
        return ''
    if v.isdigit():
        return v + 's'
    return v if re.match(r'^(\d+(ms|s|m|h))+$', v) else ''


_SCHEME_IN_HOST = re.compile(r'^(https?|h2c)://', re.I)


def _backend_servers(rows, key, scheme_default='http'):
    servers = []
    for row in rows if isinstance(rows, list) else []:
        if not isinstance(row, dict):
            continue
        host = str(row.get('host') or '').strip()
        if not host:
            continue
        port = str(row.get('port') or '').strip()
        if key == 'url':
            if _SCHEME_IN_HOST.match(host):
                servers.append({'url': host})
            else:
                scheme = str(row.get('scheme') or scheme_default).strip() or scheme_default
                servers.append({'url': f"{scheme}://{host}:{port}" if port else f"{scheme}://{host}"})
        else:
            servers.append({key: f"{host}:{port}" if port else host})
    return servers


def _sticky_block(sticky):
    if not isinstance(sticky, dict) or not sticky.get('enabled'):
        return None
    cookie = {}
    name = str(sticky.get('cookieName') or '').strip()
    if name:
        cookie['name'] = name
    if sticky.get('secure'):
        cookie['secure'] = True
    if sticky.get('httpOnly'):
        cookie['httpOnly'] = True
    return {'cookie': cookie}


_HC_DURATIONS = ('interval', 'unhealthyInterval', 'timeout')
_HC_TEXT      = ('scheme', 'mode', 'hostname', 'method')
_HC_KNOWN     = ('path', 'port', 'status', 'followRedirects', 'headers') + _HC_DURATIONS + _HC_TEXT


def _healthcheck_block(hc):
    if not isinstance(hc, dict) or not hc.get('enabled'):
        return None
    path = str(hc.get('path') or '').strip()
    block = {'path': path} if path else {}
    for field in _HC_DURATIONS:
        val = _clean_duration(hc.get(field))
        if val:
            block[field] = val
    for field in _HC_TEXT:
        val = str(hc.get(field) or '').strip()
        if val:
            block[field] = val
    for field in ('port', 'status'):
        val = str(hc.get(field) or '').strip()
        if val.isdigit():
            block[field] = int(val)
    if hc.get('followRedirects') is False:
        block['followRedirects'] = False
    headers = hc.get('headers')
    if isinstance(headers, dict):
        clean = {str(k).strip(): str(v) for k, v in headers.items() if str(k).strip()}
        if clean:
            block['headers'] = clean
    return block


_ROUTE_38_TIMEOUTS = {
    'router':  (('readTimeout', 'routerReadTimeout'), ('writeTimeout', 'routerWriteTimeout')),
    'backend': (('readTimeout', 'backendReadTimeout'), ('writeTimeout', 'backendWriteTimeout')),
}


def _duration_seconds(value) -> float:
    text = str(value)
    if text.isdigit():
        return float(text)
    units = {'ns': 1e-9, 'us': 1e-6, 'µs': 1e-6, 'ms': 1e-3, 's': 1, 'm': 60, 'h': 3600}
    return sum(float(n) * units[u] for n, _frac, u in re.findall(r'(\d+(\.\d+)?)(ns|us|µs|ms|s|m|h)', text))


def _route_38_from_form(form) -> tuple:
    out = {}
    for group, fields in _ROUTE_38_TIMEOUTS.items():
        if not any(field in form for _key, field in fields):
            continue
        values = {}
        for key, field in fields:
            raw = form.get(field, '').strip()
            if not raw:
                continue
            if not _is_valid_duration(raw):
                return {}, gettext('Invalid duration for %(yaml_key)s: %(value)s', yaml_key=key, value=repr(raw))
            values[key] = int(raw) if raw.isdigit() else raw
        out[group] = values
    router = out.get('router') or {}
    write  = _duration_seconds(router.get('writeTimeout', 0))
    if 'readTimeout' in router and 0 < write < _duration_seconds(router['readTimeout']):
        return {}, gettext('The read timeout of a router must not be longer than its write timeout')
    if 'peerCertSans' in form:
        sans = []
        for value in (line.strip() for line in form.get('peerCertSans', '').splitlines()):
            if not value:
                continue
            if ':' not in value and not _SNI_NAME_RE.match(value):
                return {}, gettext('Backend certificate names must be hostnames or URIs, got %(value)s', value=repr(value))
            sans.append({'type': 'URI' if ':' in value else 'DNSName', 'value': value})
        out['sans'] = sans
    return out, ''


_STATIC_TP_TLS_KEYS = {
    prefix: {'cipherSuites': f'{prefix}_cipher_suites', 'minVersion': f'{prefix}_min_version',
             'maxVersion': f'{prefix}_max_version', 'curvePreferences': f'{prefix}_curve_preferences'}
    for prefix in ('st', 'tcp_st')
}

_ROUTE_TP_TLS_KEYS = {'cipherSuites': 'stCipherSuites', 'minVersion': 'stMinVersion',
                      'maxVersion': 'stMaxVersion', 'curvePreferences': 'stCurvePreferences'}


def _tp_tls_message(err) -> str:
    if err.code == 'not_list':
        return gettext('%(field)s must be a list of names', field=err.field)
    if err.code == 'min_above_max':
        return gettext('The minimum TLS version must not be above the maximum TLS version')
    return gettext('Unknown value for %(field)s: %(value)s', field=err.field, value=repr(err.value))


def _tcp_tp_message(err) -> str:
    if err.code == 'passthrough':
        return gettext('Backend TLS cannot be used with TLS passthrough')
    if err.code == 'duration':
        return gettext('Invalid duration for %(yaml_key)s: %(value)s', yaml_key=err.field, value=repr(err.value))
    if err.code == 'sni':
        return gettext('Backend server name must be a hostname, got %(value)s', value=repr(err.value))
    if err.code == 'san':
        return gettext('Backend certificate names must be hostnames or URIs, got %(value)s', value=repr(err.value))
    if err.code == 'proxy':
        return gettext('PROXY protocol version must be 1 or 2, got %(value)s', value=repr(err.value))
    if err.code.startswith('tls_'):
        return _tp_tls_message(_tp_tls.Invalid(err.code[4:], err.field, err.value))
    return gettext('Invalid TCP transport setting')


def _apply_transport_38(transport: dict, fields: dict) -> None:
    if 'backend' in fields:
        timeouts = dict(_cfg.as_dict(transport.get('forwardingTimeouts')))
        for key, _field in _ROUTE_38_TIMEOUTS['backend']:
            if key in fields['backend']:
                timeouts[key] = fields['backend'][key]
            else:
                timeouts.pop(key, None)
        if timeouts:
            transport['forwardingTimeouts'] = timeouts
        else:
            transport.pop('forwardingTimeouts', None)
    if 'sans' in fields:
        if fields['sans']:
            transport['peerCertSANs'] = fields['sans']
        else:
            transport.pop('peerCertSANs', None)


def _with_streaming_timeouts(current, on: bool) -> dict:
    timeouts = dict(current) if isinstance(current, dict) else {}
    if on:
        timeouts.update(_rb.STREAMING_TIMEOUTS)
    elif _rb.is_streaming_timeouts(timeouts):
        for key in _rb.STREAMING_TIMEOUTS:
            timeouts.pop(key)
    return timeouts


def _headers_toggles_from_form(form) -> dict:
    perms = {}
    for feat in HEADERS_PRESET_FEATURES:
        val = form.get(f'hp_perm_{feat}', '')
        perms[feat] = val if val in ('self', 'all', 'block') else 'block'
    return {
        'perms': perms,
        'hsts': form.get('hp_hsts') == 'true',
        'nosniff': form.get('hp_nosniff') == 'true',
        'frameDeny': form.get('hp_frameDeny') == 'true',
        'referrer': (form.get('hp_referrer') or '').strip(),
    }


def _composite_children(svc_def) -> list:
    if not isinstance(svc_def, dict):
        return []
    names = []
    for key in ('weighted', 'highestRandomWeight'):
        block = svc_def.get(key)
        if isinstance(block, dict):
            for child in (block.get('services') or []):
                if isinstance(child, dict):
                    names.append(child.get('name', ''))
    mirroring = svc_def.get('mirroring')
    if isinstance(mirroring, dict):
        names.append(mirroring.get('service', ''))
        for mirror in (mirroring.get('mirrors') or []):
            if isinstance(mirror, dict):
                names.append(mirror.get('name', ''))
    failover = svc_def.get('failover')
    if isinstance(failover, dict):
        names.append(failover.get('service', ''))
        names.append(failover.get('fallback', ''))
    return [n for n in names if isinstance(n, str) and n]


def _service_in_disabled_snapshots(target: str, exclude_router: str, within: str = '', server=None) -> bool:
    try:
        disabled = load_settings().get('disabled_routes', {}) or {}
    except Exception:
        return False
    prefix = f'agent_{server}::' if server else ''
    for key, snap in disabled.items():
        key = str(key)
        if server is not None and not (key.startswith(prefix) if prefix else not key.startswith('agent_')):
            continue
        if not isinstance(snap, dict) or within and snap.get('protocol', 'http') != within:
            continue
        if _disabled_router_name(key[len(prefix):]) == exclude_router:
            continue
        router = snap.get('router')
        if isinstance(router, dict) and _svc_key(router.get('service', '')) == target:
            return True
        for child in _composite_children(snap.get('service')):
            if _svc_key(child) == target:
                return True
    return False


class _LazyConfigs:
    def __init__(self, loaders):
        self._loaders = list(loaders)
        self._loaded = []

    def __iter__(self):
        i = 0
        while True:
            if i < len(self._loaded):
                yield self._loaded[i]
            elif self._loaders:
                self._loaded.extend(self._loaders.pop(0)())
                continue
            else:
                return
            i += 1


def _other_configs(agent=None, current='', cache=None, overrides=None):
    overrides = overrides or {}
    if agent:
        def _agent_others():
            return [overrides.get(f, c) for f, c in _agent_load_configs(agent).items() if f != current]
        return _LazyConfigs([_agent_others])
    cache = {} if cache is None else cache
    moved = {os.path.realpath(k): v for k, v in overrides.items()}

    def _loader(p):
        def _load():
            if p not in cache:
                real = os.path.realpath(p)
                cache[p] = moved[real] if real in moved else load_config(p)
            return [cache[p]]
        return _load
    return _LazyConfigs(_loader(p) for p in env.CONFIG_PATHS if p != current)


def _rest_configs(agent=None, current='', overrides=None):
    if agent:
        return _other_configs(agent, current, overrides=overrides)
    here  = os.path.realpath(current)
    moved = {os.path.realpath(k): v for k, v in (overrides or {}).items()}
    paths = {os.path.realpath(p): p for p in reversed(env.CONFIG_PATHS) if os.path.realpath(p) != here}
    return _LazyConfigs((lambda real=real, p=p: [moved[real] if real in moved else load_config(p)]) for real, p in paths.items())


def _used_in_rest(rest, uses) -> bool:
    try:
        return any(uses(cfg) for cfg in rest)
    except _cfg.ConfigUnreadable:
        return True


def _links_transport(cfg, proto, name) -> bool:
    return any(_transport_name(s) == name for s in _definition_section(cfg, proto, 'services').values())


def _service_used_in(cfg: dict, target: str, exclude_router: str = '', middlewares: bool = True, within: str = '') -> bool:
    if middlewares and _svc_own.middlewares_using(cfg, target):
        return True
    for sec in (within,) if within else ROUTE_TYPES:
        sec_cfg = cfg.get(sec) or {}
        for rn, rd in (sec_cfg.get('routers') or {}).items():
            if (exclude_router and rn == exclude_router) or not isinstance(rd, dict):
                continue
            if _svc_key(rd.get('service', '')) == target:
                return True
        for sn, sd in (sec_cfg.get('services') or {}).items():
            if _svc_key(sn) == target:
                continue
            for child in _composite_children(sd):
                if _svc_key(child) == target:
                    return True
    return False


def _service_shared(config: dict, svc_name: str, exclude_router: str, others=(),
                    middlewares: bool = True, within: str = '', server=None) -> bool:
    target = _svc_key(svc_name)
    if _service_used_in(config, target, exclude_router, middlewares, within):
        return True
    if _service_in_disabled_snapshots(target, exclude_router, within, server):
        return True
    return any(_service_used_in(cfg, target, middlewares=middlewares, within=within) for cfg in others)


ROUTE_TYPES = ('http', 'tcp', 'udp')


def _route_type(sent) -> str:
    sent = str(sent or '').strip().lower()
    return sent if sent in ROUTE_TYPES else ''


def _types_of(name: str, configs) -> list:
    configs = list(configs)
    return [t for t in ROUTE_TYPES if any(name in _definition_section(c, t, 'routers') for c in configs)]


def _type_needed(name: str, types, field: str) -> dict:
    params = {'name': name, 'types': ', '.join(types).upper(), 'field': field}
    text   = _agent_err.MESSAGES['route_type_needed'](params)
    return {'ok': False, 'message': text, 'error': text, 'code': 'route_type_needed', 'params': params}


def _file_needed(name: str, files, field: str) -> dict:
    params = {'name': name, 'files': ', '.join(files), 'field': field}
    text   = _agent_err.MESSAGES['route_file_needed'](params)
    return {'ok': False, 'message': text, 'error': text, 'code': 'route_file_needed', 'params': params}


def _route_missing(name: str) -> dict:
    return {'ok': False, 'message': gettext('Route "%(plain_id)s" not found', plain_id=name)}


def _distinct(paths) -> list:
    seen = {}
    for path in paths:
        seen.setdefault(os.path.realpath(path), path)
    return list(seen.values())


def _host_files(name: str, there: bool = True) -> list:
    path = _resolve_config_path(name) if name else ''
    sent = name.strip()
    if not path:
        one = not ACTIVE_CONFIG_DIR and len(env.CONFIG_PATHS) == 1 and not _stored_scope(f'{sent}::')[0]
        return list(env.CONFIG_PATHS) if one else []
    found = _distinct(p for p in env.CONFIG_PATHS if p == path or sent != path and os.path.basename(p) == sent)
    return [p for p in found if os.path.lexists(p)] if there else found


def _file_label(path: str) -> str:
    name = os.path.basename(path)
    return path if sum(os.path.basename(p) == name for p in _distinct(env.CONFIG_PATHS)) > 1 else name


def _agent_files(configs, name: str) -> list:
    if not name:
        return list(configs)
    unread = getattr(configs, 'unreadable', {}).get(name)
    if unread is not None:
        raise unread
    name = _only_agent_file(configs, name)
    return [name] if name in configs else []


def _holding(files, name: str, types, configs=None) -> list:
    if configs is not None:
        return [f for f in files if set(_types_of(name, [configs[f]])) & set(types)]
    return [p for p in _distinct(files) if any(set(_types_of(name, [c])) & set(types) for c in _readable_configs([p]))]


def _readable_configs(paths) -> list:
    configs = []
    for path in paths:
        try:
            configs.append(load_config(path))
        except _cfg.ConfigUnreadable:
            continue
    return configs


def _saved_type(key: str) -> str:
    snap = (load_settings().get('disabled_routes') or {}).get(key)
    return str(snap.get('protocol', 'http')) if isinstance(snap, dict) else ''


def _transport_name(service) -> str:
    return str(_cfg.as_dict(_cfg.as_dict(service).get('loadBalancer')).get('serversTransport') or '')


class _MovedParts:
    def __init__(self, ledger, agent_id, own_key):
        self.ledger, self.agent_id, self.own_key = ledger, agent_id, own_key
        self.prefix = f'agent_{agent_id}::' if agent_id else ''
        self.kept, self.changed, self.left, self.own = [], False, None, set()

    def paused(self, proto):
        for key, snap in (load_settings().get('disabled_routes') or {}).items():
            mine = key.startswith(self.prefix) if self.prefix else not key.startswith('agent_')
            if mine and key != self.own_key and isinstance(snap, dict) and snap.get('protocol', 'http') == proto:
                yield _disabled_router_name(key[len(self.prefix):]), snap

    def uses_middleware(self, name, configs):
        def refers(entry):
            return any(_naming.refers_to(ref, name) for ref in _to_list(_cfg.as_dict(entry).get('middlewares')))
        return any(refers(snap.get('router')) for _, snap in self.paused('http')) or any(
            any(refers(r) for r in _definition_section(c, 'http', 'routers').values())
            or any(refers(_cfg.as_dict(m).get('chain')) for m in _definition_section(c, 'http', 'middlewares').values())
            for c in configs)

    def keeps_headers(self, name, config, route, rest):
        def refers(entry):
            return any(_naming.refers_to(ref, name) for ref in _to_list(_cfg.as_dict(entry).get('middlewares')))

        def uses(cfg, own=None):
            return any(refers(r) for n, r in _definition_section(cfg, 'http', 'routers').items() if n != own) \
                or any(refers(_cfg.as_dict(m).get('chain')) for m in _definition_section(cfg, 'http', 'middlewares').values())
        return name in _definition_section(config, 'http', 'middlewares') and (
            any(refers(snap.get('router')) for _, snap in self.paused('http')) or uses(config, route) or _used_in_rest(rest, uses))

    def uses_transport(self, proto, name, configs):
        return any(_transport_name(snap.get('service')) == name for _, snap in self.paused(proto)) or _used_in_rest(
            configs, lambda c: any(_transport_name(s) == name and (id(c), k) != self.left and (id(c), k) not in self.own
                                   for k, s in _definition_section(c, proto, 'services').items()))

    def service_taken(self, config, proto, service, own, rest, old=None, old_route=''):
        if service not in _definition_section(config, proto, 'services'):
            return False
        if _service_used_in(config, service, own, True, proto):
            return True
        if any(_svc_key(_cfg.as_dict(snap.get('router')).get('service', '')) == service for _, snap in self.paused(proto)):
            return True
        return _used_in_rest(rest, lambda c: service not in _definition_section(c, proto, 'services')
                             and _service_used_in(c, service, old_route if c is old else '', True, proto))

    def drop(self, config, proto, kind, name, key, used):
        if key not in self.ledger:
            return
        if used:
            self.kept.append((config, proto, kind, name))
            return
        entries = _definition_section(config, proto, kind)
        entries.pop(name, None)
        if not entries and kind in (config.get(proto) or {}):
            del config[proto][kind]
        del self.ledger[key]
        self.changed = True

    def drop_headers(self, config, route, configs):
        name = f'{route}-headers'
        used = name in _definition_section(config, 'http', 'middlewares') and self.uses_middleware(name, configs)
        self.drop(config, 'http', 'middlewares', name, self.prefix + name, used)

    def drop_transports(self, config, route, configs):
        name = f'{route}-transport'
        for proto, key in (('http', f'{self.prefix}tp::{name}'), ('tcp', _tcp_tp.ledger_key(name, self.agent_id))):
            named = route in _definition_section(config, proto, 'routers') or any(n == route for n, _ in self.paused(proto))
            if name in _definition_section(config, proto, 'serversTransports') and not named:
                self.drop(config, proto, 'serversTransports', name, key, self.uses_transport(proto, name, configs))

    def drop_replaced(self, config):
        for old, proto, kind, name in self.kept:
            if old is not config and name in _definition_section(config, proto, kind):
                entries = _definition_section(old, proto, kind)
                entries.pop(name, None)
                if not entries:
                    del old[proto][kind]


def _needed_elsewhere(rest, proto, service, target, replaced) -> bool:
    service = _svc_key(service)
    return _used_in_rest(rest, lambda c: service not in _definition_section(c, proto, 'services')
                         and _service_used_in(c, service, replaced if c is target else '', True, proto))


def _free_service(configs, proto, wanted, name):
    taken = {s for c in configs for s in _definition_section(c, proto, 'services')}
    service, n = wanted, 1
    while service in taken:
        service, n = f'{name}-service' if n == 1 else f'{name}-service-{n}', n + 1
    return service


def _stored_scope(key):
    owner, sep, rest = key.partition('::')
    if not sep or not owner.startswith('agent_') or owner.endswith(('.yml', '.yaml')):
        return '', key
    return owner[len('agent_'):], rest


def _stored_files(key, snap) -> list:
    rid, place = _stored_scope(key)[1], _cfg.as_dict(snap).get('configFile')
    place = place if isinstance(place, str) else ''
    return [rid.split('::', 1)[0], place] if '::' in rid else [place]


def _stored_routes(disabled, router_id, agent_id, here, chosen=False, shown=lambda file: False):
    exact = f'agent_{agent_id}::{router_id}' if agent_id else router_id
    owner = _stored_scope(exact)[0]
    if exact in disabled and (owner == agent_id or not _agent_by_id(owner)) \
            and (not chosen or any(here(f) or shown(f) for f in _stored_files(exact, disabled[exact]))):
        return [exact], True
    if owner != agent_id:
        return [], False
    plain = router_id.split('::', 1)[-1]
    return [key for key, snap in disabled.items() if _stored_scope(key)[0] == agent_id
            and _disabled_router_name(_stored_scope(key)[1]) == plain and here(_stored_files(key, snap)[0])], False


def _of_type(disabled, sent) -> dict:
    return {k: v for k, v in disabled.items() if not sent or isinstance(v, dict) and v.get('protocol', 'http') == sent}


def _stored_type(snap) -> str:
    kind = snap.get('protocol', 'http') if isinstance(snap, dict) else ''
    return kind if isinstance(kind, str) and kind else '?'


def _stored_in(file: str) -> list:
    return _host_files(file, there=False) if file else [env.CONFIG_PATH]


def _only_agent_file(configs, name: str) -> str:
    one = name and len(configs) == 1 and getattr(configs, 'single', None) is True
    return next(iter(configs)) if one else name


def _deletes_from(chosen, configs=None):
    def here(file):
        if not chosen or file == chosen:
            return True
        if configs is not None:
            return _only_agent_file(configs, file or 'dynamic.yml') == _only_agent_file(configs, chosen)
        return bool({os.path.realpath(p) for p in _stored_in(chosen)} & {os.path.realpath(p) for p in _stored_in(file)})
    return here


def _shown_as(chosen, configs=None):
    def shown(file):
        if not chosen:
            return False
        if configs is not None:
            return list(configs) == [chosen] and (file or 'dynamic.yml') != chosen
        only = env.CONFIG_PATHS
        return len(only) == 1 and only[0] in _host_files(chosen, there=False) and not _host_files(file)
    return shown


def _asked_file(own, chosen, configs=None):
    if not own or not chosen:
        return chosen or own, False
    if configs is not None:
        return chosen, _only_agent_file(configs, own) != _only_agent_file(configs, chosen)
    mine = {os.path.realpath(p) for p in _stored_in(own)}
    return chosen, not mine & {os.path.realpath(p) for p in _stored_in(chosen)}


def _sent_file(value):
    if value and not isinstance(value, str):
        return '', (jsonify({'ok': False, 'error': gettext('Invalid request body'), 'message': gettext('Invalid request body')}), 400)
    return (value or '').strip(), None


def _several_places(name, live, stored, configs=None, field='configFile'):
    places = {}
    for file in [*live, *stored]:
        if configs is not None:
            at = _only_agent_file(configs, file or 'dynamic.yml')
        else:
            at = os.path.realpath(next(iter(_stored_in(file)), file))
        places.setdefault(at, file or os.path.basename(at))
    return _file_needed(name, places.values(), field) if len(places) > 1 else None


def _bare_origin(name, file, proto, sent, configs, agent_id):
    disabled = load_settings().get('disabled_routes') or {}
    here     = _deletes_from(file, configs)
    shown    = _shown_as(file, configs)
    files    = _agent_files(configs, file) if configs is not None else _host_files(file) if file else env.CONFIG_PATHS
    rows, _  = _stored_routes(disabled, name, agent_id, here, bool(file), shown)
    if not sent:
        saved = {_stored_type(disabled[k]) for k in rows}
        types = [t for t in ROUTE_TYPES if t in saved or _holding(files, name, (t,), configs)]
        if not types:
            return (_stored_scope(rows[0])[1], '', None) if rows else (name, '', _not_there(name, configs, files))
        if proto not in types and len(types) > 1:
            return name, '', (_type_needed(name, types, 'originalProtocol'), 409)
        sent = proto if proto in types else types[0]
    live    = _holding(files, name, (sent,), configs)
    rows, _ = _stored_routes(_of_type(disabled, sent), name, agent_id, here, bool(file), shown)
    labels  = live if configs is not None else [_file_label(p) for p in live]
    if len(live) > 1:
        return name, '', (_file_needed(name, labels, 'originalConfigFile'), 409)
    several = _several_places(name, labels, [_stored_files(k, disabled[k])[0] for k in rows], configs, 'originalConfigFile')
    if several:
        return name, '', (several, 409)
    if live:
        return name, live[0], None
    return (_stored_scope(rows[0])[1], '', None) if rows else (name, '', _not_there(name, configs, files))


def _not_there(name, configs, files):
    for path in files if configs is None else []:
        load_config(path)
    for unread in getattr(configs, 'unreadable', {}).values():
        raise unread
    return _route_missing(name), 404


def _save_disabled_routes(settings, disabled):
    _save_edit_dicts(disabled_routes=disabled)


def _put_service_back(config: dict, proto: str, svc_name: str, svc) -> bool:
    if not svc:
        return False
    services = config.setdefault(proto, {}).setdefault('services', {})
    if svc_name in services:
        return False
    services[svc_name] = svc
    return True


def _seed_disabled_route(config: dict, snapshot: dict, name: str, agent=None) -> dict:
    proto    = snapshot.get('protocol', 'http')
    router   = snapshot.get('router')
    service  = snapshot.get('service')
    svc_name = _svc_key(router.get('service', '')) if isinstance(router, dict) else ''
    cf       = snapshot.get('configFile', '')
    svc_cf   = snapshot.get('serviceConfigFile', cf)
    block    = config.setdefault(proto, {})
    routers  = block.setdefault('routers', {})
    services = block.setdefault('services', {})
    seeded   = {'proto': proto, 'name': name, 'service': svc_name,
                'had_services': {p: set((config.get(p) or {}).get('services') or {})
                                 for p in ('http', 'tcp', 'udp')},
                'had_router': name in routers}
    if isinstance(router, dict):
        routers.setdefault(name, copy.deepcopy(router))
    elsewhere = False
    if svc_cf and svc_cf != cf and not agent:
        svc_path  = _resolve_config_path(svc_cf)
        svc_other = load_config(svc_path) if svc_path else {}
        elsewhere = svc_name in ((svc_other.get(proto) or {}).get('services') or {})
    if svc_name and isinstance(service, dict) and service and not elsewhere:
        services.setdefault(svc_name, copy.deepcopy(service))
    return seeded


def _clone_source_tls(route_id: str, proto: str, agent, config: dict, cfg_filename: str, src_file: str = '') -> dict:
    id_file, _, name = route_id.rpartition('::')
    key  = f"agent_{agent['id']}::{route_id}" if agent else route_id
    snap = load_settings().get('disabled_routes', {}).get(key)
    if isinstance(snap, dict) and snap.get('protocol', 'http') == proto:
        return _cfg.as_dict(_cfg.as_dict(snap.get('router')).get('tls'))

    def routers_of(cfg):
        return _cfg.as_dict(_cfg.as_dict(_cfg.as_dict(cfg).get(proto)).get('routers'))

    src_file = id_file or src_file
    routers  = {}
    if src_file and src_file != cfg_filename:
        if agent:
            cfgs    = _agent_load_configs(agent)
            routers = routers_of(cfgs.get(_agent_target_name(cfgs, src_file)))
        else:
            path    = _resolve_config_path(src_file)
            routers = routers_of(load_config(path)) if path else {}
    else:
        routers = routers_of(config)
        if not src_file and name not in routers:
            others  = _agent_load_configs(agent).values() if agent else map(load_config, env.CONFIG_PATHS)
            routers = next((r for r in map(routers_of, others) if name in r), {})
    return _cfg.as_dict(_cfg.as_dict(routers.get(name)).get('tls'))


def _take_disabled_route(config: dict, snapshot: dict, seeded: dict, proto: str, name: str,
                         service_name: str, config_file: str, others=()) -> dict:
    svc_key  = _svc_key(service_name)
    section  = config.get(proto) or {}
    router   = dict((section.get('routers') or {}).pop(name, {}))
    services = section.get('services') or {}
    same_svc = proto == seeded['proto'] and svc_key == seeded['service']
    service  = dict(services.get(svc_key) or {})
    if svc_key in services and (svc_key not in seeded['had_services'].get(proto, ())
                                or not _service_shared(config, svc_key, name, others)):
        del services[svc_key]
    old_section = config.get(seeded['proto']) or {}
    if not seeded['had_router']:
        (old_section.get('routers') or {}).pop(seeded['name'], None)
    if seeded['service'] not in seeded['had_services'].get(seeded['proto'], ()):
        (old_section.get('services') or {}).pop(seeded['service'], None)
    old_cf = snapshot.get('configFile', '')
    svc_cf = snapshot.get('serviceConfigFile', old_cf)
    if not service and same_svc:
        service = dict(snapshot.get('service') or {})
    return {'protocol': proto, 'router': router, 'service': service, 'configFile': config_file,
            'serviceConfigFile': svc_cf if same_svc and svc_cf != old_cf else config_file}


def _toggle_route(route_id: str, enable: bool, types=ROUTE_TYPES, files=(), chosen='') -> bool:
    settings = load_settings()
    disabled = settings.get('disabled_routes', {})
    rname = route_id.split('::', 1)[1] if '::' in route_id else route_id

    if enable:
        if route_id not in disabled:
            return True
        saved       = disabled.pop(route_id)
        proto       = saved.get('protocol', 'http')
        router      = saved.get('router', {})
        svc_name    = _svc_key(router.get('service', rname))
        svc         = saved.get('service', {})
        cf          = saved.get('configFile', '')
        svc_cf      = saved.get('serviceConfigFile', cf)
        def _resolve_or_fallback(f):
            p = _resolve_config_path(f)
            if not p and f:
                safe = f if f.endswith(('.yml', '.yaml')) else f + '.yml'
                candidate = os.path.join(os.path.dirname(env.CONFIG_PATH) or '.', safe)
                p = candidate if _is_safe_path(candidate) else env.CONFIG_PATH
            return p or env.CONFIG_PATH
        target_path = env.CONFIG_PATHS[0] if _shown_as(chosen)(cf) else _resolve_or_fallback(cf)
        config      = load_config(target_path)
        config.setdefault(proto, {}).setdefault('routers', {})[rname] = router
        if svc_cf == cf or not svc_cf:
            _put_service_back(config, proto, svc_name, svc)
            create_backup(target_path)
            save_config(_strip_empty_sections(config), target_path)
        else:
            create_backup(target_path)
            save_config(_strip_empty_sections(config), target_path)
            svc_path   = _resolve_or_fallback(svc_cf)
            svc_config = load_config(svc_path)
            if _put_service_back(svc_config, proto, svc_name, svc):
                create_backup(svc_path)
                save_config(_strip_empty_sections(svc_config), svc_path)
    else:
        proto        = None
        router       = None
        svc_name     = None
        svc          = None
        target_path  = None
        svc_path     = None
        svc_config   = None
        for p in files:
            config = load_config(p)
            for prot in types:
                routers = config.get(prot, {}).get('routers', {})
                if rname in routers:
                    proto       = prot
                    router      = dict(routers.pop(rname))
                    svc_name    = _svc_key(router.get('service', rname))
                    target_path = p
                    svc_config  = config
                    break
            if proto:
                break
        if proto is None:
            return True
        if route_id in disabled:
            return False
        writes = []
        _cache = {}
        others = _other_configs(current=target_path, cache=_cache)
        shared = _service_shared(svc_config, svc_name, rname, others)
        if shared:
            svc = dict(svc_config.get(proto, {}).get('services', {}).get(svc_name, {}))
        else:
            svc = dict(svc_config.get(proto, {}).get('services', {}).pop(svc_name, {}))
        if not svc:
            for p in env.CONFIG_PATHS:
                if p == target_path:
                    continue
                other = _cache[p] if p in _cache else load_config(p)
                if svc_name in other.get(proto, {}).get('services', {}):
                    svc_path = p
                    svc_map  = _file_template_map(p)
                    if shared:
                        svc = dict(other[proto]['services'][svc_name])
                    else:
                        svc = dict(other[proto]['services'].pop(svc_name))
                        writes.append((p, _cfg.render_config(_strip_empty_sections(other), p)))
                    svc = _restore_go_templates(svc, svc_map)
                    break
        _target_map = _file_template_map(target_path)
        router = _restore_go_templates(router, _target_map)
        if svc_path is None:
            svc = _restore_go_templates(svc, _target_map)
        cf = _file_label(target_path) if (env.MULTI_CONFIG or ACTIVE_CONFIG_DIR) else ''
        svc_cf = _file_label(svc_path) if svc_path and (env.MULTI_CONFIG or ACTIVE_CONFIG_DIR) else cf
        disabled[route_id] = {'protocol': proto, 'router': router, 'service': svc, 'configFile': cf, 'serviceConfigFile': svc_cf}
        writes.append((target_path, _cfg.render_config(_strip_empty_sections(svc_config), target_path)))
        for p, text in writes:
            create_backup(p)
            _cfg.write_config_text(text, p)

    _save_edit_dicts(disabled_routes=disabled)
    return True


def _self_route_service_name() -> str:
    try:
        return str((load_settings().get('self_route') or {}).get('router_name')
                   or 'traefik-manager')
    except Exception:
        return 'traefik-manager'


def _collect_file_services(configs):
    out = {'http': set(), 'tcp': set(), 'udp': set()}
    skip = _self_route_service_name()
    for cfg in configs:
        for sec in out:
            out[sec].update(k for k in ((cfg.get(sec) or {}).get('services') or {})
                            if isinstance(k, str) and k and k != skip)
    return {sec: sorted(names) for sec, names in out.items()}


@app.route('/api/routes')
@login_required
def api_routes():
    parsed = _rb.parse_config_files()
    apps, middlewares = _build_all_apps(include_external=False, live_tls=True, parsed=parsed)
    return jsonify({'apps': apps, 'middlewares': middlewares,
                    'configErrors': _cfg.parse_errors_from(parsed),
                    'services': _collect_file_services(_p.services_view() for _p in parsed)})


@app.route('/api/routes/all')
@login_required
def api_routes_all():
    parsed = _rb.parse_config_files()
    apps, middlewares = _build_all_apps(include_external=True, include_internal=True, parsed=parsed)
    services = _collect_file_services(_p.services_view() for _p in parsed)
    return jsonify({'apps': apps, 'middlewares': middlewares, 'services': services,
                    'configErrors': _cfg.parse_errors_from(parsed)})


@app.route('/api/configs')
@login_required
def api_configs():
    env.refresh_config_paths()
    return jsonify({
        'files': [{'label': os.path.basename(p), 'path': p} for p in env.CONFIG_PATHS],
        'configDirSet': bool(ACTIVE_CONFIG_DIR),
    })


def _load_groups_file():
    try:
        with open(GROUPS_CONFIG_FILE, 'r') as f:
            doc = SafeYAML(typ='safe').load(f) or {}
    except FileNotFoundError:
        return {}
    if not isinstance(doc, dict):
        raise ValueError('the dashboard file is not a map')
    return doc


def _read_groups_file():
    try:
        return _load_groups_file()
    except Exception:
        logger.exception("Failed to read dashboard config")
        return {}


def _keep_groups_file():
    kept = _noti._reserve_corrupt_name(GROUPS_CONFIG_FILE)
    try:
        try:
            os.replace(GROUPS_CONFIG_FILE, kept)
        except OSError as e:
            if e.errno not in (errno.EBUSY, errno.EXDEV):
                raise
            shutil.copyfile(GROUPS_CONFIG_FILE, kept)
    except OSError:
        os.unlink(kept)
        raise
    logger.error("The dashboard file could not be read; it was kept as %s and a new one started", kept)


def _groups_file_for_write():
    try:
        try:
            return _load_groups_file()
        except OSError:
            raise
        except Exception:
            _keep_groups_file()
            return {}
    except OSError as e:
        raise _cfg.ConfigUnreadable(GROUPS_CONFIG_FILE, e.strerror or type(e).__name__) from e


def _groups_scope_key(server):
    s = str(server or '').strip()
    return s if s and s != 'host' else ''


def _read_groups_config(server=''):
    data = _read_groups_file()
    key = _groups_scope_key(server)
    if key:
        data = ((data.get('servers') or {}).get(key)) or {}
    return {
        'custom_groups':   list(data.get('custom_groups', []) or []),
        'route_overrides': _sanitize_route_overrides(data.get('route_overrides', {}) or {}),
    }

def _sanitize_route_overrides(overrides):
    out = {}
    for rid, ov in (overrides or {}).items():
        if not isinstance(ov, dict):
            continue
        ov = dict(ov)
        url = str(ov.get('url') or '').strip()
        if not url or not url.lower().startswith(('http://', 'https://')):
            ov.pop('url', None)
        else:
            ov['url'] = url
        out[rid] = ov
    return out


def _write_groups_config(data, server=''):
    with _locks.file_lock(GROUPS_CONFIG_FILE):
        doc = _groups_file_for_write()
        scope = {
            'custom_groups':   list(data.get('custom_groups', []) or []),
            'route_overrides': _sanitize_route_overrides(data.get('route_overrides', {})),
        }
        key = _groups_scope_key(server)
        if key:
            servers = dict(doc.get('servers') or {})
            servers[key] = scope
            doc['servers'] = servers
        else:
            doc['custom_groups'] = scope['custom_groups']
            doc['route_overrides'] = scope['route_overrides']
        _y = _cfg.state_yaml()
        tmp = f"{GROUPS_CONFIG_FILE}.tmp.{os.getpid()}.{threading.get_ident()}"
        try:
            with _locks.open_new(tmp, 'w', instead_of=GROUPS_CONFIG_FILE) as f:
                _y.dump(doc, f)
            _cfg._replace_or_copy(tmp, GROUPS_CONFIG_FILE)
        finally:
            if os.path.exists(tmp):
                try:
                    os.unlink(tmp)
                except OSError:
                    pass

@app.route('/api/dashboard/config', methods=['GET'])
@login_required
def dashboard_config_get():
    cfg = _read_groups_config(request.args.get('server', ''))
    sr  = load_settings().get('self_route', {})
    cfg['tm_route_name'] = sr.get('router_name', 'traefik-manager') or 'traefik-manager'
    return jsonify(cfg)

@app.route('/api/dashboard/config', methods=['POST'])
@login_required
@csrf_protect
def dashboard_config_post():
    data = request.get_json() or {}
    _write_groups_config(data, data.get('server', '') or request.args.get('server', ''))
    return jsonify({'ok': True})

@app.route('/api/dashboard/icon/<slug>')
@login_required
def dashboard_icon(slug):
    slug = re.sub(r'[^a-z0-9-]', '', slug.lower())
    if not slug:
        return ('', 404)
    cache_path = os.path.join(GROUPS_CACHE_DIR, slug + '.png')
    miss_path  = os.path.join(GROUPS_CACHE_DIR, slug + '.404')
    if os.path.exists(cache_path):
        return send_file(cache_path, mimetype='image/png', max_age=86400, conditional=True)
    if os.path.exists(miss_path):
        return ('', 404)
    try:
        r = http_ua.get(f'https://cdn.jsdelivr.net/gh/selfhst/icons@main/png/{slug}.png', timeout=2)
        if r.status_code == 200 and 'image' in r.headers.get('content-type', ''):
            with open(cache_path, 'wb') as wf:
                wf.write(r.content)
            return send_file(cache_path, mimetype='image/png', max_age=86400, conditional=True)
        open(miss_path, 'w').close()
    except Exception:
        pass
    return ('', 404)


def _toggle_route_agent(agent: dict, agent_id: str, route_id: str, enable: bool, types=ROUTE_TYPES, files=(), chosen='') -> bool:
    settings = load_settings()
    disabled = dict(settings.get('disabled_routes', {}))
    rname    = route_id.split('::', 1)[1] if '::' in route_id else route_id
    store_key = f"agent_{agent_id}::{route_id}"
    if enable:
        if store_key not in disabled:
            return True
        saved    = disabled.pop(store_key)
        proto    = saved.get('protocol', 'http')
        router   = saved.get('router', {})
        svc_name = _svc_key(router.get('service', rname))
        svc      = saved.get('service', {})
        cf       = saved.get('configFile', 'dynamic.yml')
        all_cfgs = _agent_load_configs(agent)
        only     = next(iter(all_cfgs), '') if getattr(all_cfgs, 'single', False) is None and len(all_cfgs) == 1 else ''
        if only and cf not in ('', 'dynamic.yml', only) and chosen != only:
            raise _agen.AgentSingleFile(only)
        cf       = only or (chosen if _shown_as(chosen, all_cfgs)(cf) else _agent_target_name(all_cfgs, cf))
        config   = _agent_config_for_write(all_cfgs, cf)
        config.setdefault(proto, {}).setdefault('routers', {})[rname] = router
        _put_service_back(config, proto, svc_name, svc)
        _agent_write_config(agent, cf, config)
    else:
        all_cfgs = _agent_load_configs(agent)
        for fname, config in [(f, all_cfgs[f]) for f in files if f in all_cfgs]:
            for prot in types:
                routers = config.get(prot, {}).get('routers', {})
                if rname in routers:
                    if store_key in disabled:
                        return False
                    router   = dict(routers.pop(rname))
                    svc_name = _svc_key(router.get('service', rname))
                    others = [c for f, c in all_cfgs.items() if f != fname]
                    if _service_shared(config, svc_name, rname, others):
                        svc = dict(config.get(prot, {}).get('services', {}).get(svc_name, {}))
                    else:
                        svc = dict(config.get(prot, {}).get('services', {}).pop(svc_name, {}))
                    disabled[store_key] = {'protocol': prot, 'router': router, 'service': svc, 'configFile': fname}
                    _agent_write_config(agent, fname, config)
                    break
            else:
                continue
            break
        else:
            return True
    _save_edit_dicts(disabled_routes=disabled)
    return True


def _on_in_file(name, own, chosen, sent, configs):
    file, clash = _asked_file(own, chosen, configs)
    files = [] if clash else _agent_files(configs, file) if configs is not None else _host_files(file)
    types = _types_of(name, [configs[f] for f in files] if configs is not None else [load_config(p) for p in files])
    on    = sent in types if sent else bool(types)
    return ({'ok': True}, 200) if on else (_route_missing(name), 404)


def _enable_key(route_id, sent, agent, agent_id, chosen=''):
    disabled = load_settings().get('disabled_routes') or {}
    owner    = agent_id if agent else ''
    key      = f'agent_{agent_id}::{route_id}' if agent else route_id
    file, _, name = route_id.partition('::') if '::' in route_id else ('', '', route_id)
    if _stored_scope(key)[0] != owner:
        return route_id, (_route_missing(name), 404)
    if key in disabled and not chosen:
        return route_id, None
    configs = _agent_load_configs(agent) if agent and (file or chosen) else None
    here    = (lambda f: f == chosen) if agent and chosen else _deletes_from(chosen)
    if key in disabled:
        shown = _shown_as(chosen, configs)
        if any(here(f) or shown(f) for f in _stored_files(key, disabled[key])):
            return route_id, None
    if file and (chosen or key in disabled):
        return route_id, (_route_missing(name), 404) if key in disabled else _on_in_file(name, file, chosen, sent, configs)
    if file:
        files = _agent_files(configs, file) if agent else _host_files(file)
        for path in [] if agent else files:
            load_config(path)
        return route_id, None if files else (_route_missing(name), 404)
    others  = {k: v for k, v in _of_type(disabled, sent).items() if k != key}
    rows, _ = _stored_routes(others, route_id, owner, here)
    types   = list(dict.fromkeys(_stored_type(disabled[k]) for k in rows))
    if len(types) > 1:
        return route_id, (_type_needed(name, types, 'protocol'), 409)
    if len(rows) > 1:
        return route_id, (_file_needed(name, [_stored_files(k, disabled[k])[0] for k in rows], 'configFile'), 409)
    if chosen and not rows:
        return route_id, _on_in_file(name, '', chosen, sent, configs)
    return _stored_scope(rows[0])[1] if rows else route_id, None


def _off_already(key, name, sent, owner, chosen, configs):
    row   = (load_settings().get('disabled_routes') or {}).get(key)
    saved = _saved_type(key)
    here  = (lambda f: f == chosen) if configs is not None else _deletes_from(chosen)
    shown = _shown_as(chosen, configs)
    kept  = not chosen or row is None or any(here(f) or shown(f) for f in _stored_files(key, row))
    off   = kept and saved and saved == (sent or saved) and _stored_scope(key)[0] == owner
    return ({'ok': True}, 200) if off else (_route_missing(name), 404)


def _toggle_types(route_id, enable, sent, agent, agent_id, chosen=''):
    file, _, name = route_id.partition('::') if '::' in route_id else ('', '', route_id)
    key   = f'agent_{agent_id}::{route_id}' if agent else route_id
    owner = agent_id if agent else ''
    saved = _saved_type(key)
    if enable and (not sent or saved == sent):
        return ROUTE_TYPES, (), None
    configs = _agent_load_configs(agent) if agent else None
    if enable:
        files = list(configs) if agent else env.CONFIG_PATHS
    else:
        file, clash = _asked_file(file, chosen, configs)
        if clash:
            return (), (), (_route_missing(name), 404)
        files = _agent_files(configs, file) if agent else _host_files(file) if file else env.CONFIG_PATHS
        if not files:
            return (), (), _off_already(key, name, sent, owner, chosen, configs)
    if agent:
        found = [configs[f] for f in files]
    else:
        found = [load_config(p) for p in files] if sent else _readable_configs(files)
    types = _types_of(name, found)
    if chosen and not enable and (sent not in types if sent else not types):
        return (), (), _off_already(key, name, sent, owner, chosen, configs)
    if sent and (sent not in types or enable):
        if sent in types or saved == sent:
            return (), (), ({'ok': True}, 200)
        return (), (), (_route_missing(name), 404)
    if len(types) > 1 and not sent:
        return (), (), (_type_needed(name, types, 'protocol'), 409)
    types = (sent,) if sent else ROUTE_TYPES
    live  = _holding(files, name, types, configs)
    if len(live) > 1:
        return (), (), (_file_needed(name, live if agent else [_file_label(p) for p in live], 'configFile'), 409)
    return types, files, None


@app.route('/api/routes/<path:route_id>/toggle', methods=['POST'])
@csrf_protect
@login_required
@_config_edit
def api_toggle_route(route_id):
    body     = request.get_json(force=True, silent=True) or {}
    enable   = body.get('enable', True)
    agent_id = _edit_agent_id()
    agent    = _agent_by_id(agent_id) if agent_id else None
    try:
        sent = _route_type(body.get('protocol'))
        told = None
        chosen, refused = _sent_file(body.get('configFile'))
        if refused:
            return refused
        if enable:
            route_id, told = _enable_key(route_id, sent, agent, agent_id, chosen)
        if not told:
            types, files, told = _toggle_types(route_id, bool(enable), sent, agent, agent_id, chosen)
        if told:
            return jsonify(told[0]), told[1]
        saved = (load_settings().get('disabled_routes') or {}).get(f"agent_{agent_id}::{route_id}" if agent else route_id)
        rname = route_id.split('::', 1)[1] if '::' in route_id else route_id
        taken = enable and isinstance(saved, dict) and _entry_in_files(rname, saved.get('protocol', 'http'), 'routers', agent)
        if not taken:
            taken = not (_toggle_route_agent(agent, agent_id, route_id, bool(enable), types, files, chosen) if agent
                         else _toggle_route(route_id, bool(enable), types, files, chosen))
        if taken:
            msg = gettext('A route named %(name)s already exists', name=rname)
            return jsonify({'ok': False, 'error': msg, 'message': msg}), 409
        if agent:
            threading.Thread(target=lambda: _git_push_agent_if_enabled(agent, 'route toggle'), daemon=True).start()
        else:
            threading.Thread(target=lambda: _git_push_if_enabled('route toggle'), daemon=True).start()
        return jsonify({'ok': True})
    except _cfg.ConfigUnreadable as e:
        return jsonify({'ok': False, 'message': e.message}), 409
    except Exception as e:
        logger.error(f"Toggle route error: {e}")
        return jsonify({'ok': False, 'message': str(e)}), 500


def _route_transport_name(svc):
    lb = svc.get('loadBalancer') if isinstance(svc, dict) else None
    return str(lb.get('serversTransport') or '') if isinstance(lb, dict) else ''


def _local_middleware_names(router):
    names = []
    for raw in _to_list(router.get('middlewares')):
        name = str(raw or '')
        provider = name.split('@', 1)[1] if '@' in name else ''
        if provider and provider != 'file':
            continue
        short = name.split('@', 1)[0]
        if short and short not in names:
            names.append(short)
    return names


def _definition_section(config, scope, kind):
    if not isinstance(config, dict):
        return {}
    section = config.get(scope)
    if not isinstance(section, dict):
        return {}
    holder = section.get(kind)
    return holder if isinstance(holder, dict) else {}


def _route_dependency_names(proto, router, svc):
    wanted = []
    transport = _route_transport_name(svc)
    if transport:
        wanted.append((proto, 'serversTransports', transport))
    for name in _local_middleware_names(router):
        wanted.append((proto, 'middlewares', name))
    tls = router.get('tls')
    option = str((tls or {}).get('options') or '') if isinstance(tls, dict) else ''
    option = option.split('@', 1)[0]
    if option:
        wanted.append(('tls', 'options', option))
    return wanted


def _find_definition(scope, kind, name, own_config, own_path):
    defined = _definition_section(own_config, scope, kind).get(name)
    if defined is not None:
        return defined, own_path
    for path in env.CONFIG_PATHS:
        if own_path and os.path.abspath(path) == os.path.abspath(own_path):
            continue
        try:
            other = load_config(path)
        except Exception:
            logger.debug(f"Cannot read {path} while locating {kind}/{name}", exc_info=True)
            continue
        defined = _definition_section(other, scope, kind).get(name)
        if defined is not None:
            return defined, path
    return None, None


def _add_route_dependencies(out, config, proto, router, svc, own_path=None):
    origins = {}
    for scope, kind, name in _route_dependency_names(proto, router, svc):
        defined, path = _find_definition(scope, kind, name, config, own_path)
        if defined is None:
            continue
        out.setdefault(scope, {}).setdefault(kind, {})[name] = dict(defined)
        origins.setdefault(scope, {}).setdefault(kind, {})[name] = os.path.basename(path)
    return origins


def _plain_value(value, templates=None):
    if isinstance(value, dict):
        return {str(k): _plain_value(v, templates) for k, v in value.items()}
    if isinstance(value, (list, tuple)):
        return [_plain_value(v, templates) for v in value]
    if isinstance(value, str) and templates:
        for placeholder, original in templates.items():
            value = value.replace(placeholder, original)
    return value


_ELSEWHERE_MESSAGES = {
    'readonly': lambda name, where: gettext(
        '%(name)s is defined in %(file)s, which is read-only here.', name=name, file=where),
    'stale': lambda where: gettext(
        '%(file)s changed on disk since this editor opened. Reopen it and make the change again.',
        file=where),
    'renamed': lambda name, where: gettext(
        'Renaming %(name)s here would leave it behind in %(file)s. Rename it on the Middlewares tab.',
        name=name, file=where),
}


def _dependency_scopes(data):
    for proto in ('http', 'tcp', 'udp'):
        for kind in ('serversTransports', 'middlewares'):
            if _definition_section(data, proto, kind):
                yield proto, kind
    if _definition_section(data, 'tls', 'options'):
        yield 'tls', 'options'


def _sections_defined_elsewhere(new_data, config, target_path, user_map):
    unchanged, changed = [], []
    for scope, kind in _dependency_scopes(new_data):
        for name, edited in _definition_section(new_data, scope, kind).items():
            defined, path = _find_definition(scope, kind, name, config, target_path)
            if path is None or os.path.abspath(path) == os.path.abspath(target_path):
                continue
            with open(path, 'r') as f:
                _, their_map = _sanitize_go_templates(f.read())
            here = _plain_value(edited, user_map)
            there = _plain_value(defined, their_map)
            (unchanged if here == there else changed).append(
                {'scope': scope, 'kind': kind, 'name': name, 'path': path,
                 'file': os.path.basename(path), 'value': edited})
    return unchanged, changed


_MISSING_REFERENCE_MESSAGES = {
    'middlewares': lambda name: gettext(
        'The middleware %(name)s is not defined anywhere. Create it first, or correct the name.',
        name=name),
    'services': lambda name: gettext(
        'The service %(name)s is not defined anywhere. Create it first, or correct the name.',
        name=name),
    'serversTransports': lambda name: gettext(
        'The serversTransport %(name)s is not defined anywhere. Create it first, or correct the name.',
        name=name),
    'options': lambda name: gettext(
        'The TLS options %(name)s are not defined anywhere. Create them first, or correct the name.',
        name=name),
}


def _file_reference(raw):
    name = str(raw or '').strip()
    if '@' not in name:
        return name
    short, provider = name.split('@', 1)
    return short if provider == 'file' else ''


def _reference_exists(new_data, config, target_path, scope, kind, name):
    if name in _definition_section(new_data, scope, kind):
        return True
    _defined, path = _find_definition(scope, kind, name, config, target_path)
    return path is not None


def _missing_route_references(new_data, config, target_path, untouched=()):
    missing = []
    skip = {(c['scope'], c['kind'], c['name']) for c in untouched}

    def check(scope, kind, raw):
        name = _file_reference(raw)
        if not name or (kind == 'options' and name == 'default'):
            return
        if not _reference_exists(new_data, config, target_path, scope, kind, name):
            if (kind, name) not in missing:
                missing.append((kind, name))

    for proto in ('http', 'tcp', 'udp'):
        for rname, router in _definition_section(new_data, proto, 'routers').items():
            if not isinstance(router, dict):
                continue
            for raw in _to_list(router.get('middlewares')):
                check(proto, 'middlewares', raw)
            check(proto, 'services', router.get('service', rname))
            tls = router.get('tls')
            if isinstance(tls, dict):
                check('tls', 'options', tls.get('options'))
        for svc in _definition_section(new_data, proto, 'services').values():
            check(proto, 'serversTransports', _route_transport_name(svc))
        for mw_name, mw in _definition_section(new_data, proto, 'middlewares').items():
            if not isinstance(mw, dict) or (proto, 'middlewares', mw_name) in skip:
                continue
            chain = mw.get('chain')
            if isinstance(chain, dict):
                for raw in _to_list(chain.get('middlewares')):
                    check(proto, 'middlewares', raw)
            for block in _svc_own.middleware_service_refs(mw):
                check(proto, 'services', block['service'])
    return missing


def _definition_reference_warnings(out, origins, config, target_path):
    warnings = []
    for proto in ('http', 'tcp', 'udp'):
        where = (origins.get(proto) or {}).get('middlewares') or {}
        for name, mw in _definition_section(out, proto, 'middlewares').items():
            if not isinstance(mw, dict):
                continue
            refs = []
            chain = mw.get('chain')
            if isinstance(chain, dict):
                refs += [(proto, 'middlewares', r) for r in _to_list(chain.get('middlewares'))]
            refs += [(proto, 'services', block['service']) for block in _svc_own.middleware_service_refs(mw)]
            for scope, kind, raw in refs:
                missing = _file_reference(raw)
                if not missing or _reference_exists(out, config, target_path, scope, kind, missing):
                    continue
                warnings.append({'name': name, 'kind': kind, 'missing': missing,
                                 'file': where.get(name, os.path.basename(target_path))})
    return warnings


def _file_fingerprint(path):
    try:
        with open(path, 'rb') as f:
            return hashlib.sha256(f.read()).hexdigest()[:16]
    except OSError:
        return ''


def _route_dependency_fingerprints(origins, own_path):
    prints = {os.path.basename(own_path): _file_fingerprint(own_path)}
    for kinds in origins.values():
        for names in kinds.values():
            for where in names.values():
                if where in prints:
                    continue
                for path in env.CONFIG_PATHS:
                    if os.path.basename(path) == where:
                        prints[where] = _file_fingerprint(path)
                        break
    return prints


def _routes_using(scope, kind, name):
    users = []
    services = set()
    if kind == 'serversTransports':
        for path in env.CONFIG_PATHS:
            try:
                cfg = load_config(path)
            except Exception:
                continue
            for svc_name, svc in _definition_section(cfg, scope, 'services').items():
                if _route_transport_name(svc) == name:
                    services.add(str(svc_name))
    for path in env.CONFIG_PATHS:
        try:
            cfg = load_config(path)
        except Exception:
            continue
        for proto in ('http', 'tcp', 'udp'):
            if kind != 'options' and proto != scope:
                continue
            for rname, router in _definition_section(cfg, proto, 'routers').items():
                if not isinstance(router, dict):
                    continue
                if kind == 'middlewares':
                    hit = name in _local_middleware_names(router)
                elif kind == 'serversTransports':
                    hit = _svc_key(router.get('service', rname)) in services
                else:
                    tls = router.get('tls')
                    option = str((tls or {}).get('options') or '') if isinstance(tls, dict) else ''
                    hit = option.split('@', 1)[0] == name
                if hit:
                    users.append(str(rname))
    return sorted(set(users))


def _shared_change_prompt(changes):
    out = []
    for change in changes:
        routes = _routes_using(change['scope'], change['kind'], change['name'])
        out.append({'name': change['name'], 'kind': change['kind'], 'file': change['file'],
                    'usedBy': {'count': len(routes), 'routes': routes[:3]}})
    return out


def _atomic_write(path, text):
    tmp = f"{path}.tmp.{os.getpid()}.{threading.get_ident()}"
    try:
        with _locks.open_new(tmp, 'w', instead_of=path) as f:
            f.write(text)
            f.flush()
            os.fsync(f.fileno())
        _cfg._replace_or_copy(tmp, path)
    finally:
        try:
            os.unlink(tmp)
        except OSError:
            pass


def _renamed_copy(new_data, config, target_path, route_name, user_map):
    for proto in ('http', 'tcp'):
        old_routers = _definition_section(config, proto, 'routers')
        for name, new_router in _definition_section(new_data, proto, 'routers').items():
            old_router = old_routers.get(name)
            if not isinstance(old_router, dict) or not isinstance(new_router, dict):
                continue
            old_svc = _definition_section(config, proto, 'services').get(
                _svc_key(old_router.get('service', name)))
            new_svc = _definition_section(new_data, proto, 'services').get(
                _svc_key(new_router.get('service', name)))
            kept = set(_route_dependency_names(proto, new_router, new_svc))
            for scope, kind, dropped in _route_dependency_names(proto, old_router, old_svc):
                if (scope, kind, dropped) in kept or kind not in ('middlewares', 'serversTransports'):
                    continue
                old_body, old_path = _find_definition(scope, kind, dropped, config, target_path)
                if old_body is None:
                    continue
                with open(old_path, 'r') as f:
                    _, old_map = _sanitize_go_templates(f.read())
                for candidate, body in _definition_section(new_data, scope, kind).items():
                    if candidate == dropped:
                        continue
                    _found, where = _find_definition(scope, kind, candidate, config, target_path)
                    if where is not None:
                        continue
                    if _plain_value(body, user_map) != _plain_value(old_body, old_map):
                        continue
                    others = [r for r in _routes_using(scope, kind, dropped) if r != route_name]
                    return {'from': dropped, 'to': candidate, 'kind': kind,
                            'file': os.path.basename(old_path),
                            'usedBy': {'count': len(others), 'routes': others[:3]}}
    return None


def _write_shared_definitions(changes, user_map):
    paths = sorted({c['path'] for c in changes})
    loaded = {}
    for path in paths:
        cfg = load_config(path)
        their_map = {}
        if os.path.exists(path):
            with open(path, 'r') as f:
                sanitized, their_map = _sanitize_go_templates(f.read())
            _cfg._config_mapping(path, sanitized)
        loaded[path] = (cfg, their_map)
    texts = []
    for path in paths:
        cfg, their_map = loaded[path]
        for change in changes:
            if change['path'] != path:
                continue
            holder = cfg.setdefault(change['scope'], {})
            holder.setdefault(change['kind'], {})[change['name']] = change['value']
        text = _cfg.dump_readable(_strip_empty_sections(cfg), path)
        for placeholder, original in {**their_map, **user_map}.items():
            text = text.replace(placeholder, original)
        texts.append((path, text))
    for path, text in texts:
        create_backup(path)
        _atomic_write(path, text)
        logger.info(f"Shared definitions written to {path} from a route raw save")


def _renamed_shared_definition(new_data, config, target_path):
    for scope, kind in (('http', 'middlewares'), ('tcp', 'middlewares'),
                        ('http', 'serversTransports'), ('tcp', 'serversTransports')):
        present = _definition_section(new_data, scope, kind)
        routers = _definition_section(new_data, scope, 'routers')
        for rname, router in routers.items():
            if not isinstance(router, dict):
                continue
            svc = _definition_section(new_data, scope, 'services').get(
                _svc_key(router.get('service', rname)))
            for dep_scope, dep_kind, dep_name in _route_dependency_names(scope, router, svc):
                if dep_kind != kind or dep_scope != scope or dep_name in present:
                    continue
                _defined, path = _find_definition(dep_scope, dep_kind, dep_name, config,
                                                  target_path)
                if path is None or os.path.abspath(path) == os.path.abspath(target_path):
                    continue
                for candidate in present:
                    _found, where = _find_definition(scope, kind, candidate, config, target_path)
                    if where is None:
                        return dep_name, os.path.basename(path)
    return None, None


def _raw_refused(status, code, **params):
    body = {'ok': False, 'error': _agent_err.MESSAGES[code](params), 'code': code}
    return jsonify({**body, 'params': params} if params else body), status


_RAW_SECTIONS = {**{proto: ('routers', 'services', 'middlewares', 'serversTransports') for proto in ('http', 'tcp', 'udp')},
                 'tls': ('options',)}


def _without_merge_keys(node, levels):
    if not isinstance(node, dict):
        return node
    if getattr(node, 'merge', None):
        plain = CommentedMap((key, node[key]) for key in node)
        plain.ca.items.update({key: note for key, note in node.ca.items.items() if key in plain})
        for key, place in (node.lc.data or {}).items():
            plain.lc.add_kv_line_col(key, place)
        node = plain
    for key in list(node) if levels else ():
        node[key] = _without_merge_keys(node[key], levels - 1)
    return node


def _key_text(key) -> str:
    return str(key).lower() if isinstance(key, bool) else str(key)


def _route_key(config, proto, name):
    return next((key for key in _definition_section(config, proto, 'routers') if _key_text(key) == name), None)


def _raw_foreign_section(data, user_map):
    def refuse(code, holder, key, *names):
        placed = getattr(getattr(holder, 'lc', None), 'data', None) or {}
        line = placed[key][0] + 1 if key in placed else 1
        name = '.'.join(str(_restore_go_templates(n, user_map)) for n in names)
        return _raw_refused(409, code, name=name, line=line)

    for scope, block in data.items():
        if not block:
            continue
        if scope not in _RAW_SECTIONS:
            return refuse('raw_extra_section', data, scope, scope)
        if not isinstance(block, dict):
            return refuse('raw_text_section', data, scope, scope)
        for kind, entries in block.items():
            if not entries:
                continue
            if kind not in _RAW_SECTIONS[scope]:
                return refuse('raw_extra_section', block, kind, scope, kind)
            if not isinstance(entries, dict):
                return refuse('raw_text_section', block, kind, scope, kind)
    return None


def _route_protocol(config, name, types=ROUTE_TYPES):
    return next((p for p in types if _route_key(config, p, name) is not None), '')


def _raw_name_taken(new_data, config, target_path, rname, user_map, types=ROUTE_TYPES):
    own = _route_protocol(config, rname, types)
    for proto in ('http', 'tcp', 'udp'):
        for key in _definition_section(new_data, proto, 'routers'):
            name = _restore_go_templates(_key_text(key), user_map)
            if name == rname and proto == own:
                continue
            for off, snap in _switched_off_routes((proto,)):
                if off == name:
                    return name, os.path.basename(snap.get('configFile') or target_path)
            for path in [target_path] + [p for p in env.CONFIG_PATHS if p != target_path]:
                cfg = config if path == target_path else load_config(path)
                if name in [_restore_go_templates(_key_text(r), _file_template_map(path))
                            for r in _definition_section(cfg, proto, 'routers')]:
                    return name, os.path.basename(path)
    return None


def _raw_service_stays(new_data, config, target_path, name, rname):
    if _service_used_in(new_data, name):
        return True
    try:
        return _service_shared(config, name, rname, _other_configs(current=target_path))
    except _cfg.ConfigUnreadable:
        return True


def _raw_several(name, paths, types):
    for path in paths:
        shown = [t for t in types if _holding([path], name, (t,))]
        live  = _holding(paths, name, shown[:1])
        if len(live) > 1:
            return _raw_refused(409, 'route_file_needed', name=name, files=', '.join(map(_file_label, live)), field='configFile')
        if shown:
            break
    return None


@app.route('/api/routes/<path:route_id>/raw', methods=['GET'])
@login_required
def api_route_raw_get(route_id):
    rname = route_id.split('::', 1)[1] if '::' in route_id else route_id
    cf    = route_id.split('::', 1)[0] if '::' in route_id else ''

    sent  = _route_type(request.args.get('protocol'))
    types = (sent,) if sent else ROUTE_TYPES
    cf, clash = _asked_file(cf, request.args.get('configFile', '').strip())
    paths = [] if clash else _host_files(cf) if cf else env.CONFIG_PATHS
    several = _raw_several(rname, paths, types)
    if several:
        return several

    for p in paths:
        config = load_config(p)
        for proto in types:
            routers = config.get(proto, {}).get('routers', {})
            if rname in routers:
                router   = routers[rname]
                svc_name = router.get('service', rname)
                svc_key  = _svc_key(svc_name)
                svc      = config.get(proto, {}).get('services', {}).get(svc_key)
                out      = {proto: {'routers': {rname: dict(router)}}}
                if svc is not None:
                    out[proto]['services'] = {svc_name: dict(svc)}
                origins = _add_route_dependencies(out, config, proto, router, svc, p)
                stream = StringIO()
                yaml.dump(out, stream)
                raw = stream.getvalue()
                with open(p, 'r') as f:
                    _, template_map = _sanitize_go_templates(f.read())
                for placeholder, original in template_map.items():
                    raw = raw.replace(placeholder, original)
                return jsonify({'raw': raw, 'configFile': os.path.basename(p), 'proto': proto,
                                'origins': origins,
                                'fingerprints': _route_dependency_fingerprints(origins, p),
                                'warnings': _definition_reference_warnings(out, origins, config, p)})

    return jsonify({'error': gettext('Route not found')}), 404


@app.route('/api/routes/<path:route_id>/raw', methods=['POST'])
@csrf_protect
@login_required
@_config_edit
def api_route_raw_save(route_id):
    body    = request.get_json(force=True, silent=True) or {}
    content = body.get('content', '')
    if not content.strip():
        return jsonify({'ok': False, 'error': gettext('No content')}), 400

    rname = route_id.split('::', 1)[1] if '::' in route_id else route_id
    cf    = route_id.split('::', 1)[0] if '::' in route_id else ''

    user_map     = {}
    user_counter = [0]
    def _replace_user(match):
        key = f'__TM_USER_{user_counter[0]}__'
        user_map[key] = match
        user_counter[0] += 1
        return key
    sanitized_user = _cfg._replace_spans(content, _replace_user)

    try:
        new_data = yaml.load(sanitized_user)
        if not isinstance(new_data, dict):
            raise ValueError("Expected a YAML mapping")
        new_data = _without_merge_keys(new_data, 2)
    except Exception as e:
        return jsonify({'ok': False, 'error': gettext('Invalid YAML: %(error)s', error=e)}), 400
    refused = _raw_foreign_section(new_data, user_map)
    if refused:
        return refused
    if not any(_definition_section(new_data, p, 'routers') for p in ('http', 'tcp', 'udp')):
        return _raw_refused(400, 'router_name_required')

    chosen, refused = _sent_file(body.get('configFile'))
    if refused:
        return refused
    cf, clash = _asked_file(cf, chosen)
    paths = [] if clash else _host_files(cf, there=False) if cf else env.CONFIG_PATHS
    sent  = _route_type(body.get('protocol'))
    types = (sent,) if sent else ROUTE_TYPES
    if not sent:
        found = _types_of(rname, _readable_configs(paths))
        if len(found) > 1:
            types = (found[0],)
            if not any(_route_key(new_data, t, rname) is not None for t in found):
                return _raw_refused(409, 'route_type_needed', name=rname, types=', '.join(found).upper(), field='protocol')
    several = _raw_several(rname, paths, types)
    if several:
        return several
    target_path = paths[0] if cf and len(paths) == 1 else None
    if not target_path:
        for p in paths:
            cfg = load_config(p)
            for proto in types:
                if rname in cfg.get(proto, {}).get('routers', {}):
                    target_path = p
                    break
            if target_path:
                break
    if not target_path:
        return jsonify({'ok': False, 'error': gettext('Route not found')}), 404

    config = load_config(target_path)
    if sent and not _route_protocol(config, rname, types):
        return jsonify({'ok': False, 'error': gettext('Route not found')}), 404

    file_map = {}
    if os.path.exists(target_path):
        with open(target_path, 'r') as f:
            sanitized, file_map = _sanitize_go_templates(f.read())
        try:
            _cfg._config_mapping(target_path, sanitized)
        except _cfg.ConfigUnreadable as e:
            return jsonify({'ok': False, 'error': e.message, 'message': e.message}), 409

    taken = _raw_name_taken(new_data, config, target_path, rname, user_map, types)
    if taken:
        return _raw_refused(409, 'raw_route_taken', name=taken[0], file=taken[1])

    renamed, renamed_file = _renamed_shared_definition(new_data, config, target_path)
    if renamed:
        return jsonify({'ok': False, 'renamed': renamed,
                        'error': _ELSEWHERE_MESSAGES['renamed'](renamed, renamed_file)}), 409

    copied = _renamed_copy(new_data, config, target_path, rname, user_map)
    if copied and not body.get('applyRename'):
        return jsonify({'ok': False, 'renamedCopy': copied}), 409

    elsewhere, changed = _sections_defined_elsewhere(new_data, config, target_path, user_map)
    for change in changed:
        if not os.access(change['path'], os.W_OK):
            return jsonify({'ok': False, 'readOnly': change['file'],
                            'error': _ELSEWHERE_MESSAGES['readonly'](change['name'],
                                                                     change['file'])}), 409

    sent = body.get('fingerprints') or {}
    for change in changed:
        was = sent.get(change['file'])
        if was and was != _file_fingerprint(change['path']):
            return jsonify({'ok': False, 'stale': change['file'],
                            'error': _ELSEWHERE_MESSAGES['stale'](change['file'])}), 409

    missing = _missing_route_references(new_data, config, target_path, elsewhere)
    if missing:
        kind, name = missing[0]
        return jsonify({'ok': False, 'error': _MISSING_REFERENCE_MESSAGES[kind](name),
                        'missingReferences': [{'kind': k, 'name': n} for k, n in missing]}), 409

    if changed and not body.get('applyShared'):
        return jsonify({'ok': False, 'needsConfirm': True,
                        'sharedChanges': _shared_change_prompt(changed)}), 409

    for change in elsewhere:
        _definition_section(new_data, change['scope'], change['kind']).pop(change['name'], None)
    for change in changed:
        _definition_section(new_data, change['scope'], change['kind']).pop(change['name'], None)

    own_proto = _route_protocol(config, rname, types)
    if own_proto:
        old_router = _cfg.as_dict(config[own_proto]['routers'].pop(_route_key(config, own_proto, rname)))
        old_svc = _naming.own_name(old_router.get('service', rname))
        if not _raw_service_stays(new_data, config, target_path, old_svc, rname):
            _definition_section(config, own_proto, 'services').pop(old_svc, None)

    for proto in ('http', 'tcp', 'udp'):
        new_proto = new_data.get(proto, {})
        if not new_proto:
            continue
        section = config.setdefault(proto, {})
        new_routers  = new_proto.get('routers', {})
        new_services = new_proto.get('services', {})
        if new_routers:
            section.setdefault('routers', {}).update(new_routers)
        if new_services:
            section.setdefault('services', {}).update(new_services)
        for name in ('serversTransports', 'middlewares'):
            edited = new_proto.get(name) or {}
            if edited:
                section.setdefault(name, {}).update(edited)

    new_tls_options = (new_data.get('tls') or {}).get('options') or {}
    if new_tls_options:
        config.setdefault('tls', {}).setdefault('options', {}).update(new_tls_options)

    try:
        yaml_content = _cfg.dump_readable(_strip_empty_sections(config), target_path)
        for placeholder, original in {**file_map, **user_map}.items():
            yaml_content = yaml_content.replace(placeholder, original)
        if changed:
            _write_shared_definitions(changed, user_map)
        create_backup(target_path)
        _atomic_write(target_path, yaml_content)
        logger.info(f"Route '{rname}' raw config saved: {target_path}")
        add_notification('success', _i18n.lazy_gettext("Route '%(name)s' updated", name=rname))
        threading.Thread(target=lambda: _git_push_if_enabled('route raw save'), daemon=True).start()
        return jsonify({'ok': True})
    except _cfg.ConfigUnreadable as e:
        return jsonify({'ok': False, 'error': e.message, 'message': e.message}), 409
    except Exception as e:
        logger.exception("Route raw save error")
        return jsonify({'ok': False, 'error': str(e)}), 500


def _static_cert_resolvers():
    path = _get_static_config_path()
    if not path or not os.path.exists(path):
        return []
    try:
        with open(path, 'r') as f:
            data = _yaml_safe.load(f) or {}
        resolvers = data.get('certificatesResolvers') or {}
        if isinstance(resolvers, dict):
            return [str(k).strip() for k in resolvers if str(k).strip()]
    except Exception:
        logger.debug("Failed to read certificatesResolvers from static config", exc_info=True)
    return []

@app.route('/')
@login_required
def index():
    settings    = load_settings()
    apps, middlewares = _build_all_apps(include_external=False)
    auth_on    = _auth_required()
    _ack       = bool(load_settings().get('auth_external_ack'))
    no_auth    = not _auth_required() and not _ack
    login_time = session.get('login_time', '')
    config_paths_list = [{'label': os.path.basename(p), 'path': p} for p in env.CONFIG_PATHS]
    cert_resolvers    = [r.strip() for r in settings['cert_resolver'].split(',') if r.strip()]
    for r in _static_cert_resolvers():
        if r not in cert_resolvers:
            cert_resolvers.append(r)

    return render_template('index.html', apps=apps, domains=settings['domains'],
                           middlewares=middlewares, settings=settings,
                           auth_enabled=auth_on, no_auth=no_auth, login_time=login_time,
                           multi_config=env.MULTI_CONFIG,
                           config_paths_list=config_paths_list,
                           config_dir_set=bool(ACTIVE_CONFIG_DIR),
                           cert_resolvers=cert_resolvers,
                           crowdsec_enabled=bool(_cs_lapi_url() and (_cs_api_key() or _cs_has_machine())),
                           ui_prefs=settings.get('ui_prefs', {}))


def _is_fetch():
    return request.headers.get('X-Requested-With') == 'fetch'


_SNI_NAME_RE = re.compile(r'^(?=.{1,253}$)[A-Za-z0-9_*]([A-Za-z0-9_.-]*[A-Za-z0-9])?$')


@app.route('/save', methods=['POST'])
@csrf_protect
@login_required
@_config_edit
def save_entry():
    fetch = _is_fetch()
    try:
        settings       = load_settings()
        svc_name       = request.form.get('serviceName', '').strip()
        subdomain      = request.form.get('subdomain', '').strip()
        domain         = request.form.get('domain', settings['domains'][0]).strip()
        middlewares_in = request.form.get('middlewares', '').strip()
        protocol       = request.form.get('protocol', 'http').strip().lower()
        is_edit        = request.form.get('isEdit') == 'true'
        original_id    = request.form.get('originalId', '')
        tcp_rule       = request.form.get('tcpRule', '').strip()
        http_rule      = request.form.get('httpRule', '').strip()
        scheme         = request.form.get('scheme', 'http').strip().lower()
        pass_host      = request.form.get('passHostHeader') == 'true'
        _all_eps       = request.form.getlist('entryPoints')
        http_eps       = [ep.strip() for ep in (_all_eps[0] if _all_eps else 'https').split(',') if ep.strip()] or ['https']
        tcp_eps        = [ep.strip() for ep in (_all_eps[1] if len(_all_eps) > 1 else '').split(',') if ep.strip()]
        _all_ips       = request.form.getlist('targetIp')
        _all_ports     = request.form.getlist('targetPort')
        if protocol == 'tcp':
            target_ip   = (_all_ips[1]   if len(_all_ips)   > 1 else '').strip()
            target_port = (_all_ports[1] if len(_all_ports) > 1 else '').strip()
        elif protocol == 'udp':
            target_ip   = (_all_ips[2]   if len(_all_ips)   > 2 else '').strip()
            target_port = (_all_ports[2] if len(_all_ports) > 2 else '').strip()
        else:
            target_ip   = (_all_ips[0]   if _all_ips   else '').strip()
            target_port = (_all_ports[0] if _all_ports else '').strip()
        resolvers      = [r.strip() for r in settings['cert_resolver'].split(',') if r.strip()]
        _all_resolvers    = request.form.getlist('certResolver')
        cert_resolver_raw = (_all_resolvers[0] if _all_resolvers else '').strip()
        no_tls            = cert_resolver_raw == '__disabled__'
        cert_resolver     = '' if (cert_resolver_raw in ('__none__', 'none', '__disabled__')) else (cert_resolver_raw or (resolvers[0] if resolvers else ''))
        use_tls_tcp       = request.form.get('useTls') == 'true'
        tls_passthrough   = request.form.get('tlsPassthrough') == 'true'
        mws_tcp_raw       = request.form.get('middlewaresTcp')
        tcp_cert_raw      = (_all_resolvers[1] if len(_all_resolvers) > 1 else '').strip()
        tcp_cert_resolver = '' if (tcp_cert_raw in ('__none__', 'none', '__disabled__')) else (tcp_cert_raw or (resolvers[0] if resolvers else ''))
        config_file_raw = request.form.get('configFile', '').strip()
        agent_id        = _edit_agent_id()
        agent           = _agent_by_id(agent_id) if agent_id else None
        target_path     = None if agent else (_resolve_config_path(config_file_raw) or env.CONFIG_PATH)
        cfg_filename    = config_file_raw or 'dynamic.yml'

        if not svc_name:
            if fetch:
                return jsonify({'ok': False, 'message': gettext('Service name is required')}), 400
            flash(gettext('Service name is required'), "error")
            return redirect(url_for('index'))
        svc_name_err = _naming.name_error(svc_name)
        if svc_name_err:
            if fetch:
                return jsonify({'ok': False, 'message': svc_name_err}), 400
            flash(svc_name_err, "error")
            return redirect(url_for('index'))
        if protocol not in ('http', 'tcp', 'udp'):
            if fetch:
                return jsonify({'ok': False, 'message': gettext('Invalid protocol')}), 400
            flash(gettext('Invalid protocol'), "error")
            return redirect(url_for('index'))

        _backends_field = {'http': 'backendsJsonHttp', 'tcp': 'backendsJsonTcp',
                           'udp': 'backendsJsonUdp'}[protocol]
        _has_backends_json = bool((_parse_backends_json(request.form.get(_backends_field)) or {}).get('servers'))
        service_ref         = request.form.get('serviceRef', '').strip()
        _service_ref_posted = 'serviceRef' in request.form
        if _service_ref_posted and not service_ref:
            _msg = gettext('Select a service to reference, or switch the backend to Manual.')
            if fetch:
                return jsonify({'ok': False, 'message': _msg}), 400
            flash(_msg, "error")
            return redirect(url_for('index'))
        _o_reply, _o_start = None, ''
        _o_asked  = request.form.get('originalConfigFile', '').strip()
        _o_target = config_file_raw
        if not original_id.partition('::')[0].strip():
            original_id = original_id.partition('::')[2]
        if is_edit and original_id and '::' not in original_id:
            original_id, _o_start, _o_reply = _bare_origin(original_id, _o_asked, protocol, _route_type(request.form.get('originalProtocol')),
                                                           _agent_load_configs(agent) if agent else None, agent_id if agent else '')
        _old_dkey  = f"agent_{agent_id}::{original_id}" if agent else original_id
        _snapshot  = None
        _origin    = ''
        _changing  = False
        _origin_path = ''
        _gone      = False
        if is_edit and original_id:
            _snapshot = copy.deepcopy(load_settings().get('disabled_routes', {}).get(_old_dkey))
            _o_own, _o_sent = '::' in original_id, _route_type(request.form.get('originalProtocol'))
            _o_file, _, _o_name = original_id.partition('::') if _o_own else ('', '', original_id)
            _o_cfgs  = _agent_load_configs(agent) if agent else None
            _o_row   = (load_settings().get('disabled_routes') or {}).get(_old_dkey)
            if _o_start and _o_row is not None and not any(map(_deletes_from(_o_asked, _o_cfgs), _stored_files(_old_dkey, _o_row))):
                _snapshot = _o_row = None
            _o_kept  = _stored_files(_old_dkey, _o_row)[-1] if _o_row is not None else ''
            _targets = []
            if agent:
                _o_first = _only_agent_file(_o_cfgs, _o_file) if _o_own else _o_start
                _o_split = _o_own and _asked_file(_o_file, _o_asked, _o_cfgs)[1]
                _o_paths = [] if _o_split else _agent_files(_o_cfgs, _o_first) if _o_first else []
                _o_kept  = next(iter(_o_cfgs)) if len(_o_cfgs) == 1 else _o_kept
            else:
                _targets = _host_files(config_file_raw, there=False) if config_file_raw else []
                _o_paths = _host_files(_o_file) if _o_own else [_o_start] if _o_start else []
                if _o_own and _o_asked:
                    _o_same  = {os.path.realpath(p) for p in _host_files(_o_asked, there=False)}
                    _o_paths = [p for p in _o_paths if os.path.realpath(p) in _o_same]
                _o_split = bool(_o_own and _o_asked and not _o_paths)
                if config_file_raw and not _targets and not (ACTIVE_CONFIG_DIR and _resolve_config_path(config_file_raw)):
                    _o_reply = _o_reply or ({'ok': False, 'message': gettext('The file %(file)s cannot be used, so nothing was saved',
                                                                             file=config_file_raw)}, 409)
            if _o_split and _o_row is not None:
                _o_here  = (lambda f: f == _o_asked) if agent else _deletes_from(_o_asked)
                _o_split = not any(_o_here(f) or _shown_as(_o_asked, _o_cfgs)(f) for f in _stored_files(_old_dkey, _o_row))
            if _o_split or not _o_paths and _o_row is None:
                _o_reply = _o_reply or (_route_missing(_o_name), 404)
            _o_live = next((f for f in (_holding(_o_paths, _o_name, t, _o_cfgs) for t in ([(_o_sent,)] if _o_sent else [(protocol,), ROUTE_TYPES])) if f), [])
            if len(_o_live) > 1 and len(_targets) == 1 and _targets[0] in _o_live:
                _o_live = _targets
            if _o_row is not None and not agent and not _o_live and len(_o_paths) != 1:
                _o_kept  = _stored_in(_o_kept)
                if len(_o_kept) == 1 and (_o_kept[0] in _o_paths or not _o_paths and not config_file_raw):
                    target_path = _o_kept[0] if not _o_paths else target_path
                    _o_paths    = [p for p in _o_paths if p == _o_kept[0]]
            _o_from = _o_live[0] if _o_live else _o_paths[0] if _o_paths else ''
            _shown  = (lambda files: list(files) if agent else [_file_label(p) for p in files])
            if len(_o_live) > 1:
                _o_reply = _o_reply or (_file_needed(_o_name, _shown(_o_live), 'originalConfigFile'), 409)
            elif len(_targets) > 1 and _o_from not in _targets:
                _o_reply = _o_reply or (_file_needed(_o_name, _shown(_targets), 'configFile'), 409)
            _origin_path = _o_from
            if _o_from and not agent and (not config_file_raw or len(_targets) > 1):
                target_path = _o_from
            if agent and not _o_from and _o_row is not None and _o_kept:
                _origin_path = _o_kept if len(_o_cfgs) == 1 else ''
            if not config_file_raw and (_o_own or _o_from and (agent or env.MULTI_CONFIG or ACTIVE_CONFIG_DIR)):
                config_file_raw = _o_file or _shown([_o_from])[0]
                cfg_filename    = config_file_raw
            if agent and not _o_target and not _o_from and _o_kept:
                config_file_raw = cfg_filename = _o_kept
            if _o_reply:
                _o_cfg = {}
            elif agent:
                _o_cfg = _o_cfgs.get(_o_from) or {}
            else:
                _o_cfg = load_config(_o_from) if _o_from else {}
            _live  = _types_of(_o_name, [_o_cfg])
            _saved = _saved_type(_old_dkey) if _o_row is not None else ''
            if _o_reply or not _saved or _saved in ROUTE_TYPES:
                _types = [t for t in ROUTE_TYPES if t == _saved or t in _live]
                _sent  = _o_sent
                _reply = _o_reply
                if _reply:
                    pass
                elif _sent and _sent not in _types:
                    _reply = {'ok': False, 'message': gettext('Route "%(plain_id)s" not found', plain_id=_o_name)}, 404
                elif _sent or len(_types) == 1:
                    _origin   = _sent or _types[0]
                    _changing = bool(_sent) and _sent != protocol
                elif protocol in _types:
                    _origin = protocol
                elif _types:
                    _reply = _type_needed(_o_name, _types, 'originalProtocol'), 409
                elif _o_asked:
                    _reply = _route_missing(_o_name), 404
                else:
                    _gone = True
                if _reply is None and _origin and _origin == _saved and _saved in _live:
                    _reply = {'ok': False, 'message': gettext('A route named %(name)s already exists', name=_o_name)}, 409
                if _reply:
                    if fetch:
                        return jsonify(_reply[0]), _reply[1]
                    flash(_reply[0]['message'], "error")
                    return redirect(url_for('index'))
                if _saved != _origin:
                    _snapshot = None
        _origins      = () if _gone else (_origin,) if _origin else ROUTE_TYPES
        _was_disabled = isinstance(_snapshot, dict)
        _existing_is_composite = not _changing and (_router_resolves_to_composite(
            request.form.get('originalName', '').strip() or svc_name, agent)
            or (_was_disabled and bool(_svc_own.composite_type(_snapshot.get('service')))))
        if not target_ip and not _has_backends_json and not service_ref \
                and not _existing_is_composite:
            _msg = gettext('A backend host is required for %(protocol)s routes. '
                           'Send targetIp (repeated per protocol, index %(index)s) or %(field)s.',
                           protocol=protocol.upper(), index={'http': 0, 'tcp': 1, 'udp': 2}[protocol],
                           field=_backends_field)
            if fetch:
                return jsonify({'ok': False, 'message': _msg}), 400
            flash(_msg, "error")
            return redirect(url_for('index'))

        if protocol in ('tcp', 'udp') and not _has_backends_json and not target_port and not service_ref:
            _host, _sep, _tail = target_ip.rpartition(':')
            if _sep and _tail.isdigit() and (':' not in _host or _host.endswith(']')):
                target_ip, target_port = _host, _tail
            else:
                _msg = gettext('A backend port is required for %(protocol)s routes. '
                               'Send targetPort (repeated per protocol, index %(index)s) or %(field)s.',
                               protocol=protocol.upper(), index={'tcp': 1, 'udp': 2}[protocol],
                               field=_backends_field)
                if fetch:
                    return jsonify({'ok': False, 'message': _msg}), 400
                flash(_msg, "error")
                return redirect(url_for('index'))

        router_name  = svc_name
        service_name = f"{svc_name}-service"
        if agent:
            _agent_cfgs  = _agent_load_configs(agent)
            cfg_filename = _agent_write_target(_agent_cfgs, config_file_raw)
            config = _agent_config_for_write(_agent_cfgs, cfg_filename)
        else:
            config = load_config(target_path)

        orig_parts = original_id.split('::', 1)
        plain_original_id = orig_parts[1] if len(orig_parts) > 1 else original_id
        orig_cfg_file = orig_parts[0] if len(orig_parts) > 1 else _file_label(_o_start) if _o_start and not agent else cfg_filename
        if agent:
            orig_cfg_file = _origin_path or _agent_target_name(_agent_cfgs, orig_cfg_file)
        elif orig_cfg_file != cfg_filename:
            _orig_path = _origin_path or _resolve_config_path(orig_cfg_file)
            if _orig_path and os.path.realpath(_orig_path) == os.path.realpath(target_path):
                orig_cfg_file = cfg_filename

        _renaming = not (is_edit and plain_original_id) or plain_original_id != router_name
        _new_rid  = f"{cfg_filename}::{router_name}" if '::' in original_id else router_name
        if _was_disabled and not _renaming and _o_asked and _o_asked == _o_target:
            _new_rid = original_id
        _new_dkey = f"agent_{agent_id}::{_new_rid}" if agent else _new_rid
        _moving   = bool(is_edit and plain_original_id and orig_cfg_file != cfg_filename)
        _in_way   = _moving and (
            protocol in _types_of(router_name, [config]) or _new_dkey != _old_dkey and _saved_type(_new_dkey) == protocol
            ) or _was_disabled and _origin in _types_of(plain_original_id, [config])
        _skip_key = _old_dkey if is_edit and (_was_disabled or not _origin) else ''
        if _in_way or ((_renaming or _changing or _gone) and _route_name_taken(router_name, protocol, agent, agent_id,
                                                                      target_path, _skip_key)) \
                or (_was_disabled and _new_dkey != _old_dkey and _new_dkey in settings.get('disabled_routes', {})):
            _msg = gettext('A route named %(name)s already exists', name=router_name)
            if fetch:
                return jsonify({'ok': False, 'message': _msg}), 409
            flash(_msg, "error")
            return redirect(url_for('index'))

        _seeded = None
        _parts  = _MovedParts(settings.get('managed_middlewares', {}), agent_id if agent else '', _old_dkey if _was_disabled else '')
        if _was_disabled:
            _seeded = _seed_disabled_route(config, _snapshot, plain_original_id, agent)

        _ledger            = settings.get('managed_middlewares', {})
        _ledger_changed    = False
        hdr_name           = f"{router_name}-headers"
        hdr_ledger_key     = f"agent_{agent_id}::{hdr_name}" if agent else hdr_name
        hdr_preset_present = protocol == 'http' and request.form.get('headersPresetPresent') == 'true'
        hdr_preset_on      = hdr_preset_present and request.form.get('headersPresetEnabled') == 'true'
        hdr_preset_custom  = request.form.get('headersPresetCustom') == 'true'
        stream_preset_present = protocol == 'http' and request.form.get('streamingPresetPresent') == 'true'
        stream_preset_on      = stream_preset_present and request.form.get('streamingPresetEnabled') == 'true'
        _here = cfg_filename if agent else target_path
        if hdr_preset_on:
            _existing_hdr = config.get('http', {}).get('middlewares', {}).get(hdr_name)
            _hdr_foreign  = _existing_hdr is not None and (
                hdr_ledger_key not in _ledger or (is_edit and orig_cfg_file != cfg_filename))
            if _hdr_foreign:
                _msg = gettext("A middleware named '%(name)s' already exists and wasn't created by the route presets. "
                               "Rename or remove it first, then re-save.", name=hdr_name)
                if fetch:
                    return jsonify({'ok': False, 'message': _msg}), 409
                flash(_msg, "error")
                return redirect(url_for('index'))

        _prev_tcp_mws = None
        _prev_tcp_tls = {}
        _prev_http_domains = []
        if is_edit and plain_original_id:
            _prev_src = config
            if orig_cfg_file != cfg_filename and not _was_disabled:
                if agent:
                    _prev_src = _agent_load_configs(agent).get(orig_cfg_file, {})
                else:
                    _prev_path = _origin_path or _resolve_config_path(orig_cfg_file)
                    _prev_src = load_config(_prev_path) if _prev_path else {}
            _prev_tcp_mws = _prev_src.get('tcp', {}).get('routers', {}).get(plain_original_id, {}).get('middlewares')
            _prev_http_domains = _cfg.as_dict(_prev_src.get('http', {}).get('routers', {}).get(plain_original_id, {}).get('tls')).get('domains')
            _prev_http_domains = list(_prev_http_domains) if isinstance(_prev_http_domains, list) else []
            _prev_tcp_tls = _cfg.as_dict(_prev_src.get('tcp', {}).get('routers', {}).get(plain_original_id, {}).get('tls'))
            for sec in _origins:
                prev_router = _prev_src.get(sec, {}).get('routers', {}).get(plain_original_id)
                if not isinstance(prev_router, dict):
                    continue
                prev_svc = (prev_router.get('service') or '').split('@')[0].strip()
                if prev_svc and prev_svc in _prev_src.get(sec, {}).get('services', {}):
                    service_name = prev_svc
                break

        def _service_refused():
            own = plain_original_id if _was_disabled else router_name if protocol in _types_of(router_name, [config]) else ''
            if _changing or not (_moving or _origin and _origin != protocol) \
                    or _was_disabled and service_name not in _seeded['had_services'].get(protocol, ()) \
                    or not _parts.service_taken(config, protocol, _svc_key(service_name), own, _rest_configs(
                        agent, _here, overrides={(orig_cfg_file if agent else _origin_path or _resolve_config_path(orig_cfg_file) or ''): _prev_src}),
                        _prev_src, plain_original_id):
                return None
            msg = gettext("A service named '%(name)s' already exists", name=service_name)
            if fetch:
                return jsonify({'ok': False, 'message': msg}), 409
            flash(msg, "error")
            return redirect(url_for('index'))

        if _was_disabled and not service_ref and _snapshot.get('service'):
            _refused = _service_refused()
            if _refused:
                return _refused

        if _changing:
            service_name = _free_service([config, *_other_configs(agent, cfg_filename if agent else target_path)],
                                         protocol, service_name, svc_name)

        clone_of = request.form.get('cloneOf', '').strip()
        if clone_of and not is_edit:
            _src_tls = _clone_source_tls(clone_of, protocol, agent, config, cfg_filename,
                                         request.form.get('cloneOfFile', '').strip())
            if protocol == 'tcp':
                _prev_tcp_tls = _src_tls
            elif protocol == 'http':
                _prev_http_domains = _src_tls.get('domains')
                _prev_http_domains = list(_prev_http_domains) if isinstance(_prev_http_domains, list) else []

        _detach_ref = request.form.get('detachServiceRef') == 'true'
        if not service_ref and is_edit and plain_original_id and not _changing:
            for sec in _origins:
                prev_router = _prev_src.get(sec, {}).get('routers', {}).get(plain_original_id)
                if not isinstance(prev_router, dict):
                    continue
                _prev_ref = (prev_router.get('service') or '').strip()
                _prev_provider = _prev_ref.partition('@')[2]
                if _detach_ref and sec == protocol and _prev_provider and _prev_provider != 'file':
                    service_name = f"{svc_name}-service"
                    break
                if _prev_ref and _prev_ref != f"{plain_original_id}-service":
                    _ref_in_svcs = _svc_key(_prev_ref) in (_prev_src.get(sec, {}).get('services') or {})
                    if not _ref_in_svcs or _service_shared(
                            _prev_src, _prev_ref, plain_original_id, middlewares=False,
                            within=sec, server=agent_id if agent else ''):
                        service_ref = _prev_ref
                break

        if service_ref:
            if _service_ref_posted and '@' not in service_ref:
                if agent:
                    _ref_cfgs = list(_agent_load_configs(agent).values())
                else:
                    _ref_cfgs = [load_config(_p) for _p in env.CONFIG_PATHS]
                if _was_disabled:
                    _ref_cfgs.append(config)
                if not any(service_ref in ((_c.get(protocol) or {}).get('services') or {}) for _c in _ref_cfgs):
                    _msg = gettext("Service '%(service)s' does not exist for %(protocol)s routes.",
                                   service=service_ref, protocol=protocol.upper())
                    if fetch:
                        return jsonify({'ok': False, 'message': _msg}), 400
                    flash(_msg, "error")
                    return redirect(url_for('index'))
            service_name = service_ref
        elif not _was_disabled:
            _refused = _service_refused()
            if _refused:
                return _refused

        if not agent:
            create_backup(target_path)
        _moved_from = {}
        _parts.ledger = _ledger
        if _moving:
            if agent:
                old_all_cfgs = _agent_load_configs(agent)
                old_config = _agent_config_for_write(old_all_cfgs, orig_cfg_file)
            else:
                orig_target_path = _origin_path or _resolve_config_path(orig_cfg_file)
                old_config = load_config(orig_target_path) if orig_target_path else {}
            _old_key = orig_cfg_file if agent else orig_target_path
            _all_now = [config, *_rest_configs(agent, _here, overrides={_old_key: old_config} if _old_key else {})]
            _not_old = [c for c in _all_now if c is not old_config]
            if _changing:
                _remove_router(old_config, _origin, plain_original_id, _ledger, agent_id if agent else '',
                               _not_old, within=_origin, rest=_not_old)
                _parts.changed = True
                if _origin == 'http':
                    _parts.drop_headers(old_config, plain_original_id, _all_now)
            for sec in _origins:
                s = old_config.get(sec, {})
                old_routers = s.get('routers', {})
                old_svc = (old_routers.get(plain_original_id, {}).get('service') or '').strip()
                if plain_original_id in old_routers:
                    del old_routers[plain_original_id]
                if old_svc and service_ref and not _service_shared(old_config, old_svc, plain_original_id):
                    _parts.left = (id(old_config), old_svc)
                if (old_svc and 'services' in s and old_svc in s['services']
                        and not service_ref
                        and not _service_shared(old_config, old_svc, plain_original_id,
                                                middlewares=old_svc != service_name)
                        and (sec == protocol and old_svc == service_name or not _needed_elsewhere(
                            _not_old, sec, old_svc, config, router_name if sec == protocol else ''))):
                    del s['services'][old_svc]
            if not _gone:
                _parts.drop_transports(old_config, plain_original_id, _all_now)
            if hdr_preset_present and not _gone:
                _parts.drop_headers(old_config, plain_original_id, _all_now)
            if agent:
                _moved_from = {orig_cfg_file: old_config}
            elif orig_target_path:
                _moved_from = {orig_target_path: old_config}

        if _changing and not _moving:
            _rest = list(_other_configs(agent, cfg_filename if agent else target_path))
            if _remove_router(config, _origin, plain_original_id, _ledger, agent_id if agent else '', _rest, within=_origin,
                              rest=list(_rest_configs(agent, _here))):
                _parts.changed = True
            if _origin == 'http':
                _parts.drop_headers(config, plain_original_id, [config, *_rest])

        _rest_now = _rest_configs(agent, _here, overrides=_moved_from)
        if is_edit and plain_original_id and not _changing and not _gone and (
                not _moving or not _renaming and _origin == protocol or _was_disabled or not _origin):
            others = _other_configs(agent, cfg_filename if agent else target_path, overrides=_moved_from)
            for sec in _origins:
                s = config.get(sec, {})
                old_routers = s.get('routers', {})
                old_svc = (old_routers.get(plain_original_id, {}).get('service') or '').strip()
                if plain_original_id != router_name and plain_original_id in old_routers:
                    del old_routers[plain_original_id]
                if (old_svc and old_svc != service_name and 'services' in s and old_svc in s['services']
                        and not _service_shared(config, old_svc, plain_original_id, others)):
                    _old_tcp_link = ''
                    if sec == 'tcp':
                        _old_tcp_link = str(_cfg.as_dict(_cfg.as_dict(s['services'][old_svc]).get('loadBalancer')).get('serversTransport') or '')
                    del s['services'][old_svc]
                    if _old_tcp_link and _drop_owned_tcp_transport(
                            config, _old_tcp_link, _ledger, agent_id if agent else '', _rest_now):
                        _ledger_changed = True
            if hdr_preset_present and plain_original_id != router_name:
                _parts.drop_headers(config, plain_original_id, [config, *others])
        _ledger_changed = _ledger_changed or _parts.changed
        _parts.own = {(id(config), k) for k in (service_name, *_svc_own.owned_children(
            _ledger, {service_name, router_name, f'{router_name}-service'}, agent_id if agent else ''))}

        if protocol == 'http':
            if http_rule:
                rule = http_rule
            else:
                selected_domains = request.form.getlist('domains') or [domain]
                if subdomain and '.' in subdomain:
                    rule = f"Host(`{subdomain}`)"
                elif subdomain:
                    hosts = [f"Host(`{subdomain}.{d}`)" for d in selected_domains]
                    rule  = " || ".join(hosts)
                else:
                    hosts = [f"Host(`{d}`)" for d in selected_domains]
                    rule  = " || ".join(hosts)
            if target_ip.startswith(('http://', 'https://')):
                target_url = target_ip
            else:
                target_url = f"{scheme}://{target_ip}:{target_port}" if target_port else f"{scheme}://{target_ip}"
            mws        = [m.strip() for m in middlewares_in.split(',')] if middlewares_in else []
            insecure   = request.form.get('insecureSkipVerify') == 'true'
            sni_posted = 'backendServerName' in request.form
            sni_name   = request.form.get('backendServerName', '').strip()
            if sni_name and not _SNI_NAME_RE.match(sni_name):
                _sni_msg = gettext('Backend server name must be a hostname, got %(value)s', value=repr(sni_name))
                if fetch:
                    return jsonify({'ok': False, 'message': _sni_msg}), 400
                flash(_sni_msg, "error")
                return redirect(url_for('index'))
            _f38, _f38_msg = _route_38_from_form(request.form)
            if not _f38_msg:
                _tls_tp_name = f"{svc_name}-transport"
                _tls_tp_key = f"agent_{agent_id}::tp::{_tls_tp_name}" if agent else f"tp::{_tls_tp_name}"
                _tls_tp_old = _cfg.as_dict(_cfg.as_dict(config.get('http')).get('serversTransports')).get(_tls_tp_name)
                try:
                    _ftls = _tp_tls.parse(request.form, _ROUTE_TP_TLS_KEYS)
                    if isinstance(_tls_tp_old, dict) and _tls_tp_key in _ledger:
                        _tp_tls.check_against(_tls_tp_old, _ftls)
                except _tp_tls.Invalid as _tls_err:
                    _f38_msg = _tp_tls_message(_tls_err)
            if _f38_msg:
                if fetch:
                    return jsonify({'ok': False, 'message': _f38_msg}), 400
                flash(_f38_msg, "error")
                return redirect(url_for('index'))
            config.setdefault('http', {}).setdefault('routers', {})
            config['http'].setdefault('services', {})
            if hdr_preset_present:
                if hdr_preset_on or hdr_ledger_key in _ledger:
                    mws = [m for m in mws if m != hdr_name]
                if hdr_preset_on and not hdr_preset_custom:
                    config['http'].setdefault('middlewares', {})[hdr_name] = _build_headers_middleware(_headers_toggles_from_form(request.form))
                _hdr_present_now = config.get('http', {}).get('middlewares', {}).get(hdr_name) is not None
                if hdr_preset_on and _hdr_present_now:
                    mws.append(hdr_name)
                    if hdr_ledger_key not in _ledger:
                        _ledger[hdr_ledger_key] = {'kind': 'route-headers', 'route': router_name}
                        _ledger_changed = True
                elif hdr_ledger_key in _ledger and not _parts.keeps_headers(hdr_name, config, router_name, _rest_now):
                    _hdr_sec = config.get('http', {}).get('middlewares', {})
                    _hdr_sec.pop(hdr_name, None)
                    if not _hdr_sec and 'middlewares' in config['http']:
                        del config['http']['middlewares']
                    _ledger.pop(hdr_ledger_key, None)
                    _ledger_changed = True
            r = {'rule': rule, 'entryPoints': http_eps, 'service': service_name}
            if mws:
                r['middlewares'] = mws
            _router_38 = ('respondingTimeouts',) if 'router' in _f38 else ()
            if _f38.get('router'):
                r['respondingTimeouts'] = _f38['router']
            if not no_tls:
                tls_entry = {'certResolver': cert_resolver} if cert_resolver else {}
                tls_main  = request.form.get('tlsWildcardMain', '').strip()
                tls_sans  = [s.strip() for s in request.form.get('tlsWildcardSans', '').splitlines() if s.strip()]
                if tls_main:
                    domain_entry = {'main': tls_main}
                    if tls_sans:
                        domain_entry['sans'] = tls_sans
                    tls_entry['domains'] = [domain_entry] + [
                        copy.deepcopy(d) for d in _prev_http_domains[1:]
                        if not (isinstance(d, dict) and d.get('main') == tls_main)]
                tls_opts_profile = request.form.get('tlsOptionsProfile', '').strip()
                if tls_opts_profile:
                    tls_entry['options'] = tls_opts_profile
                r['tls'] = tls_entry
            if service_ref:
                _merge_router(config['http']['routers'], router_name, r,
                              ('rule', 'entryPoints', 'service', 'middlewares', 'tls') + _router_38)
                if _drop_owned_transport(config, '', _ledger, agent_id if agent else '', name=f"{svc_name}-transport",
                                         rest=_rest_now):
                    _ledger_changed = True
            else:
                _be = _parse_backends_json(request.form.get('backendsJsonHttp'))
                _managed_backends = False
                _composite_posted = isinstance(_be, dict) and 'children' in _be
                _composite_type = str((_be or {}).get('compositeType') or 'weighted').strip()
                if _composite_posted and _composite_type == 'failover' \
                        and len(_composite.normalise_children(_be.get('children'))) > 2:
                    _fo_msg = gettext('Failover takes two backends: the one that serves and the one that takes over')
                    if fetch:
                        return jsonify({'ok': False, 'message': _fo_msg}), 400
                    flash(_fo_msg, "error")
                    return redirect(url_for('index'))
                if _be is not None:
                    _servers = _backend_servers(_be.get('servers'), 'url', scheme)
                    if _servers:
                        _managed_backends = True
                        lb = {'servers': _servers}
                    else:
                        lb = {'servers': [{'url': target_url}]}
                else:
                    lb = {'servers': [{'url': target_url}]}
                if not pass_host and not stream_preset_on:
                    lb['passHostHeader'] = False
                if _managed_backends:
                    _sticky = _sticky_block(_be.get('sticky'))
                    if _sticky:
                        lb['sticky'] = _sticky
                    _hc = _healthcheck_block(_be.get('healthCheck'))
                    if _hc:
                        lb['healthCheck'] = _hc
                    _prio = _clean_priority(_be.get('priority'))
                    if _prio:
                        r['priority'] = _prio
                transport_name = f"{svc_name}-transport"
                _http_prev_link = _service_transport_link(config['http']['services'].get(service_name))
                tp_ledger_key = f"agent_{agent_id}::tp::{transport_name}" if agent else f"tp::{transport_name}"
                existing_transports = config.get('http', {}).get('serversTransports', {})
                tp_existing = existing_transports.get(transport_name)
                tp_existing = tp_existing if isinstance(tp_existing, dict) else None
                tp_ours = tp_existing is None or tp_ledger_key in _ledger
                if not tp_ours:
                    lb['serversTransport'] = transport_name
                else:
                    tp = dict(tp_existing) if tp_existing else {}
                    if insecure:
                        tp['insecureSkipVerify'] = True
                    else:
                        tp.pop('insecureSkipVerify', None)
                    if sni_posted:
                        if sni_name:
                            tp['serverName'] = sni_name
                        else:
                            tp.pop('serverName', None)
                    if stream_preset_present:
                        _timeouts = _with_streaming_timeouts(tp.get('forwardingTimeouts'), stream_preset_on)
                        if _timeouts:
                            tp['forwardingTimeouts'] = _timeouts
                        else:
                            tp.pop('forwardingTimeouts', None)
                    _apply_transport_38(tp, _f38)
                    _tp_tls.apply(tp, _ftls)
                    if tp:
                        config['http'].setdefault('serversTransports', {})[transport_name] = tp
                        lb['serversTransport'] = transport_name
                        if tp_ledger_key not in _ledger:
                            _ledger[tp_ledger_key] = {'kind': 'route-transport', 'route': router_name}
                            _ledger_changed = True
                    elif transport_name in existing_transports \
                            and not _parts.uses_transport('http', transport_name, [config, *_rest_now]):
                        del existing_transports[transport_name]
                        if not existing_transports and 'serversTransports' in config['http']:
                            del config['http']['serversTransports']
                        if tp_ledger_key in _ledger:
                            del _ledger[tp_ledger_key]
                            _ledger_changed = True
                _http_managed = ('rule', 'entryPoints', 'service', 'middlewares', 'tls', 'priority') \
                    if _managed_backends else ('rule', 'entryPoints', 'service', 'middlewares', 'tls')
                _merge_router(config['http']['routers'], router_name, r, _http_managed + _router_38)
                _svc_section = config['http']['services']
                _child_others = _other_configs(agent, cfg_filename if agent else target_path, overrides=_moved_from)

                def _child_used(child):
                    return _service_shared(config, child, router_name, _child_others)
                if _composite_posted:
                    _loop = _composite.find_cycle(_svc_section, service_name, _be.get('children'))
                    if _loop:
                        _loop_msg = (gettext('%(name)s cannot use itself as a backend', name=service_name)
                                     if _loop == service_name
                                     else gettext('%(loop)s already routes back to %(name)s, which would make a cycle Traefik cannot load',
                                                  loop=_loop, name=service_name))
                        if fetch:
                            return jsonify({'ok': False, 'message': _loop_msg}), 400
                        flash(_loop_msg, "error")
                        return redirect(url_for('index'))
                _cmp_block, _cmp_owned, _cmp_names = (
                    _composite.build(router_name, _composite_type, _be.get('children'),
                                     lb_extra={k: v for k, v in lb.items() if k != 'servers'})
                    if _composite_posted else (None, {}, []))
                if _cmp_block:
                    _composite.merge_into(_svc_section, service_name, _cmp_block, _cmp_owned)
                    _stale_prefixes = [router_name]
                    if is_edit and plain_original_id and plain_original_id != router_name and not _gone and not _moving:
                        _stale_prefixes.append(plain_original_id)
                    _drop_owned_children(_svc_section, {service_name, *(f'{p}-service' for p in _stale_prefixes)},
                                         _cmp_owned, _ledger, agent_id, _child_used)
                    for _k, _v in _composite.ledger_entries(service_name, _cmp_block, _cmp_owned,
                                                            cfg_filename, agent_id).items():
                        _ledger[_k] = _v
                    _ledger_changed = True
                else:
                    if _composite_posted:
                        if _svc_ledger_key(service_name, agent_id) in _ledger:
                            del _ledger[_svc_ledger_key(service_name, agent_id)]
                            _ledger_changed = True
                            _existing_svc = _svc_section.get(service_name)
                            if isinstance(_existing_svc, dict):
                                for _stale in _composite.TYPES + ('highestRandomWeight',):
                                    _existing_svc.pop(_stale, None)
                        if _drop_owned_children(_svc_section, (service_name,), (), _ledger, agent_id, _child_used):
                            _ledger_changed = True
                    _merge_service(_svc_section, service_name, lb, 'url', transport_name,
                                   managed_backends=_managed_backends)
                    if _http_prev_link and _http_prev_link != transport_name \
                            and _drop_owned_transport(config, '', _ledger, agent_id if agent else '',
                                                      name=_http_prev_link, rest=_rest_now):
                        _ledger_changed = True

        elif protocol == 'tcp':
            try:
                _tcp_tp_fields = _tcp_tp.parse(request.form) if not service_ref else {}
                if tls_passthrough and (_tcp_tp_fields.get('tls') or {}).get('on'):
                    raise _tcp_tp.Invalid('passthrough')
                _tcp_tp_name = f"{svc_name}-transport"
                _tcp_tp_key = _tcp_tp.ledger_key(_tcp_tp_name, agent_id if agent else '')
                _tcp_tp_old = _cfg.as_dict(_cfg.as_dict(config.get('tcp')).get('serversTransports')).get(_tcp_tp_name)
                if isinstance(_tcp_tp_old, dict) and _tcp_tp_key in _ledger:
                    _tcp_tp.check_against(_tcp_tp_old, _tcp_tp_fields)
            except _tcp_tp.Invalid as _tcp_err:
                _tcp_msg = _tcp_tp_message(_tcp_err)
                if fetch:
                    return jsonify({'ok': False, 'message': _tcp_msg}), 400
                flash(_tcp_msg, "error")
                return redirect(url_for('index'))
            if tcp_rule:
                rule = tcp_rule
            elif subdomain:
                _sni = subdomain if '.' in subdomain else f"{subdomain}.{domain}"
                rule = f"HostSNI(`{_sni}`)"
            else:
                rule = "HostSNI(`*`)"
            config.setdefault('tcp', {}).setdefault('routers', {})
            config['tcp'].setdefault('services', {})
            router_entry = {'rule': rule, 'service': service_name}
            if tcp_eps:
                router_entry['entryPoints'] = tcp_eps
            if mws_tcp_raw is not None:
                tcp_mws = [m.strip() for m in mws_tcp_raw.split(',') if m.strip()]
                if tcp_mws:
                    router_entry['middlewares'] = tcp_mws
            elif _prev_tcp_mws:
                router_entry['middlewares'] = _prev_tcp_mws
            if tls_passthrough:
                router_entry['tls'] = {'passthrough': True}
            elif use_tls_tcp:
                router_entry['tls'] = {'certResolver': tcp_cert_resolver} if tcp_cert_resolver else {}
                router_entry['tls'].update({k: copy.deepcopy(_prev_tcp_tls[k])
                                            for k in ('domains', 'options') if k in _prev_tcp_tls})
            if service_ref:
                _merge_router(config['tcp']['routers'], router_name, router_entry,
                              ('rule', 'entryPoints', 'service', 'middlewares', 'tls'))
            else:
                _be_tcp = _parse_backends_json(request.form.get('backendsJsonTcp'))
                _tcp_managed = False
                _tcp_lb = {'servers': [{'address': f"{target_ip}:{target_port}"}]}
                if _be_tcp is not None:
                    _tcp_servers = _backend_servers(_be_tcp.get('servers'), 'address')
                    if _tcp_servers:
                        _tcp_managed = True
                        _tcp_lb = {'servers': _tcp_servers}
                        _tcp_prio = _clean_priority(_be_tcp.get('priority'))
                        if _tcp_prio:
                            router_entry['priority'] = _tcp_prio
                _tcp_keys = ('rule', 'entryPoints', 'service', 'middlewares', 'tls', 'priority') \
                    if _tcp_managed else ('rule', 'entryPoints', 'service', 'middlewares', 'tls')
                _merge_router(config['tcp']['routers'], router_name, router_entry, _tcp_keys)
                _tcp_tp_link = ''
                _tcp_prev_link = str(_cfg.as_dict(_cfg.as_dict((config['tcp'].get('services') or {}).get(service_name)).get('loadBalancer')).get('serversTransport') or '')
                if _tcp_tp_fields:
                    _tcp_tp_link = _tcp_tp_name
                    _tcp_transports = config['tcp'].get('serversTransports') or {}
                    _tcp_tp_cur = _tcp_transports.get(_tcp_tp_name)
                    _tcp_tp_cur = _tcp_tp_cur if isinstance(_tcp_tp_cur, dict) else None
                    if _tcp_tp_cur is not None and _tcp_tp_key not in _ledger:
                        _tcp_lb['serversTransport'] = _tcp_tp_name
                    else:
                        _tcp_tp_cfg = dict(_tcp_tp_cur) if _tcp_tp_cur else {}
                        _tcp_tp.apply(_tcp_tp_cfg, _tcp_tp_fields)
                        if _tcp_tp_cfg:
                            config['tcp'].setdefault('serversTransports', {})[_tcp_tp_name] = _tcp_tp_cfg
                            _tcp_lb['serversTransport'] = _tcp_tp_name
                            if _tcp_tp_key not in _ledger:
                                _ledger[_tcp_tp_key] = {'kind': 'route-transport', 'route': router_name}
                                _ledger_changed = True
                        elif _tcp_tp_name not in _tcp_transports \
                                or not _parts.uses_transport('tcp', _tcp_tp_name, [config, *_rest_now]):
                            if _tcp_tp_name in _tcp_transports:
                                del _tcp_transports[_tcp_tp_name]
                                if not _tcp_transports:
                                    config['tcp'].pop('serversTransports', None)
                            if _tcp_tp_key in _ledger:
                                del _ledger[_tcp_tp_key]
                                _ledger_changed = True
                _merge_service(config['tcp']['services'], service_name, _tcp_lb, 'address', _tcp_tp_link,
                               managed_backends=_tcp_managed)
                if _tcp_tp_fields and _tcp_prev_link and _tcp_prev_link != _tcp_tp_name:
                    if _drop_owned_tcp_transport(config, _tcp_prev_link, _ledger, agent_id if agent else '', _rest_now):
                        _ledger_changed = True

        elif protocol == 'udp':
            udp_ep = request.form.get('udpEntryPoint', '').strip()
            config.setdefault('udp', {}).setdefault('routers', {})
            config['udp'].setdefault('services', {})
            _merge_router(config['udp']['routers'], router_name,
                          {'entryPoints': [udp_ep] if udp_ep else [], 'service': service_name},
                          ('entryPoints', 'service'))
            if not service_ref:
                _be_udp = _parse_backends_json(request.form.get('backendsJsonUdp'))
                _udp_managed = False
                _udp_lb = {'servers': [{'address': f"{target_ip}:{target_port}"}]}
                if _be_udp is not None:
                    _udp_servers = _backend_servers(_be_udp.get('servers'), 'address')
                    if _udp_servers:
                        _udp_managed = True
                        _udp_lb = {'servers': _udp_servers}
                _merge_service(config['udp']['services'], service_name, _udp_lb, 'address', '',
                               managed_backends=_udp_managed)

        _parts.drop_replaced(config)
        _disabled_after = None
        if _was_disabled:
            _stored_cf = cfg_filename if agent else (
                _file_label(target_path) if (env.MULTI_CONFIG or ACTIVE_CONFIG_DIR) else '')
            _others  = _other_configs(agent, cfg_filename if agent else target_path, overrides=_moved_from)
            _updated = _take_disabled_route(config, _snapshot, _seeded, protocol, router_name,
                                            service_name, _stored_cf, _others)
            if not agent:
                _tpl_map = _file_template_map(target_path)
                _updated['router']  = _restore_go_templates(_updated['router'], _tpl_map)
                _updated['service'] = _restore_go_templates(_updated['service'], _tpl_map)
            _disabled_after = dict(load_settings().get('disabled_routes', {}))
            _disabled_after.pop(_old_dkey, None)
            _disabled_after[_new_dkey] = _updated
        _render = _cfg.dump_config_text if agent else _cfg.render_config
        _texts  = [(_name, _render(_strip_empty_sections(_doc), _name))
                   for _name, _doc in [(cfg_filename if agent else target_path, config), *_moved_from.items()]]
        if _ledger_changed:
            _save_edit_dicts(managed_middlewares=_ledger)
        if _disabled_after is not None:
            _save_disabled_routes(load_settings(), _disabled_after)
        if agent:
            _agent_write_config(agent, cfg_filename, config)
            for _moved_name, _moved_cfg in _moved_from.items():
                _agent_write_config(agent, _moved_name, _moved_cfg)
        else:
            for _path, _text in _texts:
                _cfg.write_config_text(_text, _path)
            _register_config_path(target_path)
        if agent:
            threading.Thread(target=lambda: _git_push_agent_if_enabled(agent, 'route save'), daemon=True).start()
        else:
            threading.Thread(target=lambda: _git_push_if_enabled('route save'), daemon=True).start()
        add_notification('success', _i18n.lazy_gettext('Route %(name)s updated', name=svc_name) if is_edit
                         else _i18n.lazy_gettext('Route %(name)s created', name=svc_name))
        msg = (gettext('Route %(name)s updated', name=svc_name) if is_edit
               else gettext('Route %(name)s created', name=svc_name))
        if fetch:
            return jsonify({'ok': True, 'message': msg})
        flash(msg, "success")
    except _cfg.ConfigUnreadable as e:
        if fetch:
            return jsonify({'ok': False, 'message': e.message}), 409
        flash(_i18n.shown(e.message), "error")
    except Exception:
        logger.exception("Error saving configuration")
        if fetch:
            return jsonify({'ok': False, 'message': gettext('Error saving configuration')}), 500
        flash(gettext('Error saving configuration'), "error")
    return redirect(url_for('index'))


def _transport_in_use(config, name, exclude_service='', rest=()):
    http = config.get('http') or {}
    for sname, sdef in (http.get('services') or {}).items():
        if sname == exclude_service or not isinstance(sdef, dict):
            continue
        lb = sdef.get('loadBalancer')
        if isinstance(lb, dict) and lb.get('serversTransport') == name:
            return True
    if _used_in_rest(rest, lambda cfg: _links_transport(cfg, 'http', name)):
        return True
    try:
        disabled = load_settings().get('disabled_routes', {}) or {}
    except Exception:
        return True
    for snap in disabled.values():
        if not isinstance(snap, dict):
            continue
        svc = snap.get('service')
        if not isinstance(svc, dict):
            continue
        lb = svc.get('loadBalancer')
        if isinstance(lb, dict) and lb.get('serversTransport') == name:
            return True
    return False


def _tcp_transport_in_use(config, name, rest=()):
    tcp = config.get('tcp') or {}
    for sdef in (tcp.get('services') or {}).values():
        lb = sdef.get('loadBalancer') if isinstance(sdef, dict) else None
        if isinstance(lb, dict) and lb.get('serversTransport') == name:
            return True
    if _used_in_rest(rest, lambda cfg: _links_transport(cfg, 'tcp', name)):
        return True
    try:
        disabled = load_settings().get('disabled_routes', {}) or {}
    except Exception:
        return True
    for snap in disabled.values():
        if not isinstance(snap, dict) or snap.get('protocol') != 'tcp':
            continue
        lb = _cfg.as_dict(_cfg.as_dict(snap.get('service')).get('loadBalancer'))
        if lb.get('serversTransport') == name:
            return True
    return False


def _drop_owned_tcp_transport(config, name, ledger, agent_id='', rest=()):
    key = _tcp_tp.ledger_key(name, agent_id)
    if not name or key not in ledger:
        return False
    tcp = config.get('tcp') or {}
    transports = tcp.get('serversTransports') or {}
    if name in transports:
        if _tcp_transport_in_use(config, name, rest):
            return False
        del transports[name]
        if not transports and 'serversTransports' in tcp:
            del tcp['serversTransports']
    ledger.pop(key, None)
    return True


def _service_transport_link(service) -> str:
    lb = service.get('loadBalancer') if isinstance(service, dict) else None
    return str(lb.get('serversTransport') or '') if isinstance(lb, dict) else ''


def _drop_owned_transport(config, svc_name, ledger, agent_id='', name='', rest=()):
    if not svc_name and not name:
        return False
    name = name or f"{svc_name}-transport"
    key = f"agent_{agent_id}::tp::{name}" if agent_id else f"tp::{name}"
    if key not in ledger:
        return False
    http = config.get('http') or {}
    transports = http.get('serversTransports') or {}
    if name in transports:
        if _transport_in_use(config, name, exclude_service=svc_name, rest=rest):
            return False
        del transports[name]
        if not transports and 'serversTransports' in http:
            del http['serversTransports']
    ledger.pop(key, None)
    return True


@app.route('/delete/<router_id>', methods=['POST'])
@csrf_protect
@login_required
@_config_edit
def delete_entry(router_id):
    fetch = _is_fetch()
    try:
        settings        = load_settings()
        config_file_raw = request.form.get('configFile', '').strip()
        agent_id        = _edit_agent_id()
        agent           = _agent_by_id(agent_id) if agent_id else None
        plain_id = router_id.split('::', 1)[1] if '::' in router_id else router_id
        enabled  = {'true': True, 'false': False}.get(request.form.get('enabled', '').strip().lower())
        proto    = request.form.get('protocol', '').strip().lower()
        sections = (proto,) if proto in ('http', 'tcp', 'udp') else ('http', 'tcp', 'udp')
        paused   = {k: v for k, v in (settings.get('disabled_routes') or {}).items()
                    if len(sections) > 1 or (isinstance(v, dict) and v.get('protocol', 'http') == proto)}
        deleted = False
        _del_ledger = dict(settings.get('managed_middlewares', {}) or {})
        _del_ledger_changed = False
        searched, all_configs = [], {}
        id_file = router_id.split('::', 1)[0] if '::' in router_id else ''
        sent_file, own_key = config_file_raw, f"agent_{agent_id}::{router_id}" if agent else router_id
        if agent and enabled is False and config_file_raw and own_key in paused \
                and config_file_raw not in _stored_files(own_key, paused[own_key]):
            all_configs = _agent_load_configs(agent)
        elif agent and enabled is not False:
            all_configs = _agent_load_configs(agent)
            if enabled or own_key not in paused:
                config_file_raw = _only_agent_file(all_configs, config_file_raw)
            id_file = _only_agent_file(all_configs, id_file)
            elsewhere    = id_file and config_file_raw and id_file != config_file_raw
            search_paths = [] if elsewhere else _agent_files(all_configs, id_file or config_file_raw)
            config_file_raw = config_file_raw or id_file
            searched = [all_configs[f] for f in search_paths]
        elif enabled is not False:
            search_paths = _host_files(config_file_raw or id_file) if config_file_raw or id_file else env.CONFIG_PATHS
            if config_file_raw and id_file:
                own = {os.path.realpath(p) for p in _stored_in(id_file)}
                search_paths = [p for p in search_paths if os.path.realpath(p) in own]
            if _stored_scope(router_id)[0]:
                search_paths = []
            searched = _readable_configs(search_paths)
        elif not agent:
            search_paths = []
        chosen = bool(config_file_raw)
        here   = _deletes_from(config_file_raw or id_file, all_configs if agent else None)
        shown  = _shown_as(sent_file, all_configs if agent else None)
        split  = _asked_file(id_file, sent_file, all_configs if agent else None)[1]
        if len(sections) > 1:
            found = set(_types_of(plain_id, searched))
            if not enabled:
                rows, exact = _stored_routes(paused, router_id, agent_id if agent else '', here, chosen, shown)
                if exact or '::' not in router_id or enabled is None and not found and not split:
                    found |= {_stored_type(paused[k]) for k in rows}
            types = [t for t in ROUTE_TYPES if t in found] + sorted(found - set(ROUTE_TYPES))
            if len(types) > 1:
                needed = _type_needed(plain_id, types, 'protocol')
                if fetch:
                    return jsonify(needed), 409
                flash(needed['message'], "error")
                return redirect(url_for('index'))
        live = [] if enabled is False else _holding(search_paths, plain_id, sections, all_configs if agent else None)
        rows, exact = ([], False) if enabled else _stored_routes(paused, router_id, agent_id if agent else '', here, chosen, shown)
        rows = [k for k in rows if exact or enabled is None and not split or '::' not in router_id]
        several = _several_places(plain_id, live if agent else [_file_label(p) for p in live],
                                  [_stored_files(k, paused[k])[0] for k in rows if exact or '::' not in router_id],
                                  all_configs if agent else None)
        if several:
            if fetch:
                return jsonify(several), 409
            flash(several['message'], "error")
            return redirect(url_for('index'))
        if enabled is False:
            pass
        elif agent:
            for fname, config in all_configs.items():
                if fname not in search_paths:
                    continue
                others = [c for f, c in all_configs.items() if f != fname]
                for sec in sections:
                    if _remove_router(config, sec, plain_id, _del_ledger, agent_id, others, rest=others):
                        _del_ledger_changed = True
                        _agent_write_config(agent, fname, config)
                        deleted = True
                        break
                if deleted:
                    break
        else:
            _cache = {}
            for target_path in search_paths:
                if target_path not in _cache:
                    _cache[target_path] = load_config(target_path)
                config = _cache[target_path]
                others = _other_configs(current=target_path, cache=_cache)
                for sec in sections:
                    if _remove_router(config, sec, plain_id, _del_ledger, '', others, rest=_rest_configs(current=target_path)):
                        _del_ledger_changed = True
                        create_backup(target_path)
                        save_config(_strip_empty_sections(config), target_path)
                        deleted = True
                        break
                if deleted:
                    break
        if not deleted and not enabled:
            if rows:
                disabled = dict(settings.get('disabled_routes', {}))
                disabled.pop(rows[0])
                _save_disabled_routes(settings, disabled)
                deleted = True
        if not deleted:
            if fetch:
                return jsonify({'ok': False, 'message': gettext('Route "%(plain_id)s" not found', plain_id=plain_id)}), 404
            flash(gettext('Route "%(plain_id)s" not found', plain_id=plain_id), "error")
            return redirect(url_for('index'))
        if agent:
            threading.Thread(target=lambda: _git_push_agent_if_enabled(agent, 'route delete'), daemon=True).start()
        else:
            threading.Thread(target=lambda: _git_push_if_enabled('route delete'), daemon=True).start()
        if _del_ledger_changed:
            _save_edit_dicts(managed_middlewares=_del_ledger)
        add_notification('warning', _i18n.lazy_gettext('Route %(name)s deleted', name=plain_id))
        msg = gettext('Route %(name)s deleted', name=plain_id)
        if fetch:
            return jsonify({'ok': True, 'message': msg})
        flash(msg, "success")
    except _cfg.ConfigUnreadable as e:
        if fetch:
            return jsonify({'ok': False, 'message': e.message}), 409
        flash(_i18n.shown(e.message), "error")
    except Exception:
        logger.exception("Delete error")
        if fetch:
            return jsonify({'ok': False, 'message': gettext('Error deleting')}), 500
        flash(gettext('Error deleting'), "error")
    return redirect(url_for('index'))


@app.route('/save-middleware', methods=['POST'])
@csrf_protect
@login_required
@_config_edit
def save_middleware():
    fetch = _is_fetch()
    try:
        mw_name         = request.form.get('middlewareName', '').strip()
        mw_content      = request.form.get('middlewareContent', '').strip()
        is_edit         = request.form.get('isMwEdit') == 'true'
        original_id     = request.form.get('originalMwId', '')
        mw_protocol     = request.form.get('mwProtocol', 'http').strip().lower()
        if mw_protocol not in ('http', 'tcp'):
            mw_protocol = 'http'
        original_proto  = request.form.get('originalMwProtocol', '').strip().lower()
        if original_proto not in ('http', 'tcp'):
            original_proto = mw_protocol
        config_file_raw = request.form.get('configFile', '').strip()
        agent_id        = _edit_agent_id()
        agent           = _agent_by_id(agent_id) if agent_id else None
        cfg_filename    = config_file_raw or 'dynamic.yml'
        target_path     = None if agent else (_resolve_config_path(config_file_raw) or env.CONFIG_PATH)
        if not mw_name:
            if fetch:
                return jsonify({'ok': False, 'message': gettext('Middleware name is required')}), 400
            flash(gettext('Middleware name is required'), "error")
            return redirect(url_for('index'))
        mw_name_err = _naming.name_error(mw_name)
        if mw_name_err:
            if fetch:
                return jsonify({'ok': False, 'message': mw_name_err}), 400
            flash(mw_name_err, "error")
            return redirect(url_for('index'))
        if not mw_content:
            if fetch:
                return jsonify({'ok': False, 'message': gettext('Middleware content cannot be empty')}), 400
            flash(gettext('Middleware content cannot be empty'), "error")
            return redirect(url_for('index'))
        try:
            parsed_mw = SafeYAML(typ='safe').load(mw_content)
        except Exception as ye:
            msg = gettext('Invalid YAML: %(error)s', error=ye)
            if fetch:
                return jsonify({'ok': False, 'message': msg}), 400
            flash(msg, "error")
            return redirect(url_for('index'))
        if parsed_mw is None or not isinstance(parsed_mw, dict) or not parsed_mw:
            if fetch:
                return jsonify({'ok': False, 'message': gettext('Middleware content is empty or invalid')}), 400
            flash(gettext('Middleware content is empty or invalid'), "error")
            return redirect(url_for('index'))
        wrapper = next((k for k in ('http', 'tcp', 'udp') if k in parsed_mw), None)
        if wrapper:
            section = parsed_mw.get(wrapper)
            inner = section.get('middlewares') if isinstance(section, dict) else None
            if wrapper == 'udp' or len(parsed_mw) != 1 or not isinstance(inner, dict) or not inner:
                msg = gettext('Paste the middleware body, or a full http:/tcp: block holding a single middleware')
                if fetch:
                    return jsonify({'ok': False, 'message': msg}), 400
                flash(msg, "error")
                return redirect(url_for('index'))
            if len(inner) > 1:
                msg = gettext('That block defines several middlewares - paste one at a time')
                if fetch:
                    return jsonify({'ok': False, 'message': msg}), 400
                flash(msg, "error")
                return redirect(url_for('index'))
            body = next(iter(inner.values()))
            if not isinstance(body, dict) or not body:
                msg = gettext('The middleware in that block has no configuration')
                if fetch:
                    return jsonify({'ok': False, 'message': msg}), 400
                flash(msg, "error")
                return redirect(url_for('index'))
            parsed_mw = body
            mw_protocol = wrapper
        if mw_protocol == 'tcp' and not set(parsed_mw.keys()) <= {'ipAllowList', 'ipWhiteList', 'inFlightConn'}:
            msg = gettext('TCP middlewares support only ipAllowList and inFlightConn')
            if fetch:
                return jsonify({'ok': False, 'message': msg}), 400
            flash(msg, "error")
            return redirect(url_for('index'))
        if agent:
            _agent_cfgs  = _agent_load_configs(agent)
            cfg_filename = _agent_write_target(_agent_cfgs, config_file_raw)
            config = _agent_config_for_write(_agent_cfgs, cfg_filename)
        else:
            config = load_config(target_path)
        _same_mw = is_edit and original_id in ('', mw_name) and original_proto == mw_protocol
        if not _same_mw and _entry_in_files(mw_name, mw_protocol, 'middlewares', agent, target_path):
            msg = gettext('A middleware named %(name)s already exists', name=mw_name)
            if fetch:
                return jsonify({'ok': False, 'message': msg}), 409
            flash(msg, "error")
            return redirect(url_for('index'))
        _here  = cfg_filename if agent else target_path
        _steps = []
        if is_edit and original_id and (original_id != mw_name or original_proto != mw_protocol):
            _files = _agent_load_configs(agent) if agent else {_p: load_config(_p) for _p in env.CONFIG_PATHS}
            for _unreadable in getattr(_files, 'unreadable', {}).values():
                raise _unreadable
            _files[_here] = config
            _users = _middleware_users(_files, original_id, original_proto, agent_id if agent else '')[0] if original_proto != mw_protocol else []
            if _users:
                msg = gettext('%(child)s is still used by %(users)s', child=original_id, users=_name_list(_users))
                if fetch:
                    return jsonify({'ok': False, 'message': msg, 'inUseBy': _users}), 409
                flash(msg, "error")
                return redirect(url_for('index'))
            _before = copy.deepcopy(config)
        elif not agent:
            create_backup(target_path)
        config.setdefault(mw_protocol, {}).setdefault('middlewares', {})
        if is_edit and original_id and (original_id != mw_name or original_proto != mw_protocol):
            _old_mw = config.get(original_proto, {}).get('middlewares', {}).pop(original_id, None)
            _stored = None
            if original_id != mw_name and original_proto == mw_protocol:
                _retarget_middleware(config, mw_protocol, original_id, mw_name)
                for _where, _doc in _files.items():
                    _was = copy.deepcopy(_doc)
                    if _doc is not config and _retarget_middleware(_doc, mw_protocol, original_id, mw_name):
                        _steps.append((_where, _doc, _was))
                _stored = _stored_with_middleware(mw_protocol, original_id, mw_name, agent_id if agent else '')
            config[mw_protocol]['middlewares'][mw_name] = parsed_mw
            if _old_mw is not None and (_steps or _stored is not None):
                _both = copy.deepcopy(config)
                _both[mw_protocol]['middlewares'][original_id] = _old_mw
                _steps = [(_here, _both, _before), *_steps, (_here, config, _both)]
            else:
                _steps = [(_here, config, _before), *_steps]
            _write_in_order(agent, _steps, _stored)
        config[mw_protocol]['middlewares'][mw_name] = parsed_mw
        if agent:
            if not _steps:
                _agent_write_config(agent, cfg_filename, config)
            threading.Thread(target=lambda: _git_push_agent_if_enabled(agent, 'middleware save'), daemon=True).start()
        else:
            if not _steps:
                save_config(_strip_empty_sections(config), target_path)
            _register_config_path(target_path)
            threading.Thread(target=lambda: _git_push_if_enabled('middleware save'), daemon=True).start()
        add_notification('success', _i18n.lazy_gettext('Middleware %(name)s updated', name=mw_name) if is_edit
                         else _i18n.lazy_gettext('Middleware %(name)s created', name=mw_name))
        msg = (gettext('Middleware %(name)s updated', name=mw_name) if is_edit
               else gettext('Middleware %(name)s created', name=mw_name))
        if fetch:
            return jsonify({'ok': True, 'message': msg})
        flash(msg, "success")
    except _FilesNotWritten as e:
        if fetch:
            return jsonify({'ok': False, 'message': e.message}), e.status
        flash(_i18n.shown(e.message), "error")
    except _cfg.ConfigUnreadable as e:
        if fetch:
            return jsonify({'ok': False, 'message': e.message}), 409
        flash(_i18n.shown(e.message), "error")
    except Exception:
        logger.exception("Middleware save error")
        if fetch:
            return jsonify({'ok': False, 'message': gettext('Error saving middleware')}), 500
        flash(gettext('Error saving middleware'), "error")
    return redirect(url_for('index'))


def _retarget_service(config, old: str, new: str) -> bool:
    bare = _naming.own_name(old)
    changed = False
    for rdata in _definition_section(config, 'http', 'routers').values():
        if isinstance(rdata, dict) and _naming.refers_to(rdata.get('service'), bare):
            rdata['service'] = new
            changed = True
    for sdata in ((config.get('http') or {}).get('services') or {}).values():
        if not isinstance(sdata, dict):
            continue
        for kind in ('weighted', 'mirroring', 'failover', 'highestRandomWeight'):
            block = sdata.get(kind)
            if not isinstance(block, dict):
                continue
            for key in ('service', 'fallback'):
                if _naming.refers_to(block.get(key), bare):
                    block[key] = new
                    changed = True
            for child in (block.get('services') or []) + (block.get('mirrors') or []):
                if isinstance(child, dict) and _naming.refers_to(child.get('name'), bare):
                    child['name'] = new
                    changed = True
    for mw_def in ((config.get('http') or {}).get('middlewares') or {}).values():
        for block in _svc_own.middleware_service_refs(mw_def):
            if _naming.refers_to(block['service'], bare):
                block['service'] = new
                changed = True
    return changed


def _cascade_across_configs(agent, fn, already=''):
    touched = []
    if agent:
        for fname, cfg in _agent_load_configs(agent).items():
            if fname == already:
                continue
            if fn(cfg):
                _agent_write_config(agent, fname, cfg)
                touched.append(fname)
        return touched
    for path in env.CONFIG_PATHS:
        if path == already or os.path.basename(path) == already:
            continue
        cfg = load_config(path)
        if fn(cfg):
            create_backup(path)
            save_config(_strip_empty_sections(cfg), path)
            touched.append(os.path.basename(path))
    return touched


class _FilesNotWritten(Exception):
    def __init__(self, message, status):
        super().__init__(message)
        self.message, self.status = message, status


def _file_blocked(path) -> bool:
    folder = os.path.dirname(path) or '.'
    try:
        flags = os.statvfs(path if os.path.exists(path) else folder).f_flag
    except OSError:
        return True
    return bool(flags & os.ST_RDONLY) or not os.access(folder, os.W_OK | os.X_OK)


def _text_of(path):
    try:
        with open(path, newline='') as f:
            return f.read()
    except FileNotFoundError:
        return None


def _put_text_back(path, text):
    if _text_of(path) == text:
        return
    if text is None:
        os.unlink(path)
    else:
        _cfg.write_config_text(text, path)


def _put_agent_file_back(agent, name, before):
    if (_agent_load_configs(agent).get(name) or {}) != (before or {}):
        _agent_write_config(agent, name, before)


def _write_in_order(agent, steps, stored=None):
    name  = lambda where: where if agent else _file_label(where)
    texts = [(_cfg.dump_config_text if agent else _cfg.render_config)(_strip_empty_sections(after), where) for where, after, _before in steps]
    if not agent:
        blocked = next((w for w, _after, _before in steps if _file_blocked(w)), None)
        if blocked:
            raise _FilesNotWritten(gettext('%(file)s cannot be written here: the file or its folder is read-only.', file=name(blocked)), 409)
        for where in dict.fromkeys(w for w, _after, _before in steps):
            create_backup(where)
    kept    = copy.deepcopy(load_settings().get('disabled_routes') or {}) if stored is not None else None
    undo    = []
    current = ''
    try:
        for i, (where, after, before) in enumerate(steps):
            if stored is not None and i == len(steps) - 1:
                current = os.path.basename(env.SETTINGS_PATH)
                undo.append((current, lambda: _save_edit_dicts(disabled_routes=kept)))
                _save_edit_dicts(disabled_routes=stored)
            current = name(where)
            if agent:
                undo.append((current, lambda w=where, b=before: _put_agent_file_back(agent, w, b)))
                _agent_write_config(agent, where, after)
            else:
                undo.append((current, lambda w=where, t=_text_of(where): _put_text_back(w, t)))
                _cfg.write_config_text(texts[i], where)
    except Exception as e:
        logger.exception(f"Could not write {current}, putting the other files back")
        changed = len(undo) > 1
        while undo:
            try:
                undo[-1][1]()
            except Exception:
                logger.exception(f"Could not put {undo[-1][0]} back")
                break
            undo.pop()
        left = list(dict.fromkeys(n for n, _back in undo))
        if left:
            text = gettext('%(file)s could not be written, and these could not be put back: %(files)s', file=current, files=', '.join(left))
        elif changed:
            text = gettext('%(file)s could not be written, so the other files were put back', file=current)
        else:
            text = gettext('%(file)s could not be written, so nothing was saved: %(detail)s', file=current,
                           detail=gettext('the agent answered HTTP %(status)s', status=e.response.status_code)
                           if isinstance(e, requests.HTTPError) and e.response is not None else _i18n.shown_error(e))
        raise _FilesNotWritten(text, 500) from e


def _static_plugins(doc) -> dict:
    block = ((doc or {}).get('experimental') or {}).get('plugins') or {}
    return {k: v for k, v in block.items() if isinstance(v, dict)}


def _plugin_diff(before: dict, after: dict) -> tuple:
    gone = [k for k in before if k not in after]
    added = [k for k in after if k not in before]
    renames = {}
    for old in list(gone):
        mod = str(before[old].get('moduleName') or '').strip()
        if not mod:
            continue
        for new in list(added):
            if str(after[new].get('moduleName') or '').strip() == mod:
                renames[old] = new
                gone.remove(old)
                added.remove(new)
                break
    return renames, gone


def _middlewares_using_plugin(configs, name: str) -> list:
    out = []
    for cfg in configs:
        for section in ('http', 'tcp'):
            for mname, mdata in ((cfg.get(section) or {}).get('middlewares') or {}).items():
                if isinstance(mdata, dict) and isinstance(mdata.get('plugin'), dict) \
                        and name in mdata['plugin']:
                    out.append(mname)
    return sorted(set(out))


def _retarget_plugin(config, old: str, new: str) -> bool:
    changed = False
    for section in ('http', 'tcp'):
        for mdata in ((config.get(section) or {}).get('middlewares') or {}).values():
            if not isinstance(mdata, dict):
                continue
            block = mdata.get('plugin')
            if isinstance(block, dict) and old in block:
                block[new] = block.pop(old)
                changed = True
    return changed


def _retarget_tls_option(config, old: str, new: str) -> bool:
    bare = _naming.own_name(old)
    changed = False
    for section in ('http', 'tcp'):
        for rdata in ((config.get(section) or {}).get('routers') or {}).values():
            if not isinstance(rdata, dict):
                continue
            tls = rdata.get('tls')
            if isinstance(tls, dict) and _naming.refers_to(tls.get('options'), bare):
                tls['options'] = new
                changed = True
    return changed


def _tls_option_routers_using(configs, name: str, agent_id: str = '') -> list:
    routers = [item for cfg in configs for section in ('http', 'tcp')
               for item in _definition_section(cfg, section, 'routers').items()]
    routers += [(rname, snap['router']) for rname, snap in _switched_off_routes(('http', 'tcp'), agent_id)]
    return sorted({rname for rname, rdata in routers if isinstance(rdata, dict)
                   and _naming.refers_to(_cfg.as_dict(rdata.get('tls')).get('options'), name)})


def _middleware_lists(config, proto: str):
    for rname, rdata in _definition_section(config, proto, 'routers').items():
        if isinstance(rdata, dict) and rdata.get('middlewares'):
            yield rname, rdata, False
    if proto == 'http':
        for mname, mdata in _definition_section(config, proto, 'middlewares').items():
            chain = mdata.get('chain') if isinstance(mdata, dict) else None
            if isinstance(chain, dict) and chain.get('middlewares'):
                yield mname, chain, True


_GUARD_TYPES = {'basicauth', 'digestauth', 'forwardauth', 'ipallowlist', 'ipwhitelist'}


def _middleware_reach(files, name: str, proto: str):
    kinds, members = {}, {}
    for cfg in files.values():
        for mname, mdata in _definition_section(cfg, proto, 'middlewares').items():
            kinds.setdefault(mname, set()).update(str(kind).lower() for kind in _cfg.as_dict(mdata))
        for owner, holder, chain in _middleware_lists(cfg, proto):
            if chain:
                members.setdefault(owner, set()).update(_naming.own_name(ref) or str(ref) for ref in _to_list(holder['middlewares']))

    def inside(start):
        seen, todo = {start}, [start]
        while todo:
            new = members.get(todo.pop(), set()) - seen
            seen |= new
            todo += new
        return seen

    chains = {owner for owner in members if owner != name and name in inside(owner)}
    return chains, set().union(*(kinds.get(member, {'elsewhere'}) for member in inside(name)))


def _middleware_users(files, name: str, proto: str, agent_id: str = '', chains=()):
    lists = [(owner, where if agent_id else _file_label(where), holder, chain)
             for where, cfg in files.items() for owner, holder, chain in _middleware_lists(cfg, proto)]
    lists += [(rname, _stored_files('', snap)[0], snap['router'], False) for rname, snap in _switched_off_routes((proto,), agent_id)]
    direct, through = [], []
    for owner, where, holder, chain in lists:
        refs = _to_list(holder.get('middlewares'))
        if any(_naming.refers_to(ref, name) for ref in refs):
            direct.append((owner, where, chain))
        elif not chain and any(_naming.own_name(ref) in chains for ref in refs):
            through.append((owner, where, chain))
    names = [owner for owner, _where, _chain in direct + through]

    def shown(users):
        return sorted(f'{owner} ({where})' if where and names.count(owner) > 1 else owner for owner, where, _chain in users)

    return shown(direct), shown(through), shown(user for user in direct + through if not user[2])


def _middleware_delete_question(files, searched, name: str, proto: str, agent=None):
    chains, kinds = _middleware_reach(files, name, proto)
    users, through, routes = _middleware_users(files, name, proto, str(agent['id']) if agent else '', chains)
    external = _live_middleware_users({name}, proto, agent)
    beyond   = [user for user in _live_middleware_users(chains, proto, agent) if user not in external] if chains else []
    if not users and not external:
        return None
    through, routes = through + beyond, routes + beyond
    twins = sorted(where if agent else _file_label(where) or os.path.basename(where) for where, cfg in files.items()
                   if where not in searched and name in _definition_section(cfg, proto, 'middlewares'))
    if twins:
        keeping = sorted(set(users + through + external))
        msg = gettext('%(name)s is also defined in %(files)s. These keep the name and then use the settings from there: %(users)s. '
                      'If this one is a sign-in and the other is not, their routes are open to everyone',
                      name=name, files=', '.join(twins), users=', '.join(keeping))
        return {'message': msg, 'inUseBy': [], 'externalUsers': [], 'needsConfirm': True, 'definedIn': twins, 'keptBy': keeping}
    body, warnings = {'inUseBy': users + external, 'externalUsers': external}, []
    if through:
        body['viaChain'] = through
        warnings.append(gettext('These routes use it through a chain: %(routes)s', routes=', '.join(through)))
    if routes and kinds & _GUARD_TYPES:
        body['opens'] = routes
        warnings.append(gettext('Without it, these routes lose their sign-in or allow list: %(routes)s', routes=', '.join(routes)))
    elif routes and kinds & {'plugin', 'elsewhere'}:
        body['mayOpen'] = routes
        if 'plugin' in kinds:
            warnings.append(gettext('This is a plugin, or a chain that uses one. If that plugin does the sign-in, these routes lose it: %(routes)s',
                                    routes=', '.join(routes)))
        else:
            warnings.append(gettext('These routes, and routes that use it through a chain, then work without it. '
                                    'If it is a sign-in, they are open to everyone'))
    body['message'] = gettext('%(child)s is still used by %(users)s', child=name, users=_name_list(body['inUseBy']))
    if warnings:
        body['warning']  = '. '.join(warnings)
        body['message'] += '. ' + body['warning']
    return body


def _stored_with_middleware(proto: str, old: str, new: str, agent_id: str = ''):
    after  = copy.deepcopy(load_settings().get('disabled_routes') or {})
    prefix = f'agent_{agent_id}::' if agent_id else ''
    hits   = [_retarget_middleware({proto: {'routers': {'x': snap['router']}}}, proto, old, new) for key, snap in after.items()
              if isinstance(snap, dict) and isinstance(snap.get('router'), dict) and snap.get('protocol', 'http') == proto
              and (key.startswith(prefix) if prefix else not key.startswith('agent_'))]
    return after if any(hits) else None


def _live_middleware_users(names, proto: str, agent=None) -> list:
    wanted = {f'{_naming.own_name(name)}@file' for name in names if _naming.own_name(name)}
    if not wanted:
        return []
    try:
        if agent:
            resp = _agent_request(agent, 'GET', '/api/traefik/middlewares')
            data = resp.json() if resp.ok else {}
            items = data.get(proto) if isinstance(data, dict) else []
        else:
            items = traefik_api_get_all(f'/api/{proto}/middlewares')
    except Exception as e:
        logger.debug(f"Live middleware usage unavailable: {e}")
        return []
    out = set()
    for mw in (items if isinstance(items, list) else []):
        if not isinstance(mw, dict) or mw.get('name') not in wanted:
            continue
        for router in (mw.get('usedBy') or []):
            router = str(router)
            if '@' in router and not router.endswith('@file'):
                out.add(router)
    return sorted(out)


def _retarget_middleware(config, proto: str, old: str, new: str) -> bool:
    changed = False
    for _owner, holder, chain in list(_middleware_lists(config, proto)):
        refs = _to_list(holder['middlewares'])
        if not any(_naming.refers_to(ref, old) for ref in refs):
            continue
        rebuilt = [new if _naming.refers_to(ref, old) else ref for ref in refs
                   if new or not _naming.refers_to(ref, old)]
        changed = True
        if rebuilt or chain:
            holder['middlewares'] = rebuilt
        else:
            holder.pop('middlewares', None)
    return changed


@app.route('/delete-middleware/<mw_name>', methods=['POST'])
@csrf_protect
@login_required
@_config_edit
def delete_middleware(mw_name):
    fetch = _is_fetch()
    try:
        config_file_raw = request.form.get('configFile', '').strip()
        agent_id        = _edit_agent_id()
        agent           = _agent_by_id(agent_id) if agent_id else None
        force           = str(request.form.get('force', '')).strip().lower() in ('1', 'true', 'yes')
        if agent:
            _files = _agent_load_configs(agent)
            _target = _agent_write_target(_files, config_file_raw, '')
            for _unreadable in getattr(_files, 'unreadable', {}).values():
                raise _unreadable
        else:
            _files = {_p: load_config(_p) for _p in env.CONFIG_PATHS}
            _target = _resolve_config_path(config_file_raw) if config_file_raw else ''
            if config_file_raw and not _target:
                msg = gettext('The file %(file)s cannot be used, so nothing was saved', file=config_file_raw)
                if fetch:
                    return jsonify({'ok': False, 'message': msg}), 400
                flash(msg, "error")
                return redirect(url_for('index'))
            if _target and _target not in _files:
                _files[_target] = load_config(_target)
        _searched = {f: c for f, c in _files.items() if not _target or f == _target}
        _fits     = [p for p in ('http', 'tcp')
                     if any(mw_name in _definition_section(c, p, 'middlewares') for c in _searched.values())]
        proto     = request.form.get('mwProtocol', '').strip().lower()
        if proto in ('http', 'tcp'):
            _fits = [p for p in _fits if p == proto]
        if len(_fits) != 1:
            msg = (gettext('%(name)s exists as an HTTP and as a TCP middleware. Send mwProtocol to pick one', name=mw_name) if _fits
                   else gettext('Middleware %(name)s not found', name=mw_name))
            if fetch:
                return jsonify({'ok': False, 'message': msg}), 409 if _fits else 404
            flash(msg, "error")
            return redirect(url_for('index'))
        proto = _fits[0]
        _last = not any(mw_name in _definition_section(c, proto, 'middlewares')
                        for f, c in _files.items() if f not in _searched)
        _question = None if force else _middleware_delete_question(_files, _searched, mw_name, proto, agent)
        if _question:
            if fetch:
                return jsonify({'ok': False, **_question}), 409
            flash(_question['message'], "error")
            return redirect(url_for('index'))
        _using, _defining = [], []
        for _where, config in _files.items():
            _before = copy.deepcopy(config)
            _found  = _where in _searched and mw_name in _definition_section(config, proto, 'middlewares')
            if _found:
                del config[proto]['middlewares'][mw_name]
            if (_last and _retarget_middleware(config, proto, mw_name, '')) or _found:
                (_defining if _found else _using).append((_where, config, _before))
        _write_in_order(agent, _using + _defining, _stored_with_middleware(proto, mw_name, '', agent_id if agent else '') if _last else None)
        if agent:
            threading.Thread(target=lambda: _git_push_agent_if_enabled(agent, 'middleware delete'), daemon=True).start()
        else:
            threading.Thread(target=lambda: _git_push_if_enabled('middleware delete'), daemon=True).start()
        add_notification('warning', _i18n.lazy_gettext('Middleware %(name)s deleted', name=mw_name))
        msg = gettext('Middleware %(name)s deleted', name=mw_name)
        if fetch:
            return jsonify({'ok': True, 'message': msg})
        flash(msg, "success")
    except _FilesNotWritten as e:
        if fetch:
            return jsonify({'ok': False, 'message': e.message}), e.status
        flash(_i18n.shown(e.message), "error")
    except _cfg.ConfigUnreadable as e:
        if fetch:
            return jsonify({'ok': False, 'message': e.message}), 409
        flash(_i18n.shown(e.message), "error")
    except Exception:
        logger.exception("Middleware delete error")
        if fetch:
            return jsonify({'ok': False, 'message': gettext('Error deleting middleware')}), 500
        flash(gettext('Error deleting middleware'), "error")
    return redirect(url_for('index'))


def _oidc_redirect_uri() -> str:
    if env.OIDC_REDIRECT_URI:
        return env.OIDC_REDIRECT_URI
    address  = url_for('oidc_callback', _external=True)
    language = request.environ.get(_i18n.URL_LOCALE_KEY)
    if not language:
        return address
    before, _, path = address.rpartition(f'/{language}/')
    return f'{before}/{path}'


def _oidc_issuer_matches(issuer, provider_url) -> bool:
    return bool(issuer) and str(issuer).rstrip('/') == str(provider_url or '').rstrip('/')


_ENTRA_HOSTS = ('login.microsoftonline.com',)
_ENTRA_GUID = r'([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})'
_ENTRA_ISSUER = re.compile(rf'https://login\.microsoftonline\.com/{_ENTRA_GUID}/v2\.0|https://sts\.windows\.net/{_ENTRA_GUID}/')


def _oidc_entra_tenant(issuer, provider_url) -> str:
    if not isinstance(issuer, str):
        return ''
    try:
        parsed = urlparse(str(provider_url or ''))
    except ValueError:
        return ''
    if parsed.scheme != 'https' or parsed.netloc.lower() not in _ENTRA_HOSTS:
        return ''
    match = _ENTRA_ISSUER.fullmatch(issuer)
    return (match.group(1) or match.group(2)) if match else ''


def _oidc_discovery(provider_url: str) -> dict:
    disc = http_ua.get(f"{provider_url}/.well-known/openid-configuration", timeout=5, allow_redirects=False)
    if disc.status_code >= 300:
        raise requests.HTTPError(f'discovery answered HTTP {disc.status_code}', response=disc)
    cfg = disc.json()
    if not isinstance(cfg, dict):
        raise ValueError('discovery document is not a JSON object')
    if not _oidc_issuer_matches(cfg.get('issuer'), provider_url):
        if _oidc_entra_tenant(cfg.get('issuer'), provider_url):
            logger.info("OIDC accepted the Microsoft Entra issuer %r for %r, the tenant ID URL is recommended",
                        cfg.get('issuer'), provider_url)
            return cfg
        raise ValueError(f"discovery issuer {cfg.get('issuer')!r} does not match the provider URL {provider_url!r}")
    return cfg


_OIDC_AGAIN_SECONDS = 600
_OIDC_AGAIN_LEEWAY = 60


def _forget_sign_in_again():
    session.pop(_confirm.SIGNED_IN_AGAIN, None)
    started = session.pop(_confirm.SIGN_IN_AGAIN_STARTED, None)
    if not isinstance(started, int) or not 0 <= int(time.time()) - started <= _OIDC_AGAIN_SECONDS:
        return None
    return started


def _oidc_signed_in_since(claims: dict, started: int) -> bool:
    sent = claims.get('auth_time')
    if sent is None:
        logger.info(f"OIDC sign-in from {request.remote_addr} counts as a new one, "
                    "but the provider sent no auth_time to prove it")
        return True
    try:
        at = int(sent)
    except (TypeError, ValueError, OverflowError):
        at = 0
    return at >= max(started, int(time.time()) - _confirm.RECENT_SECONDS) - _OIDC_AGAIN_LEEWAY


@app.route('/auth/oidc/login')
@limiter.limit("10 per minute")
def oidc_login():
    _forget_sign_in_again()
    s = load_settings()
    silent = request.args.get('silent') == '1'
    if silent:
        session['oidc_auto_tried'] = True
    session['oidc_silent'] = silent
    if not s.get('oidc_enabled'):
        return redirect(url_for('login'))
    provider_url = s.get('oidc_provider_url', '').rstrip('/')
    if not provider_url:
        return redirect(url_for('login'))
    try:
        cfg = _oidc_discovery(provider_url)
    except Exception:
        logger.exception("OIDC discovery failed")
        flash(gettext('OIDC provider unavailable. Try again later.'), "error")
        return redirect(url_for('login'))
    state = secrets.token_urlsafe(32)
    nonce = secrets.token_urlsafe(32)
    session['oidc_state'] = state
    session['oidc_nonce'] = nonce
    redirect_uri = _oidc_redirect_uri()
    from urllib.parse import urlencode
    scopes = ['openid', 'email', 'profile']
    groups_claim = s.get('oidc_groups_claim', '').strip()
    if s.get('oidc_allowed_groups', '').strip() and groups_claim and groups_claim not in scopes:
        scopes.append(groups_claim)
    verifier  = secrets.token_urlsafe(64)
    challenge = base64.urlsafe_b64encode(
        hashlib.sha256(verifier.encode('ascii')).digest()).decode('ascii').rstrip('=')
    session['oidc_verifier'] = verifier
    auth_params = {
        'response_type':         'code',
        'client_id':             s.get('oidc_client_id', ''),
        'redirect_uri':          redirect_uri,
        'scope':                 ' '.join(scopes),
        'state':                 state,
        'nonce':                 nonce,
        'code_challenge':        challenge,
        'code_challenge_method': 'S256',
    }
    if silent:
        auth_params['prompt'] = 'none'
    elif request.args.get('reauth') == '1':
        auth_params['prompt'] = 'login'
        auth_params['max_age'] = '0'
        session[_confirm.SIGN_IN_AGAIN_STARTED] = int(time.time())
    params = urlencode(auth_params)
    return redirect(f"{cfg['authorization_endpoint']}?{params}")


@app.route('/auth/oidc/callback')
@limiter.limit("30 per minute")
def oidc_callback():
    started_again = _forget_sign_in_again()
    s = load_settings()
    if not s.get('oidc_enabled'):
        return redirect(url_for('login'))
    state = request.args.get('state', '')
    expected_state = session.pop('oidc_state', '')
    if not state or not secrets.compare_digest(state, expected_state):
        session.pop('oidc_nonce', None)
        session.pop('oidc_verifier', None)
        logger.warning(f"OIDC callback rejected from {request.remote_addr} - state mismatch "
                       f"(provider sent {'a state' if state else 'no state'}, "
                       f"session {'has one' if expected_state else 'has none'})"
                       + (f", provider error={request.args.get('error')!r}"
                          if request.args.get('error') else ''))
        flash(gettext('Invalid OIDC state. Please try again.'), "error")
        return redirect(url_for('login'))
    err = request.args.get('error', '')
    if err in ('login_required', 'interaction_required', 'consent_required', 'account_selection_required'):
        logger.info(f"OIDC silent login not possible ({err}) - showing the login page")
        return redirect(url_for('login'))
    code = request.args.get('code', '')
    if not code:
        logger.warning(f"OIDC callback returned no code from {request.remote_addr}"
                       + (f" - provider error={request.args.get('error')!r} "
                          f"{request.args.get('error_description', '')!r}"
                          if request.args.get('error') else ''))
        flash(gettext('OIDC login failed - no code returned.'), "error")
        return redirect(url_for('login'))
    provider_url = s.get('oidc_provider_url', '').rstrip('/')
    try:
        cfg = _oidc_discovery(provider_url)
    except Exception:
        logger.exception("OIDC discovery failed in callback")
        flash(gettext('OIDC provider unavailable.'), "error")
        return redirect(url_for('login'))
    try:
        client_id     = s.get('oidc_client_id', '')
        client_secret = s.get('oidc_client_secret', '')
        payload = {
            'grant_type':   'authorization_code',
            'code':         code,
            'redirect_uri': _oidc_redirect_uri(),
            'code_verifier': session.pop('oidc_verifier', ''),
        }
        supported = cfg.get('token_endpoint_auth_methods_supported') or []

        def _post_basic():
            basic = base64.b64encode(
                f"{quote(client_id, safe='')}:{quote(client_secret, safe='')}".encode()
            ).decode()
            return http_ua.post(cfg['token_endpoint'], data=payload,
                                headers={'Authorization': f'Basic {basic}'}, timeout=8,
                                allow_redirects=False)

        def _post_body():
            return http_ua.post(
                cfg['token_endpoint'],
                data=dict(payload, client_id=client_id, client_secret=client_secret), timeout=8,
                allow_redirects=False)

        if not client_secret:
            token_resp = http_ua.post(
                cfg['token_endpoint'], data=dict(payload, client_id=client_id), timeout=8,
                allow_redirects=False)
        else:
            basic_only = ('client_secret_basic' in supported
                          and 'client_secret_post' not in supported)
            order = [_post_basic, _post_body] if basic_only else [_post_body, _post_basic]
            token_resp = order[0]()
            first_err = ''
            if token_resp.status_code >= 400:
                try:
                    first_err = (token_resp.json() or {}).get('error', '')
                except Exception:
                    first_err = ''
            retryable = (400 <= token_resp.status_code < 500
                         and token_resp.status_code != 429
                         and first_err != 'invalid_grant')
            if retryable:
                logger.info(
                    "OIDC token exchange rejected with %s (HTTP %s), retrying with the other method",
                    'client_secret_basic' if basic_only else 'client_secret_post',
                    token_resp.status_code)
                retry = order[1]()
                if retry.status_code < 300:
                    logger.info("OIDC token exchange succeeded on the second method")
                    token_resp = retry
                else:
                    logger.error(
                        "OIDC rejected both client authentication methods. "
                        "TM sent client_id=%r, a secret of %d characters, to %s. "
                        "Compare that client_id and secret length against the provider.",
                        client_id, len(client_secret), cfg['token_endpoint'])
        if token_resp.status_code >= 300:
            detail = ''
            try:
                body = token_resp.json()
                detail = str(body.get('error_description') or body.get('error') or '')
            except Exception:
                detail = (token_resp.text or '')[:300]
            logger.error(
                "OIDC token exchange rejected by the provider (HTTP %s): %s",
                token_resp.status_code, detail or '(empty response body)')
            flash(gettext('OIDC login failed - the provider rejected the token request: %(detail)s', detail=detail)
                  if detail else gettext('OIDC login failed - the provider rejected the token request.'),
                  "error")
            return redirect(url_for('login'))
        tokens = token_resp.json()
    except Exception:
        logger.exception("OIDC token exchange failed")
        flash(gettext('OIDC login failed - token exchange error.'), "error")
        return redirect(url_for('login'))
    id_token = tokens.get('id_token', '')
    expected_nonce = session.pop('oidc_nonce', '')
    if not id_token:
        logger.error("OIDC login refused from %s - the provider returned no id_token",
                     request.remote_addr)
        flash(gettext('OIDC login failed - the provider returned no id_token.'), "error")
        return redirect(url_for('login'))
    try:
        id_claims = _oidc_tokens.verify(id_token, cfg, client_id, client_secret)
    except _oidc_tokens.IdTokenError as exc:
        logger.error("OIDC login refused from %s - %s", request.remote_addr, exc)
        flash(gettext("OIDC login failed - the provider's id_token could not be verified."), "error")
        return redirect(url_for('login'))
    if not expected_nonce or not secrets.compare_digest(
            str(id_claims.get('nonce', '')), expected_nonce):
        logger.warning(f"OIDC nonce mismatch from {request.remote_addr}")
        flash(gettext('OIDC login failed - nonce mismatch.'), "error")
        return redirect(url_for('login'))
    if started_again is not None and not _oidc_signed_in_since(id_claims, started_again):
        logger.warning(f"OIDC sign-in from {request.remote_addr} refused, the provider did not ask for a new "
                       f"sign-in (auth_time {str(id_claims.get('auth_time'))[:40]!r}, asked for at {started_again})")
        flash(gettext('Sign in again to confirm this action.'), "error")
        return redirect(url_for('login'))
    access_token = tokens.get('access_token', '')
    groups_claim = str(s.get('oidc_groups_claim', '') or 'groups').strip()
    need_email  = not str(id_claims.get('email', '')).strip()
    need_groups = bool(str(s.get('oidc_allowed_groups', '')).strip()) and not id_claims.get(groups_claim)
    userinfo = {}
    if access_token and cfg.get('userinfo_endpoint') and (need_email or need_groups):
        try:
            userinfo_resp = http_ua.get(cfg['userinfo_endpoint'],
                                        headers={'Authorization': f'Bearer {access_token}'},
                                        timeout=(3, 5))
            userinfo_resp.raise_for_status()
            userinfo = userinfo_resp.json()
        except Exception as e:
            logger.warning("OIDC userinfo fetch failed (%s) - falling back to the id_token claims", e)
    if userinfo and str(userinfo.get('sub', '')) != str(id_claims.get('sub', '')):
        logger.warning("OIDC userinfo subject does not match the id_token subject - ignoring userinfo")
        userinfo = {}
    claims = {**id_claims, **userinfo}
    if not claims:
        logger.error("OIDC login failed - no claims from userinfo or the id_token")
        flash(gettext('OIDC login failed - the provider returned no account details.'), "error")
        return redirect(url_for('login'))
    email  = str(claims.get('email', '')).strip().lower()
    name   = str(claims.get('name', claims.get('preferred_username', email))).strip()
    groups = claims.get(s.get('oidc_groups_claim', 'groups'), [])
    if not isinstance(groups, list):
        groups = [str(groups)]
    _ev = next((said.get('email_verified') for said in (userinfo, id_claims)
                if email and str(said.get('email') or '').strip().lower() == email
                and said.get('email_verified') is not None), None)
    if isinstance(_ev, bool):
        email_verified = _ev
    elif isinstance(_ev, str):
        email_verified = _ev.strip().lower() in ('true', '1', 'yes')
    else:
        email_verified = False
    email_unverified = not email_verified
    allowed_emails = [e.strip().lower() for e in s.get('oidc_allowed_emails', '').split(',') if e.strip()]
    allowed_groups = [g.strip() for g in s.get('oidc_allowed_groups', '').split(',') if g.strip()]
    if not allowed_emails and not allowed_groups and not s.get('oidc_allow_any_authenticated'):
        logger.warning(f"OIDC login denied for {email!r} - no allowed emails/groups configured (set an allowlist or enable 'Allow any authenticated account')")
        flash(gettext('OIDC is enabled but no allowed emails or groups are configured. Ask an admin to set an allowlist.'), "error")
        return redirect(url_for('login'))
    if allowed_emails and email not in allowed_emails:
        logger.warning(f"OIDC login denied for {email!r} - not in allowed emails")
        flash(gettext('Your account is not authorized to access this application.'), "error")
        return redirect(url_for('login'))
    if allowed_emails and email in allowed_emails and email_unverified:
        logger.warning(f"OIDC login denied for {email!r} - "
                       + ("the provider sent no email_verified claim, so the address is not "
                          "asserted as verified (map the claim in your provider, or allow the "
                          "account by group instead)"
                          if _ev is None else
                          f"email not verified by the identity provider (email_verified={_ev!r})"))
        flash(gettext('Your account is not authorized to access this application.'), "error")
        return redirect(url_for('login'))
    if allowed_groups and not any(g in allowed_groups for g in groups):
        logger.warning(f"OIDC login denied for {email!r} - no matching group")
        flash(gettext('Your account is not authorized to access this application.'), "error")
        return redirect(url_for('login'))
    oidc_extra = {'oidc_email': email, 'oidc_name': name, 'auth_method': 'oidc'}
    if session.get('oidc_silent'):
        oidc_extra['oidc_silent'] = True
    if started_again is not None:
        oidc_extra[_confirm.SIGNED_IN_AGAIN] = True
    _start_session(False, oidc_extra,
                   note=_i18n.lazy_gettext('OIDC login: %(email)s from %(ip)s', email=email, ip=request.remote_addr))
    logger.info(f"OIDC login success for {email!r} from {request.remote_addr}")
    return redirect(url_for('index'))


@app.route('/api/auth/oidc', methods=['GET'])
@login_required
def api_get_oidc():
    s = load_settings()
    return jsonify({
        'oidc_enabled':         s.get('oidc_enabled', False),
        'oidc_provider_url':    _mask_url_credentials(s.get('oidc_provider_url', '')),
        'oidc_client_id':       s.get('oidc_client_id', ''),
        'oidc_client_secret_set': bool(s.get('oidc_client_secret', '')),
        'oidc_display_name':    s.get('oidc_display_name', 'OIDC'),
        'oidc_allowed_emails':  s.get('oidc_allowed_emails', ''),
        'oidc_allowed_groups':  s.get('oidc_allowed_groups', ''),
        'oidc_allow_any_authenticated': bool(s.get('oidc_allow_any_authenticated', False)),
        'oidc_groups_claim':    s.get('oidc_groups_claim', 'groups'),
        'oidc_auto_login':      bool(s.get('oidc_auto_login', False)),
    })


def _oidc_sign_in_changes(s: dict, data: dict) -> bool:
    was_on = bool(s.get('oidc_enabled'))
    now_on = bool(data.get('oidc_enabled', False))
    if was_on != now_on:
        return True
    if not now_on:
        return False
    secret = str(data.get('oidc_client_secret', '')).strip()
    if secret and secret != s.get('oidc_client_secret', ''):
        return True
    fields = (('oidc_provider_url', ''), ('oidc_client_id', ''), ('oidc_allowed_emails', ''),
              ('oidc_allowed_groups', ''), ('oidc_groups_claim', 'groups'))
    for name, default in fields:
        if str(data.get(name, default)).strip() != str(s.get(name, default) or default).strip():
            return True
    return bool(data.get('oidc_allow_any_authenticated', False)) != bool(s.get('oidc_allow_any_authenticated', False))


@app.route('/api/auth/oidc', methods=['POST'])
@_confirm_limited
@csrf_protect
@login_required
@session_only
def api_save_oidc():
    try:
        data = request.get_json(silent=True)
        data = data if isinstance(data, dict) else {}
        s    = load_settings()
        provider_url, bad = _kept_url(data.get('oidc_provider_url', ''), s.get('oidc_provider_url', ''),
                                      _mask_url_credentials(s.get('oidc_provider_url', '')))
        if bad:
            return jsonify({'ok': False, 'error': gettext('Type the full URL, or leave the masked one unchanged')}), 400
        data['oidc_provider_url'] = provider_url
        if _oidc_sign_in_changes(s, data):
            refusal = _confirm.check('oidc_change')
            if refusal:
                return refusal
        secret_raw = str(data.get('oidc_client_secret', '')).strip()
        if not secret_raw:
            new_provider = provider_url
            if _secret_moved('', s.get('oidc_client_secret'), new_provider, s.get('oidc_provider_url', '')):
                return jsonify({'ok': False, 'error': gettext('Re-enter the client secret when changing the provider URL')}), 400
            secret_raw = s.get('oidc_client_secret', '')
        save_settings(
            domains=s['domains'],
            cert_resolver=s['cert_resolver'],
            traefik_api_url=s['traefik_api_url'],
            auth_enabled=s.get('auth_enabled', True),
            password_hash=s.get('password_hash', ''),
            visible_tabs=s.get('visible_tabs'),
            oidc_enabled=bool(data.get('oidc_enabled', False)),
            oidc_provider_url=str(data.get('oidc_provider_url', '')).strip(),
            oidc_client_id=str(data.get('oidc_client_id', '')).strip(),
            oidc_client_secret=secret_raw,
            oidc_display_name=str(data.get('oidc_display_name', 'OIDC')).strip() or 'OIDC',
            oidc_allowed_emails=str(data.get('oidc_allowed_emails', '')).strip(),
            oidc_allowed_groups=str(data.get('oidc_allowed_groups', '')).strip(),
            oidc_allow_any_authenticated=bool(data.get('oidc_allow_any_authenticated', False)),
            oidc_groups_claim=str(data.get('oidc_groups_claim', 'groups')).strip() or 'groups',
            oidc_auto_login=bool(data.get('oidc_auto_login', False)),
        )
        reauth = _auth_required() and not session.get('authenticated')
        return jsonify({'ok': True, 'reauth_required': reauth})
    except Exception:
        logger.exception("OIDC save error")
        return jsonify({'ok': False, 'error': gettext('Save failed')}), 500


@app.route('/api/auth/oidc/test', methods=['POST'])
@csrf_protect
@login_required
def api_test_oidc():
    data = request.get_json(silent=True) or {}
    url  = str(data.get('provider_url', '')).strip().rstrip('/')
    if '***' in url:
        saved = str(load_settings().get('oidc_provider_url', ''))
        url, bad = _kept_url(url, saved.strip().rstrip('/'), _mask_url_credentials(saved.strip().rstrip('/')))
        if bad:
            return jsonify({'ok': False, 'error': gettext('Type the full URL, or leave the masked one unchanged')})
    if not url or not url.startswith(('http://', 'https://')):
        return jsonify({'ok': False, 'error': gettext('No provider URL')})
    if not _ssrf_ok(url):
        return jsonify({'ok': False, 'error': gettext('Target address not allowed')})
    logger.info(f"OIDC provider test to {_mask_url_credentials(url)!r} by {request.remote_addr}")
    try:
        resp = _reach.safe_get(f"{url}/.well-known/openid-configuration", timeout=5,
                               ssrf=_ssrf_ok)
        resp.raise_for_status()
        cfg = resp.json()
        if not isinstance(cfg, dict):
            raise ValueError('discovery document is not a JSON object')
        tenant = ''
        if not _oidc_issuer_matches(cfg.get('issuer'), url):
            if getattr(resp, 'url', '') == f"{url}/.well-known/openid-configuration":
                tenant = _oidc_entra_tenant(cfg.get('issuer'), url)
        if tenant:
            return jsonify({
                'ok': True,
                'issuer': cfg.get('issuer'),
                'checked': 'discovery only',
                'note': gettext('Provider reachable. Using https://login.microsoftonline.com/%(tenant)s/v2.0 '
                                'as the Provider URL is recommended.', tenant=tenant),
            })
        if not _oidc_issuer_matches(cfg.get('issuer'), url):
            return jsonify({'ok': False, 'error': gettext(
                'The provider URL must match the issuer in the discovery document: %(issuer)s',
                issuer=str(cfg.get('issuer') or '-'))})
        return jsonify({
            'ok': True,
            'issuer': cfg.get('issuer', url),
            'checked': 'discovery only',
            'note': gettext('Provider reachable. Credentials are not verified until you sign in.'),
        })
    except Exception as e:
        return jsonify({'ok': False, 'error': _i18n.shown_error(e)})


def _redact_agent(a: dict) -> dict:
    out = dict(a)
    out['api_key'] = '***' if out.get('api_key') else ''
    out['traefik_api_password'] = '***' if out.get('traefik_api_password') else ''
    out['crowdsec_api_key'] = '***' if out.get('crowdsec_api_key') else ''
    out['crowdsec_machine_password'] = '***' if out.get('crowdsec_machine_password') else ''
    out['git_backup_token'] = '***' if out.get('git_backup_token') else ''
    for key in _AGENT_CREDENTIAL_URL_FIELDS:
        if key in out:
            out[key] = _mask_url_credentials(out.get(key))
    return out


_AGENT_CREDENTIAL_URL_FIELDS = ('traefik_api_url', 'git_backup_repo', 'crowdsec_lapi_url')


def _agent_kept_urls(target: dict, data: dict) -> bool:
    for key in _AGENT_CREDENTIAL_URL_FIELDS:
        if key in data and isinstance(data[key], str):
            stored = str(target.get(key) or '')
            data[key], bad = _kept_url(data[key], stored, _mask_url_credentials(stored))
            if bad:
                return False
    return True


@app.route('/api/mw/templates', methods=['GET'])
@login_required
def api_mw_templates_list():
    return jsonify({'templates': load_templates()})


@app.route('/api/mw/templates', methods=['POST'])
@csrf_protect
@login_required
def api_mw_templates_create():
    import uuid as _uuid
    data = request.get_json(silent=True) or {}
    name = str(data.get('name', '')).strip()[:100]
    yaml_content = str(data.get('yaml', '')).strip()
    if not name:
        return jsonify({'error': gettext('name is required')}), 400
    templates = _templates_for_write()
    template = {'id': str(_uuid.uuid4()), 'name': name, 'yaml': yaml_content}
    templates.append(template)
    save_templates_file(templates)
    return jsonify({'ok': True, 'template': template})


@app.route('/api/mw/templates/<template_id>', methods=['PUT'])
@csrf_protect
@login_required
def api_mw_templates_update(template_id):
    data = request.get_json(silent=True) or {}
    templates = _templates_for_write()
    updated = False
    for i, t in enumerate(templates):
        if t['id'] == template_id:
            if 'name' in data:
                templates[i]['name'] = str(data['name']).strip()[:100]
            if 'yaml' in data:
                templates[i]['yaml'] = str(data['yaml'])
            updated = True
            break
    if not updated:
        return jsonify({'error': gettext('Template not found')}), 404
    save_templates_file(templates)
    return jsonify({'ok': True})


@app.route('/api/mw/templates/<template_id>', methods=['DELETE'])
@csrf_protect
@login_required
def api_mw_templates_delete(template_id):
    templates = [t for t in _templates_for_write() if t['id'] != template_id]
    save_templates_file(templates)
    return jsonify({'ok': True})


def _agent_routes_payload(agent, agent_id):
    pool = ThreadPoolExecutor(max_workers=3)
    try:
        configs_job = pool.submit(_agent_parsed_configs, agent)
        routers_job = pool.submit(_agent_request, agent, 'GET', '/api/traefik/routers')
        services_job = pool.submit(_agent_request, agent, 'GET', '/api/traefik/services')
        return _agent_routes_from(agent, agent_id, configs_job, routers_job, services_job)
    finally:
        pool.shutdown(wait=False, cancel_futures=True)


def _agent_routes_from(agent, agent_id, configs_job, routers_job, services_job):
    parsed = configs_job.result()
    all_configs = {p.path: p.display for p in parsed}

    config_errors = _cfg.parse_errors_from(parsed)
    try:
        r_resp = routers_job.result()
        s_resp = services_job.result()
        all_routers  = r_resp.json()  if r_resp.ok  else {}
        all_services = s_resp.json()  if s_resp.ok  else {}
        if r_resp.ok and all_routers.get('complete') is False:
            config_errors.append({'file': "Agent Traefik API",
                                  'error': all_routers.get('tcp_error') or all_routers.get('udp_error') or 'router list incomplete'})
        if not r_resp.ok:
            try:
                err = _agent_err.localize(r_resp.json()).get('error') or r_resp.text
            except Exception:
                err = r_resp.text
            config_errors.append({'file': "Agent Traefik API", 'error': err or f'HTTP {r_resp.status_code}'})
    except requests.exceptions.RequestException as e:
        all_routers  = {}
        all_services = {}
        config_errors.append({'file': "Agent Traefik API",
                              'error': _reach.failure_reason(e, agent.get('url', '')) or str(e)})
    except Exception as e:
        all_routers  = {}
        all_services = {}
        config_errors.append({'file': "Agent Traefik API", 'error': str(e)})

    svc_urls = _traefik_service_url_map(all_services)

    combined_http, combined_tcp, combined_udp = {}, {}, {}
    for config in all_configs.values():
        for k, v in config.get('http', {}).get('services', {}).items():
            combined_http.setdefault(k, v)
        for k, v in config.get('tcp',  {}).get('services', {}).items():
            combined_tcp.setdefault(k, v)
        for k, v in config.get('udp',  {}).get('services', {}).items():
            combined_udp.setdefault(k, v)

    apps, middlewares = [], []
    owned_ledger = _rb._owned_ledger()
    for fname, config in all_configs.items():
        apps.extend(_build_apps(config, config_file=fname,
                                extra_http_svcs=combined_http,
                                extra_tcp_svcs=combined_tcp,
                                extra_udp_svcs=combined_udp,
                                api_svc_urls=svc_urls,
                                agent_id=agent_id,
                                owned_ledger=owned_ledger))
        middlewares.extend(_build_middlewares(config, config_file=fname))

    apps.extend(_build_external_routes(all_routers, svc_urls))
    _rb.apply_live_rules(apps, all_routers)
    _rb.apply_live_tls(apps, all_routers)

    prefix = f"agent_{agent_id}::"
    for store_key, rdata in load_settings().get('disabled_routes', {}).items():
        if not store_key.startswith(prefix):
            continue
        row = _rb.disabled_app(store_key[len(prefix):], rdata, all_configs, combined_http,
                               combined_tcp, combined_udp, agent_id=agent_id, owned_ledger=owned_ledger)
        if row:
            apps.append(row)

    _mm_ledger       = load_settings().get('managed_middlewares', {})
    _http_mw_by_file = {fn: ((cfg.get('http') or {}).get('middlewares') or {}) for fn, cfg in all_configs.items()}
    for _app in apps:
        if _app.get('protocol') != 'http' or _app.get('provider') != 'file':
            continue
        hdr_mw_name = f"{_app.get('name')}-headers"
        hdr_body    = _http_mw_by_file.get(_app.get('configFile', ''), {}).get(hdr_mw_name)
        owned       = f"agent_{agent_id}::{hdr_mw_name}" in _mm_ledger
        decoded     = _decode_headers_middleware(hdr_body) if (owned and hdr_body is not None) else None
        if not owned or hdr_body is None:
            hdr_state = 'off'
        elif decoded is not None:
            hdr_state = 'toggles'
        else:
            hdr_state = 'custom'
        _app['headersPreset'] = {
            'owned':   owned,
            'exists':  hdr_body is not None,
            'state':   hdr_state,
            'toggles': decoded if decoded is not None else _headers_preset_defaults(),
        }

    return {'apps': apps, 'middlewares': middlewares, 'configErrors': config_errors,
            'services': _collect_file_services(all_configs.values()),
            'traefikServices': all_services}


def _agent_unreachable_error(exc, agent, fallback):
    if isinstance(exc, _agen.AgentRedirect):
        return _agen.redirect_error(exc.status)
    verify = _reach.cert_verify_reason(exc)
    if verify:
        return gettext('TLS verification failed - the agent certificate is not trusted '
                       'by Traefik Manager (%(error)s)', error=verify)
    reason = _reach.failure_reason(exc, agent.get('url', ''))
    return _i18n.lazy_gettext('Cannot reach agent (%(reason)s)', reason=reason) if reason else fallback


@app.route('/api/agents/<agent_id>/routes')
@login_required
def api_agent_routes(agent_id):
    agent = _agent_by_id(agent_id)
    if not agent:
        return jsonify({'error': gettext('Agent not found')}), 404
    try:
        payload = _agent_routes_payload(agent, agent_id)
        payload.pop('traefikServices', None)
        return jsonify(payload)
    except requests.exceptions.SSLError as e:
        return jsonify({'error': _agent_unreachable_error(e, agent, gettext('Cannot reach agent'))}), 502
    except requests.exceptions.ConnectionError as e:
        return jsonify({'error': _agent_unreachable_error(e, agent, gettext('Cannot reach agent'))}), 502
    except requests.exceptions.Timeout:
        return jsonify({'error': gettext('Agent timed out')}), 504
    except Exception as e:
        logger.exception("Agent routes error")
        return jsonify({'error': str(e)}), 500


def _agent_api_cert_resolvers(agent) -> list:
    found = []
    try:
        resp = _agent_request(agent, 'GET', '/api/traefik/routers')
        if resp.status_code != 200:
            return found
        data = resp.json() or {}
        for proto in ('http', 'tcp'):
            for r in (data.get(proto) or []):
                if not isinstance(r, dict):
                    continue
                tls = r.get('tls')
                if not isinstance(tls, dict):
                    continue
                name = str(tls.get('certResolver') or '').strip()
                if name and name not in found:
                    found.append(name)
    except Exception:
        logger.debug("Failed to read cert resolvers from agent Traefik API", exc_info=True)
    return found


@app.route('/api/agents/<agent_id>/cert-resolvers')
@login_required
def api_agent_cert_resolvers(agent_id):
    agent = _agent_by_id(agent_id)
    if not agent:
        return jsonify({'resolvers': []})
    configured = [r.strip() for r in (agent.get('cert_resolver') or '').split(',') if r.strip()]
    for name in _agent_api_cert_resolvers(agent):
        if name not in configured:
            configured.append(name)
    try:
        resp = _agent_request(agent, 'GET', '/api/static')
        if resp.status_code != 200:
            return jsonify({'resolvers': configured})
        content   = (resp.json() or {}).get('content', '')
        data      = _yaml_safe.load(content) or {}
        resolvers = data.get('certificatesResolvers') or {}
        if isinstance(resolvers, dict):
            for k in resolvers:
                k = str(k).strip()
                if k and k not in configured:
                    configured.append(k)
    except Exception:
        logger.debug("Failed to read agent cert resolvers", exc_info=True)
    return jsonify({'resolvers': configured})


@app.route('/api/agents', methods=['GET'])
@login_required
def api_agents_list():
    agents = load_settings().get('agents', [])
    return jsonify({'agents': [_redact_agent(a) for a in agents]})


@app.route('/api/agents', methods=['POST'])
@_confirm_limited
@csrf_protect
@login_required
@_agents_locked
def api_agents_create():
    import uuid as _uuid
    data = request.get_json(silent=True) or {}
    if not isinstance(data, dict):
        return jsonify({'error': gettext('Invalid request body')}), 400
    name = str(data.get('name', '')).strip()[:100]
    url  = str(data.get('url', '')).strip().rstrip('/')
    if not name or not url:
        return jsonify({'error': gettext('name and url are required')}), 400
    url_err = _agent_url_error(url)
    if url_err:
        return jsonify({'error': url_err}), 400
    refusal = _confirm.check('agent_create')
    if refusal:
        return refusal
    raw_key = secrets.token_urlsafe(32)
    agent = {
        'id':         str(_uuid.uuid4()),
        'name':       name,
        'url':        url,
        'api_key':    raw_key,
        'created_at': datetime.now(timezone.utc).isoformat(),
        'install_method':        'cli' if str(data.get('install_method', '')).strip() == 'cli' else 'manual',
        'traefik_api_url':       str(data.get('traefik_api_url', 'http://traefik:8080')).strip(),
        'cert_resolver':         str(data.get('cert_resolver', '')).strip(),
        'config_path':           str(data.get('config_path', '/app/config')).strip(),
        'backup_keep_count':     str(data.get('backup_keep_count', '')).strip(),
        'static_config_path':    str(data.get('static_config_path', '')).strip(),
        'acme_json_path':        str(data.get('acme_json_path', '')).strip(),
        'acme_writable':         bool(data.get('acme_writable', False)),
        'access_log_path':       str(data.get('access_log_path', '')).strip(),
        'plugins_dir':           str(data.get('plugins_dir', '')).strip(),
        'restart_method':        str(data.get('restart_method', '')).strip(),
        'traefik_container':     str(data.get('traefik_container', 'traefik')).strip(),
        'docker_host':           str(data.get('docker_host', '')).strip(),
        'signal_file_path':      str(data.get('signal_file_path', '')).strip(),
        'crowdsec_lapi_url':     str(data.get('crowdsec_lapi_url', '')).strip(),
        'crowdsec_api_key':      str(data.get('crowdsec_api_key', '')).strip(),
        'crowdsec_machine_id':       str(data.get('crowdsec_machine_id', '')).strip(),
        'crowdsec_machine_password': str(data.get('crowdsec_machine_password', '')).strip(),
        'crowdsec_client_cert':      str(data.get('crowdsec_client_cert', '')).strip(),
        'crowdsec_client_key':       str(data.get('crowdsec_client_key', '')).strip(),
        'crowdsec_ca_cert':          str(data.get('crowdsec_ca_cert', '')).strip(),
        'git_backup_enabled':    bool(data.get('git_backup_enabled', False)),
        'git_backup_repo':       str(data.get('git_backup_repo', '')).strip(),
        'git_backup_branch':     str(data.get('git_backup_branch', 'main')).strip() or 'main',
        'git_backup_username':   str(data.get('git_backup_username', '')).strip(),
        'git_backup_token':      str(data.get('git_backup_token', '')).strip(),
        'git_backup_auto_push':  bool(data.get('git_backup_auto_push', True)),
        'git_backup_commit_message': str(data.get('git_backup_commit_message', 'traefik-manager: {action} at {timestamp}')).strip() or 'traefik-manager: {action} at {timestamp}',
    }
    agents = load_agents()
    agents.append(agent)
    save_agents_file(agents)
    result = _redact_agent(agent)
    result['api_key_raw'] = raw_key
    return jsonify({'ok': True, 'agent': result})


def _agent_url_error(url: str) -> str:
    value = str(url or '').strip()
    if not value:
        return gettext('Agent URL must not be empty.')
    if not value.startswith(('http://', 'https://')):
        return gettext('Agent URL must start with http:// or https:// - without a scheme the agent cannot be reached.')
    rest = value.split('://', 1)[1]
    if not rest or rest.startswith('/'):
        return gettext('Agent URL must include a host, for example %(example)s', example='http://10.0.0.5:8090')
    return ''


def _agent_url_change_refusal(target: dict, data: dict):
    if not target or 'url' not in data or data['url'] == str(target.get('url', '')).strip().rstrip('/'):
        return None
    given = str(data.get('current_api_key') or '').strip()
    if not given:
        return jsonify({'ok': False, 'code': 'agent_key_required',
                        'error': gettext('Enter the current agent API key to change the URL.')}), 403
    stored = str(target.get('api_key') or '').strip()
    if not stored or not hmac.compare_digest(given.encode('utf-8', 'surrogatepass'), stored.encode('utf-8', 'surrogatepass')):
        logger.warning(f"Agent URL change refused for {request.remote_addr}, the agent key does not match")
        return jsonify({'ok': False, 'code': 'agent_key_invalid',
                        'error': gettext('The agent API key is incorrect.')}), 403
    return None


def _agent_secret_moved(target: dict, data: dict):
    if not target:
        return None

    def sent(key):
        return key in data and str(data[key]) not in ('', '***')

    def moved(secret, destination):
        return (destination in data and _secret_moved(sent(secret), _ag.has_secret(target.get(secret)), str(data[destination]),
                                                      str(target.get(destination) or '')))

    if ('traefik_api_url' in data and not sent('traefik_api_password') and target.get('traefik_api_password')
            and str(data['traefik_api_url']).strip()
            and not _same_api_origin(str(data['traefik_api_url']), str(target.get('traefik_api_url') or ''))):
        return gettext('Re-enter the Traefik API password when changing the API URL')
    for secret in ('crowdsec_api_key', 'crowdsec_machine_password'):
        if moved(secret, 'crowdsec_lapi_url'):
            data[secret] = ''
            target[secret] = ''
    if 'git_backup_repo' in data and _secret_moved(
            sent('git_backup_token'), _ag.has_secret(target.get('git_backup_token')), str(data['git_backup_repo']),
            str(target.get('git_backup_repo') or ''), _same_git_remote):
        target['git_backup_token'] = ''
    return None


def _sends_agent_key() -> bool:
    data = request.get_json(silent=True)
    return isinstance(data, dict) and bool(data.get('current_api_key'))


def _wrong_agent_key(response) -> bool:
    return response.status_code == 403 and (response.get_json(silent=True) or {}).get('code') == 'agent_key_invalid'


_agent_key_failure_limit = limiter.shared_limit(
    '10 per hour', scope='agent-key-failures',
    key_func=lambda: f"{get_remote_address()}/{(request.view_args or {}).get('agent_id', '')}",
    methods=['PUT'], deduct_when=_wrong_agent_key, exempt_when=lambda: not _sends_agent_key(),
    error_message=lambda: gettext('Too many wrong agent API keys. Try again later.'))


@app.route('/api/agents/<agent_id>', methods=['PUT'])
@_agent_key_failure_limit
@csrf_protect
@login_required
@_agents_locked
def api_agents_update(agent_id):
    data    = request.get_json(silent=True)
    if data is not None and not isinstance(data, dict):
        return jsonify({'ok': False, 'error': gettext('Invalid request body')}), 400
    data    = data or {}
    agents  = load_agents()
    if 'url' in data:
        url_err = _agent_url_error(str(data.get('url', '')).strip())
        if url_err:
            return jsonify({'ok': False, 'error': url_err}), 400
        data['url'] = str(data.get('url', '')).strip().rstrip('/')
    if 'name' in data:
        data['name'] = str(data.get('name', '')).strip()[:100]
        if not data['name']:
            return jsonify({'ok': False, 'error': gettext('Name must not be empty.')}), 400
    target  = next((a for a in agents if a.get('id') == agent_id), {})
    refusal = _agent_url_change_refusal(target, data)
    if refusal:
        return refusal
    if target and not _agent_kept_urls(target, data):
        return jsonify({'ok': False, 'error': gettext('Type the full URL, or leave the masked one unchanged')}), 400
    moved = _agent_secret_moved(target, data)
    if moved:
        return jsonify({'ok': False, 'error': moved}), 400
    renames_derived_branch = ('name' in data
                              and target.get('git_host_backup')
                              and not str(target.get('git_host_branch') or '').strip())
    if 'git_host_branch' in data or data.get('git_host_backup') or renames_derived_branch:
        s = load_settings()
        probe = {**target, 'git_host_branch': ''}
        if 'name' in data:
            probe['name'] = data['name']
        branch = _safe_git_branch(str(data.get('git_host_branch', target.get('git_host_branch') or '')).strip() or _agent_git_branch(probe))
        enabled = bool(data.get('git_host_backup', target.get('git_host_backup')))
        if enabled:
            if branch == _safe_git_branch(s.get('git_backup_branch', 'main')):
                return jsonify({'ok': False, 'error': gettext('Branch "%(branch)s" is used by the Host - each server needs its own branch', branch=branch)}), 400
            for other in agents:
                if other.get('id') != agent_id and other.get('git_host_backup') and _agent_git_branch(other) == branch:
                    return jsonify({'ok': False, 'error': gettext('Branch "%(branch)s" is already used by agent "%(name)s"', branch=branch, name=other.get("name"))}), 400
        if 'git_host_branch' in data:
            data['git_host_branch'] = branch
    updated = False
    for i, a in enumerate(agents):
        if a.get('id') == agent_id:
            updatable = [
                'name', 'url', 'traefik_api_url', 'traefik_insecure_skip_verify',
                'cert_resolver',
                'config_path', 'static_config_path',
                'acme_json_path', 'acme_writable', 'access_log_path', 'plugins_dir', 'backup_dir', 'backup_keep_count',
                'restart_method', 'traefik_container', 'docker_host', 'signal_file_path',
                'crowdsec_lapi_url', 'crowdsec_machine_id',
                'crowdsec_client_cert', 'crowdsec_client_key', 'crowdsec_ca_cert',
                'git_backup_enabled', 'git_backup_repo',
                'git_backup_branch', 'git_backup_username', 'git_backup_auto_push',
                'git_backup_commit_message', 'tma_port', 'tma_rate_limit', 'domains',
                'git_host_backup', 'git_host_branch',
                'traefik_api_user', 'git_backup_commit_message',
                'install_method',
            ]
            for field in updatable:
                if field in data:
                    agents[i][field] = data[field]
            if 'domains' in data:
                agents[i]['domains'] = _cfg.parse_domains(data['domains'])
            if 'visible_tabs' in data:
                agents[i]['visible_tabs'] = _settings.sanitize_visible_tabs(data['visible_tabs'])
            if 'traefik_api_password' in data and data['traefik_api_password'] not in ('', '***'):
                agents[i]['traefik_api_password'] = str(data['traefik_api_password'])
            if 'crowdsec_api_key' in data and data['crowdsec_api_key'] not in ('', '***'):
                agents[i]['crowdsec_api_key'] = str(data['crowdsec_api_key'])
            if 'crowdsec_machine_password' in data and data['crowdsec_machine_password'] not in ('', '***'):
                agents[i]['crowdsec_machine_password'] = str(data['crowdsec_machine_password'])
            if 'git_backup_token' in data and data['git_backup_token'] not in ('', '***'):
                agents[i]['git_backup_token'] = str(data['git_backup_token'])
            updated = True
            break
    if not updated:
        return jsonify({'error': gettext('Agent not found')}), 404
    save_agents_file(agents)
    return jsonify({'ok': True})


def _remove_agent_git_clone(agent_id: str) -> bool:
    try:
        target = os.path.abspath(_git_agent_repo_dir(agent_id))
        base   = os.path.abspath(env.BACKUP_DIR)
        if not target.startswith(base + os.sep):
            return False
        if not os.path.basename(target).startswith('git-agent-'):
            return False
        if not os.path.isdir(target):
            return False
        shutil.rmtree(target, ignore_errors=True)
        return True
    except Exception:
        logger.exception("Could not remove the git clone for agent %s" % agent_id)
        return False


def _forget_agent_settings(agent_id: str) -> bool:
    prefix  = f"agent_{agent_id}::"
    changed = []

    def forget(s):
        disabled = {k: v for k, v in (s.get('disabled_routes') or {}).items()
                    if not str(k).startswith(prefix)}
        ledger   = {k: v for k, v in (s.get('managed_middlewares') or {}).items()
                    if not str(k).startswith(prefix)}
        if (len(disabled) == len(s.get('disabled_routes') or {})
                and len(ledger) == len(s.get('managed_middlewares') or {})):
            return None
        changed.append(True)
        return {'disabled_routes': disabled, 'managed_middlewares': ledger}

    with _locks.config_edit_lock(f'config:agent:{agent_id}'):
        _settings.modify_settings(forget)
    return bool(changed)


@app.route('/api/agents/<agent_id>', methods=['DELETE'])
@_confirm_limited
@csrf_protect
@login_required
@_agents_locked
def api_agents_delete(agent_id):
    refusal = _confirm.check('agent_delete')
    if refusal:
        return refusal
    before = load_agents()
    agents = [a for a in before if a.get('id') != agent_id]
    if len(agents) == len(before):
        return jsonify({'ok': True})
    save_agents_file(agents)
    _remove_agent_git_clone(agent_id)
    _forget_agent_settings(agent_id)
    return jsonify({'ok': True})


@app.route('/api/agents/<agent_id>/rotate-key', methods=['POST'])
@_confirm_limited
@csrf_protect
@login_required
@_agents_locked
def api_agents_rotate_key(agent_id):
    try:
        agents = load_agents()
        idx    = next((i for i, a in enumerate(agents) if a.get('id') == agent_id), None)
        if idx is None:
            return jsonify({'error': gettext('Agent not found')}), 404
        refusal = _confirm.check('agent_rotate_key')
        if refusal:
            return refusal
        raw_key = secrets.token_urlsafe(32)
        agents[idx] = dict(agents[idx])
        agents[idx]['api_key'] = raw_key
        save_agents_file(agents)
        result = _redact_agent(agents[idx])
        result['api_key_raw'] = raw_key
        return jsonify({'ok': True, 'agent': result})
    except _cfg.ConfigUnreadable:
        raise
    except Exception as e:
        import traceback
        traceback.print_exc()
        return jsonify({'error': str(e)}), 500


@app.route('/api/agents/<agent_id>/health', methods=['GET'])
@login_required
def api_agents_health(agent_id):
    agent = _agent_by_id(agent_id)
    if not agent:
        return jsonify({'error': gettext('Agent not found')}), 404
    try:
        t0   = time.time()
        resp = http_ua.get(agent['url'].rstrip('/') + '/health', timeout=5, allow_redirects=False)
        ms   = int((time.time() - t0) * 1000)
        if 300 <= resp.status_code < 400:
            return jsonify({'ok': False, 'latency_ms': ms, 'status': resp.status_code,
                            'error': _agen.redirect_error(resp.status_code)})
        body = resp.json() if resp.headers.get('content-type', '').startswith('application/json') else {}
        return jsonify({'ok': resp.status_code == 200, 'latency_ms': ms, 'version': body.get('version', ''), 'status': resp.status_code})
    except requests.exceptions.SSLError as e:
        verify = _reach.cert_verify_reason(e)
        if verify:
            return jsonify({'ok': False, 'latency_ms': -1,
                            'error': gettext('TLS verification failed - the agent certificate is not trusted '
                                             'by Traefik Manager (%(error)s)', error=verify)})
        return jsonify({'ok': False, 'latency_ms': -1, 'error': _reach.failure_reason(e, agent['url'])})
    except (requests.exceptions.ConnectionError, requests.exceptions.Timeout) as e:
        return jsonify({'ok': False, 'latency_ms': -1, 'error': _reach.failure_reason(e, agent['url'])})
    except Exception as e:
        return jsonify({'ok': False, 'latency_ms': -1, 'error': str(e)})


def _raw_save_body(sent):
    try:
        text = sent.decode('utf-8', 'replace') if isinstance(sent, bytes) else str(sent or '')
        body = json.JSONDecoder(object_pairs_hook=list).raw_decode(text.lstrip())[0]
        read = {str(k).lower(): v for k, v in body if v is not None or str(k).lower() != 'content'}
        content = read.get('content', '')
    except (ValueError, TypeError, RecursionError):
        return None
    return (_route_type(read.get('protocol')), content, read.get('configfile')) if isinstance(content, str) else None


def _config_write_refused(agent, sent):
    try:
        only = _agen._agent_only_file(agent)
    except requests.HTTPError as e:
        if e.response.status_code == 404:
            return None
        return jsonify({'ok': False, 'error': gettext('the agent answered HTTP %(status)s', status=e.response.status_code)}), 502
    if not only:
        return None
    try:
        text = sent.decode('utf-8', 'replace') if isinstance(sent, bytes) else str(sent or '')
        body = json.JSONDecoder(object_pairs_hook=list).raw_decode(text.lstrip())[0]
        name = {str(k).lower(): v for k, v in body if v is not None}.get('name', '')
    except (ValueError, TypeError, RecursionError):
        return jsonify({'ok': False, 'error': gettext('Invalid request body')}), 400
    return None if name == only else _raw_refused(409, 'single_config_file', file=only)


def _raw_save_file(sent) -> str:
    body = _raw_save_body(sent)
    return body[2].strip() if body and isinstance(body[2], str) else ''


def _holds_sections(content) -> bool:
    if not content.strip():
        return False
    try:
        root = YAML().compose(content)
    except Exception:
        return True
    return root is None or isinstance(root, MappingNode)


def _other_route_shown(agent, agent_path, named):
    shown = _agent_request(agent, 'GET', agent_path, params={'protocol': named})
    if shown.status_code != 200:
        if not _agen.is_json_answer(shown):
            return jsonify({'ok': False, 'error': gettext('the agent answered HTTP %(status)s', status=shown.status_code)}), 502
        return _agent_err.localize_bytes(shown.content, 'application/json'), shown.status_code, {'Content-Type': 'application/json'}
    return None if not _shows_other_type(shown, named) else 'other'


def _raw_at_file(agent, agent_path, route_id, chosen):
    prefix = '/api/routes/'
    own    = route_id.split('::', 1)[0] if '::' in route_id else ''
    rest   = agent_path[len(prefix):]
    path   = agent_path if own else f"{prefix}{chosen}::{rest.removeprefix('::')}"
    if own not in ('', chosen) or not agent_path.startswith(prefix) or '::' in chosen \
            or re.search(r'[/\\%?#\r\n]', chosen) or _agen.leaves_api(agent, path):
        return '', _raw_refused(404, 'route_not_found')
    try:
        configs = _agent_load_configs(agent)
    except (ValueError, requests.exceptions.RequestException):
        return path, None
    if list(configs) == [chosen] and not getattr(configs, 'unreadable', {}):
        path = prefix + (rest.split('::', 1)[1] if '::' in rest else rest)
    return path, None


def _raw_files(agent, route_id):
    file, _, name = route_id.partition('::') if '::' in route_id else ('', '', route_id)
    configs = _agent_load_configs(agent)
    if not file:
        return name, configs, list(configs), None
    if file in configs:
        return name, configs, [file], None
    if getattr(configs, 'single', None) is True:
        return name, configs, list(configs), None
    unread = getattr(configs, 'unreadable', {}).get(file)
    if unread is not None:
        return name, configs, [], (jsonify({'ok': False, 'error': unread.message, 'message': unread.message}), 409)
    return name, configs, [], _raw_refused(404, 'route_not_found')


def _raw_read_unclear(agent, route_id, shown):
    if '::' in route_id or shown.status_code != 200:
        return None
    try:
        proto = _cfg.as_dict(shown.json()).get('proto')
        if proto not in ROUTE_TYPES:
            return None
        name, configs, files, _ = _raw_files(agent, route_id)
    except (ValueError, requests.exceptions.RequestException):
        return None
    live = _holding(files, name, (proto,), configs)
    return _raw_refused(409, 'route_file_needed', name=name, files=', '.join(live), field='configFile') if len(live) > 1 else None


def _raw_save_refused(agent, agent_path, route_id, sent):
    body  = _raw_save_body(sent)
    typed = body[0] if body else ''
    if not sent or body and (not body[1].strip() or not typed and not _holds_sections(body[1])):
        return None
    try:
        name, configs, files, refused = _raw_files(agent, route_id)
    except requests.HTTPError as e:
        return jsonify({'ok': False, 'error': gettext('the agent answered HTTP %(status)s', status=e.response.status_code)}), 502
    if refused:
        return refused
    types = _types_of(name, [configs[f] for f in files])
    meant = typed or (types[0] if len(types) == 1 else '')
    live  = _holding(files, name, (meant,), configs)
    if len(live) > 1:
        return _raw_refused(409, 'route_file_needed', name=name, files=', '.join(live), field='configFile')
    if typed:
        told = _other_route_shown(agent, agent_path, typed)
        if told:
            return _type_unsupported(route_id) if told == 'other' else told
    if len(types) < 2:
        return None
    told = _other_route_shown(agent, agent_path, next(t for t in reversed(types[:2]) if t != typed))
    if told != 'other':
        return told
    if typed:
        return _type_unsupported(route_id)
    return jsonify({k: v for k, v in _type_needed(name, types, 'protocol').items() if k != 'message'}), 409


def _shows_other_type(resp, named) -> bool:
    try:
        return _cfg.as_dict(resp.json()).get('proto') != named
    except ValueError:
        return True


def _type_unsupported(route_id):
    name = route_id.split('::', 1)[1] if '::' in route_id else route_id
    text = gettext('This agent cannot tell apart routes that share the name %(name)s, so nothing was changed. Update the agent first.', name=name)
    return jsonify({'ok': False, 'error': text, 'code': 'route_type_unsupported', 'params': {'name': name}}), 409


@app.route('/api/agents/proxy/<agent_id>/<path:path>', methods=['GET', 'POST', 'PUT', 'DELETE', 'PATCH'])
@_confirm_limited
@csrf_protect
@login_required
def api_agents_proxy(agent_id, path):
    agent = _agent_by_id(agent_id)
    if not agent:
        return jsonify({'error': gettext('Agent not found')}), 404
    try:
        kwargs = {}
        if request.is_json:
            kwargs['json'] = _confirm.strip_fields(request.get_json(silent=True))
        elif request.content_type and 'json' in request.content_type:
            kwargs['json'] = None
        elif request.data:
            kwargs['data'] = request.data
        agent_path = '/api/' + path.lstrip('/')
        if _agen.leaves_api(agent, agent_path):
            logger.warning(f"Agent proxy path refused from {request.remote_addr}")
            return jsonify({'ok': False, 'error': gettext('Invalid agent path')}), 400
        targets_keys = _agen.targets_agent_keys(agent, agent_path)
        if _check_api_key() and targets_keys:
            logger.warning(f"API key request for agent keys refused from {request.remote_addr}")
            return jsonify({'ok': False, 'error': gettext('API keys cannot manage agent keys. Use the web interface.')}), 403
        if targets_keys and request.method in ('POST', 'PUT', 'PATCH'):
            refusal = _confirm.check('agent_key_create')
            if refusal:
                return refusal
        if request.query_string:
            kwargs['params'] = request.query_string
        raw_route = _agen.raw_route_id(agent, agent_path) if request.method in ('GET', 'POST') else ''
        chosen    = request.args.get('configFile', '').strip() if raw_route and request.method == 'GET' else ''
        if raw_route and request.method == 'POST':
            chosen = _raw_save_file(json.dumps(kwargs['json']) if kwargs.get('json') is not None else kwargs.get('data'))
        if chosen:
            agent_path, refused = _raw_at_file(agent, agent_path, raw_route, chosen)
            if refused:
                return refused
            raw_route = _agen.raw_route_id(agent, agent_path)
        named     = _route_type(request.args.get('protocol')) if raw_route and request.method == 'GET' else ''
        if raw_route and request.method == 'POST':
            forwarded = json.dumps(kwargs['json']) if kwargs.get('json') is not None else kwargs.get('data')
            refused = _raw_save_refused(agent, agent_path, raw_route, forwarded)
            if refused:
                return refused
        if request.method == 'POST' and _agen.targets_config_files(agent, agent_path):
            refused = _config_write_refused(agent, json.dumps(kwargs['json']) if kwargs.get('json') is not None else kwargs.get('data'))
            if refused:
                return refused
        restart_taken = None
        cert_change = request.method == 'POST' and _agen.targets_cert_change(agent, agent_path)
        if cert_change or (request.method == 'POST' and _agen.targets_restart(agent, agent_path)):
            restart_taken, wait = _restart_take(f"agent/{agent.get('id', agent_id)}")
            if wait:
                return _restart_refused(wait)
        try:
            resp = _agent_request(agent, request.method, agent_path, **kwargs)
        except BaseException:
            _restart_release(restart_taken)
            raise
        if restart_taken and (not _agent_restarted(resp) if cert_change else resp.status_code >= 400):
            _restart_release(restart_taken)
        elif restart_taken is None and request.method != 'GET' and _agent_restarted(resp):
            _restart_note(f"agent/{agent.get('id', agent_id)}")
        if named and request.method == 'GET' and resp.status_code == 200 and _shows_other_type(resp, named):
            return _type_unsupported(raw_route)
        unclear = _raw_read_unclear(agent, raw_route, resp) if raw_route and request.method == 'GET' else None
        if unclear:
            return unclear
        if (request.method in ('POST', 'PUT', 'DELETE') and resp.status_code < 400
                and not agent_path.startswith('/api/backup/git')
                and any(agent_path.startswith(x) for x in ('/api/configs', '/api/routes', '/api/middlewares', '/api/static', '/api/restore/', '/api/backup/'))):
            threading.Thread(target=lambda: _git_push_agent_if_enabled(agent, 'config change'), daemon=True).start()
        if not _agen.is_json_answer(resp):
            logger.warning(f"Agent {agent.get('name')} answered without JSON (HTTP {resp.status_code})")
            return jsonify({'ok': False, 'error': gettext('the agent answered HTTP %(status)s', status=resp.status_code)}
                           ), resp.status_code if resp.status_code >= 400 else 502
        content = _agent_err.localize_bytes(resp.content, 'application/json')
        if request.method == 'POST' and agent_path == '/api/static' and resp.status_code < 400:
            content = _with_static_warnings(content, kwargs.get('json'))
        return content, resp.status_code, {'Content-Type': 'application/json', **_agen.passed_headers(resp)}
    except requests.exceptions.SSLError as e:
        return jsonify({'error': _agent_unreachable_error(
            e, agent, gettext('Cannot reach agent - check URL and network'))}), 502
    except requests.exceptions.ConnectionError as e:
        return jsonify({'error': _agent_unreachable_error(
            e, agent, gettext('Cannot reach agent - check URL and network'))}), 502
    except requests.exceptions.Timeout:
        return jsonify({'error': gettext('Agent timed out')}), 504
    except Exception as e:
        logger.exception("Agent proxy error")
        return jsonify({'error': str(e)}), 500


if __name__ == '__main__':
    logger.info("Development server starting...")
    app.run(host='0.0.0.0', port=5000, debug=False)
else:
    logger.info("🟢 Traefik Manager: Server is UP and Ready")
