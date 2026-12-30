import json
import posixpath
import re
from urllib.parse import unquote, urlsplit

import requests

from core import http_ua
from core import config, i18n
from core import settings as settings_mod


class AgentRedirect(requests.exceptions.ConnectionError):
    def __init__(self, status: int):
        super().__init__(status)
        self.status = status

    def __str__(self):
        return str(redirect_error(self.status))


def redirect_error(status: int):
    return i18n.lazy_gettext('The agent URL answers with a redirect (HTTP %(status)s). Set it to the final URL, '
                             'for example https:// instead of http://', status=status)


def _agent_by_id(agent_id: str):
    for a in settings_mod.load_settings().get('agents', []):
        if a.get('id') == agent_id:
            return a
    return None

_DECODE_ROUNDS = 8


def _path_readings(path: str):
    cleaned = re.sub(r'[\x00-\x20\x7f]', '', path)
    for text in (path, cleaned, cleaned.replace('\\', '/')):
        parts = [p for p in text.lower().split('/') if p]
        for segments in (parts, [p.split(';', 1)[0] for p in parts]):
            yield [p for p in segments if p not in ('', '.')]
            yield posixpath.normpath('/' + '/'.join(segments)).strip('/').split('/')


def _names_agent_keys(path: str) -> bool:
    return any(('api', 'keys') in zip(segments, segments[1:]) for segments in _path_readings(path))


def _names_restart(path: str) -> bool:
    return any(('api', 'static', 'restart') in zip(segments, segments[1:], segments[2:])
               for segments in _path_readings(path))


def _names_config_files(path: str) -> bool:
    return any(('api', 'configs') in zip(segments, segments[1:]) for segments in _path_readings(path))


_CONFIG_SUFFIXES = ('.yml', '.yaml', '.toml')


def _bak_base_name(name: str) -> str:
    base = name[:-len('.bak')] if name.endswith('.bak') else name
    idx = base.rfind('.')
    if idx >= 0 and len(base) - idx == 16:
        return base[:idx]
    return base


def _names_cert_change(path: str) -> bool:
    for segments in _path_readings(path):
        if ('api', 'traefik', 'certs', 'delete') in zip(segments, segments[1:], segments[2:], segments[3:]):
            return True
        for first, second, name in zip(segments, segments[1:], segments[2:]):
            if (first, second) == ('api', 'restore') and not _bak_base_name(name).endswith(_CONFIG_SUFFIXES):
                return True
    return False


def targets_cert_change(agent: dict, path: str) -> bool:
    return _sent_path_matches(agent, path, _names_cert_change)


def targets_config_files(agent: dict, path: str) -> bool:
    return _sent_path_matches(agent, path, _names_config_files)


def _has_dot_segment(path: str) -> bool:
    cleaned = re.sub(r'[\x00-\x20\x7f]', '', path)
    for text in (path, cleaned):
        for segment in re.split(r'[/\\]', text):
            if segment.split(';', 1)[0] in ('.', '..'):
                return True
    return False


def leaves_api(agent: dict, path: str) -> bool:
    text = path
    for _ in range(_DECODE_ROUNDS):
        if _has_dot_segment(text):
            return True
        decoded = unquote(text)
        if decoded == text:
            break
        text = decoded
    else:
        return True
    base = str(agent.get('url', '')).rstrip('/')
    try:
        sent = urlsplit(requests.Request('GET', base + '/' + path.lstrip('/')).prepare().url).path
    except (ValueError, requests.exceptions.RequestException):
        return True
    if not sent.startswith(urlsplit(base).path.rstrip('/') + '/api/'):
        return True
    return _sent_path_matches(agent, path, _has_dot_segment)


def targets_agent_keys(agent: dict, path: str) -> bool:
    return _sent_path_matches(agent, path, _names_agent_keys)


def targets_restart(agent: dict, path: str) -> bool:
    return _sent_path_matches(agent, path, _names_restart)


def raw_route_id(agent: dict, path: str) -> str:
    base = str(agent.get('url', '')).rstrip('/')
    try:
        sent = urlsplit(requests.Request('GET', base + '/' + path.lstrip('/')).prepare().url).path
        prefix = urlsplit(base).path.rstrip('/')
    except (ValueError, requests.exceptions.RequestException):
        return ''
    for _ in range(_DECODE_ROUNDS):
        decoded = unquote(sent)
        found = re.fullmatch(r'/+api/routes/(.*)/raw', decoded.removeprefix(prefix), re.S)
        if found:
            return found.group(1)
        if decoded == sent:
            break
        sent = decoded
    return ''


def _sent_path_matches(agent: dict, path: str, names) -> bool:
    base = str(agent.get('url', '')).rstrip('/')
    full = base + '/' + path.lstrip('/')
    try:
        sent = urlsplit(requests.Request('GET', full).prepare().url).path
    except (ValueError, requests.exceptions.RequestException):
        return True
    for _ in range(_DECODE_ROUNDS):
        if any(names(p) for p in (sent, re.split(r'[?#]', sent, maxsplit=1)[0])):
            return True
        decoded = unquote(sent)
        if decoded == sent:
            return False
        sent = decoded
    return True


