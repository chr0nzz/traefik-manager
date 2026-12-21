import requests

from core import env
from core import net_guard

USER_AGENT = f'traefik-manager/{env.APP_VERSION}'
HEALTH_CHECK_USER_AGENT = f'{USER_AGENT} (health check)'


def with_ua(kwargs: dict, user_agent: str = USER_AGENT) -> dict:
    headers = dict(kwargs.get('headers') or {})
    if not any(str(k).lower() == 'user-agent' for k in headers):
        headers['User-Agent'] = user_agent
    kwargs['headers'] = headers
    return kwargs


def request(method, url, **kwargs):
    return requests.request(method, url, **with_ua(kwargs))


def get(url, **kwargs):
    return requests.get(url, **with_ua(kwargs))


def post(url, **kwargs):
    return requests.post(url, **with_ua(kwargs))


def head(url, **kwargs):
    return requests.head(url, **with_ua(kwargs))


def health_get(url, **kwargs):
    return requests.get(url, **with_ua(kwargs, HEALTH_CHECK_USER_AGENT))


def health_head(url, **kwargs):
    return requests.head(url, **with_ua(kwargs, HEALTH_CHECK_USER_AGENT))


def _guarding(name):
    def call(*args, **kwargs):
        with net_guard.guarded():
            return globals()[name](*args, **kwargs)
    call.__name__ = f'guarded_{name}'
    return call


guarded_get = _guarding('get')
guarded_post = _guarding('post')
guarded_head = _guarding('head')
guarded_health_get = _guarding('health_get')
guarded_health_head = _guarding('health_head')


def proxy_bypassed(host: str) -> bool:
    import urllib.request
    return bool(urllib.request.proxy_bypass_environment(host))
