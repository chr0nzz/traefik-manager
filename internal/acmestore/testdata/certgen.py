import base64
import datetime as dt

from cryptography import x509
from cryptography.hazmat.primitives import serialization
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
from cryptography.x509.oid import NameOID

KEY = Ed25519PrivateKey.from_private_bytes(b"\x07" * 32)


def cert(cn=("app.example.test",), sans=(), end="2026-03-04T05:06:07", serial=7, ip=False, extra=()):
    names = [x509.NameAttribute(NameOID.COMMON_NAME, c) for c in cn] if isinstance(cn, (list, tuple)) else [cn]
    names += list(extra)
    until = dt.datetime.fromisoformat(end)
    b = (x509.CertificateBuilder().subject_name(x509.Name(names)).issuer_name(x509.Name(names)).public_key(KEY.public_key())
         .serial_number(serial).not_valid_before(until - dt.timedelta(days=90)).not_valid_after(until))
    alt = [x509.DNSName(s) for s in sans]
    if ip:
        import ipaddress
        alt.append(x509.IPAddress(ipaddress.ip_address("192.0.2.1")))
    if alt:
        b = b.add_extension(x509.SubjectAlternativeName(alt), critical=False)
    return b.sign(KEY, None).public_bytes(serialization.Encoding.PEM).decode()


def b64(text):
    return base64.b64encode(text.encode() if isinstance(text, str) else text).decode()


def entry(main, sans=(), pem=None, key="S0VZ", **more):
    domain = {"main": main}
    if sans is not None:
        domain["sans"] = list(sans)
    return {"domain": domain, "certificate": b64(pem if pem is not None else cert((main,), sans or ())), "key": key, "Store": "default", **more}


def account(mail="ops@example.test"):
    return {"Email": mail, "Registration": {"body": {"status": "valid"}, "uri": "https://acme.test/acct/1"}, "PrivateKey": "UFJJVkFURQ==",
            "KeyType": "4096"}


def store(**resolvers):
    return {name: {"Account": account(), "Certificates": certs} for name, certs in resolvers.items()}
