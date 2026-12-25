import json
import os
import shutil
import socket
import sys
import tempfile
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp(prefix="tm-gitgen-"))
(TMP / "gitconfig").write_text("")
os.chdir(TMP)
for k in list(os.environ):
    if k.lower().endswith("_proxy") or k.startswith("GIT_"):
        os.environ.pop(k)
os.environ.update(SETTINGS_PATH=str(TMP / "manager.yml"), BACKUP_DIR=str(TMP / "backups"), CONFIG_PATHS=str(TMP / "dynamic.yml"),
                  GIT_CONFIG_GLOBAL=str(TMP / "gitconfig"), GIT_CONFIG_NOSYSTEM="1", SECRET_KEY="x" * 40, TZ="UTC")
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

from core import git, reachability  # noqa: E402

DNS = {
    "git.example.test": ["203.0.113.5", "2001:db8::5"], "one.example.test": ["203.0.113.9"], "dup.example.test": ["203.0.113.5", "203.0.113.5"],
    "local.example.test": ["127.0.0.1"], "lan.example.test": ["10.1.2.3"], "v6.example.test": ["2001:db8::7"], "my_git": ["172.18.0.4"],
    "meta.example.test": ["169.254.169.254"], "mixed.example.test": ["203.0.113.5", "169.254.1.1"], "multi.example.test": ["224.0.0.1"],
    "any.example.test": ["0.0.0.0"], "metadata.internal.": ["169.254.169.254"], "ll6.example.test": ["fe80::1"],
}


def fake(host, port, *a, **k):
    try:
        socket.inet_pton(socket.AF_INET6 if ":" in host else socket.AF_INET, host)
        ips = [host]
    except (OSError, ValueError):
        ips = DNS.get(host)
    if ips is None:
        raise socket.gaierror(socket.EAI_NONAME, "Name or service not known")
    return [(socket.AF_INET6 if ":" in ip else socket.AF_INET, socket.SOCK_STREAM, 6, "", (ip, port or 0)) for ip in ips]


socket.getaddrinfo = fake

SCHEMES = ["https", "http", "ssh", "git", "HTTPS", "Git", "file", "ext", "ftp", "git+ssh"]
AUTHS = ["{h}", "{h}:8443", "{h}:22", "{h}:80", "u@{h}", "u:p@{h}:9000", "a@b@{h}", "{h}#@169.254.169.254", "{h}?@169.254.169.254",
         "{h}\\x", "{h} ", "{h}:x", "{h}:70000", "{h}:0", "{h}:", ":{h}"]
HOSTS = list(DNS) + ["10.0.0.5", "169.254.169.254", "0.0.0.0", "127.0.0.1", "[2001:db8::1]", "[::1]", "[fe80::1]", "[2001:db8::1", "a[b]", "missing.example.test",
                     "GIT.example.test", "", "2852039166", "0x7f.1", "127.1"]
urls = [f"{s}://{a.format(h=h)}/r.git" for s in SCHEMES for h in HOSTS for a in AUTHS]
urls += ["https://git.example.test", "git://one.example.test", "ssh://git@one.example.test", " https://git.example.test/r.git", "git@github.com:o/r.git",
         "https:/git.example.test/r", "ext::sh -c x", "", "https://", "nourl", "https://git.example.test/a b", "https://ho'st/r", "https://ho*st/r",
         "https://[::1/r", "https://[x]/r", "https://%31.example.test/r"]
urls += [f"{s}://{u}[{a}%{z}]/r.git" for s in ("ssh", "git", "https", "http") for u in ("", "git@") for a in ("2001:db8::1", "fe80::1", "::1") for z in ("eth0", "a;b", "3", "$(id)")]


def pin(u):
    if not reachability.ssrf_ok(u):
        return None
    return reachability.git_pin(u, ssh_base="ssh -i /k")


branches = ["", " ", "main", "-x", "--upload-pack=x", "a b", "a;rm -rf /", "../evil", "a$(whoami)", "feature/x", "refs/heads/main", "caf\u00e9", "\u65e5\u672c", "a\u0301b",
            "x\ny", "a:b", "+main", "v1.0_x", "\u00b2x", "\u2168", "a\u00a0b"]
agents = [["", "Edge Node", "a1"], ["", "  ", "0123456789abcdef"], ["", "\u00c9dge \u2014 1", "x"], ["edge", "n", "x"], [" -x", "n", "x"], ["", "--a--", "x"], ["", "a..b/c", "x"],
          ["", "!!!", "id-with-more"], ["", "\u0130stanbul", "x"], ["", "A_b.C-d", "x"], ["a b", "n", "x"], ["", "/", ""]]
