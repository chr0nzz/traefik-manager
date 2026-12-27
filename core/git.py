import contextlib
import fcntl
import os
import re
import shlex
import shutil
import stat
import subprocess
import time
from urllib.parse import urlparse

from core import agents_http, backups, env, http_ua, i18n, notifications
from core import settings as settings_mod
from core.env import logger

_GIT_ALLOWED_SCHEMES = ('https://', 'http://', 'ssh://', 'git://')
_GIT_PROTO_HARDENING = ['-c', 'protocol.ext.allow=never',
                        '-c', 'protocol.file.allow=user',
                        '-c', 'protocol.fd.allow=user',
                        '-c', 'credential.helper=',
                        '-c', 'http.followRedirects=false']


def _git_repo_dir():
    return os.path.join(env.BACKUP_DIR, 'git-repo')

def _valid_git_url(url: str) -> bool:
    return any((url or '').strip().lower().startswith(s) for s in _GIT_ALLOWED_SCHEMES)

def _safe_git_branch(branch: str) -> str:
    branch = re.sub(r'[^\w./-]', '', (branch or '').strip())
    if not branch or branch.startswith('-'):
        return 'main'
    return branch

ASKPASS_SCRIPT = (
    '#!/bin/sh\n'
    'p=$(printf \'%s\' "$1" | tr \'A-Z\' \'a-z\')\n'
    'o="$GIT_ASKPASS_SCHEME://$GIT_ASKPASS_HOST"\n'
    'case "$p" in\n'
    '  "username for \'$o\': "|"username for \'$o/"*) printf \'%s\' "$GIT_ASKPASS_USER" ;;\n'
    '  "password for \'$o\': "|"password for \'$o/"*|"password for \'$GIT_ASKPASS_SCHEME://"*"@$GIT_ASKPASS_HOST\': "'
    '|"password for \'$GIT_ASKPASS_SCHEME://"*"@$GIT_ASKPASS_HOST/"*) printf \'%s\' "$GIT_ASKPASS_PASS" ;;\n'
    'esac\n'
)


def _git_askpass_path() -> str:
    import tempfile
    p = os.path.join(env.BACKUP_DIR, '.git-askpass.sh')
    try:
        st = os.lstat(p)
        if stat.S_ISREG(st.st_mode) and (st.st_mode & 0o777) == 0o700:
            with open(p) as f:
                if f.read() == ASKPASS_SCRIPT:
                    return p
    except OSError:
        pass
    os.makedirs(env.BACKUP_DIR, exist_ok=True)
    fd, tmp = tempfile.mkstemp(prefix='.git-askpass-', suffix='.tmp', dir=env.BACKUP_DIR)
    try:
        with os.fdopen(fd, 'w') as f:
            os.fchmod(f.fileno(), 0o700)
            f.write(ASKPASS_SCRIPT)
        os.replace(tmp, p)
    except BaseException:
        try:
            os.unlink(tmp)
        except OSError:
            pass
        raise
    return p


_BRACKETED = re.compile(r'^\[[0-9A-Fa-f:.]+\](?::[0-9]+)?$')


def _askpass_target(url):
    rest = (url or '').strip().split('://', 1)
    if len(rest) != 2 or not rest[0]:
        return None
    authority = rest[1].split('/', 1)[0].split('?', 1)[0].split('#', 1)[0].rpartition('@')[2]
    if not authority or any(c in authority for c in '\'"\\$`*?') or any(c.isspace() for c in authority):
        return None
    if ('[' in authority or ']' in authority) and not _BRACKETED.match(authority):
        return None
    return rest[0].lower(), authority.lower()


PIN_REFUSED = -2


def _ssh_base(cwd=None):
    if os.environ.get('GIT_SSH_COMMAND'):
        return os.environ['GIT_SSH_COMMAND']
    if os.environ.get('GIT_SSH'):
        return shlex.quote(os.environ['GIT_SSH'])
    try:
        out = subprocess.run(['git', 'config', '--get', 'core.sshCommand'],
                             cwd=cwd if cwd and os.path.isdir(cwd) else None,
                             capture_output=True, text=True, timeout=10)
        if out.returncode == 0 and out.stdout.strip():
            return out.stdout.strip()
    except Exception:
        pass
    return 'ssh'


