import os
import threading

from core import config, crypto, env, locks
from core.env import logger


SECRET_FIELDS = ('api_key', 'crowdsec_api_key', 'crowdsec_machine_password', 'git_backup_token')


class StoredSecret(str):
    stored = ''

    def __new__(cls, stored=''):
        secret = super().__new__(cls, '')
        secret.stored = str(stored)
        return secret


def has_secret(value) -> bool:
    return bool(value or getattr(value, 'stored', ''))


def _read_secret(value):
    token = str(value or '')
    return crypto.decrypt_secret(token) or (StoredSecret(token) if token else '')


def encrypt_agents(agents: list) -> list:
    out = []
    for a in agents:
        enc = dict(a)
        for field in SECRET_FIELDS:
            if isinstance(enc.get(field), StoredSecret):
                enc[field] = enc[field].stored
            elif enc.get(field):
                enc[field] = crypto.encrypt_secret(enc[field])
        out.append(enc)
    return out

def parse_agent_dict(a: dict, read_secret=_read_secret) -> dict:
    return {
        'id':         str(a['id']),
        'name':       str(a['name'])[:100],
        'url':        str(a['url']).strip().rstrip('/'),
        'api_key':    read_secret(a.get('api_key')),
        'created_at': str(a.get('created_at', '')),
        'traefik_api_url':              str(a.get('traefik_api_url', 'http://traefik:8080')).strip(),
        'traefik_insecure_skip_verify': bool(a.get('traefik_insecure_skip_verify', False)),
        'cert_resolver':                str(a.get('cert_resolver', '')).strip(),
        'config_path':                  str(a.get('config_path', '/app/config')).strip(),
        'backup_dir':                   str(a.get('backup_dir', '')).strip(),
        'backup_keep_count':            str(a.get('backup_keep_count', '')).strip(),
        'static_config_path':           str(a.get('static_config_path', '')).strip(),
        'acme_json_path':               str(a.get('acme_json_path', '')).strip(),
        'acme_writable':                bool(a.get('acme_writable', False)),
        'access_log_path':              str(a.get('access_log_path', '')).strip(),
        'plugins_dir':                  str(a.get('plugins_dir', '')).strip(),
        'restart_method':               str(a.get('restart_method', '')).strip(),
        'traefik_container':            str(a.get('traefik_container', 'traefik')).strip(),
        'docker_host':                  str(a.get('docker_host', '')).strip(),
        'signal_file_path':             str(a.get('signal_file_path', '')).strip(),
        'install_method':               'cli' if str(a.get('install_method', '')).strip() == 'cli' else 'manual',
        'traefik_api_user':             str(a.get('traefik_api_user', '')).strip(),
        'traefik_api_password':         str(a.get('traefik_api_password', '')),
        'crowdsec_lapi_url':            str(a.get('crowdsec_lapi_url', '')).strip(),
        'crowdsec_api_key':             read_secret(a.get('crowdsec_api_key')),
        'crowdsec_machine_id':          str(a.get('crowdsec_machine_id', '')).strip(),
        'crowdsec_machine_password':    read_secret(a.get('crowdsec_machine_password')),
        'crowdsec_client_cert':         str(a.get('crowdsec_client_cert', '')).strip(),
        'crowdsec_client_key':          str(a.get('crowdsec_client_key', '')).strip(),
        'crowdsec_ca_cert':             str(a.get('crowdsec_ca_cert', '')).strip(),
        'git_backup_enabled':           bool(a.get('git_backup_enabled', False)),
        'git_backup_repo':              str(a.get('git_backup_repo', '')).strip(),
        'git_backup_branch':            str(a.get('git_backup_branch', 'main')).strip() or 'main',
        'git_backup_username':          str(a.get('git_backup_username', '')).strip(),
        'git_backup_token':             read_secret(a.get('git_backup_token')),
        'git_backup_auto_push':         bool(a.get('git_backup_auto_push', True)),
        'git_backup_commit_message':    str(a.get('git_backup_commit_message', 'traefik-manager: {action} at {timestamp}')).strip() or 'traefik-manager: {action} at {timestamp}',
        'git_host_backup':              bool(a.get('git_host_backup', False)),
        'git_host_branch':              str(a.get('git_host_branch', '')).strip(),
        'tma_port':                     str(a.get('tma_port', '')).strip(),
        'tma_rate_limit':               str(a.get('tma_rate_limit', '')).strip(),
        'domains':                      config.parse_domains(a.get('domains') or []),
        'visible_tabs':                 {str(k): bool(v) for k, v in a['visible_tabs'].items()} if isinstance(a.get('visible_tabs'), dict) else {},
        'provider_tabs_seen':           [str(t) for t in (a.get('provider_tabs_seen') or []) if str(t)],
    }