P = "http://proxy.example.test:3128"
M = "https://missing.example.test/r.git"
H = "http://missing.example.test/r.git"
proxies = [[{}, M], [{"https_proxy": P}, M], [{"HTTPS_PROXY": P}, M], [{"HTTPS_PROXY": "http://upper:1", "https_proxy": P}, M], [{"all_proxy": P}, H],
           [{"ALL_PROXY": "http://upper:1", "all_proxy": P}, H], [{"http_proxy": P}, H], [{"http_proxy": P}, M], [{"https_proxy": P}, H], [{"HTTP_PROXY": P}, H],
           [{"https_proxy": P, "no_proxy": "example.test"}, M], [{"https_proxy": P, "no_proxy": ".example.test"}, M], [{"https_proxy": P, "no_proxy": "ample.test"}, M],
           [{"https_proxy": P, "NO_PROXY": "*"}, M], [{"https_proxy": P, "NO_PROXY": "a,*"}, M], [{"https_proxy": P, "NO_PROXY": "missing.example.test"}, M],
           [{"https_proxy": P, "NO_PROXY": "MISSING.example.test , x"}, M], [{"https_proxy": P, "no_proxy": "", "NO_PROXY": "*"}, M],
           [{"https_proxy": P, "no_proxy": "x", "NO_PROXY": "*"}, M], [{"https_proxy": " "}, M], [{"HTTPS_PROXY": P, "https_proxy": ""}, M],
           [{"https_proxy": "", "ALL_PROXY": P}, M], [{"https_proxy": "proxy.example.test:3128"}, M], [{"https_proxy": "SOCKS5h://p:1080"}, M],
           [{"https_proxy": "HTTP://p:1"}, M], [{"https_proxy": "socks5h://p:1080"}, M], [{"https_proxy": "socks4a://p:1080"}, M], [{"https_proxy": "socks5://p:1080"}, M],
           [{"https_proxy": "http://p:1\nx"}, M], [{"https_proxy": P}, "ssh://git@missing.example.test/r"], [{"https_proxy": P}, "git://missing.example.test/r"],
           [{"https_proxy": P}, "https://git.example.test/r"], [{"https_proxy": P}, "https://meta.example.test/r"], [{"https_proxy": P}, "https://2852039166/r"],
           [{"https_proxy": P}, "https://missing.example.test#@169.254.169.254/r"], [{"https_proxy": P, "GIT_CONFIG_COUNT": "x"}, M],
           [{"https_proxy": P, "GIT_CONFIG_COUNT": "-1"}, M], [{"https_proxy": P, "GIT_CONFIG_PARAMETERS": "'remote.origin.proxy'=''"}, M],
           [{"https_proxy": P, "GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "user.name", "GIT_CONFIG_VALUE_0": "kept"}, M],
           [{"https_proxy": P, "@config": "[http]\n\tproxy =\n"}, M], [{"https_proxy": P, "@config": "[http\n"}, M],
           [{"@config": "[http \"https://missing.example.test\"]\n\tproxy = http://cfg:1\n"}, M], [{"@config": "[http \"https://missing.example.test\"]\n\tproxy = http://cfg:1\n"}, H]]


def proxied(env, url):
    old = {k: os.environ.get(k) for k in env}
    cfg = env.get("@config", "")
    (TMP / "gitconfig").write_text(cfg)
    os.environ.update({k: v for k, v in env.items() if k != "@config"})
    try:
        got, extra = git._push_pin(url)
        return {"pin": got, "env": extra}
    finally:
        for k, v in old.items():
            if v is None:
                os.environ.pop(k, None)
            else:
                os.environ[k] = v


redact = [["fatal: TOK at https://u:pw@h/r", "TOK", "https://u:pw@h/r"], ["fatal: TOK", "", "https://h/r"], ["", "TOK", "x"], ["u@ x", "", "ssh://u@h/r"],
          ["keep u:pw", "", "u:pw@h/r"], ["a TOKTOK b", "TOK", ""]]
raw_text = [b"plain", b"a\r\nb\rc\n", b"\xff\xfe", b"\xe2\x82", b"\xe2\x82x", b"\xf0\x9f\x98", b"\xf0\x9f\x98\x80", b"\xed\xa0\x80", b"\xc0\xaf", b"\xf4\x90\x80\x80",
            b"\xe0\x80\x80", b"a\xc3\xa9b", b"\xc3", b"\xf0\x80x", b"\r\r\n\n", b"\xf8\x88\x80\x80", b"\xef\xbf\xbd", b"\x1c x \x85", "\u2003x\u3000".encode()]


def text(b):
    import subprocess
    out = subprocess.run([sys.executable, "-c", "import sys;sys.stdout.buffer.write(bytes.fromhex(sys.argv[1]))", b.hex()], capture_output=True, text=True,
                         encoding="utf-8", errors="replace").stdout
    return {"hex": b.hex(), "text": out, "strip": out.strip()}


ssrf_real = {u: pin(u) for u in dict.fromkeys(urls)}
out = {
    "dns": DNS,
    "pins": [{"url": u, "pin": p, "valid": git._valid_git_url(u), "unresolvable": reachability.git_unresolvable(u),
              "askpass": git._askpass_target(u)} for u, p in ssrf_real.items()],
    "branches": [[b, git._safe_git_branch(b)] for b in branches],
    "agents": [[a, git._agent_git_branch({"git_host_branch": a[0], "name": a[1], "id": a[2]}), os.path.basename(git._git_agent_repo_dir(a[2]))] for a in agents],
    "proxies": [{"input": e, "url": u, **proxied(e, u)} for e, u in proxies],
    "redact": [[*r, git._redact_text(*r)] for r in redact],
    "text": [text(b) for b in raw_text],
    "askpass_script": git.ASKPASS_SCRIPT,
}
shutil.rmtree(TMP, ignore_errors=True)
blob = json.dumps(out, sort_keys=True, ensure_ascii=True, indent=0) + "\n"
target = HERE / "vectors.json"
if "--check" in sys.argv:
    if not target.exists() or target.read_text() != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
target.write_text(blob)
print(len(out["pins"]), "urls,", sum(1 for p in out["pins"] if p["pin"] is not None), "allowed")