def _git_pin(url, cwd=None):
    from core import reachability
    if not reachability.ssrf_ok(url):
        return None
    base = _ssh_base(cwd) if (url or '').strip().lower().startswith('ssh://') else 'ssh'
    return reachability.git_pin(url, ssh_base=base)


_CONFIG_UNSET = object()


def _git_config_get(args, cwd=None, env=None):
    try:
        out = subprocess.run(['git', 'config'] + args, cwd=cwd if cwd and os.path.isdir(cwd) else None,
                             capture_output=True, text=True, timeout=10,
                             env=dict(os.environ, **env) if env else None)
    except Exception:
        return None
    if out.returncode == 0:
        return out.stdout.strip()
    if out.returncode == 1 and not out.stderr.strip():
        return _CONFIG_UNSET
    return None


def _env_override(*names):
    value = None
    for name in names:
        if name in os.environ:
            value = os.environ[name]
    return value


_REMOTE_RESOLVING = ('http', 'https', 'socks4a', 'socks5h')


def _push_proxy(url, cwd=None):
    try:
        parsed = urlparse((url or '').strip())
        host = parsed.hostname
        parsed.port
    except ValueError:
        return None
    if parsed.scheme not in ('http', 'https') or not host:
        return None
    configured = _git_config_get(['--get-urlmatch', 'http.proxy', url.strip()], cwd)
    if configured is None:
        return None
    if configured is not _CONFIG_UNSET:
        value = configured
    else:
        if parsed.scheme == 'https':
            value = _env_override('HTTPS_PROXY', 'https_proxy')
        else:
            value = _env_override('http_proxy')
        if value is None:
            value = _env_override('ALL_PROXY', 'all_proxy')
        if http_ua.proxy_bypassed(host):
            return None
    value = (value or '').strip()
    if not value or any(c.isspace() or ord(c) < 32 for c in value):
        return None
    if '://' not in value:
        return None
    scheme = value.split('://', 1)[0]
    if scheme not in _REMOTE_RESOLVING:
        return None
    return value


_FORCE_PROXY = {'no_proxy': '', 'NO_PROXY': ''}


def _proxy_env(proxy):
    try:
        n = int(os.environ.get('GIT_CONFIG_COUNT', '') or 0)
    except ValueError:
        return None
    if n < 0:
        return None
    env = dict(_FORCE_PROXY)
    for i, key in enumerate(('http.proxy', 'remote.origin.proxy')):
        env[f'GIT_CONFIG_KEY_{n + i}'] = key
        env[f'GIT_CONFIG_VALUE_{n + i}'] = proxy
    env['GIT_CONFIG_COUNT'] = str(n + 2)
    return env


def _push_pin(url, cwd=None):
    from core import reachability
    pin = _git_pin(url, cwd)
    if pin is not None:
        return pin, None
    if reachability.git_unresolvable(url):
        proxy = _push_proxy(url, cwd)
        env = _proxy_env(proxy) if proxy else None
        if env and _proxy_applied(url, cwd, env, proxy):
            return [], env
    return None, None


def _proxy_applied(url, cwd, env, proxy):
    return (_git_config_get(['--get', 'remote.origin.proxy'], cwd, env) == proxy
            and _git_config_get(['--get-urlmatch', 'http.proxy', url.strip()], cwd, env) == proxy)