def load_agents(fresh: bool = False) -> list:
    blob, digest = config.read_for_cache(env.AGENTS_PATH)
    if not fresh:
        hit = config.cached_parse('agents', digest)
        if hit is not None:
            return hit
    return config.store_parse('agents', digest, _load_agents(blob))


def _parse_store(blob, read_secret=_read_secret) -> list:
    raw = config.yaml_safe.load(blob.decode('utf-8')) or {}
    records = (raw.get('agents') or []) if isinstance(raw, dict) else None
    if not isinstance(records, list):
        raise config.ConfigUnreadable(env.AGENTS_PATH)
    return [
        parse_agent_dict(a, read_secret)
        for a in records
        if isinstance(a, dict) and a.get('id') and a.get('name') and a.get('url')
    ]


def require_writable() -> None:
    try:
        with open(env.AGENTS_PATH, 'rb') as f:
            _parse_store(f.read(), read_secret=str)
    except FileNotFoundError:
        return
    except config.ConfigUnreadable:
        raise
    except OSError as e:
        raise config.ConfigUnreadable(env.AGENTS_PATH, e.strerror or type(e).__name__) from e
    except Exception as e:
        raise config.ConfigUnreadable(env.AGENTS_PATH, config._parse_error_line(e)) from e


def _encrypted(agents: list) -> list:
    try:
        return encrypt_agents(agents)
    except (OSError, ValueError) as e:
        name = 'OTP_ENCRYPTION_KEY' if os.environ.get('OTP_ENCRYPTION_KEY', '').strip() else env.OTP_KEY_PATH
        raise config.ConfigUnreadable(name, config._parse_error_line(e)) from e


def _load_agents(blob) -> list:
    if blob is not None:
        try:
            return _parse_store(blob)
        except Exception as e:
            logger.warning(f"Could not load agents.yml: {e}")
            return []

    if os.path.exists(env.SETTINGS_PATH):
        try:
            with open(env.SETTINGS_PATH, 'r') as f:
                data = config.yaml_safe.load(f) or {}
            raw_agents = data.get('agents', [])
            if raw_agents and isinstance(raw_agents, list):
                agents = [
                    parse_agent_dict(a)
                    for a in raw_agents
                    if isinstance(a, dict) and a.get('id') and a.get('name') and a.get('url')
                ]
                if agents:
                    save_agents_file(agents)
                    logger.info(f"Migrated {len(agents)} agent(s) from manager.yml to agents.yml")
                return agents
        except Exception as e:
            logger.warning(f"Agent migration from manager.yml failed: {e}")

    return []

def modify_agents(fn):
    with locks.file_lock(env.AGENTS_PATH):
        agents = load_agents()
        result = fn(agents)
        if result is not False:
            save_agents_file(agents)
        return result


def save_agents_file(agents: list):
    require_writable()
    content = {'agents': _encrypted(agents)}
    os.makedirs(os.path.dirname(env.AGENTS_PATH), exist_ok=True)
    tmp = f"{env.AGENTS_PATH}.tmp.{os.getpid()}.{threading.get_ident()}"
    try:
        with config.open_private(tmp, env.AGENTS_PATH) as f:
            config.yaml.dump(content, f)
        os.replace(tmp, env.AGENTS_PATH)
    finally:
        if os.path.exists(tmp):
            try:
                os.unlink(tmp)
            except OSError:
                pass
