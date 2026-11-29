"""Verify the Android application and TCP forwarding on an isolated emulator."""
import contextlib
import http.server
import re
import secrets
import socket
import struct
import subprocess
import threading
import time
import xml.etree.ElementTree as ET

PACKAGE = "com.usaibrowser.bridge"
DEVICE = "emulator-5554"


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
    def do_GET(self):
        body = b"android-emulator-through-adb"
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *_):
        pass


def check_http(port, key, origin):
    with socket.create_connection(("127.0.0.1", port), timeout=4) as connection:
        connection.sendall(key + b"\x05\x01\x00")
        assert read_exact(connection, 3) == b"\x01\x05\x00"
        connection.sendall(b"\x05\x01\x00\x01" + socket.inet_aton("10.0.2.2") + struct.pack("!H", origin))
        assert read_exact(connection, 10)[:2] == b"\x05\x00"
        connection.sendall(b"GET / HTTP/1.0\r\nHost: test.invalid\r\n\r\n")
        response = bytearray()
        while chunk := connection.recv(4096):
            response.extend(chunk)
        assert b"200 OK" in response and response.endswith(b"android-emulator-through-adb")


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
        with http.server.ThreadingHTTPServer(("127.0.0.1", 0), Origin) as origin:
            worker = threading.Thread(target=origin.serve_forever, daemon=True)
            worker.start()
            try:
                check_http(port, key.encode(), origin.server_port)
            finally:
                origin.shutdown()
                worker.join()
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
        print("PASS: installed APK, start/stop, wrong key rejected and HTTP via Android SOCKS5")
    finally:
        with contextlib.suppress(subprocess.SubprocessError):
            adb("forward", "--remove", f"tcp:{port}")


if __name__ == "__main__":
    main()