def _git_run(args, cwd=None, credentials=None, extra_config=None, pin_url=None, env_extra=None):
    if pin_url is not None:
        pin = _git_pin(pin_url, cwd)
        if pin is None:
            return '', '', PIN_REFUSED
        extra_config = list(extra_config or []) + pin
    env = os.environ.copy()
    if any(str(item).startswith('core.sshCommand=') for item in (extra_config or [])):
        env.pop('GIT_SSH_COMMAND', None)
        env.pop('GIT_SSH', None)
    env.update(env_extra or {})
    env['GIT_TERMINAL_PROMPT'] = '0'
    env['GIT_AUTHOR_NAME'] = 'Traefik Manager'
    env['GIT_AUTHOR_EMAIL'] = 'traefik-manager@localhost'
    env['GIT_COMMITTER_NAME'] = 'Traefik Manager'
    env['GIT_COMMITTER_EMAIL'] = 'traefik-manager@localhost'
    target = _askpass_target(credentials.get('url')) if credentials and credentials.get('token') else None
    helper = None
    if target:
        try:
            helper = _git_askpass_path()
        except OSError:
            logger.warning("Git credentials not used: the askpass helper could not be written")
    if helper:
        env['GIT_ASKPASS'] = helper
        env['GIT_ASKPASS_USER'] = credentials.get('username') or 'git'
        env['GIT_ASKPASS_PASS'] = credentials.get('token')
        env['GIT_ASKPASS_SCHEME'], env['GIT_ASKPASS_HOST'] = target
    else:
        env['GIT_ASKPASS'] = ''
    result = subprocess.run(
        ['git'] + _GIT_PROTO_HARDENING + [part for item in (extra_config or []) for part in ('-c', item)] + args,
        cwd=cwd or _git_repo_dir(),
        capture_output=True,
        text=True,
        encoding='utf-8',
        errors='replace',
        timeout=30,
        env=env
    )
    return result.stdout.strip(), result.stderr.strip(), result.returncode

def _git_ensure_repo_at(repo_dir, repo_url, branch, creds, pin=None, env_extra=None):
    def _fresh_clone():
        if os.path.exists(repo_dir):
            shutil.rmtree(repo_dir, ignore_errors=True)
        os.makedirs(repo_dir, exist_ok=True)
        _, _, rc = _git_run(['clone', '--origin', 'origin', '--branch', branch, '--', repo_url, '.'], cwd=repo_dir, credentials=creds,
                            extra_config=pin, env_extra=env_extra)
        if rc != 0:
            _git_run(['init'], cwd=repo_dir)
            _git_run(['remote', 'add', '--', 'origin', repo_url], cwd=repo_dir)
            _git_run(['pull', 'origin', branch], cwd=repo_dir, credentials=creds, extra_config=pin,
                     env_extra=env_extra)
        _git_run(['config', 'user.email', 'traefik-manager@localhost'], cwd=repo_dir)
        _git_run(['config', 'user.name', 'Traefik Manager'], cwd=repo_dir)

    valid = False
    if os.path.exists(os.path.join(repo_dir, '.git')):
        _, _, rc = _git_run(['rev-parse', '--git-dir'], cwd=repo_dir)
        valid = (rc == 0)
    if not valid:
        _fresh_clone()
    else:
        _, _, rc = _git_run(['remote', 'get-url', 'origin'], cwd=repo_dir)
        if rc != 0:
            _, _, arc = _git_run(['remote', 'add', '--', 'origin', repo_url], cwd=repo_dir)
            if arc != 0:
                _fresh_clone()
        else:
            _git_run(['remote', 'set-url', '--', 'origin', repo_url], cwd=repo_dir)
        _git_run(['config', 'user.email', 'traefik-manager@localhost'], cwd=repo_dir)
        _git_run(['config', 'user.name', 'Traefik Manager'], cwd=repo_dir)
    return repo_dir

def _git_ensure_repo(pin=None, env_extra=None):
    s        = settings_mod.load_settings()
    repo_url = s.get('git_backup_repo', '').strip()
    branch   = _safe_git_branch(s.get('git_backup_branch', 'main'))
    username = s.get('git_backup_username', '').strip()
    token    = s.get('git_backup_token', '').strip()
    if not _valid_git_url(repo_url):
        raise ValueError(i18n.lazy_gettext('Unsupported git repository URL scheme'))
    creds    = {'username': username, 'token': token, 'url': repo_url} if token else None
    return _git_ensure_repo_at(_git_repo_dir(), repo_url, branch, creds, pin, env_extra)

@contextlib.contextmanager
def _git_lock():
    os.makedirs(env.BACKUP_DIR, exist_ok=True)
    f = open(os.path.join(env.BACKUP_DIR, '.git-push.lock'), 'w')
    try:
        fcntl.flock(f, fcntl.LOCK_EX)
        yield
    finally:
        try:
            fcntl.flock(f, fcntl.LOCK_UN)
        finally:
            f.close()

