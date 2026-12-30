<p align="center"><img src="docs/icon.png" width="96" alt="CrossSync 图标"></p>
<h1 align="center">BetterCrossSync</h1>

<p align="center"><a href="README.md">English</a> · <strong>简体中文</strong></p>

在 Windows 上截图，直接粘贴到 Android 手机上。用手机分享文件时，可以只发给指定电脑。即使电脑关机，两台手机也能通过自建中继互传文件。

BetterCrossSync 是 [Sanket-Baviskar/CrossSync](https://github.com/Sanket-Baviskar/CrossSync) 的一个分支，保留了 Windows 与 Android 的局域网配对方式，并加入 **Docker 自建中继**，让 Linux、Windows 和 Android 可以跨网络同步。

[下载客户端和 Docker 服务端](https://github.com/mnmododo715923716/BetterCrossSync/releases/latest) · [Linux 图形界面和命令行指南](linux/README.md)

| | 局域网直连 | 自建中继 |
|---|---|---|
| 需要保持在线 | Windows 客户端 | 运行 Linux 容器的 AMD64 或 ARM64 主机 |
| 连接方式 | 扫描电脑或输入电脑 IP | 输入中继域名或 IP 和 TCP 端口 |
| 首次登录 | 核对电脑指纹，输入六位配对码 | 核对中继指纹，输入 `.env` 中的密钥 |
| 手机之间互传 | 由 Windows 电脑转发 | 由中继转发，电脑可以关机 |

两种模式都支持文字和图片。**剪贴板内容会同步给其他所有在线设备**。发送文件时可以选择收件设备，接收端会校验文件的 SHA-256 摘要。

## 启动自建中继

准备好 Linux 容器模式的 Docker、支持 `--wait` 和环境变量来源 secrets 的 Docker Compose，以及 Python 3.9 或更高版本。使用中继时，请[下载本分支的客户端](https://github.com/mnmododo715923716/BetterCrossSync/releases/latest)或[从源码构建](#构建客户端)。上游原版客户端只支持局域网配对。

```sh
git clone https://github.com/mnmododo715923716/BetterCrossSync.git
cd BetterCrossSync/server
python3 deploy.py
```

Windows 上可用 `python deploy.py`。脚本会保留已有的 `server/.env`，文件不存在时自动生成。它会从源码构建镜像，启动中继，并在终端显示**证书指纹**。**登录密钥**保存在 `.env` 里。两者都是 64 位十六进制字符串，填写时请注意区分。

| `server/.env` 配置项 | 填写说明 |
|---|---|
| `CROSSSYNC_LOGIN_KEY` | 使用自动生成的密钥，或将 32 字节随机数编码成 64 位十六进制字符串。客户端只填等号右边的值。 |
| `CROSSSYNC_BIND` | 默认 `0.0.0.0`。可改成内网或 VPN 地址，并通过防火墙限制访问来源。 |
| `CROSSSYNC_PORT` | 默认 TCP `45678`。如果同机的 Windows 客户端已在局域网模式下占用该端口，可改为 `45679`，手机和电脑也要填新端口。 |

要在首次启动前指定地址或端口，请先运行 `python3 init_env.py`，编辑 `.env` 后再运行 `python3 deploy.py`。中继使用 TCP 上的 TLS 协议，没有网页登录页面。地址栏只填域名或 IP，无需加 `https://`。

## 连接设备

请从可信的服务器终端获取完整的 SHA-256 证书指纹。需要再次查看时，在 `server/` 目录执行以下命令。

```sh
docker compose exec -T relay /relay fingerprint
```

**Linux**　普通 Intel 或 AMD 电脑下载 `amd64` 包，64 位 ARM 设备下载 `arm64` 包。解压后在目录里运行 `./bettercrosssync-gui.py`，填写地址、指纹和密钥，点击 **登录**，再点 **启动同步**。图形界面需要 Python 3 和 Tk。剪贴板同步在 Wayland 下需要 `wl-clipboard`，在 X11 下需要 `xclip`。无桌面环境也能用[命令行](linux/README.md)传文件。Linux 目前仅支持中继模式。

**Windows**　进入 **Relay** 页，填写服务器地址、端口、完整证书指纹和登录密钥，点击 **Sign in to relay**。切换到中继后，Windows 会停止监听局域网连接。

**Android**　手机连上中继后，密钥输入框会出现在首页的登录弹窗中。

1. 在 **Settings** 填写 **Hostname or IP** 和 **Port**。每修改一项，都要点右侧的对勾保存。
2. 返回 **Dashboard**。如果同步尚未启动，点击 **Start Sync**，然后选择 **Sign in or pair → Relay key**。
3. 逐组核对手机与服务器终端显示的完整指纹。确认一致后，勾选 **The fingerprint matches**，输入 `CROSSSYNC_LOGIN_KEY` 的值，点击 **Sign in**。

连上两台设备后，先复制一行不含敏感信息的文字试试。发送文件可用 Windows 资源管理器的 **CrossSync** 右键菜单，或 Android 系统分享菜单。中继不暂存离线文件，重要文件请在接收端确认。

### 仅使用局域网

让电脑和手机接入同一个局域网，启动 Windows 客户端。如果已登录中继，选择 **Forget token and use LAN**。在手机上扫描电脑，选择 **PC code**，核对电脑指纹后输入六位配对码。此模式无需部署 Docker。

### Android 后台同步

Android 10 及以上版本可通过应用的无障碍服务检测后台复制操作。它会监听复制动作和剪贴板提示，短暂打开透明界面以获得焦点并读取剪贴板。请按需启用。部分应用或系统省电策略可能导致漏检，此时仍可手动分享。

## 安全与隐私

- **请使用可信的中继服务器。** 设备和中继之间使用 TLS 1.2 或 1.3。中继在内存中解密并转发内容，能接触明文，因此不具备端到端加密能力。服务端只在 `identity` 卷中保存 TLS 身份文件，不保存剪贴板历史或传输的文件。客户端可能保留本地历史。
- **同一个中继里的设备彼此共享剪贴板。** 每个实例最多允许 12 台设备同时在线，持有密钥的人都能加入。自动同步会跳过单独的 64 位十六进制字符串和登录密钥配置行，但无法识别所有敏感信息。复制密码等内容前建议暂停同步。
- **设备令牌与证书和设备绑定。** 客户端根据登录密钥、证书指纹和设备 UUID，通过 HMAC-SHA256 生成可重复登录的令牌。Windows 使用 DPAPI 保护令牌，Android 使用 Keystore 加密保存。Linux 将令牌明文存放在仅当前用户可读写的文件中（权限 `0600`）。请勿公开登录配置、`.env`、签名私钥或中继身份卷。

设备丢失或密钥泄露时，在 `server/` 目录执行以下命令。重建容器后，所有设备都要用新密钥重新登录。保留身份卷就能沿用原证书指纹。

```sh
python3 init_env.py --rotate
docker compose up -d --force-recreate --wait
```

## 构建客户端

各组命令分别从仓库根目录运行。

**Linux**　需要 Go 1.26 或更高版本。使用图形界面时，让生成的程序和 `bettercrosssync-gui.py` 保持在同一目录。

```sh
cd linux
go test ./...
CGO_ENABLED=0 go build -trimpath -o bettercrosssync .
```

**Windows x64**　需要 Windows 和 .NET 9 SDK。生成的独立运行程序位于 `publish/windows/CrossSync.exe`。

```powershell
dotnet publish windows/src/ClipWindows/ClipWindows.csproj -c Release -r win-x64 --self-contained true -p:PublishSingleFile=true -p:IncludeNativeLibrariesForSelfExtract=true -o publish/windows
```

**Android 8.0 及以上**　需要 JDK 17 和 Android SDK 35。Windows 上将 `./gradlew` 换成 `.\gradlew.bat`。

```sh
cd android
./gradlew :app:assembleDebug :app:testDebugUnitTest
```

可以直接安装 `android/app/build/outputs/apk/debug/app-debug.apk` 进行测试。若想单独安装 **CrossSync Relay**，在 `android/` 下运行 `./gradlew :app:assembleRelay`，再用自己的 Android 签名密钥签署 `app/build/outputs/apk/relay/app-relay-unsigned.apk`。包名为 `com.crosssync.app.relay`，以后覆盖更新需沿用相同签名。

## 常见问题

| 现象 | 排查方法 |
|---|---|
| 手机找不到密钥输入框 | 确认使用本分支客户端，已保存服务器地址和端口，同步服务已启动，且手机可以连接中继。已有有效令牌时会自动登录。 |
| Docker 容器启动失败 | 在 `server/` 执行 `docker compose ps -a` 和 `docker compose logs --tail 100 relay`。如果还未创建容器，运行 `docker compose up --build` 查看配置或端口错误。 |
| 指纹突然改变 | 暂停登录，核实服务器和身份卷。执行 `docker compose down -v` 会删除身份卷，下次启动将生成新证书。 |
| 文件没有送达 | 检查所有收件设备是否在线，是否正在接收其他文件。传输中断后需要重新发送。 |

更多细节请参阅[中文部署指南](server/README.zh-CN.md)、[通信协议](docs/PROTOCOL.md#self-hosted-relay)、[中继测试](server/tests/docker_smoke.py)和[安全说明](SECURITY.md)。

## 致谢与许可

本项目是 Sanket Baviskar 开发的 [CrossSync](https://github.com/Sanket-Baviskar/CrossSync) 的分支。原作版权 © 2026 Sanket Baviskar。BetterCrossSync 沿用 [GPL-3.0-or-later](LICENSE) 许可。
