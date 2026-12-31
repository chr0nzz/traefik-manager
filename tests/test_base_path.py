import os
import re



ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


def test_no_template_still_hardcodes_a_static_path():
    offenders = []
    tpl = os.path.join(ROOT, 'internal/pages/templates')
    for dirpath, _dirs, files in os.walk(tpl):
        for name in files:
            if not name.endswith(('.html', '.json')):
                continue
            path = os.path.join(dirpath, name)
            for i, line in enumerate(_read(os.path.relpath(path, ROOT)).splitlines(), 1):
                if '"/static/' in line:
                    offenders.append(f'{os.path.relpath(path, ROOT)}:{i}')
    assert not offenders, 'these bypass base_path: %s' % offenders


def test_the_fetch_wrapper_prefixes_relative_urls():
    js = _read('static', 'js', 'core.js')
    assert 'function tmUrl(' in js
    assert 'input = tmUrl(input)' in js, 'the single fetch wrapper must apply the prefix'


def test_tm_url_is_a_no_op_without_a_base_path():
    js = _read('static', 'js', 'core.js')
    m = re.search(r'function tmUrl\(path\) \{(.*?)\n\}', js, re.S)
    assert m, 'tmUrl not found'
    assert 'if (!TM_BASE) return path;' in m.group(1), \
        'an empty base path must return the url untouched'


def test_the_login_redirect_goes_through_tm_url():
    js = _read('static', 'js', 'core.js')
    assert "tmUrl('/login')" in js
    assert "window.location.href = '/login?next='" not in js


def test_the_service_worker_registers_under_the_prefix():
    js = _read('static', 'js', 'init.js')
    assert "tmUrl('/static/sw.js')" in js
    assert "scope: / Firefox\\//.test(navigator.userAgent) ? tmUrl('/') : tmUrl('/static/')" in js


def test_both_page_templates_publish_the_base_path():
    for tpl in ('index.html', 'login.html'):
        assert 'name="tm-base-path"' in _read('internal/pages/templates', tpl), tpl


def test_no_script_hardcodes_a_static_path_outside_fetch():
    offenders = []
    js_dir = os.path.join(ROOT, 'static', 'js')
    for name in sorted(os.listdir(js_dir)):
        if not name.endswith('.js'):
            continue
        rel = os.path.join('static', 'js', name)
        for i, line in enumerate(_read(rel).splitlines(), 1):
            for hit in re.finditer(r"""['"]/static/""", line):
                before = line[:hit.start()]
                if before.rstrip().endswith('fetch('):
                    continue
                if 'tmUrl(' in line[max(0, hit.start() - 12):hit.start()]:
                    continue
                offenders.append('%s:%d' % (rel, i))
    assert not offenders, (
        'these bypass BASE_PATH - wrap them in tmUrl(), since only fetch() is '
        'rewritten automatically: %s' % offenders)


def test_the_monaco_loader_follows_the_base_path():
    src = _read(os.path.join('static', 'js', 'static-config.js'))
    first = src.splitlines()[0]
    assert 'require.config' in first, 'the Monaco loader config moved'
    assert 'tmUrl(' in first, \
        'the AMD loader injects script tags, so the fetch wrapper never sees it'
