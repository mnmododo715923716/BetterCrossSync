"""Create an exclusive local .env. --rotate only changes the login key."""
import argparse
import os
import re
import secrets
import tempfile
from pathlib import Path


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--rotate", action="store_true", help="Revoke all current logins after container recreation")
    args = parser.parse_args()
    path = Path(__file__).resolve().with_name(".env")
    source = path if args.rotate else path.with_name(".env.example")
    if path.is_symlink() or not source.is_file():
        parser.error("Missing input or unsafe .env path")
    if not args.rotate and path.exists():
        parser.error(".env already exists. Keeping it unchanged.")
    data, count = re.subn(r"(?m)^[ \t]*(?:export[ \t]+)?CROSSSYNC_LOGIN_KEY[ \t]*=.*$",
                          "CROSSSYNC_LOGIN_KEY=" + secrets.token_hex(32),
                          source.read_text(encoding="utf-8-sig"))
    if count != 1:
        parser.error("Expected a single CROSSSYNC_LOGIN_KEY entry")
    if args.rotate:
        fd, tmp = tempfile.mkstemp(prefix=".env.", dir=path.parent)
        try:
            with os.fdopen(fd, "w", encoding="utf-8", newline="\n") as f:
                f.write(data)
            os.replace(tmp, path)
        finally:
            if os.path.exists(tmp):
                os.unlink(tmp)
        print("Login key replaced. Run docker compose up -d --force-recreate and sign in again.")
    else:
        fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, "w", encoding="utf-8", newline="\n") as f:
            f.write(data)
        print("Created private .env. Do not share the file or include it in archives.")


if __name__ == "__main__":
    main()