def _failed(step, detail):
    if step == 'init':
        return i18n.lazy_gettext('Repo init failed: %(error)s', error=detail)
    if step == 'commit':
        return i18n.lazy_gettext('Commit failed: %(error)s', error=detail)
    return i18n.lazy_gettext('Push failed: %(error)s', error=detail)


def _init_detail(exc, redact):
    args = getattr(exc, 'args', ())
    if len(args) == 1 and isinstance(args[0], i18n.Message):
        return args[0]
    return redact(str(exc))


def _redact_text(text, token, repo_url):
    if not text:
        return text
    if token:
        text = text.replace(token, '***')
    try:
        userinfo = urlparse(str(repo_url or '').strip()).netloc.rpartition('@')[0]
    except ValueError:
        userinfo = ''
    if '://' in str(repo_url or '') and userinfo:
        text = text.replace(userinfo, '***')
    return text


def _clone_folder(repo_dir, parts):
    path = repo_dir
    for part in parts:
        path = os.path.join(path, part)
        if os.path.islink(path):
            os.unlink(path)
        os.makedirs(path, exist_ok=True)
    return path


def _clone_write(repo_dir, parts, data, mode=0o644):
    dest = os.path.join(_clone_folder(repo_dir, parts[:-1]), parts[-1])
    if os.path.lexists(dest):
        os.unlink(dest)
    fd = os.open(dest, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o644)
    with os.fdopen(fd, 'wb') as fh:
        fh.write(data)
        os.fchmod(fd, mode)


def _clone_copy(repo_dir, parts, source):
    with open(source, 'rb') as fh:
        data = fh.read()
        mode = stat.S_IMODE(os.fstat(fh.fileno()).st_mode)
    _clone_write(repo_dir, parts, data, mode)


def _stage_configs(repo_dir):
    _clone_folder(repo_dir, ['dynamic'])
    _clone_folder(repo_dir, ['static'])
    keys = backups.config_keys()
    for p in env.CONFIG_PATHS:
        if env.is_own_state(p):
            logger.warning(f"Not pushing {os.path.basename(p)}: it holds Traefik Manager's own settings, not Traefik config")
            continue
        parts = keys[p].split('/')
        if any(part in ('', '.', '..') for part in parts):
            logger.warning(f"Not pushing {p}: its backup name leaves the dynamic folder")
            continue
        if os.path.exists(p):
            _clone_copy(repo_dir, ['dynamic'] + parts, p)
    sp = settings_mod._get_static_config_path()
    if sp and os.path.exists(sp):
        _clone_copy(repo_dir, ['static', os.path.basename(sp)], sp)


def _stage_agent_configs(repo_dir, files, static_name, static_content):
    _clone_folder(repo_dir, ['dynamic'])
    _clone_folder(repo_dir, ['static'])
    for f in files:
        name = os.path.basename(str(f.get('name') or '').strip())
        if name and not name.lower().endswith(agents_http._CONFIG_SUFFIXES):
            logger.warning(f"Not pushing {name!r} from the agent: it is not a .yml, .yaml or .toml file")
        elif name:
            _clone_write(repo_dir, ['dynamic', name], str(f.get('content') or '').encode('utf-8'))
    if static_content and static_name.lower().endswith(agents_http._CONFIG_SUFFIXES):
        _clone_write(repo_dir, ['static', static_name], static_content.encode('utf-8'))


def _commit_staged(msg, fetched, cwd=None):
    _, err, rc = _git_run(['add', '-A'], cwd=cwd)
    if rc != 0:
        return err or 'git add', False
    _, _, rc = _git_run(['diff', '--cached', '--quiet'], cwd=cwd)
    if rc == 0:
        return '', not fetched and _git_run(['rev-parse', '--verify', '--quiet', 'HEAD'], cwd=cwd)[2] == 0
    _, err, rc = _git_run(['commit', '-m', msg], cwd=cwd)
    return ('', True) if rc == 0 else (err or 'git commit', False)


