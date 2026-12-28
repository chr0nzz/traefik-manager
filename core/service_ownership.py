from core import env

LEDGER_KIND = 'composite-service'
COMPOSITE_TYPES = ('weighted', 'mirroring', 'failover', 'highestRandomWeight')


def ledger_key(name: str, agent_id: str = '') -> str:
    base = f'svc::{name}'
    return f'agent_{agent_id}::{base}' if agent_id else base


def composite_type(svc_def) -> str:
    if not isinstance(svc_def, dict):
        return ''
    for t in COMPOSITE_TYPES:
        if isinstance(svc_def.get(t), dict):
            return t
    return ''


def child_names(svc_def) -> list:
    t = composite_type(svc_def)
    if not t:
        return []
    block = svc_def.get(t) or {}
    out = []
    if t in ('weighted', 'highestRandomWeight'):
        for child in (block.get('services') or []):
            if isinstance(child, dict) and child.get('name'):
                out.append(str(child['name']))
    elif t == 'mirroring':
        if block.get('service'):
            out.append(str(block['service']))
        for child in (block.get('mirrors') or []):
            if isinstance(child, dict) and child.get('name'):
                out.append(str(child['name']))
    elif t == 'failover':
        for key in ('service', 'fallback'):
            if block.get(key):
                out.append(str(block[key]))
    return out


def middleware_service_refs(mw_def) -> list:
    if not isinstance(mw_def, dict):
        return []
    blocks = [mw_def.get('errors')]
    tap = mw_def.get('tap')
    if isinstance(tap, dict):
        blocks += [tap.get('request'), tap.get('response')]
    return [b for b in blocks
            if isinstance(b, dict) and isinstance(b.get('service'), str) and b['service'].strip()]


def middlewares_using(config, name: str) -> list:
    out = []
    http = (config or {}).get('http')
    middlewares = http.get('middlewares') if isinstance(http, dict) else None
    for mw_name, mw_def in (middlewares.items() if isinstance(middlewares, dict) else ()):
        for block in middleware_service_refs(mw_def):
            bare, _, provider = block['service'].strip().partition('@')
            if bare == name and provider in ('', 'file'):
                out.append(str(mw_name))
                break
    return out


def ledger_entry(svc_def, config_file: str = '') -> dict:
    return {
        'kind':     LEDGER_KIND,
        'type':     composite_type(svc_def),
        'children': child_names(svc_def),
        'file':     config_file,
    }


def is_owned(name: str, svc_def, ledger, agent_id: str = '') -> bool:
    entry = (ledger or {}).get(ledger_key(name, agent_id))
    if not isinstance(entry, dict) or entry.get('kind') != LEDGER_KIND:
        return False
    current = composite_type(svc_def)
    if not current or current != entry.get('type'):
        return False
    recorded = entry.get('children')
    if not isinstance(recorded, list):
        return False
    return [str(c) for c in recorded] == child_names(svc_def)


def owned_children(ledger, parents, agent_id: str = '') -> list:
    prefix = ledger_key('', agent_id)
    return [key[len(prefix):] for key, entry in (ledger or {}).items()
            if isinstance(key, str) and key.startswith(prefix) and isinstance(entry, dict)
            and entry.get('kind') == LEDGER_KIND and entry.get('child') is True and entry.get('parent') in parents]


def _live_service_names(configs) -> set:
    names = set()
    for cfg in configs:
        for section in ('http', 'tcp', 'udp'):
            for key in ((cfg.get(section) or {}).get('services') or {}):
                if isinstance(key, str):
                    names.add(key)
    return names


def prune(ledger, configs, agent_id: str = '') -> tuple:
    if not isinstance(ledger, dict):
        return {}, False
    live = _live_service_names(configs)
    prefix = f'agent_{agent_id}::svc::' if agent_id else 'svc::'
    kept = {}
    dropped = False
    for key, value in ledger.items():
        if not (isinstance(key, str) and key.startswith(prefix)):
            kept[key] = value
            continue
        if not (isinstance(value, dict) and value.get('kind') == LEDGER_KIND):
            kept[key] = value
            continue
        if key[len(prefix):] in live:
            kept[key] = value
        else:
            dropped = True
            env.logger.info(f"Dropping stale service ledger entry {key!r}")
    return kept, dropped
