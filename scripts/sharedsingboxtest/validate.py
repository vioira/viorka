#!/usr/bin/env python3
"""Exercise official sing-box and nftables in a disposable Linux network namespace."""

import argparse
import base64
import contextlib
import http.client
import http.server
import json
import secrets
import socket
import socketserver
import subprocess
import tempfile
import threading
import time
from pathlib import Path

from singbox_configs import HOST, cases, chacha2022

VERSION = "1.14.5"
TABLE = "viorka_shared_test"
MASK = 0x00FFFF00
FOREIGN_BITS = 0x81000005
MARKS = {"alice": 0x1100, "bob": 0x2200, "rotated": 0x3300}
SNI = "probe.invalid"
PAYLOAD_SIZE = 1024


def run(*args, input=None):
    result = subprocess.run(args, input=input, capture_output=True, text=True, timeout=10)
    if result.returncode:
        raise RuntimeError(f"{args[0]} {args[1]} failed: {result.stderr.strip()}")
    return result.stdout


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


class Meter:
    def create(self):
        foreign_mask = ~MASK & 0xffffffff
        seed = f"ct direction original ct state new meta mark & {MASK:#x} != 0 ct mark set {FOREIGN_BITS:#x}"
        preserved = (f"ct direction reply ct mark & {MASK:#x} != 0 "
                     f"ct mark & {foreign_mask:#x} == {FOREIGN_BITS:#x} counter name preserved")
        run("nft", "-f", "-", input=f"""
            table inet {TABLE} {{
                map uplink {{ type mark : counter; }}
                map downlink {{ type mark : counter; }}
                map stamp {{ type mark : verdict; }}
                counter preserved {{ }}
                chain stamp_foreign_bits {{
                    type filter hook postrouting priority -130; policy accept;
                    {seed}
                }}
                chain outbound {{
                    type filter hook postrouting priority -120; policy accept;
                    ct direction original meta mark & {MASK:#x} vmap @stamp
                    ct direction original counter name meta mark & {MASK:#x} map @uplink
                }}
                chain inbound {{
                    type filter hook input priority 10; policy accept;
                    ct direction reply counter name ct mark & {MASK:#x} map @downlink
                    {preserved}
                }}
            }}
        """)

    def add(self, slot):
        mark = MARKS[slot]
        run("nft", "-f", "-", input=f"""
            add counter inet {TABLE} up_{slot}
            add counter inet {TABLE} down_{slot}
            add chain inet {TABLE} stamp_{slot}
            add rule inet {TABLE} stamp_{slot} ct mark set (ct mark & {~MASK & 0xffffffff:#x}) | {mark:#x}
            add element inet {TABLE} stamp {{ {mark:#x} : jump stamp_{slot} }}
            add element inet {TABLE} uplink {{ {mark:#x} : up_{slot} }}
            add element inet {TABLE} downlink {{ {mark:#x} : down_{slot} }}
        """)
        counters = self.read()
        require(counters[f"up_{slot}"] == counters[f"down_{slot}"] == 0,
                f"new counters for {slot} lack a zero baseline")

    def read(self):
        entries = json.loads(run("nft", "-j", "list", "counters", "table", "inet", TABLE))["nftables"]
        return {entry["counter"]["name"]: entry["counter"]["bytes"]
                for entry in entries if "counter" in entry}

    def retire(self, *slots):
        commands = [f"delete element inet {TABLE} {name} {{ {MARKS[slot]:#x} }}"
                    for slot in slots for name in ("stamp", "uplink", "downlink")]
        run("nft", "-f", "-", input="\n".join(commands) + "\n")

    def settled(self):
        before = self.read()
        for _ in range(20):
            time.sleep(0.07)
            after = self.read()
            if before == after:
                return after
            before = after
        raise RuntimeError("packet counts did not settle")


class TCPEcho(socketserver.BaseRequestHandler):
    def handle(self):
        with contextlib.suppress(OSError):
            self.request.settimeout(2)
            with self.request.makefile("rb") as stream:
                while data := stream.read(PAYLOAD_SIZE):
                    self.request.sendall(self.client_address[0].encode() + b" " + data)


class UDPEcho(socketserver.BaseRequestHandler):
    def handle(self):
        data, listener = self.request
        listener.sendto(self.client_address[0].encode() + b" " + data, self.client_address)


class HTTPOrigin(http.server.BaseHTTPRequestHandler):
    body = b"viorka" * 200

    def do_GET(self):
        self.send_response(200)
        self.send_header("Content-Length", str(len(self.body)))
        self.end_headers()
        self.wfile.write(self.body)

    def log_message(self, _format, *_args):
        pass


def start_echo(stack, server_class, handler):
    server = stack.enter_context(server_class((HOST, 0), handler))
    thread = threading.Thread(target=server.serve_forever, kwargs={"poll_interval": 0.05})
    thread.start()
    stack.callback(thread.join)
    stack.callback(server.shutdown)
    return server.server_address[1]


