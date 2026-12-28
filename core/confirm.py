import os
import secrets
import time
from datetime import datetime

from flask import g, jsonify, make_response, request, session
from flask_babel import gettext

from core import auth as auth_mod
from core import settings as settings_mod
from core.env import logger

API_KEYS_MUST_CONFIRM = True

VERSION = 1
RECENT_SECONDS = 300
MAX_FIELD_LENGTH = 1024
FIELDS = ('confirm_password', 'confirm_otp')
ACTIONS = (
    'otp_disable',
    'auth_disable',
    'apikey_create',
    'agent_create',
    'agent_delete',
    'agent_rotate_key',
    'agent_key_create',
    'oidc_change',
)
REPLACE_OTP = 'otp_replace'
SIGNED_IN_AGAIN = 'oidc_reauth'
SIGN_IN_AGAIN_STARTED = 'oidc_reauth_started'
CODES = (
    'confirm_required',
    'confirm_otp_required',
    'confirm_invalid',
    'confirm_unavailable',
    'confirm_rate_limited',
)


def _body() -> dict:
    data = request.get_json(silent=True)
    return data if isinstance(data, dict) else {}


def _field(body: dict, name: str) -> str:
    value = body.get(name)
    if not isinstance(value, str):
        return ''
    return value[:MAX_FIELD_LENGTH]


def sent() -> bool:
    body = _body()
    return any(_field(body, name) for name in FIELDS)


def strip_fields(data):
    if not isinstance(data, dict):
        return data
    return {k: v for k, v in data.items() if k not in FIELDS}


def _admin_password() -> str:
    return os.environ.get('ADMIN_PASSWORD', '').strip()


def _password_available(settings: dict) -> bool:
    return auth_mod._auth_enabled() and bool(_admin_password() or settings.get('password_hash'))


def _otp_needed(settings: dict) -> bool:
    return bool(settings.get('otp_enabled')) and not _admin_password()


def _oidc_session(is_key: bool) -> bool:
    return not is_key and session.get('auth_method') == 'oidc' and auth_mod._oidc_active()


def _signed_in_recently() -> bool:
    if session.get(SIGNED_IN_AGAIN) is not True or session.get('oidc_silent'):
        return False
    raw = session.get('login_time')
    if not isinstance(raw, str) or not raw:
        return False
    try:
        started = datetime.fromisoformat(raw).timestamp()
    except ValueError:
        return False
    return 0 <= time.time() - started <= RECENT_SECONDS


def capability(is_key=None, settings=None) -> dict:
    if is_key is None:
        is_key = auth_mod._check_api_key()
    if settings is None:
        settings = settings_mod.load_settings()
    info = {
        'version':        VERSION,
        'required':       False,
        'password':       False,
        'otp':            False,
        'recent_sign_in': False,
        'recent_seconds': RECENT_SECONDS,
        'actions':        list(ACTIONS),
    }
    if not auth_mod._auth_required():
        return info
    password = _password_available(settings)
    info['required'] = API_KEYS_MUST_CONFIRM if is_key else True
    info['password'] = password
    info['otp'] = password and _otp_needed(settings)
    info['recent_sign_in'] = _oidc_session(is_key)
    return info


def _messages(code: str, info: dict) -> str:
    if code == 'confirm_required':
        if info['recent_sign_in'] and not info['password']:
            return gettext('Sign in again to confirm this action.')
        if info['otp']:
            return gettext('Enter your password and two-factor code to confirm this action.')
        return gettext('Enter your password to confirm this action.')
    if code == 'confirm_otp_required':
        return gettext('Enter your two-factor code to confirm this action.')
    if code == 'confirm_invalid':
        return gettext('The password or two-factor code is incorrect.')
    if code == 'confirm_secret_unreadable':
        return gettext('Two-factor authentication is on, but its secret cannot be read, so this action '
                       'cannot be confirmed. Restore the secret encryption key, or set ADMIN_PASSWORD.')
    return gettext('This action cannot be confirmed with an API key on this server. Use the web interface.')


def refusal(code: str, info: dict, message_code=None):
    body = {'ok': False, 'code': code, 'error': _messages(message_code or code, info), 'confirm': info}
    return jsonify(body), 403


def same_text(given, wanted) -> bool:
    return secrets.compare_digest(str(given).encode('utf-8', 'surrogatepass'), str(wanted).encode('utf-8', 'surrogatepass'))


def _password_ok(given: str, settings: dict) -> bool:
    admin = _admin_password()
    if admin:
        return same_text(given, admin)
    stored = settings.get('password_hash', '')
    return bool(stored) and auth_mod._check_password(given, stored)


def _otp_ok(code: str, secret: str) -> bool:
    import pyotp
    try:
        return bool(pyotp.TOTP(secret).verify(code.strip(), valid_window=1))
    except Exception:
        logger.exception("OTP verify error during confirmation - secret may be corrupt")
        return False


def check(action: str):
    if action not in ACTIONS + (REPLACE_OTP,):
        raise ValueError(action)
    if not auth_mod._auth_required():
        return None
    is_key = auth_mod._check_api_key()
    settings = settings_mod.load_settings()
    info = capability(is_key, settings)
    body = _body()
    password = _field(body, 'confirm_password')
    code = _field(body, 'confirm_otp')
    who = 'API key' if is_key else 'session'

    if not password and not code:
        if info['recent_sign_in'] and _signed_in_recently():
            logger.info(f"{action} confirmed by a recent sign-in from {request.remote_addr}")
            return None
        if not info['required']:
            logger.warning(f"{action} by API key without confirmation from {request.remote_addr}")
            return None
        if not info['password'] and not info['recent_sign_in']:
            logger.warning(f"{action} refused for {who} from {request.remote_addr}, no confirmation method")
            return refusal('confirm_unavailable', info)
        return refusal('confirm_required', info)

    if not info['password']:
        logger.warning(f"{action} refused for {who} from {request.remote_addr}, password confirmation is not available")
        return refusal('confirm_unavailable', info)
    if info['otp'] and not settings.get('otp_secret'):
        logger.error(f"{action} refused for {who} from {request.remote_addr}, two-factor secret cannot be read")
        return refusal('confirm_unavailable', info, 'confirm_secret_unreadable')
    if info['otp'] and not code.strip():
        return refusal('confirm_otp_required', info)
    if not _password_ok(password, settings):
        g.confirm_failure = 'password'
        logger.warning(f"{action} refused for {who} from {request.remote_addr}, wrong confirmation password")
        return refusal('confirm_invalid', info)
    if info['otp'] and not _otp_ok(code, settings.get('otp_secret', '')):
        g.confirm_failure = 'otp'
        logger.warning(f"{action} refused for {who} from {request.remote_addr}, wrong confirmation code")
        return refusal('confirm_invalid', info)
    logger.info(f"{action} confirmed with the password by {who} from {request.remote_addr}")
    return None


def rate_limited(_limit=None):
    body = {'ok': False, 'code': 'confirm_rate_limited',
            'error': gettext('Too many failed confirmations. Try again later.')}
    return make_response(jsonify(body), 429)


def failed(kind=None) -> bool:
    found = g.get('confirm_failure')
    if kind is None:
        return bool(found)
    return found == kind
