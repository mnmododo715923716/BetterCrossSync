# BetterCrossSync for Linux

[简体中文](#快速开始) · [English](#quick-start) · [Downloads](https://github.com/mnmododo715923716/BetterCrossSync/releases/latest)

## 快速开始

程序连接 BetterCrossSync 自建中继，支持和 Windows、Android 或另一台 Linux 设备同步。无需在客户端安装 Docker。Linux 端暂不支持局域网六位码配对。

运行 `uname -m` 查看架构。`x86_64` 选 `amd64`，`aarch64` 选 `arm64`。以下以 Debian 或 Ubuntu 的 x86-64 桌面为例。ARM64 用户将两处 `amd64` 换成 `arm64`。

```sh
sudo apt install python3-tk wl-clipboard xclip
tar -xzf BetterCrossSync-Linux-amd64.tar.gz
cd BetterCrossSync-Linux-amd64
./bettercrosssync-gui.py
```

1. 在服务器上进入含 `compose.yaml` 的目录，运行 `docker compose exec -T relay /relay fingerprint`。通过可信渠道获取完整 SHA-256 指纹。
2. 在客户端填写 `域名或IP:端口`（默认端口 `45678`）、本机名称和证书指纹。在密钥栏填入服务端 `.env` 中 `CROSSSYNC_LOGIN_KEY=` 右侧的值。确认指纹与密钥没有填反，点 **登录**。
3. 选择 **自动检测** 或 **仅传文件**，点 **启动同步**。开启剪贴板后，新复制的文字和图片会发给中继上所有其他在线设备。复制密码等敏感信息前请停止同步。
4. 选择在线设备，点 **选择文件并发送**。Linux 收件目录默认为 `~/Downloads/BetterCrossSync`。接收端校验 SHA-256，同名文件会自动改名。传输中断后需要重发。

关闭窗口会停止该窗口启动的同步。再次打开时登录信息会保留，点击 **启动同步** 即可。程序在网络中断后会自动重连。若服务器更换了证书或密钥，请核对新指纹后重新登录。

### 命令行

无桌面环境只需运行 `bettercrosssync`，无需安装 Python。下面的地址和指纹请换成实际值。密钥在提示时输入，不写在命令行里。

```sh
./bettercrosssync login --server relay.example.com:45678 --fingerprint YOUR_SHA256 --name Linux
./bettercrosssync run --clipboard off
```

保持同步进程运行，在另一个终端进入相同目录。用第一条命令列出的设备 UUID 替换 `DEVICE_UUID`。

```sh
./bettercrosssync devices
./bettercrosssync send --to DEVICE_UUID ./example.pdf
./bettercrosssync status
```

桌面环境可用 `./bettercrosssync run` 自动选择 Wayland 的 `wl-clipboard` 或 X11 的 `xclip`，也可指定 `--clipboard wayland` 或 `--clipboard x11`。用 `--download-dir /path/to/inbox` 更改收件目录。选择支持硬链接、路径中没有符号链接的本地目录。按 Ctrl+C 停止，运行 `./bettercrosssync logout` 清除登录。

**保护登录信息。** 默认配置文件 `~/.config/bettercrosssync/profile.json` 受 `XDG_CONFIG_HOME` 影响。它保存的是可重复登录的设备令牌，不保存主密钥。令牌以明文保存在权限为 `0600` 的文件里，请勿分享。TLS 保护设备到中继的连接，中继可以读取转发内容，请只连接可信服务器。

## Quick start

Connect Linux, Windows and Android through a trusted BetterCrossSync relay. The Linux client uses relay login only. You do not need Docker on the client.

Check `uname -m`. Choose `amd64` for `x86_64` or `arm64` for `aarch64`. Replace both occurrences of `amd64` below for ARM64. On Debian or Ubuntu with a desktop, run

```sh
sudo apt install python3-tk wl-clipboard xclip
tar -xzf BetterCrossSync-Linux-amd64.tar.gz
cd BetterCrossSync-Linux-amd64
./bettercrosssync-gui.py
```

1. On the server, run `docker compose exec -T relay /relay fingerprint` in the folder containing `compose.yaml`. Obtain the full SHA-256 fingerprint over a trusted channel.
2. Enter the server as `host:port` (default port `45678`), device name and fingerprint. In the login key field, enter only the value after `CROSSSYNC_LOGIN_KEY=` in the server's `.env`. Click **Sign in**.
3. Pick **Automatic** or **Files only**, then **Start sync**. Clipboard changes go to every other online device on the relay. Pause sync before copying secrets.
4. Select an online recipient and click **Choose file and send**. Check the destination for delivery. Linux saves verified files in `~/Downloads/BetterCrossSync`, choosing a new name on conflicts. Retry interrupted transfers.

Closing the window stops sync started there. On your next visit click **Start sync** to use the saved login. The client retries after network outages. If the relay certificate or key changes, verify the new fingerprint and sign in again.

### Command line

The standalone executable works without Python. Replace the host and fingerprint. Enter the login key at the prompt.

```sh
./bettercrosssync login --server relay.example.com:45678 --fingerprint YOUR_SHA256 --name Linux
./bettercrosssync run --clipboard off
```

Keep it running. In another terminal in this folder, replace `DEVICE_UUID` with the ID printed by `devices`.

```sh
./bettercrosssync devices
./bettercrosssync send --to DEVICE_UUID ./example.pdf
./bettercrosssync status
```

Use `./bettercrosssync run` on a desktop for automatic clipboard selection, or specify `--clipboard wayland` (wl-clipboard) or `--clipboard x11` (xclip). Set a different inbox with `--download-dir /path/to/inbox`. Use a local filesystem supporting hard links and a path without symlinks. Stop with Ctrl+C before using `./bettercrosssync logout`.

**Protect the profile.** The client stores a reusable device token in plaintext in `~/.config/bettercrosssync/profile.json` (mode `0600`, honors `XDG_CONFIG_HOME`). The master key is discarded. Keep the file private. TLS protects each connection to the relay. The relay can read the forwarded content.
