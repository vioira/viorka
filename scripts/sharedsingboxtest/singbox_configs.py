"""Synthetic credentials and sing-box 1.14.4 configs for the Linux probe."""

import base64
import secrets
import uuid
from dataclasses import dataclass

HOST = "127.0.0.1"
VISION = "xtls-rprx-vision"


def key(size):
    return base64.b64encode(secrets.token_bytes(size)).decode("ascii")


@dataclass(frozen=True)
class Case:
    label: str
    protocol: str
    udp: bool = False
    method: str = ""
    key_size: int = 0
    server_key: str = ""

    def identity(self, name):
        if self.protocol == "vless":
            return {"name": name, "uuid": str(uuid.uuid4()), "flow": VISION}
        password = key(self.key_size) if self.key_size else secrets.token_urlsafe(24)
        if self.protocol in {"socks", "http"}:
            return {"username": name, "password": password}
        identity = {"name": name, "password": password}
        if self.protocol == "tuic":
            identity["uuid"] = str(uuid.uuid4())
        return identity

    def inbound(self, port, identities, material):
        inbound = {
            "type": self.protocol,
            "tag": "shared",
            "listen": HOST,
            "listen_port": port,
            "users": list(identities),
        }
        if self.protocol == "vless":
            inbound["tls"] = material["server_reality"]
        elif self.udp:
            inbound["tls"] = material["server_tls"]
        elif self.protocol == "shadowsocks":
            inbound.update(method=self.method, network="tcp")
            if self.server_key:
                inbound["password"] = self.server_key
        return inbound

    def outbound(self, port, identity, material):
        outbound = {
            "type": self.protocol,
            "tag": "proxy",
            "server": HOST,
            "server_port": port,
        }
        outbound.update({name: value for name, value in identity.items() if name != "name"})
        if self.protocol == "vless":
            outbound.update(tls=material["client_reality"], network="tcp")
        elif self.udp:
            outbound["tls"] = material["client_tls"]
        elif self.protocol == "socks":
            outbound.update(version="5", network="tcp")
        elif self.protocol == "shadowsocks":
            outbound.update(method=self.method, network="tcp")
            if self.server_key:
                outbound["password"] = f"{self.server_key}:{identity['password']}"
        return outbound


def cases():
    yield Case("vless-reality-vision", "vless")
    yield Case("hysteria2", "hysteria2", udp=True)
    yield Case("tuic-v5", "tuic", udp=True)
    yield Case("socks5", "socks")
    yield Case("http", "http")
    for method in ("aes-128-gcm", "aes-256-gcm", "chacha20-ietf-poly1305"):
        yield Case(method, "shadowsocks", method=method)
    for method, size in (("2022-blake3-aes-128-gcm", 16), ("2022-blake3-aes-256-gcm", 32)):
        yield Case(method, "shadowsocks", method=method, key_size=size, server_key=key(size))


def chacha2022():
    method = "2022-blake3-chacha20-poly1305"
    return Case(method, "shadowsocks", method=method, key_size=32, server_key=key(32))
