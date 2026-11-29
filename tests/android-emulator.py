"""Verify the Android application and TCP forwarding on an isolated emulator."""
import base64
import contextlib
import hashlib
import http.server
import re
import secrets
import socket
import ssl
import struct
import subprocess
import tempfile
import threading
import time
import xml.etree.ElementTree as ET
from pathlib import Path

PACKAGE = "com.usaibrowser.bridge"
DEVICE = "emulator-5554"
WEB_SOCKET_GUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"


def adb(*args):
    return subprocess.check_output(["adb", "-s", DEVICE, *args], text=True, timeout=45).strip()


def read_exact(connection, count):
    data = bytearray()
    while len(data) < count:
        chunk = connection.recv(count - len(data))
        if not chunk:
            raise EOFError("Bridge closed the connection")
        data.extend(chunk)
    return bytes(data)


def tap(label):
    adb("shell", "uiautomator", "dump", "/sdcard/usb-bridge-ui.xml")
    tree = ET.fromstring(adb("shell", "cat", "/sdcard/usb-bridge-ui.xml"))
    for node in tree.iter("node"):
        if node.get("text", "").casefold() == label.casefold():
            x1, y1, x2, y2 = map(int, re.findall(r"\d+", node.attrib["bounds"]))
            adb("shell", "input", "tap", str((x1 + x2) // 2), str((y1 + y2) // 2))
            return
    raise RuntimeError(f"Button missing: {label}")


def probe(port, key):
    with socket.create_connection(("127.0.0.1", port), timeout=2) as connection:
        connection.sendall(key)
        return connection.recv(1)


class Origin(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    first_event_read = threading.Event()

    def do_GET(self):
        if self.path == "/stream":
            self.stream()
            return
        if self.path == "/websocket":
            self.websocket()
            return
        body = b"android-emulator-through-adb"
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def stream(self):
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Connection", "close")
        self.end_headers()
        self.wfile.write(b"data: first\n\n")
        self.wfile.flush()
        if self.first_event_read.wait(timeout=5):
            self.wfile.write(b"data: second\n\n")
        self.close_connection = True

    def websocket(self):
        key = self.headers["Sec-WebSocket-Key"]
        accept = base64.b64encode(hashlib.sha1((key + WEB_SOCKET_GUID).encode()).digest()).decode()
        self.send_response(101)
        self.send_header("Connection", "Upgrade")
        self.send_header("Upgrade", "websocket")
        self.send_header("Sec-WebSocket-Accept", accept)
        self.end_headers()
        assert self.rfile.read(2) == b"\x81\x84"
        mask = self.rfile.read(4)
        frame = self.rfile.read(4)
        assert bytes(value ^ mask[index] for index, value in enumerate(frame)) == b"echo"
        self.wfile.write(b"\x81\x04echo")
        self.wfile.flush()
        self.close_connection = True

    def log_message(self, *_):
        pass


@contextlib.contextmanager
def socks(port, key, origin):
    with socket.create_connection(("127.0.0.1", port), timeout=8) as connection:
        connection.sendall(key + b"\x05\x01\x00")
        assert read_exact(connection, 3) == b"\x01\x05\x00"
        connection.sendall(b"\x05\x01\x00\x01" + socket.inet_aton("10.0.2.2") + struct.pack("!H", origin))
        assert read_exact(connection, 10)[:2] == b"\x05\x00"
        yield connection


@contextlib.contextmanager
def origin_server(tls_context=None):
    with http.server.ThreadingHTTPServer(("127.0.0.1", 0), Origin) as origin:
        if tls_context:
            origin.socket = tls_context.wrap_socket(origin.socket, server_side=True)
        worker = threading.Thread(target=origin.serve_forever, daemon=True)
        worker.start()
        try:
            yield origin.server_port
        finally:
            origin.shutdown()
            worker.join()


def check_http(connection):
    connection.sendall(b"GET / HTTP/1.0\r\nHost: test.invalid\r\nConnection: close\r\n\r\n")
    response = bytearray()
    while chunk := connection.recv(4096):
        response.extend(chunk)
    assert b"200 OK" in response and response.endswith(b"android-emulator-through-adb")


def headers(stream, expected_status):
    received = stream.readline()
    assert expected_status in received, received
    while line := stream.readline():
        if line == b"\r\n":
            return
    raise EOFError("Incomplete HTTP response headers")


def check_stream(connection):
    connection.sendall(b"GET /stream HTTP/1.1\r\nHost: test.invalid\r\n\r\n")
    with connection.makefile("rb") as stream:
        headers(stream, b"200 OK")
        assert stream.readline() == b"data: first\n"
        assert stream.readline() == b"\n"
        Origin.first_event_read.set()
        assert stream.readline() == b"data: second\n"


def check_websocket(connection):
    websocket_key = base64.b64encode(secrets.token_bytes(16))
    connection.sendall(b"GET /websocket HTTP/1.1\r\nHost: test.invalid\r\nConnection: Upgrade\r\n"
                       b"Upgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: "
                       + websocket_key + b"\r\n\r\n")
    with connection.makefile("rb") as stream:
        headers(stream, b"101 Switching Protocols")
        mask = secrets.token_bytes(4)
        masked = bytes(value ^ mask[index] for index, value in enumerate(b"echo"))
        connection.sendall(b"\x81\x84" + mask + masked)
        assert stream.read(6) == b"\x81\x04echo"


def check_transports(port, key):
    with origin_server() as origin, socks(port, key, origin) as connection:
        check_http(connection)
    with tempfile.TemporaryDirectory() as work:
        cert = Path(work) / "test.crt"
        private_key = Path(work) / "test.key"
        subprocess.run(
            ["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
             "-subj", "/CN=test.invalid", "-addext", "subjectAltName=DNS:test.invalid",
             "-keyout", private_key, "-out", cert],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True,
        )
        client_tls = ssl.create_default_context(cafile=str(cert))
        server_tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        server_tls.load_cert_chain(cert, private_key)
        with origin_server(server_tls) as origin:
            for check in (check_http, check_stream, check_websocket):
                with socks(port, key, origin) as connection:
                    with client_tls.wrap_socket(connection, server_hostname="test.invalid") as secure:
                        check(secure)


def main():
    key = secrets.token_hex(32)
    adb("shell", "pm", "grant", PACKAGE, "android.permission.POST_NOTIFICATIONS")
    adb("shell", "am", "start", "-W", "-n", PACKAGE + "/.MainActivity", "--es", "session", key)
    port = int(adb("forward", "tcp:0", "tcp:38471"))
    try:
        tap("Запустить")
        for _ in range(20):
            try:
                if probe(port, key.encode()) == b"\x01":
                    break
            except OSError:
                pass
            time.sleep(0.5)
        else:
            raise RuntimeError("Foreground service did not authenticate")
        assert probe(port, b"0" * 64) == b""
        check_transports(port, key.encode())
        tap("Остановить")
        stopped = False
        for _ in range(20):
            try:
                stopped = probe(port, key.encode()) != b"\x01"
            except OSError:
                stopped = True
            if stopped:
                break
            time.sleep(0.5)
        assert stopped, "Service still accepts sessions after Stop"
        print("PASS: installed APK, start/stop, wrong key rejected and HTTP, HTTPS, SSE and WebSocket via Android SOCKS5")
    finally:
        with contextlib.suppress(subprocess.SubprocessError):
            adb("forward", "--remove", f"tcp:{port}")


if __name__ == "__main__":
    main()