def _git_push_configs(action='backup', custom_message=None):
    s = settings_mod.load_settings()
    if not s.get('git_backup_repo', '').strip():
        return False, i18n.lazy_gettext('No repository configured')
    branch = _safe_git_branch(s.get('git_backup_branch', 'main'))
    token  = s.get('git_backup_token', '').strip()
    creds  = {'username': s.get('git_backup_username', '').strip(), 'token': token,
              'url': s.get('git_backup_repo', '').strip()} if token else None
    tmpl   = s.get('git_backup_commit_message', 'traefik-manager: {action} at {timestamp}')

    def _redact(text):
        return _redact_text(text, token, s.get('git_backup_repo', ''))

    if not _valid_git_url(s.get('git_backup_repo', '').strip()):
        return False, _failed('init', i18n.lazy_gettext('Unsupported git repository URL scheme'))
    with _git_lock():
        pin, force = _push_pin(s.get('git_backup_repo', '').strip(), _git_repo_dir())
        if pin is None:
            return False, _failed('init', i18n.lazy_gettext('Target address not allowed'))
        try:
            repo_dir = _git_ensure_repo(pin, force)
        except Exception as e:
            return False, _failed('init', _init_detail(e, _redact))
        ts  = time.strftime('%Y-%m-%d %H:%M:%S')
        if custom_message and custom_message.strip():
            msg = custom_message.strip()
        else:
            msg = tmpl.replace('{action}', action).replace('{timestamp}', ts)
        err = ''
        for attempt in (1, 2):
            _, _, frc = _git_run(['fetch', 'origin', branch], credentials=creds, extra_config=pin, env_extra=force)
            if frc == 0:
                _git_run(['reset', '--hard', 'FETCH_HEAD'])
            try:
                _stage_configs(repo_dir)
            except OSError as e:
                return False, _failed('commit', _redact(str(e)))
            err, waiting = _commit_staged(msg, frc == 0)
            if err:
                return False, _failed('commit', _redact(err))
            if not waiting:
                return True, i18n.lazy_gettext('No changes')
            _, err, rc = _git_run(['push', 'origin', f'HEAD:{branch}'], credentials=creds, extra_config=pin,
                                  env_extra=force)
            if rc == 0:
                logger.info(f"Git backup: {msg}")
                return True, ''
        return False, _failed('push', _redact(err))

def _git_push_if_enabled(action='backup'):
    try:
        s = settings_mod.load_settings()
        enabled   = s.get('git_backup_enabled')
        auto_push = s.get('git_backup_auto_push')
        repo      = s.get('git_backup_repo', '').strip()
        if enabled and auto_push and repo:
            ok, err = _git_push_configs(action)
            if ok and err != 'No changes':
                notifications.add_notification('success', i18n.lazy_gettext('Git backup pushed (%(action)s)', action=action),
                                               category='backup')
            elif not ok:
                logger.warning(f"Git backup failed: {err}")
                notifications.add_notification('error', i18n.lazy_gettext('Git backup failed (%(action)s): %(error)s',
                                                                         action=action, error=err),
                                               category='backup')
    except Exception:
        logger.exception("Git push error")

def _git_agent_repo_dir(agent_id: str) -> str:
    safe = re.sub(r'[^\w-]', '', str(agent_id))
    return os.path.join(env.BACKUP_DIR, f'git-agent-{safe}')

def _agent_git_branch(agent: dict) -> str:
    branch = (agent.get('git_host_branch') or '').strip()
    if not branch:
        branch = re.sub(r'[^\w.-]+', '-', (agent.get('name') or '').strip().lower()).strip('-')
    if not branch:
        branch = f"agent-{str(agent.get('id', ''))[:8]}"
    return _safe_git_branch(branch)

