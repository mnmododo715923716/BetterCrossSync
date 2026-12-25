"""Exercise a local crosssync-relay:2.0 image in a disposable Compose project."""
import json
import os
import secrets
import shutil
import subprocess
import sys
import tempfile
import uuid
from pathlib import Path

from test_relay import HANDSHAKE, RelayTest, send

SERVER = Path(__file__).resolve().parents[1]
IMAGE = "crosssync-relay:2.0"


def run(root, *args, check=True):
    return subprocess.run(args, cwd=root, check=check, text=True, stdout=subprocess.PIPE).stdout.strip()


def smoke(root):
    # Isolate this test from real configuration, ports, secrets and volumes.
    for name in ("compose.yaml", ".env.example", "init_env.py"):
        shutil.copyfile(SERVER / name, root / name)
    for key in ("CROSSSYNC_LOGIN_KEY", "COMPOSE_FILE", "COMPOSE_ENV_FILES"):
        os.environ.pop(key, None)
    os.environ.update(CROSSSYNC_PORT="0", CROSSSYNC_BIND="127.0.0.1", CROSSSYNC_TEST_HOST="127.0.0.1")
    run(root, sys.executable, "init_env.py")

    def key():
        lines = (root / ".env").read_text().splitlines()
        return next(x.split("=", 1)[1] for x in lines if x.startswith("CROSSSYNC_LOGIN_KEY="))

    def compose(*args):
        return run(root, "docker", "compose", "-p", project, *args)

    def start():
        compose("up", "-d", "--no-build", "--pull", "never", "--force-recreate", "--wait", "--wait-timeout", "45")
        os.environ["CROSSSYNC_TEST_PORT"] = compose("port", "relay", "45678").rsplit(":", 1)[1]
        ident = compose("ps", "-q", "relay")
        for output in (compose("config"), compose("logs"), run(root, "docker", "inspect", ident),
                       run(root, "docker", "image", "history", "--no-trunc", IMAGE)):
            if key() in output:
                raise RuntimeError("Secret leaked to metadata or logs")
        return compose("exec", "-T", "relay", "/relay", "fingerprint")

    project = "crosssync-check-" + secrets.token_hex(6)
    old = key()
    try:
        pin = start()
        os.environ.update(CROSSSYNC_TEST_KEY=old, CROSSSYNC_TEST_FINGERPRINT=pin)
        run(root, sys.executable, "-B", str(SERVER / "tests/test_relay.py"), "-v")
        run(root, sys.executable, "init_env.py", "--rotate")
        if old == key() or pin != start():
            raise RuntimeError("Login rotation or TLS identity persistence failed")
        RelayTest.setUpClass()
        client = RelayTest()
        try:
            uid = str(uuid.uuid4())
            conn = client.connect()
            send(conn, HANDSHAKE, {"version": 2, "deviceId": uid, "token": client.token(uid)})
            reply = json.loads(client.expect(conn, HANDSHAKE))
            client.assertIs(reply["accepted"], False)
            client.assertEqual(reply["reason"], "invalid_token")
            client.key = bytes.fromhex(key())
            client.join("New key")
        finally:
            client.doCleanups()
        print("PASS  Certificate persisted, old login revoked, new login accepted, metadata clean")
    finally:
        compose("down", "--volumes", "--timeout", "3")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="crosssync-check-") as tmp:
        smoke(Path(tmp))
