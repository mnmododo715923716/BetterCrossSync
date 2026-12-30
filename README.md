<p align="center"><img src="docs/icon.png" width="96" alt="CrossSync icon"></p>
<h1 align="center">BetterCrossSync</h1>

<p align="center"><strong>English</strong> · <a href="README.zh-CN.md">简体中文</a></p>

Copy a screenshot on Windows and paste it on Android. Share a file from your phone with a specific PC, or send it to another phone while your PC is off.

BetterCrossSync is a fork of [Sanket-Baviskar/CrossSync](https://github.com/Sanket-Baviskar/CrossSync). It keeps the original Windows and Android LAN pairing flow and adds a **self-hosted Docker relay** for Linux, Windows and Android.

[Download the clients and Docker server](https://github.com/mnmododo715923716/BetterCrossSync/releases/latest) · [Linux desktop and command line](linux/README.md)

| | Direct LAN | Self-hosted relay |
|---|---|---|
| Always-on host | Windows app | Linux Docker host on AMD64 or ARM64 |
| Connect | Scan for a PC or enter its IP | Enter the relay hostname and TCP port |
| First login | Verify the PC fingerprint and enter its six-digit code | Verify the relay fingerprint and enter the key from `.env` |
| Phone to phone | Through the Windows PC | Through the relay, even with the PC off |

Both modes sync text and images. **Clipboard updates go to every other connected device.** Files go to the recipients you select. Each receiver checks the file's SHA-256 digest.

## Start a relay

Use Docker with Linux containers, Docker Compose with support for `--wait` and environment-backed secrets, and Python 3.9+. For relay login, use the clients from this fork's [releases](https://github.com/mnmododo715923716/BetterCrossSync/releases/latest) or [build them locally](#build-the-clients). The original CrossSync clients only support LAN pairing.

```sh
git clone https://github.com/mnmododo715923716/BetterCrossSync.git
cd BetterCrossSync/server
python3 deploy.py
```

On Windows, use `python deploy.py`. The script creates `server/.env` if missing, builds the image from source, starts the relay, and prints its **certificate fingerprint**. The **login key** stays in `.env`. Keep these two 64-character values separate.

| Setting in `server/.env` | What to use |
|---|---|
| `CROSSSYNC_LOGIN_KEY` | The generated secret, or 32 random bytes encoded as 64 hex digits. Enter only the value after `=` on clients. |
| `CROSSSYNC_BIND` | Defaults to `0.0.0.0`. To limit access, bind to a LAN or VPN address and restrict inbound traffic. |
| `CROSSSYNC_PORT` | Defaults to TCP `45678`. If the Windows LAN app already uses this port on the same host, choose `45679` and update both clients. |

To set the address or port before first launch, run `python3 init_env.py`, edit `.env`, then run `python3 deploy.py`. Use a reachable hostname or IP without a URL scheme. The relay speaks TLS over TCP and has no web login page.

## Connect your devices

Get the full SHA-256 fingerprint from a trusted server terminal. Run this in `server/` to display it again.

```sh
docker compose exec -T relay /relay fingerprint
```

**Linux** — Extract the `amd64` (x86-64) or `arm64` (AArch64) archive. In the extracted folder run `./bettercrosssync-gui.py` with Python 3 and Tk. Enter the address, fingerprint and key, then select **Sign in** and **Start sync**. Clipboard sync needs `wl-clipboard` on Wayland or `xclip` on X11. The [standalone CLI](linux/README.md) works without a desktop in files-only mode. Linux uses the relay only.

**Windows** — Open **Relay**, enter the host, port, full fingerprint and login key, then select **Sign in to relay**. Windows stops listening for LAN connections when you switch modes.

**Android** — The key field appears on the dashboard after the phone reaches the server.

1. In **Settings**, enter **Hostname or IP** and **Port**. Tap the checkmark beside each changed field.
2. Return to **Dashboard** and tap **Start Sync** if needed. Open **Sign in or pair → Relay key**.
3. Compare the full fingerprint with your server terminal. If it matches, check **The fingerprint matches**, enter `CROSSSYNC_LOGIN_KEY` and tap **Sign in**.

Test with a short, non-sensitive message. Send files through Windows Explorer's **CrossSync** menu or Android's share sheet. The relay keeps no offline queue. Check the receiving device for important files.

### Use LAN pairing instead

Run the Windows app on the same network as your phone. If already signed in to a relay, select **Forget token and use LAN**. On Android, scan for the PC, select **PC code**, compare the displayed fingerprint with the PC, and enter the six-digit pairing code. Docker is optional in this mode.

### Android background sync

On Android 10 and later, automatic background copy detection uses the app's optional accessibility service. It watches copy actions and clipboard notifications and briefly brings a transparent activity into focus to read the clipboard. Enable it only if you want that behavior. Some apps and battery restrictions can prevent detection. You can still use manual sharing.

## Security model

- **Trust the relay operator.** TLS 1.2 or 1.3 protects each connection. The relay decrypts content in memory to forward it, so this is not end-to-end encryption. The server stores its TLS identity in the `identity` volume and does not save files or clipboard history. Clients may keep local history.
- **One relay is one trust group.** Up to 12 devices can connect. Anyone with the shared key can join. Pause automatic sync before copying sensitive data. The clients skip standalone 64-digit hex strings and login-key settings, but cannot recognize every secret.
- **Credentials stay scoped to a device.** The client uses HMAC-SHA256 with the key, certificate fingerprint and device UUID to derive a reusable login token. Windows protects it with DPAPI and Android uses Keystore-backed encryption. Linux stores the token unencrypted in an owner-only file (mode `0600`). Keep the profile, `.env`, signing keys and the identity volume private.

If a device is lost, rotate the key in `server/` and sign in again on every device. Keep the identity volume to preserve the fingerprint.

```sh
python3 init_env.py --rotate
docker compose up -d --force-recreate --wait
```

## Build the clients

Run each example from the repository root.

**Linux** · Go 1.26 or later. Keep the executable next to `bettercrosssync-gui.py` to use the desktop interface.

```sh
cd linux
go test ./...
CGO_ENABLED=0 go build -trimpath -o bettercrosssync .
```

**Windows x64** · .NET 9 SDK on Windows. The self-contained executable is `publish/windows/CrossSync.exe`.

```powershell
dotnet publish windows/src/ClipWindows/ClipWindows.csproj -c Release -r win-x64 --self-contained true -p:PublishSingleFile=true -p:IncludeNativeLibrariesForSelfExtract=true -o publish/windows
```

**Android 8.0+** · JDK 17 and Android SDK 35. On Windows, use `gradlew.bat` in place of `./gradlew`.

```sh
cd android
./gradlew :app:assembleDebug :app:testDebugUnitTest
```

Install `android/app/build/outputs/apk/debug/app-debug.apk` for testing. For a separate **CrossSync Relay** installation, run `./gradlew :app:assembleRelay` in `android/` and sign `app/build/outputs/apk/relay/app-relay-unsigned.apk` with your own Android signing key. Keep the same key for updates to `com.crosssync.app.relay`.

## Troubleshooting

| Symptom | Check |
|---|---|
| No relay login dialog | Verify the client came from this fork, the server is reachable, and sync is running. A cached token can sign you in automatically. |
| Container won't start | In `server/`, run `docker compose ps -a` and `docker compose logs --tail 100 relay`. If no container exists, run `docker compose up --build` in the foreground to see configuration or port errors. |
| Fingerprint changed | Stop and verify the server and identity volume. Deleting the volume with `docker compose down -v` creates a new identity on next launch. |
| File did not arrive | Make sure all selected recipients are online and free to receive a file. Retry interrupted transfers. |

See the [wire protocol](docs/PROTOCOL.md#self-hosted-relay), [relay tests](server/tests/docker_smoke.py) and [security policy](SECURITY.md).

## Credits and license

Forked from [CrossSync](https://github.com/Sanket-Baviskar/CrossSync) by Sanket Baviskar. Original work © 2026 Sanket Baviskar. BetterCrossSync is distributed under [GPL-3.0-or-later](LICENSE).
