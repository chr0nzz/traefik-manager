import os
import sys
import tempfile
from pathlib import Path

root = Path(__file__).resolve().parents[2]
tmp = Path(tempfile.mkdtemp(prefix="tm-routes-"))
(tmp / "manager.yml").write_text("setup_complete: true\nauth_enabled: true\npassword_hash: x\n")
(tmp / "dynamic.yml").write_text("http:\n  routers: {}\n")
os.environ.update(
    SETTINGS_PATH=str(tmp / "manager.yml"),
    CONFIG_PATHS=str(tmp / "dynamic.yml"),
    BACKUP_DIR=str(tmp / "backups"),
    TRAEFIK_API_URL="http://traefik.invalid",
    STATIC_CONFIG_PATH=str(tmp / "traefik.yml"),
    GIT_CONFIG_GLOBAL=str(tmp / "gitconfig"),
)
sys.path.insert(0, str(root / "contract" / "tools"))
import host_v1

host_v1.use()
import logging

logging.disable(logging.CRITICAL)
import core.monitor as monitor

monitor.start = lambda: False
import app

lines = set()
for rule in app.app.url_map.iter_rules():
    if rule.endpoint == "static":
        continue
    for method in sorted(rule.methods - {"HEAD", "OPTIONS"}):
        lines.add(f"{method} {rule.rule}")
lines.add("GET /api/traefik/curves")
lines.add("GET /api/logs/pq")
lines.add("GET /api/readiness")
lines.add("GET /api/post-quantum-only")
lines.add("POST /api/post-quantum-only")
lines.add("GET /api/way/<token>")
out = root / "contract" / "routes.txt"
out.write_text("".join(f"{line}\n" for line in sorted(lines, key=lambda s: (s.split()[1], s.split()[0]))))
print(f"{len(lines)} method routes written to {out.relative_to(root)}")