def _git_push_agent_configs(agent, action='backup', custom_message=None):
    s        = settings_mod.load_settings()
    repo_url = s.get('git_backup_repo', '').strip()
    if not repo_url:
        return False, i18n.lazy_gettext('No repository configured on the Host')
    if not _valid_git_url(repo_url):
        return False, i18n.lazy_gettext('Unsupported git repository URL scheme')
    branch      = _agent_git_branch(agent)
    host_branch = _safe_git_branch(s.get('git_backup_branch', 'main'))
    if branch == host_branch:
        return False, i18n.lazy_gettext('Agent branch "%(branch)s" must differ from the Host branch',
                                        branch=branch)
    token = s.get('git_backup_token', '').strip()
    creds = {'username': s.get('git_backup_username', '').strip(), 'token': token, 'url': repo_url} if token else None
    tmpl  = s.get('git_backup_commit_message', 'traefik-manager: {action} at {timestamp}')

    def _redact(text):
        return _redact_text(text, token, repo_url)

    pin, force = _push_pin(repo_url, _git_agent_repo_dir(agent['id']))
    if pin is None:
        return False, _failed('init', i18n.lazy_gettext('Target address not allowed'))
    try:
        resp = agents_http._agent_request(agent, 'GET', '/api/configs')
        resp.raise_for_status()
        files = (resp.json() or {}).get('files') or []
    except Exception as e:
        return False, i18n.lazy_gettext('Could not read agent configs: %(error)s', error=str(e))
    static_content = ''
    static_name    = ''
    try:
        sresp = agents_http._agent_request(agent, 'GET', '/api/static')
        if sresp.status_code == 200:
            static_content = (sresp.json() or {}).get('content', '') or ''
            static_name    = os.path.basename((agent.get('static_config_path') or '').strip()) or 'traefik.yml'
    except Exception:
        pass

    repo_dir = _git_agent_repo_dir(agent['id'])
    ts = time.strftime('%Y-%m-%d %H:%M:%S')
    if custom_message and custom_message.strip():
        msg = custom_message.strip()
    else:
        msg = tmpl.replace('{action}', action).replace('{timestamp}', ts)
    with _git_lock():
        try:
            _git_ensure_repo_at(repo_dir, repo_url, branch, creds, pin, force)
        except Exception as e:
            return False, _failed('init', _init_detail(e, _redact))
        err = ''
        for attempt in (1, 2):
            _, _, frc = _git_run(['fetch', 'origin', branch], cwd=repo_dir, credentials=creds, extra_config=pin,
                                 env_extra=force)
            if frc == 0:
                _git_run(['reset', '--hard', 'FETCH_HEAD'], cwd=repo_dir)
            try:
                _stage_agent_configs(repo_dir, files, static_name, static_content)
            except OSError as e:
                return False, _failed('commit', _redact(str(e)))
            err, waiting = _commit_staged(msg, frc == 0, cwd=repo_dir)
            if err:
                return False, _failed('commit', _redact(err))
            if not waiting:
                return True, i18n.lazy_gettext('No changes')
            _, err, rc = _git_run(['push', 'origin', f'HEAD:{branch}'], cwd=repo_dir, credentials=creds,
                                  extra_config=pin, env_extra=force)
            if rc == 0:
                logger.info(f"Git backup ({agent.get('name')}): {msg}")
                return True, ''
        return False, _failed('push', _redact(err))

def _git_push_agent_if_enabled(agent, action='backup'):
    try:
        if not agent or not agent.get('git_host_backup'):
            return
        s = settings_mod.load_settings()
        if not (s.get('git_backup_enabled') and s.get('git_backup_auto_push') and s.get('git_backup_repo', '').strip()):
            return
        ok, err = _git_push_agent_configs(agent, action)
        if ok and err != 'No changes':
            notifications.add_notification('success', i18n.lazy_gettext('Git backup pushed (%(agent)s: %(action)s)',
                                                                       agent=agent.get('name'), action=action),
                                           category='backup')
        elif not ok:
            logger.warning(f"Agent git backup failed: {err}")
            notifications.add_notification('error', i18n.lazy_gettext('Git backup failed (%(agent)s): %(error)s',
                                                                     agent=agent.get('name'), error=err),
                                           category='backup')
    except Exception:
        logger.exception("Agent git push error")


def _git_plain_files(listed) -> list:
    rows = [line.split('\t', 1) for line in listed.splitlines() if '\t' in line]
    return [name.strip() for info, name in rows if info.startswith('100')]


def _git_holds(repo_dir, sha, candidates) -> bool:
    return any(_git_run(['ls-tree', sha, '--', c], cwd=repo_dir)[0].strip() for c in candidates)


def _git_show_first(repo_dir, sha, candidates):
    for c in candidates:
        listed, _, rc = _git_run(['ls-tree', sha, '--', c], cwd=repo_dir)
        if rc != 0 or not _git_plain_files(listed):
            continue
        content, _, rc = _git_run(['show', f'{sha}:{c}'], cwd=repo_dir)
        if rc == 0 and content:
            return content
    return None
