# CrossSync 自建中继部署指南

手机和电脑都主动连接服务器。只要能访问同一个 TCP 端口，就可以跨网络同步，Windows 电脑也可以关机。Windows 和 Android 仍可切回原版局域网配对。

本版基于 [Sanket-Baviskar/CrossSync · 4902a1d](https://github.com/Sanket-Baviskar/CrossSync/tree/4902a1d9c660732a5ce10d072331d4b33bce3241) 修改。请下载[配套的 Linux、Windows 或 Android 客户端](https://github.com/mnmododo715923716/BetterCrossSync/releases/latest)，原版发行包缺少中继登录功能。

## 1. 在服务器启动

准备 Linux 容器模式的 Docker、带 `--wait` 和环境变量来源 secrets 支持的 Docker Compose 插件，以及 Python 3.9 或更高版本。Python 脚本只用标准库。AMD64 与 ARM64 离线镜像都在服务端压缩包里。

解压后进入包含 `compose.yaml` 的目录。源码版对应 `server/`。若已有私有配置，请先把它放在同目录，文件名为 `.env`。首次启动也可以让脚本生成随机密钥。

```sh
python3 deploy.py
```

Windows 上使用 `python deploy.py`。脚本保留已有 `.env`，按 Docker 引擎架构加载对应的本地镜像，重建服务，等待健康检查通过并显示证书指纹。源码目录没有镜像包时会执行 Docker 构建。脚本不会打印登录密钥。

如果想先配置端口，先运行 `python3 init_env.py`，编辑生成的 `.env`，然后再执行部署。已有文件不会被初始化脚本覆盖。

| 配置 | 用途 |
| --- | --- |
| `CROSSSYNC_LOGIN_KEY` | 32 字节随机数的 64 位十六进制表示。请仅将等号右侧的内容输入客户端。空值、格式错误及单一字节重复的密钥会被拒绝。 |
| `CROSSSYNC_BIND` | 默认 `0.0.0.0`，监听所有 IPv4 地址。只在本机测试时改为 `127.0.0.1`。也可指定主机的内网或 VPN 地址。 |
| `CROSSSYNC_PORT` | 宿主机 TCP 端口，默认 `45678`。客户端填相同端口。 |

只允许可信设备或 VPN 访问这个端口。无需开放 UDP、HTTP 或管理端口。需要转发时使用 TCP 透传，让客户端直接校验中继证书。默认 Compose 项目名为 `crosssync`，已有同名部署时请先设置独立的 `COMPOSE_PROJECT_NAME`。

### 不使用 Python

复制 `.env.example` 为 `.env`，填入自行生成的 64 位随机十六进制密钥并收紧读取权限。确认终端没有覆盖同名配置的环境变量。在 x86-64 服务器上运行下列命令，ARM64 设备把文件名中的 `amd64` 改为 `arm64`。

```sh
docker load -i relay-linux-amd64.tar
docker compose up -d --no-build --pull never --wait
docker compose exec -T relay /relay fingerprint
```

只有源码时，改用 `docker compose up -d --build --wait`。镜像名称为 `crosssync-relay:2.0`。

## 2. 登录设备

**先从可信的服务器终端取得证书指纹。** 指纹可以公开，登录密钥必须保密。两者都是 64 位十六进制，切勿混填。请通过可信渠道将密钥传给自己的设备，不要发送整份配置或带密钥的截图。

- **Linux**　根据 `uname -m` 选择 `amd64`（x86_64）或 `arm64`（aarch64）压缩包。解压后在目录里执行 `./bettercrosssync-gui.py`。填写 `地址:端口`、设备名、完整指纹和登录密钥，点击 **登录** 和 **启动同步**。图形界面需要 Python 3 和 Tk，剪贴板同步在 Wayland 下需要 `wl-clipboard`，在 X11 下需要 `xclip`。无桌面时可按包内 `README.md` 使用命令行传文件。
- **Windows x64**　启动配套 EXE，在 **Relay** 页填写服务器 IP 或域名、端口、完整证书指纹和登录密钥，点击 **Sign in to relay**。首次连接会停止原局域网监听。切回时选择 **Forget token and use LAN**。
- **Android 8.0+**　打开 **CrossSync Relay**，在 **Settings** 中填写 **Hostname or IP** 和 **Port**，点对勾保存。返回 **Dashboard**，启动同步，选择 **Sign in or pair → Relay key**。逐组核对完整指纹，确认匹配后输入密钥并点 **Sign in**。域名不要带 `https://`、端口或路径。
- 两台设备在线后，先复制一行无敏感信息的文字，再定向发送一个小文件。检查接收端的记录及文件内容。两端均支持自动重连。Android 后台自动读取剪贴板仍取决于原应用的无障碍与后台运行授权。

Android 包名为 `com.crosssync.app.relay`。如同时保留上游客户端，建议仅开启一个客户端的自动同步，避免两套服务互相转发。Windows 版沿用原应用设置和单实例机制，切换版本前请退出原托盘程序。

## 3. 数据、密钥与信任范围

- 一个中继实例对应一组互相信任的设备，最多 12 台同时在线。任何持有主密钥的人都能加入并接收后续剪贴板广播。不同人员或不同信任范围请拆分实例、端口、卷和密钥。
- 客户端与中继使用 TLS 1.2 或 1.3。中继解密后在内存中转发，可以接触明文。请只在自己信任的服务器上运行。需要对中继运营者隐藏内容的场景需要另行实现端到端加密。
- 登录时用 HMAC-SHA256 将主密钥、完整证书指纹和设备 UUID 绑定，网络上传输派生的设备令牌。Windows 用当前用户的 DPAPI 保护令牌，Android 使用 Keystore 和 AES-GCM。Linux 在权限为 `0600` 的用户配置文件里明文保存令牌。设备令牌可以重复登录，应按凭据保护。
- Compose 从 `.env` 读取登录密钥并单独提供给中继。镜像不包含登录密钥和私钥。服务器的 Docker 管理员仍可读取它们。勿分享 `.env`、调试环境转储、私钥或提交运行中的容器。
- 中继仅将 TLS 身份文件保存到命名卷 `identity`，文件为 `/state/identity.pem`。首次运行签发五年期自签证书。不要删除卷或执行 `docker compose down -v`。迁移时安全备份该卷及 `.env`。指纹意外变化时先暂停登录并核实服务器。更换证书后需重新核对指纹和登录。
- 剪贴板文字和图片会发给所有其他在线设备。自动同步会跳过整段 64 位十六进制文本及登录密钥配置行，普通 SHA-256 摘要也可能被跳过。其他密码或嵌在长文本中的密钥仍可能同步，复制敏感信息前请暂停同步。
- 文件必须指定在线收件人，路由仅对下一个文件有效。中继不保存历史或离线文件。任一目标在开始时离线或忙碌会取消整次发送。传输开始后，各接收端独立校验 SHA-256。协议没有最终送达回执，重要文件请在接收端确认。中断后需要重发。
- 连续登录失败会限速，同一地址一分钟内累计失败 10 次会被临时阻止 30 秒。服务端也限制并发握手和消息长度，容器以非 root 用户运行。

## 4. 运维与密钥轮换

```sh
docker compose ps
docker compose exec -T relay /relay fingerprint
docker compose logs --tail 20 relay
```

设备丢失或密钥泄露时，在服务器目录执行下列命令。所有旧令牌都会失效，每台设备都需要用新密钥重新登录。仅执行 `restart` 不会重新注入密钥。

```sh
python3 init_env.py --rotate
docker compose up -d --force-recreate --wait
```

也可手工更新 `.env` 并运行第二条命令。保留身份卷时，轮换登录密钥不会改变证书指纹。停止服务可用 `docker compose down`。

## 5. 本地验证

源码目录中，`go test ./...` 运行服务端单元测试。下列命令在独立 Compose 项目中创建临时密钥和仅本机可访问的端口，验证传输、拒绝错误登录、定向路由、取消、轮换与重建，再移除测试资源。

```sh
docker build -t crosssync-relay:2.0 .
python3 -B tests/docker_smoke.py
```

部署机制参考 [Docker Compose 的 secrets 配置](https://docs.docker.com/reference/compose-file/secrets/) 与 [OWASP 的 TLS 指南](https://cheatsheetseries.owasp.org/cheatsheets/Transport_Layer_Security_Cheat_Sheet.html)。源代码采用项目原有的 GPL-3.0-or-later 许可。
