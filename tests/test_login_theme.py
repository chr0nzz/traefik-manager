import re

import core.settings as settings_mod


def _set_default(theme):
    s = settings_mod.load_settings()
    settings_mod.save_settings(domains=s['domains'], cert_resolver=s['cert_resolver'],
                               traefik_api_url=s['traefik_api_url'], default_theme=theme)


def _theme_line(html):
    return re.search(r"var t = ([^;]+);", html).group(1)


def test_the_login_page_prefers_the_saved_browser_theme(anon_client):
    _set_default('dark')
    line = _theme_line(anon_client.get('/login').get_data(as_text=True))
    assert line.index("localStorage.getItem('tm-theme')") < line.index("'dark'")


def test_the_login_page_falls_back_to_the_server_default(anon_client):
    _set_default('light')
    line = _theme_line(anon_client.get('/login').get_data(as_text=True))
    assert line == "localStorage.getItem('tm-theme') || 'light' || 'dark'"


def test_no_script_on_the_login_page_puts_the_server_default_first(anon_client):
    _set_default('dark')
    html = anon_client.get('/login').get_data(as_text=True)
    assert "applyTheme(localStorage.getItem(THEME_KEY) || 'dark' || 'dark');" in html
    assert not re.search(r"'(dark|light|system)' \|\| localStorage", html)
