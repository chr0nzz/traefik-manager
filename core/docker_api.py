import os
import time

from core.env import logger

OPEN_PROXY_TTL = 300
PROBE_TIMEOUT = 3

_open_proxy = {'at': 0.0, 'host': '', 'open': False}


def client(timeout=None):
    import docker
    return docker.from_env(timeout=timeout) if timeout else docker.from_env()


def refused(error) -> bool:
    return any(getattr(getattr(e, 'response', None), 'status_code', None) == 403
               for e in (error, error.__context__))


def restart(container: str):
    c = client()
    try:
        c.api.restart(container)
    finally:
        c.close()


def _proxy_host() -> str:
    if os.environ.get('RESTART_METHOD', 'proxy').lower() != 'proxy':
        return ''
    host = os.environ.get('DOCKER_HOST', '').strip()
    return host if host.startswith(('tcp://', 'http://', 'https://')) else ''


def proxy_too_open() -> bool:
    host = _proxy_host()
    if not host:
        return False
    now = time.monotonic()
    if _open_proxy['host'] == host and now - _open_proxy['at'] < OPEN_PROXY_TTL:
        return _open_proxy['open']
    found = False
    try:
        c = client(PROBE_TIMEOUT)
        try:
            c.api.containers(limit=1)
            found = True
        finally:
            c.close()
    except Exception as e:
        logger.debug(f"Docker proxy listing check: {e}")
    _open_proxy.update(at=now, host=host, open=found)
    return found


def warn_if_proxy_too_open():
    if proxy_too_open():
        logger.warning("The Docker socket proxy at DOCKER_HOST allows more than restarting Traefik. Set CONTAINERS=0, "
                       "ALLOW_RESTARTS=1 and POST=1 on the proxy, see "
                       "https://traefik-manager.xyzlab.dev/static.html#restart-methods")


def log_labels_unreadable():
    names = ('STATIC_CONFIG_PATH', 'TRAEFIK_CONTAINER', 'RESTART_METHOD')
    level = logger.info if all(os.environ.get(n) for n in names) else logger.warning
    level("The Docker API refused to list containers, so traefik-manager labels are not read. "
          "Set STATIC_CONFIG_PATH, TRAEFIK_CONTAINER and RESTART_METHOD on Traefik Manager instead")
