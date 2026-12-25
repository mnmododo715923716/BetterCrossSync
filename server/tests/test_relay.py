"""Black-box CrossSync v2 tests. Run only against an isolated test relay.

Set CROSSSYNC_TEST_KEY and CROSSSYNC_TEST_FINGERPRINT (64 hex digits each).
Optional CROSSSYNC_TEST_HOST and CROSSSYNC_TEST_PORT default to 127.0.0.1:45678.
"""

import base64
import hashlib
import hmac
import json
import os
import socket
import ssl
import struct
import unittest
import uuid


HANDSHAKE, TEXT, IMAGE, META, CHUNK = range(1, 6)
CANCEL, PING, PONG, DISCONNECT, DEVICES, ROUTE = range(10, 16)
LAST = 1
HEADER = struct.Struct(">4sBBq3s")


def send(sock, kind, data=b"", flags=0):
    if isinstance(data, dict):
        data = json.dumps(data).encode()
    sock.sendall(HEADER.pack(b"CRSY", kind, flags, len(data), bytes(3)) + data)


def read_exact(sock, size):
    buf = bytearray()
    while len(buf) < size:
        part = sock.recv(size - len(buf))
        if not part:
            raise EOFError("Relay closed during a frame")
        buf.extend(part)
    return bytes(buf)


def file_meta(data):
    name = "样本.bin".encode()
    fields = struct.pack(">I", len(name)) + name + struct.pack(">q", len(data))
    return fields + hashlib.sha256(data).hexdigest().encode()


class RelayTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.address = (os.getenv("CROSSSYNC_TEST_HOST", "127.0.0.1"),
                       int(os.getenv("CROSSSYNC_TEST_PORT", "45678")))
        cls.key = bytes.fromhex(os.environ["CROSSSYNC_TEST_KEY"])
        cls.pin = os.environ["CROSSSYNC_TEST_FINGERPRINT"].lower()
        if len(cls.key) != 32 or len(cls.pin) != 64:
            raise ValueError("Expected a 256-bit key and a SHA-256 certificate fingerprint")
        cls.tls = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
        cls.tls.minimum_version = ssl.TLSVersion.TLSv1_2
        # The relay may be self-signed. Require the out-of-band pin before any app data.
        cls.tls.check_hostname = False
        cls.tls.verify_mode = ssl.CERT_NONE

    def connect(self):
        raw = socket.create_connection(self.address, timeout=5)
        self.addCleanup(raw.close)
        sock = self.tls.wrap_socket(raw, server_hostname=self.address[0])
        self.addCleanup(sock.close)
        digest = hashlib.sha256(sock.getpeercert(binary_form=True)).hexdigest()
        self.assertTrue(hmac.compare_digest(digest, self.pin), "Wrong certificate")
        return sock

    def expect(self, sock, expected, flags=0):
        while True:
            header = read_exact(sock, HEADER.size)
            magic, kind, bits, size, reserved = HEADER.unpack(header)
            self.assertEqual((magic, reserved), (b"CRSY", bytes(3)))
            self.assertTrue(0 <= size <= 20 * 1024 * 1024 + 256)
            data = read_exact(sock, size)
            if kind == PING:
                self.assertEqual((bits, size), (0, 0))
                send(sock, PONG)
            elif kind != DEVICES or expected in (HANDSHAKE, DEVICES):
                self.assertEqual((kind, bits), (expected, flags))
                return data

    def token(self, device_id):
        message = f"CrossSync-v2:{self.pin}:{device_id}".encode()
        return hmac.new(self.key, message, hashlib.sha256).hexdigest()

    def join(self, name):
        sock = self.connect()
        uid = str(uuid.uuid4())
        send(sock, HANDSHAKE, {"name": name, "deviceId": uid, "version": 2,
                               "token": self.token(uid)})
        reply = json.loads(self.expect(sock, HANDSHAKE))
        self.assertIs(reply["accepted"], True)
        self.assertEqual(reply["version"], 2)
        self.assertIs(reply["relay"], True)
        self.assertTrue(reply["name"])
        self.assertFalse("token" in reply, "Server returned a credential")
        return sock, uid

    def assert_closed(self, sock):
        try:
            self.assertEqual(sock.recv(1), b"")
        except (ConnectionResetError, ConnectionAbortedError, ssl.SSLEOFError):
            pass

    def test_no_plaintext(self):
        with socket.create_connection(self.address, timeout=5) as raw:
            send(raw, PING)
            self.assert_closed(raw)

    def test_auth_requires_key_and_device_binding(self):
        uid = str(uuid.uuid4())
        for auth in ({"token": "0" * 64}, {"token": self.token(str(uuid.uuid4()))},
                     {"pairingCode": "123456"}):
            with self.connect() as sock:
                send(sock, HANDSHAKE, {"name": "Rejected", "deviceId": uid, "version": 2, **auth})
                reply = json.loads(self.expect(sock, HANDSHAKE))
                self.assertIs(reply["accepted"], False)
                self.assertEqual(reply["reason"], "invalid_token")
                self.assert_closed(sock)

    def test_device_list_and_heartbeat(self):
        a, aid = self.join("电脑")
        self.assertEqual(json.loads(self.expect(a, DEVICES)), [])
        b, bid = self.join("Phone")
        self.assertEqual(json.loads(self.expect(a, DEVICES)), [{"id": bid, "name": "Phone"}])
        self.assertEqual(json.loads(self.expect(b, DEVICES)), [{"id": aid, "name": "电脑"}])
        send(b, DISCONNECT)
        self.assertEqual(json.loads(self.expect(a, DEVICES)), [])
        send(a, PING)
        self.assertEqual(self.expect(a, PONG), b"")

    def test_clipboard_broadcast_without_echo(self):
        a, _ = self.join("Desktop")
        b, _ = self.join("Phone")
        c, _ = self.join("Tablet")
        self.expect(c, DEVICES)
        text = "CrossSync 跨设备\n🙂".encode()
        image = b"\x09image/png" + base64.b64decode(
            "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUB"
            "AScY42YAAAAASUVORK5CYII=")
        send(a, TEXT, text)
        for peer in (b, c):
            self.assertEqual(self.expect(peer, TEXT), text)
        send(b, IMAGE, image)
        for peer in (a, c):
            self.assertEqual(self.expect(peer, IMAGE), image)
        send(b, PING)
        self.assertEqual(self.expect(b, PONG), b"")

    def test_route_is_private_and_applies_to_one_file(self):
        a, _ = self.join("Desktop")
        b, bid = self.join("Phone")
        c, cid = self.join("Tablet")
        self.expect(c, DEVICES)
        first = bytes(range(256)) * 256
        meta = file_meta(first + b"tail")
        send(a, ROUTE, {"pc": False, "to": [bid]})
        send(a, META, meta)
        send(a, CHUNK, first)
        send(a, CHUNK, b"tail", LAST)
        self.assertEqual(self.expect(b, META), meta)
        self.assertEqual(self.expect(b, CHUNK), first)
        self.assertEqual(self.expect(b, CHUNK, LAST), b"tail")
        # A leak to c would make its next frame the private file, not this empty one.
        send(a, ROUTE, {"pc": False, "to": [bid, cid]})
        empty = file_meta(b"")
        send(a, META, empty)
        send(a, CHUNK, b"", LAST)
        for peer in (b, c):
            self.assertEqual(self.expect(peer, META), empty)
            self.assertEqual(self.expect(peer, CHUNK, LAST), b"")
        send(a, PING)
        self.expect(a, PONG)
        send(a, META, empty)  # The old route must not be reused or treated as a broadcast.
        self.assert_closed(a)

    def test_missing_recipient_cannot_cause_partial_delivery(self):
        a, _ = self.join("Sender")
        b, bid = self.join("Online")
        self.expect(b, DEVICES)
        send(a, ROUTE, {"pc": False, "to": [bid, str(uuid.uuid4())]})
        meta = file_meta(b"private")
        send(a, META, meta)
        self.assertEqual(self.expect(a, CANCEL), b"\1" + meta[-64:])
        send(a, CANCEL, b"\0" + meta[-64:])
        send(a, TEXT, b"next")
        self.assertEqual(self.expect(b, TEXT), b"next")

    def test_both_sides_can_cancel(self):
        a, _ = self.join("Desktop")
        b, bid = self.join("Phone")
        self.expect(b, DEVICES)
        for kind, source, target in ((0, a, b), (1, b, a)):
            meta = file_meta(b"unfinished")
            send(a, ROUTE, {"pc": False, "to": [bid]})
            send(a, META, meta)
            send(a, CHUNK, b"un")
            self.assertEqual(self.expect(b, META), meta)
            self.assertEqual(self.expect(b, CHUNK), b"un")
            cancel = bytes([kind]) + meta[-64:]
            send(source, CANCEL, cancel)
            self.assertEqual(self.expect(target, CANCEL), cancel)

    def test_invalid_header_rejected_before_body(self):
        for magic, size in ((b"NOPE", 0), (b"CRSY", -1), (b"CRSY", 16 * 1024 * 1024 + 1)):
            with self.subTest(magic=magic, size=size):
                sock, _ = self.join("Header test")
                self.expect(sock, DEVICES)
                sock.sendall(HEADER.pack(magic, TEXT, 0, size, bytes(3)))
                self.assert_closed(sock)

    def test_sender_disconnect_cancels_incomplete_file(self):
        a, _ = self.join("Sender")
        b, bid = self.join("Receiver")
        self.expect(b, DEVICES)
        meta = file_meta(b"stream")
        send(a, ROUTE, {"pc": False, "to": [bid]})
        send(a, META, meta)
        self.assertEqual(self.expect(b, META), meta)
        a.close()
        self.assertEqual(self.expect(b, CANCEL), b"\0" + meta[-64:])

    def test_busy_receiver_does_not_mix_files(self):
        a, _ = self.join("First")
        b, bid = self.join("Receiver")
        c, _ = self.join("Second")
        self.expect(c, DEVICES)
        first, other = file_meta(b"first"), file_meta(b"other")
        send(a, ROUTE, {"pc": False, "to": [bid]})
        send(a, META, first)
        self.assertEqual(self.expect(b, META), first)
        send(c, ROUTE, {"pc": False, "to": [bid]})
        send(c, META, other)
        self.assertEqual(self.expect(c, CANCEL), b"\1" + other[-64:])
        send(c, CHUNK, b"other", LAST)
        send(a, CHUNK, b"first", LAST)
        self.assertEqual(self.expect(b, CHUNK, LAST), b"first")

    def test_partial_cancel_leaves_other_recipients_connected(self):
        a, _ = self.join("Sender")
        b, bid = self.join("Receiver 1")
        c, cid = self.join("Receiver 2")
        self.expect(c, DEVICES)
        meta = file_meta(b"data")
        send(a, ROUTE, {"pc": False, "to": [bid, cid]})
        send(a, META, meta)
        for peer in (b, c):
            self.assertEqual(self.expect(peer, META), meta)
        send(b, CANCEL, b"\1" + meta[-64:])
        send(b, PING)
        self.expect(b, PONG)
        send(a, CHUNK, b"data", LAST)
        self.assertEqual(self.expect(c, CHUNK, LAST), b"data")
        send(a, TEXT, b"next")
        self.assertEqual(self.expect(b, TEXT), b"next")


if __name__ == "__main__":
    unittest.main()