def _agent_request(agent: dict, method: str, path: str, **kwargs):
    url = agent['url'].rstrip('/') + '/' + path.lstrip('/')
    headers = kwargs.pop('headers', {})
    headers['X-Api-Key'] = str(agent.get('api_key', '') or '').strip()
    kwargs['allow_redirects'] = False
    resp = http_ua.request(method, url, headers=headers, timeout=15, **kwargs)
    if 300 <= resp.status_code < 400:
        raise AgentRedirect(resp.status_code)
    return resp


PASSED_HEADERS = ('X-CS-Stale', 'X-CS-Alert-Limit', 'X-CS-Alert-Capped')


def is_json_answer(resp) -> bool:
    kind = str(resp.headers.get('content-type') or '').split(';', 1)[0].strip().lower()
    if not resp.content or kind == 'application/json':
        return True
    try:
        json.loads(resp.content)
    except ValueError:
        return False
    return True


def passed_headers(resp) -> dict:
    return {name: resp.headers[name] for name in PASSED_HEADERS if name in resp.headers}


class AgentConfigs(dict):
    def __init__(self):
        super().__init__()
        self.unreadable = {}
        self.single = None


class AgentSingleFile(config.ConfigUnreadable):
    def __init__(self, name):
        super().__init__(name)
        self.args = (i18n.lazy_gettext('This agent manages only %(file)s, no other file can be used', file=self.name),)


def _agent_listing(agent: dict) -> dict:
    resp = _agent_request(agent, 'GET', '/api/configs')
    resp.raise_for_status()
    body = resp.json()
    return body if isinstance(body, dict) else {}


def _only_listed(names, single) -> str:
    names = list(names)
    return str(names[0] or '') if names and (single is True or single is not False and len(names) == 1) else ''


def _agent_only_file(agent: dict) -> str:
    listing = _agent_listing(agent)
    return _only_listed([f.get('name') for f in listing.get('files') or [] if isinstance(f, dict)], listing.get('single'))


def _agent_load_configs(agent: dict) -> dict:
    result = AgentConfigs()
    listing = _agent_listing(agent)
    result.single = listing.get('single')
    for f in listing.get('files') or []:
        if not isinstance(f, dict):
            continue
        name = str(f.get('name') or '')
        try:
            result[name] = config.load_config_text(f.get('content'), name)
        except config.ConfigUnreadable as e:
            result[name] = {}
            result.unreadable[name] = e
    missed = listing.get('unreadable')
    for f in missed if isinstance(missed, list) else []:
        name = str(f.get('name') or '') if isinstance(f, dict) else ''
        if name and name not in result:
            result.unreadable[name] = config.ConfigUnreadable(name, str(f.get('error') or ''))
    return result


def _agent_target_name(configs: dict, name: str, default: str = 'dynamic.yml') -> str:
    single = getattr(configs, 'single', None)
    if configs and (single is True or (single is None and not name and len(configs) == 1)):
        return next(iter(configs))
    return name or default


def _agent_write_target(configs: dict, name: str, default: str = 'dynamic.yml') -> str:
    only = _only_listed(configs, getattr(configs, 'single', False))
    if not only or getattr(configs, 'single', False) is True:
        return _agent_target_name(configs, name, default)
    if name not in ('', 'dynamic.yml', only):
        raise AgentSingleFile(only)
    return only


def _agent_config_for_write(configs: dict, name: str) -> dict:
    unreadable = getattr(configs, 'unreadable', {}).get(name)
    if unreadable is not None:
        raise unreadable
    return configs.get(name, {})


def _agent_require_writable(agent: dict, filename: str):
    listing = _agent_listing(agent)
    files = [f for f in listing.get('files') or [] if isinstance(f, dict)]
    named = [f for f in files if f.get('name') == filename]
    only  = _only_listed([f.get('name') for f in files], listing.get('single'))
    if not named and only:
        config.load_config_text(files[0].get('content'), filename)
        raise AgentSingleFile(only)
    for f in named:
        config.load_config_text(f.get('content'), filename)

def refused_other_file(resp) -> bool:
    if resp.status_code not in (404, 409):
        return False
    try:
        body = resp.json()
    except ValueError:
        return False
    return isinstance(body, dict) and body.get('code') in ('single_config_file', 'config_path_not_found')


def refused_file_name(resp) -> bool:
    if resp.status_code != 400:
        return False
    try:
        body = resp.json()
    except ValueError:
        return False
    return isinstance(body, dict) and body.get('code') in ('invalid_file_name', 'invalid_config_file')


def _agent_parsed_configs(agent: dict) -> list:
    resp = _agent_request(agent, 'GET', '/api/configs')
    resp.raise_for_status()
    files = (resp.json() or {}).get('files') or []
    return [config.parse_config_text(str(f.get('name') or ''), f.get('content'))
            for f in files if isinstance(f, dict)]

def _agent_write_config(agent: dict, filename: str, config_dict: dict):
    content = config.dump_config_text(config.strip_empty_sections(config_dict) if config_dict else {}, filename)
    _agent_require_writable(agent, filename)
    resp = _agent_request(agent, 'POST', '/api/configs', json={'name': filename, 'content': content})
    resp.raise_for_status()
