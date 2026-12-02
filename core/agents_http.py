from io import StringIO

import requests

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

def _agent_request(agent: dict, method: str, path: str, **kwargs):
    url = agent['url'].rstrip('/') + '/' + path.lstrip('/')
    headers = kwargs.pop('headers', {})
    headers['X-Api-Key'] = str(agent.get('api_key', '') or '').strip()
    kwargs['allow_redirects'] = False
    resp = requests.request(method, url, headers=headers, timeout=15, **kwargs)
    if 300 <= resp.status_code < 400:
        raise AgentRedirect(resp.status_code)
    return resp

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
