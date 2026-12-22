import json
import os
import subprocess
import sys

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

ROUTE_FILE = (
    "http:\n"
    "  routers:\n"
    "    first:\n"
    "      rule: Host(`{{ env \"FIRST_HOST\" }}`)\n"
    "      service: first\n"
    "    app:\n"
    "      rule: Host(`{{ env \"APP_HOST\" }}`)\n"
    "      service: app\n"
    "  services:\n"
    "    first:\n"
    "      loadBalancer:\n"
    "        servers:\n"
    "          - url: http://{{ env \"FIRST_IP\" }}:80\n"
)

SERVICE_FILE = (
    "http:\n"
    "  routers:\n"
    "    keep:\n"
    "      rule: Host(`{{ env \"KEEP_HOST\" }}`)\n"
    "      service: keep\n"
    "  services:\n"
    "    keep:\n"
    "      loadBalancer:\n"
    "        servers:\n"
    "          - url: http://{{ env \"KEEP_IP\" }}:80\n"
    "    app:\n"
    "      loadBalancer:\n"
    "        servers:\n"
    "          - url: http://{{ env \"APP_IP\" }}:80\n"
    "          - url: http://{{ env \"APP_IP2\" }}:80\n"
)

SINGLE_FILE = (
    "http:\n"
    "  routers:\n"
    "    first:\n"
    "      rule: Host(`{{ env \"FIRST_HOST\" }}`)\n"
    "      service: first\n"
    "    app:\n"
    "      rule: Host(`{{ env \"APP_HOST\" }}`)\n"
    "      service: app\n"
    "  services:\n"
    "    first:\n"
    "      loadBalancer:\n"
    "        servers:\n"
    "          - url: http://{{ env \"FIRST_IP\" }}:80\n"
    "    app:\n"
    "      loadBalancer:\n"
    "        servers:\n"
    "          - url: http://{{ env \"APP_IP\" }}:80\n"
    "          - url: http://{{ env \"APP_IP2\" }}:80\n"
)

TAIL_FILE = SERVICE_FILE + (
    "    tail:\n"
    "      loadBalancer:\n"
    "        servers:\n"
    "          - url: http://{{ env \"TAIL_IP\" }}:80\n"
    "          - url: http://{{ env \"TAIL_IP2\" }}:80\n"
)
TAIL_ROUTE_FILE = ROUTE_FILE.replace(
    "    app:\n",
    "    tail:\n"
    "      rule: Host(`tail.example.com`)\n"
    "      service: tail\n"
    "    app:\n")

APP_SERVERS = ['http://{{ env "APP_IP" }}:80', 'http://{{ env "APP_IP2" }}:80']
APP_RULE = 'Host(`{{ env "APP_HOST" }}`)'

PROBE = r'''
import json, os, sys
d, root, mode = sys.argv[1], sys.argv[2], sys.argv[3]
files = json.loads(sys.argv[4])
for name, text in files.items():
    with open(os.path.join(d, name), 'w') as f:
        f.write(text)
os.environ['SETTINGS_PATH'] = os.path.join(d, 'manager.yml')
os.environ['BACKUP_DIR'] = os.path.join(d, 'backups')
if mode == 'configdir':
    os.environ['CONFIG_DIR'] = d
    os.environ.pop('CONFIG_PATHS', None)
else:
    os.environ.pop('CONFIG_DIR', None)
    os.environ['CONFIG_PATHS'] = ','.join(os.path.join(d, n) for n in sorted(files))
with open(os.environ['SETTINGS_PATH'], 'w') as f:
    f.write("domains: [example.com]\nauth_enabled: false\nsetup_complete: true\n")
sys.path.insert(0, root)
import app as A
from core import config as C

c = A.app.test_client()
with c.session_transaction() as s:
    s['authenticated'] = True
    s['last_active'] = 9e9
    s['csrf_token'] = 't'
H = {'X-CSRF-Token': 't', 'X-Requested-With': 'fetch'}
body = {}
rid = 'a.yml::app'
if mode == 'agent':
    store = {n: C.yaml_safe.load(t) for n, t in files.items()}
    A._agent_by_id = lambda i: {'id': i, 'name': 'x', 'url': 'http://x'}
    A._agent_load_configs = lambda ag: json.loads(json.dumps(store))
    A._agent_write_config = lambda ag, f, cfg: store.__setitem__(f, json.loads(json.dumps(cfg)))
    body = {'agent_id': 'ag1'}
    before = json.loads(json.dumps(store))
r1 = c.post('/api/routes/' + rid + '/toggle', headers=H, json=dict(body, enable=False))
snap = dict(A.load_settings().get('disabled_routes') or {})
middle = {n: open(os.path.join(d, n)).read() for n in files}
r2 = c.post('/api/routes/' + rid + '/toggle', headers=H, json=dict(body, enable=True))
after = {n: open(os.path.join(d, n)).read() for n in files}
out = {'codes': [r1.status_code, r2.status_code], 'snap': snap, 'middle': middle, 'after': after}
if mode == 'agent':
    out['agent_before'] = before
    out['agent_after'] = store
print('@@' + json.dumps(out))
'''


