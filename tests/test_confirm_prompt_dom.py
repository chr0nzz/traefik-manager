import os
import re
import shutil
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


def test_the_prompt_driver_passes():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_confirm_prompt.mjs where it is')
    proc = subprocess.run([node, os.path.join(ROOT, 'scripts', 'test_confirm_prompt.mjs')], cwd=ROOT,
                          capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, proc.stdout + proc.stderr


@pytest.mark.parametrize('path, fragment', [
    (('static', 'js', 'settings-modal.js'), "tmConfirmedFetch('/api/auth/toggle'"),
    (('static', 'js', 'settings-modal.js'), "tmConfirmedFetch('/api/auth/otp/disable'"),
    (('static', 'js', 'settings-modal.js'), "tmConfirmedFetch('/api/auth/otp/setup'"),
    (('static', 'js', 'settings.js'), "tmConfirmedFetch('/api/auth/apikey/generate'"),
    (('static', 'js', 'settings-modal.js'), "tmConfirmedFetch('/api/agents', { method: 'POST'"),
    (('static', 'js', 'settings-modal.js'), "tmConfirmedFetch('/api/agents/' + id, { method: 'DELETE'"),
    (('static', 'js', 'settings-modal.js'), "tmConfirmedFetch('/api/agents/' + _agentWizId + '/rotate-key'"),
    (('static', 'js', 'settings-modal.js'), "tmConfirmedFetch('/api/agents/proxy/' + _keysAgentId + '/keys'"),
    (('static', 'js', 'settings-modal.js'), "tmConfirmedFetch('/api/agents/proxy/' + _activeAgent.id + '/keys'"),
    (('static', 'js', 'settings-modal.js'), "tmConfirmedFetch('/api/auth/oidc', {\n            method: 'POST',\n            headers: {'Content-Type': 'application/json', 'X-CSRF-Token': _csrfHeaders()['X-CSRF-Token']},\n            body: JSON.stringify({ oidc_enabled: !isOn"),
    (('static', 'js', 'settings-modal.js'), "tmConfirmedFetch('/api/auth/oidc', {\n            method: 'POST',\n            headers: {'Content-Type': 'application/json', 'X-CSRF-Token': _csrfHeaders()['X-CSRF-Token']},\n            body: JSON.stringify({ oidc_enabled: isOn"),
])
def test_every_sensitive_call_can_prompt(path, fragment):
    src = _read(*path)
    assert fragment in src
    after = src.split(fragment, 1)[1][:700]
    assert re.search(r'if \(!res\) (return;|\{)', after), 'a cancelled prompt must stop the action'


def test_no_sensitive_call_skips_the_prompt():
    js = _read('static', 'js', 'settings-modal.js') + _read('static', 'js', 'settings.js')
    for path in ("'/api/auth/otp/disable'", "'/api/auth/otp/setup'", "'/api/auth/apikey/generate'", "'/rotate-key'", "'/api/auth/toggle'",
                 "'/api/auth/oidc', {"):
        for line in js.splitlines():
            if path in line and 'fetch(' in line:
                assert 'tmConfirmedFetch(' in line, line


def test_the_prompt_markup_is_translated_and_safe():
    html = _read('internal/pages/templates', 'index.html')
    block = html.split('id="tmConfirmOverlay"', 1)[1].split('id="staticYamlPopout"', 1)[0]
    for text in ('{{t "Confirm it is you"}}', '{{t "Password"}}', '{{t "Two-factor code"}}', '{{t "Sign in again"}}',
                 '{{tp "button" "Cancel"}}', '{{tp "button" "Confirm"}}'):
        assert text in block
    assert 'type="password"' in block and 'autocomplete="current-password"' in block
    assert 'autocomplete="one-time-code"' in block
    assert '<script' not in block and 'onclick=' not in block
