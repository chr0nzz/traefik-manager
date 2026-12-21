import re

from tests.conftest import ROOT


def test_the_startup_log_reads_only_settings_that_exist():
    from core import settings as settings_mod
    known = set(settings_mod.load_settings())
    src = (ROOT / 'app.py').read_text(encoding='utf-8')
    used = set(re.findall(r"\b_s\.get\('(\w+)'", src)) | set(re.findall(r"\b_s\['(\w+)'\]", src))
    assert used, 'the startup block no longer reads settings through _s'
    assert used <= known, f'unknown settings keys: {sorted(used - known)}'


def test_the_oidc_line_names_the_provider():
    src = (ROOT / 'app.py').read_text(encoding='utf-8')
    assert "OIDC:           enabled ({_mask_url_credentials(_s.get('oidc_provider_url'" in src