def socket_type(network):
    return socket.SOCK_DGRAM if network == "udp" else socket.SOCK_STREAM


def unused_port(network="tcp"):
    with socket.socket(type=socket_type(network)) as listener:
        listener.bind((HOST, 0))
        return listener.getsockname()[1]


def listening(port, network):
    return bool(run("ss", "-H", "-l" + network[0], "sport", "=", f":{port}").strip())


def stop(process):
    if process.poll() is None:
        process.terminate()
    try:
        process.wait(timeout=3)
    except subprocess.TimeoutExpired:
        process.kill()
        process.wait(timeout=3)


def wait_listeners(process, name, listeners):
    for _ in range(120):
        require(process.poll() is None, f"{name} exited before it was ready")
        if all(listening(port, net) for port, net in listeners):
            return
        time.sleep(0.025)
    raise RuntimeError(f"{name} listeners did not start")


def start_engine(stack, binary, directory, name, config, listeners):
    path = directory / f"{name}.json"
    path.write_text(json.dumps({"log": {"disabled": True}, **config}))
    run(binary, "check", "-c", path)
    process = subprocess.Popen([binary, "run", "-c", path], stdout=subprocess.DEVNULL,
                               stderr=subprocess.DEVNULL)
    stack.callback(stop, process)
    wait_listeners(process, name, listeners)
    return process


