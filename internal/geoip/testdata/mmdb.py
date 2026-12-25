import ipaddress
import struct


def text(value):
    raw = value.encode()
    if len(raw) < 29:
        return bytes([0x40 | len(raw)]) + raw
    return bytes([0x40 | 29, len(raw) - 29]) + raw


def number(value, size, field):
    return (bytes([field << 5 | size]) if field < 8 else bytes([size, field - 7])) + value.to_bytes(size, "big")


def encode(v):
    if isinstance(v, dict):
        return bytes([0xe0 | len(v)]) + b"".join(text(k) + encode(x) for k, x in v.items())
    if isinstance(v, bool):
        return bytes([int(v), 7])
    if isinstance(v, int):
        return number(v, 4, 6)
    if isinstance(v, list):
        return bytes([len(v), 4]) + b"".join(encode(x) for x in v)
    return text(v)


def country(code, name=None, **extra):
    c = {"iso_code": code}
    if name is not None:
        c["names"] = {"en": name}
    return {"country": c, **extra}


NETWORKS = {
    "8.8.8.0/24": country("US", "United States"), "1.1.1.0/24": country("au", "Australia"), "9.9.9.9/32": country("CH", "Switzerland"),
    "192.0.2.0/25": country("DE", "Germany"), "192.0.2.128/25": country("DE", "Germany"), "198.51.100.0/24": country("FR"),
    "203.0.113.0/26": {"country": {}}, "203.0.113.64/26": {"continent": {"code": "EU"}}, "203.0.113.128/26": country("", "Empty"),
    "203.0.113.192/26": {"country": {"iso_code": "NL", "names": {"de": "Niederlande"}}},
    "2001:4860::/32": country("US", "United States"), "2001:db8::/32": country("CI", "C\u00f4te d'Ivoire"),
}


def build(networks=NETWORKS, version=6, record_size=24, major=2, kind="Test-Country", drop=(), node_count=None):
    nodes = [[None, None]]
    data, offsets = b"", {}
    for net, value in networks.items():
        n = ipaddress.ip_network(net)
        if n.version == 6 and version == 4:
            continue
        bits = format(int(n.network_address), "0%db" % n.max_prefixlen)[:n.prefixlen]
        if n.version == 4 and version == 6:
            bits = "0" * 96 + bits
        raw = encode(value)
        if raw not in offsets:
            offsets[raw] = len(data)
            data += raw
        at = 0
        for b in bits[:-1]:
            if nodes[at][int(b)] is None:
                nodes.append([None, None])
                nodes[at][int(b)] = len(nodes) - 1
            at = nodes[at][int(b)]
        nodes[at][int(bits[-1])] = ("data", offsets[raw])
    count = len(nodes)

    def record(v):
        return count if v is None else count + 16 + v[1] if isinstance(v, tuple) else v
    tree = b""
    for left, right in nodes:
        a, b = record(left), record(right)
        if record_size == 24:
            tree += struct.pack(">I", a)[1:] + struct.pack(">I", b)[1:]
        elif record_size == 28:
            tree += struct.pack(">I", a)[1:] + bytes([(a >> 24) << 4 | b >> 24]) + struct.pack(">I", b)[1:]
        else:
            tree += struct.pack(">II", a, b)
    meta = {"binary_format_major_version": number(major, 2, 5), "binary_format_minor_version": number(0, 2, 5), "build_epoch": number(1, 8, 9),
            "database_type": text(kind), "description": encode({"en": "Test"}), "ip_version": number(version, 2, 5), "languages": encode(["en"]),
            "node_count": number(node_count or count, 4, 6), "record_size": number(record_size, 2, 5)}
    for k in drop:
        del meta[k]
    return tree + bytes(16) + data + b"\xab\xcd\xefMaxMind.com" + bytes([0xe0 | len(meta)]) + b"".join(text(k) + v for k, v in meta.items())
