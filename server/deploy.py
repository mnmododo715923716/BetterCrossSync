"""Start CrossSync using the local architecture's archive, or build from source."""
import os
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent


def run(*args, capture=False):
    proc = subprocess.run(args, cwd=ROOT, check=True, text=True,
                          stdout=subprocess.PIPE if capture else None)
    if capture:
        return proc.stdout.strip()


def deploy():
    if not (ROOT / ".env").exists():
        run(sys.executable, "init_env.py")
    # Do not accidentally override the service's credential with a shell variable.
    os.environ.pop("CROSSSYNC_LOGIN_KEY", None)
    platform = run("docker", "version", "--format", "{{.Server.Os}}/{{.Server.Arch}}", capture=True)
    if platform not in ("linux/amd64", "linux/arm64"):
        raise SystemExit("Select a Linux amd64 or arm64 Docker engine.")
    archive = ROOT / ("relay-" + platform.replace("/", "-") + ".tar")
    compose = ("docker", "compose", "--env-file", ".env", "-f", "compose.yaml")
    run(*compose, "config", "--quiet")
    if archive.exists():
        run("docker", "load", "-i", str(archive))
    else:
        run(*compose, "build", "relay")
    run(*compose, "up", "-d", "--no-build", "--pull", "never", "--wait", "--wait-timeout", "60", "--force-recreate")
    print("Relay is ready. TCP endpoint:", flush=True)
    run(*compose, "port", "relay", "45678")
    print("Verify this SHA-256 fingerprint on each client:", flush=True)
    run(*compose, "exec", "-T", "relay", "/relay", "fingerprint")


if __name__ == "__main__":
    try:
        deploy()
    except (OSError, subprocess.CalledProcessError) as error:
        raise SystemExit(f"Deployment failed ({error}). Check Docker, Compose and the private .env file.")