def _run(tmp_path, mode, files):
    probe = tmp_path / 'probe.py'
    probe.write_text(PROBE)
    work = tmp_path / 'cfg'
    work.mkdir()
    env = dict(os.environ)
    env.pop('CONFIG_DIR', None)
    res = subprocess.run([sys.executable, str(probe), str(work), ROOT, mode, json.dumps(files)],
                         capture_output=True, text=True, env=env, timeout=120)
    line = next((ln for ln in res.stdout.splitlines() if ln.startswith('@@')), None)
    assert line, res.stdout + res.stderr
    return json.loads(line[2:])


def _snapshot(out):
    snaps = list(out['snap'].values())
    assert len(snaps) == 1, out['snap']
    return snaps[0]


def _servers(snap):
    return [s['url'] for s in snap['service']['loadBalancer']['servers']]


@pytest.mark.parametrize('mode', ['multi', 'configdir'])
def test_service_in_another_file_keeps_its_own_templates(tmp_path, mode):
    out = _run(tmp_path, mode, {'a.yml': ROUTE_FILE, 'b.yml': SERVICE_FILE})
    assert out['codes'] == [200, 200]
    snap = _snapshot(out)
    assert snap['serviceConfigFile'] == 'b.yml'
    assert snap['router']['rule'] == APP_RULE
    assert _servers(snap) == APP_SERVERS
    assert 'APP_IP' not in out['middle']['b.yml']
    assert 'KEEP_IP' in out['middle']['b.yml']
    assert 'APP_HOST' not in out['middle']['a.yml']
    assert out['after']['b.yml'] == SERVICE_FILE
    assert out['after']['a.yml'] == ROUTE_FILE


@pytest.mark.parametrize('mode', ['multi', 'configdir'])
def test_disabled_snapshot_never_holds_placeholders(tmp_path, mode):
    out = _run(tmp_path, mode, {'a.yml': ROUTE_FILE, 'b.yml': SERVICE_FILE})
    text = json.dumps(out['snap'])
    assert '__TM_TEMPLATE_' not in text
    assert 'KEEP_' not in text
    assert 'FIRST_' not in text


@pytest.mark.parametrize('mode', ['multi', 'configdir'])
def test_later_templates_in_the_other_file_do_not_leak_into_the_snapshot(tmp_path, mode):
    out = _run(tmp_path, mode, {'a.yml': TAIL_ROUTE_FILE, 'b.yml': TAIL_FILE})
    assert out['codes'] == [200, 200]
    snap = _snapshot(out)
    assert _servers(snap) == APP_SERVERS
    assert 'TAIL_' not in json.dumps(out['snap'])
    assert out['middle']['b.yml'].count('TAIL_IP') == 2
    after = out['after']['b.yml']
    assert after.count('APP_IP"') == 1 and after.count('APP_IP2') == 1
    assert after.count('TAIL_IP"') == 1 and after.count('TAIL_IP2') == 1
    assert sorted(after.splitlines()) == sorted(TAIL_FILE.splitlines())
    assert out['after']['a.yml'] == TAIL_ROUTE_FILE


def test_single_file_round_trip(tmp_path):
    out = _run(tmp_path, 'multi', {'a.yml': SINGLE_FILE})
    assert out['codes'] == [200, 200]
    snap = _snapshot(out)
    assert snap['router']['rule'] == APP_RULE
    assert _servers(snap) == APP_SERVERS
    assert 'APP_' not in out['middle']['a.yml']
    assert out['after']['a.yml'] == SINGLE_FILE


def test_agent_round_trip(tmp_path):
    out = _run(tmp_path, 'agent', {'a.yml': SINGLE_FILE, 'b.yml': SERVICE_FILE})
    assert out['codes'] == [200, 200]
    snap = _snapshot(out)
    assert snap['router']['rule'] == APP_RULE
    assert _servers(snap) == APP_SERVERS
    assert out['agent_after'] == out['agent_before']
