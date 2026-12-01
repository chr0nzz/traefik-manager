import posixpath
import re
from io import StringIO
from urllib.parse import unquote, urlsplit

import requests

from core import config
from core import settings as settings_mod


def _agent_by_id(agent_id: str):
    for a in settings_mod.load_settings().get('agents', []):
        if a.get('id') == agent_id:
            return a
    return None

_DECODE_ROUNDS = 8


def _path_segments(path: str) -> list:
    cleaned = re.sub(r'[\x00-\x20\x7f]', '', path.replace('\\', '/'))
    parts = [p.split(';', 1)[0] for p in cleaned.split('/')]
    return posixpath.normpath('/' + '/'.join(p for p in parts if p)).lower().strip('/').split('/')


def _names_agent_keys(path: str) -> bool:
    segments = _path_segments(path)
    return ('api', 'keys') in zip(segments, segments[1:])


def targets_agent_keys(agent: dict, path: str) -> bool:
    base = str(agent.get('url', '')).rstrip('/')
    full = base + '/' + path.lstrip('/')
    try:
        sent = urlsplit(requests.Request('GET', full).prepare().url).path
        prefix = urlsplit(base).path
    except (ValueError, requests.exceptions.RequestException):
        return True
    for current in (prefix + '/' + path, sent):
        for _ in range(_DECODE_ROUNDS):
            if any(_names_agent_keys(p) for p in (current, re.split(r'[?#]', current, maxsplit=1)[0])):
                return True
            decoded = unquote(current)
            if decoded == current:
                break
            current = decoded
        else:
            return True
    return False


def _agent_request(agent: dict, method: str, path: str, **kwargs):
    url = agent['url'].rstrip('/') + '/' + path.lstrip('/')
    headers = kwargs.pop('headers', {})
    headers['X-Api-Key'] = str(agent.get('api_key', '') or '').strip()
    return requests.request(method, url, headers=headers, timeout=15, **kwargs)

def _agent_load_configs(agent: dict) -> dict:
    resp = _agent_request(agent, 'GET', '/api/configs')
    resp.raise_for_status()
    result = {}
    for f in (resp.json() or {}).get('files') or []:
        try:
            result[f['name']] = config.yaml_safe.load(f['content']) or {}
        except Exception:
            result[f['name']] = {}
    return result

def _agent_write_config(agent: dict, filename: str, config_dict: dict):
    stream = StringIO()
    config.yaml.dump(config.strip_empty_sections(config_dict) if config_dict else {}, stream)
    resp = _agent_request(agent, 'POST', '/api/configs', json={'name': filename, 'content': stream.getvalue()})
    resp.raise_for_status()