def tls_material(stack, binary, directory):
    cert, key = directory / "cert.pem", directory / "key.pem"
    run("openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256",
        "-nodes", "-days", "1", "-subj", f"/CN={SNI}", "-addext", f"subjectAltName=DNS:{SNI}",
        "-keyout", key, "-out", cert)
    keys = dict(line.split(": ", 1) for line in run(binary, "generate", "reality-keypair").splitlines())
    port = unused_port()
    target = subprocess.Popen(["openssl", "s_server", "-accept", f"{HOST}:{port}", "-cert", cert,
                               "-key", key, "-tls1_3", "-quiet", "-www"],
                              stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    stack.callback(stop, target)
    wait_listeners(target, "REALITY TLS target", [(port, "tcp")])
    short_id = secrets.token_hex(8)
    return {
        "server_tls": {"enabled": True, "certificate_path": str(cert), "key_path": str(key)},
        "client_tls": {"enabled": True, "server_name": SNI, "certificate_path": str(cert)},
        "server_reality": {"enabled": True, "server_name": SNI, "reality": {
            "enabled": True, "private_key": keys["PrivateKey"], "short_id": [short_id],
            "handshake": {"server": HOST, "server_port": port},
        }},
        "client_reality": {"enabled": True, "server_name": SNI,
                           "utls": {"enabled": True, "fingerprint": "chrome"}, "reality": {
                               "enabled": True, "public_key": keys["PublicKey"], "short_id": short_id,
                           }},
    }


def tunnel(tag, port, target, network):
    return {"type": "direct", "tag": tag, "listen": HOST, "listen_port": port,
            "network": network, "override_address": HOST, "override_port": target}


def server_config(case, port, sibling, active, material, destinations):
    outbounds = [{"type": "direct", "tag": "default"},
                 {"type": "direct", "tag": "preferred", "inet4_bind_address": "127.0.0.2"}]
    inbounds = [tunnel("sibling", sibling, destinations["default"][0], "tcp")]
    if active or case.protocol in {"vless", "hysteria2", "tuic"}:
        inbounds.append(case.inbound(port, active.values(), material))

    rules = [{"inbound": "shared", "port": destinations["denied"][0], "action": "reject"}]
    if case.protocol in {"socks", "shadowsocks"}:
        rules.append({"inbound": "shared", "network": "udp", "action": "reject"})
    for outbound, conditions in [("preferred", {"port": destinations["preferred"][0]}), ("default", {})]:
        for slot, identity in active.items():
            tag = f"{outbound}-{slot}"
            original = outbounds[1] if outbound == "preferred" else outbounds[0]
            outbounds.append({**original, "tag": tag, "routing_mark": MARKS[slot]})
            rules.append({"inbound": "shared", "auth_user": identity.get("name") or identity["username"],
                          **conditions, "action": "route", "outbound": tag})
    rules.append({"inbound": "shared", "action": "reject"})
    return {"inbounds": inbounds, "outbounds": outbounds,
            "route": {"rules": rules, "final": "default"}}


def start_client(stack, binary, directory, slot, outbound, destinations):
    inbounds, listeners = [], {}
    with contextlib.ExitStack() as reservations:
        for tag, (target, network) in destinations.items():
            sock = reservations.enter_context(socket.socket(type=socket_type(network)))
            sock.bind((HOST, 0))
            local_port = sock.getsockname()[1]
            inbounds.append(tunnel(tag, local_port, target, network))
            listeners[tag] = (local_port, network)
    start_engine(stack, binary, directory, f"client-{slot}", {
        "inbounds": inbounds, "outbounds": [outbound],
        "route": {"final": "proxy"},
    }, listeners.values())
    return listeners


def probe(listener, expected_source):
    port, network = listener
    payload = secrets.token_bytes(PAYLOAD_SIZE)
    wanted = b"" if expected_source is None else expected_source.encode() + b" " + payload
    with socket.socket(type=socket_type(network)) as conn:
        conn.settimeout(2)
        if expected_source is None:
            require(listening(port, network), "negative probe requires a live local client listener")
        conn.connect((HOST, port))
        try:
            conn.sendall(payload)
            if network == "udp":
                reply = conn.recv(4096)
            else:
                with conn.makefile("rb") as stream:
                    reply = stream.read(len(wanted) or 1)
        except OSError:
            if expected_source is None:
                return
            raise
        require(reply == wanted, f"{network} echo did not match the expected routing result")


def measured(meter, slot, listener, source=HOST):
    before = meter.settled()
    probe(listener, source)
    after = meter.settled()
    own = {f"up_{slot}", f"down_{slot}"}
    for key in own:
        require(after[key] - before[key] > PAYLOAD_SIZE, f"{key} did not count the payload on {listener[1]}")
    if listener[1] == "udp":
        ip_and_udp_headers = 20 + 8
        require(after[f"up_{slot}"] - before[f"up_{slot}"] == PAYLOAD_SIZE + ip_and_udp_headers,
                "UDP upload differs from the IPv4 packet size")
        require(after[f"down_{slot}"] - before[f"down_{slot}"] == PAYLOAD_SIZE + len(source) + 1 + ip_and_udp_headers,
                "UDP download differs from the IPv4 packet size")
    require(after["preserved"] - before["preserved"] == after[f"down_{slot}"] - before[f"down_{slot}"],
            "connection tracking changed unreserved mark bits")
    require(all(after[key] == amount for key, amount in before.items() if key not in own | {"preserved"}),
            "a request changed another user's counters")
    return {key: after[key] - before[key] for key in sorted(own)}


def stop_live_sibling(process, sibling):
    # A regular, unmetered listener on the same instance loses its live connection too.
    with socket.create_connection((HOST, sibling), timeout=1) as conn, conn.makefile("rb") as stream:
        payload = secrets.token_bytes(PAYLOAD_SIZE)
        expected = HOST.encode() + b" " + payload
        conn.sendall(payload)
        require(stream.read(len(expected)) == expected, "sibling did not forward the control request")
        stop(process)
        try:
            reply = stream.read(1)
        except ConnectionResetError:
            return
        require(reply == b"", "sibling connection survived shutdown")


def http_get(meter, port, origin, identity):
    credentials = f"{identity['username']}:{identity['password']}".encode()
    auth = base64.b64encode(credentials).decode()
    before = meter.settled()
    with contextlib.closing(http.client.HTTPConnection(HOST, port, timeout=2)) as conn:
        conn.request("GET", f"http://{HOST}:{origin}/payload", headers={"Proxy-Authorization": f"Basic {auth}"})
        reply = conn.getresponse()
        require(reply.status == 200 and reply.read() == HTTPOrigin.body, "HTTP forward request did not reach origin")
    after = meter.settled()
    require(after["up_alice"] > before["up_alice"] and after["down_alice"] - before["down_alice"] > len(HTTPOrigin.body),
            "HTTP forward request was not metered in both directions")
    require(all(after[key] == before[key] for key in ("up_bob", "down_bob")),
            "HTTP forward request changed Bob's counters")


def exercise(binary, case, directory):
    meter = Meter()
    ingress = "udp" if case.udp else "tcp"
    with contextlib.ExitStack() as stack:
        targets = {tag: (start_echo(stack, socketserver.ThreadingTCPServer, TCPEcho), "tcp")
                   for tag in ("default", "preferred", "denied")}
        if case.udp:
            targets["udp"] = (start_echo(stack, socketserver.UDPServer, UDPEcho), "udp")
        port, sibling = unused_port(ingress), unused_port()
        while ingress == "tcp" and port == sibling:
            sibling = unused_port()
        material = tls_material(stack, binary, directory)
        pauses_empty = case.protocol in {"socks", "http", "shadowsocks"}

        def server(active):
            listeners = [(sibling, "tcp")]
            if active or not pauses_empty:
                listeners.append((port, ingress))
            config = server_config(case, port, sibling, active, material, targets)
            return start_engine(stack, binary, directory, "server", config, listeners)

        def client(slot, identity):
            return start_client(stack, binary, directory, slot, case.outbound(port, identity, material), targets)

        process = server({})
        if pauses_empty:
            require(not listening(port, ingress), "zero grants opened an unauthenticated listener")
        require(not any(item.get("table", {}).get("name") == TABLE
                        for item in json.loads(run("nft", "-j", "list", "tables"))["nftables"]),
                "the test table already exists")
        alice, bob, rotated = case.identity("alice"), case.identity("bob"), case.identity("alice")
        a_client, b_client = client("alice", alice), client("bob", bob)
        probe(a_client["default"], None)

        stop(process)
        meter.create()
        stack.callback(run, "nft", "delete", "table", "inet", TABLE)
        meter.add("alice")
        process = server({"alice": alice})
        measured(meter, "alice", a_client["default"])
        stop_live_sibling(process, sibling)
        before = meter.settled()
        meter.add("bob")
        process = server({"alice": alice, "bob": bob})
        after = meter.settled()
        require(all(after[key] == value for key, value in before.items()), "adding Bob reset an existing counter")
        probe((sibling, "tcp"), HOST)
        require(meter.settled() == after, "a sibling listener was incorrectly counted")

        deltas = {}
        for slot, listeners in [("alice", a_client), ("bob", b_client)]:
            deltas[slot] = {"tcp": measured(meter, slot, listeners["default"]),
                            "preferred": measured(meter, slot, listeners["preferred"], "127.0.0.2")}
            if case.udp:
                deltas[slot]["udp"] = measured(meter, slot, listeners["udp"])
            before = meter.settled()
            probe(listeners["denied"], None)
            require(meter.settled() == before, "a denied route changed the counters")

        if case.protocol == "http":
            origin = start_echo(stack, http.server.ThreadingHTTPServer, HTTPOrigin)
            http_get(meter, port, origin, alice)

        stop(process)
        meter.retire("alice", "bob")
        if case.udp:
            entries = run("conntrack", "-L", "-p", "udp", "--mark", f"{MARKS['bob']:#x}/{MASK:#x}")
            require("mark=" in entries, "revoked UDP mark did not survive in conntrack after engine stop")
        meter.add("rotated")
        process = server({"rotated": rotated})
        before = meter.settled()
        probe(a_client["default"], None)
        probe(b_client["default"], None)
        require(meter.settled() == before, "rotated or revoked credentials changed the counters")
        measured(meter, "rotated", client("rotated", rotated)["default"])

        stop(process)
        server({})
        if pauses_empty:
            require(not listening(port, ingress), "revoking the last grant left the shared listener open")
        probe(a_client["default"], None)
        print(f"PASS {case.label} {json.dumps(deltas, sort_keys=True)}", flush=True)


def exercise_chacha2022(binary, directory):
    case = chacha2022()
    with contextlib.ExitStack() as stack:
        echo = start_echo(stack, socketserver.ThreadingTCPServer, TCPEcho)
        port = unused_port()
        identity = case.identity("alice")
        inbound = case.inbound(port, [identity], {})
        config = {"inbounds": [inbound], "outbounds": [{"type": "direct", "tag": "default"}]}
        path = directory / "unsupported.json"
        path.write_text(json.dumps(config))
        result = subprocess.run([binary, "check", "-c", path], capture_output=True, text=True, timeout=10)
        require(result.returncode != 0 and "initialize inbound[0]: invalid argument" in result.stderr,
                "SS2022 ChaCha did not specifically reject multi-user mode")
        del inbound["users"]
        start_engine(stack, binary, directory, "service-only", config, [(port, "tcp")])
        outbound = {**case.outbound(port, identity, {}), "password": case.server_key}
        client = start_client(stack, binary, directory, "service", outbound, {"default": (echo, "tcp")})
        probe(client["default"], HOST)
        print(f"PASS {case.label} rejects multi-user mode and accepts a service key", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path, help="official sing-box 1.14.5 binary")
    supported = {case.label: case for case in cases()}
    parser.add_argument("--case", action="append", choices=supported, help="run only the selected case(s)")
    args = parser.parse_args()
    require({name for _, name in socket.if_nameindex()} == {"lo"},
            "requires an isolated Linux namespace with only loopback")
    binary = args.binary.resolve()
    version = run(binary, "version").splitlines()[0]
    require(version == f"sing-box version {VERSION}", f"expected official v{VERSION}, got {version}")
    print(f"{version} | {run('uname', '-sr').strip()} | {run('nft', '--version').strip()}", flush=True)
    for label in args.case or supported:
        with tempfile.TemporaryDirectory(prefix="viorka-shared-sing-box-") as directory:
            exercise(binary, supported[label], Path(directory))
    if not args.case:
        with tempfile.TemporaryDirectory(prefix="viorka-shared-sing-box-") as directory:
            exercise_chacha2022(binary, Path(directory))


if __name__ == "__main__":
    main()
