# 部署平台和中转服务器

[English](deploy.md)

YCode 平台只有一个程序 `ycode-platform`，它做两件事：

- **平台**（`serve`）：账号、网页和控制台、YCode 远程的信令，以及它自己的 UDP 中转和 WebSocket 中转。
- **中转服务器**（`relay`）：放在别的机器、别的地区的更多中转。它用控制台给的令牌加入一个平台，自己不存数据，中转什么由平台告诉它。

会话在两台 YCode 电脑之间端到端加密（Noise）。中转只转发它读不了的字节，证书是什么都一样。

## 需要什么

| | 平台 | 中转服务器 |
|---|---|---|
| 系统 | 带 systemd 的 Linux（amd64 或 arm64），或 Docker | 同左 |
| 端口 | TCP 443（网页、信令、WS 中转），UDP 3478（UDP 中转） | TCP 443，UDP 3478 |
| 名字 | 解析到它的域名（自动申请 Let's Encrypt 证书），或反向代理，或你自己的证书；测试时用 IP 加自签名证书 | IP 或域名，不需要证书 |

在防火墙和云服务商的安全组里放行这两个端口：

```sh
ufw allow 443/tcp && ufw allow 3478/udp                      # 用 ufw 的 Ubuntu、Debian
firewall-cmd --permanent --add-port=443/tcp --add-port=3478/udp && firewall-cmd --reload   # RHEL、Fedora
```

UDP 3478 不通时 YCode 照样能用：会话改走 TCP 443 上的 WebSocket 中转。走 UDP 更快。

## 安装向导

在服务器上用 root 运行：

```sh
curl -fsSL https://github.com/yaibest/ycode-platform/releases/latest/download/install.sh | sudo sh
```

在终端上不带任何参数运行时，它是一个向导：

1. **语言**：English 或中文（按 `LANG` 猜，`--lang zh|en` 直接指定）。
2. **这台机器上有什么**：平台和中转服务器装没装、什么版本、在不在运行。
3. **要做什么**：安装平台、安装中转服务器、更新、卸载。
4. **一步一步填设置**：每个回答输入时就检查（域名、端口、文件、令牌），端口被别的程序占用时会提醒。
5. **最后确认**：列出要做的事，你答“是”之前什么都不改。

回答是从终端（`/dev/tty`）读的，所以 `curl | sh` 也能用。带了参数就不问（见[不问问题的安装](#不问问题的安装)），带 `--interactive` 时即使给了参数也会问。

每个下载都会检查：`SHA256SUMS` 由发布密钥签名（Ed25519，用 `openssl` 验），每个文件都要和它对上。装好的东西：

| 什么 | 在哪 |
|---|---|
| 程序 | `/usr/local/bin/ycode-platform` |
| 数据（密钥、账号、呼叫记录） | `/var/lib/ycode-platform`，0700，属于系统用户 `ycode-platform` |
| 设置 | `/etc/ycode-platform/ycode-platform.env` 和 `ycode-relay.env`（0640：中转的令牌在里面） |
| 服务 | systemd 单元 `ycode-platform`、`ycode-relay` |

### 安装平台

向导会问：

1. **访问方式**
   - *我的域名，自动申请 Let's Encrypt 证书*：域名要已经解析到这台服务器，而且公网能访问它的 TCP 443（Let's Encrypt 在这个端口上验证，用的是 `tls-alpn-01`，不需要 80 端口）。证书自动续期。
   - *放在我的反向代理后面*：代理提供 HTTPS，平台在本机端口（默认 8080）上用明文 HTTP。见[放在反向代理后面](#放在反向代理后面)。
   - *使用我自己的证书文件*：PEM 证书（完整链）和私钥，会复制进数据目录。
   - *测试：自签名证书*：只有 IP 也行。浏览器会警告；YCode 用平台链接导入（最后会打出来）。
2. **地址和端口**：默认 TCP 443、UDP 3478。
3. **平台名称**（YCode 里显示）和**第一个管理员的邮箱**。密码在最后显示一次。机器上已经有平台时，密钥和账号都保留，不再创建管理员。
4. **注册方式**：仅限邀请（默认）、开放注册、关闭。之后可以在控制台修改。

结束时打印网页地址、管理员密码，以及在 YCode 里要填什么：

1. 在要被连接的电脑（主机）上：**设置 › 设备与远程 › 本机作为主机 › 平台**，填平台地址。YCode 会从这个地址取 `/.well-known/ycode-platform.json`，显示平台名称和指纹，你确认后才用。自签名证书时安装程序改为打印平台链接，粘贴到同一个地方。
2. 主机在同一页生成分享码或配对链接。
3. 设备用它连接：**连接到远程… › 平台**。

**把 `/var/lib/ycode-platform/keys.json` 另存一份到离线的地方。** 它是平台的身份：换了它，所有电脑和设备都要重新导入平台。

### 安装中转服务器

先在平台控制台：**中转服务器 › 添加**。填名字、地区（一个标签，例如 `hk`、`us-west`），以及哪些套餐的会话可以用它。控制台只显示一次加入令牌，放在两行命令里：一行用于 Linux，一行用于 Docker。

然后在中转服务器上，二选一：

- 直接粘贴控制台给的 Linux 那行：

  ```sh
  curl -fsSL https://plat.example.com/install.sh | sudo sh -s -- relay --token ID.SECRET --region hk
  ```

- 或者运行向导，选**安装中转服务器**。它会问：
  1. **要加入的平台**：平台地址，或者直接粘贴控制台给的整行命令（令牌和地区会从里面取出来）。它会检查平台连不连得上。
  2. **加入令牌**（整行里没有时才问）：输入时不显示，写进 `/etc/ycode-platform/ycode-relay.env`，不会出现在命令行上。
  3. **这台机器的公网 IP 或域名**：设备连它用的地址。平台告诉它看到的 IP，作为默认值。
  4. **地区**和**端口**。

装好后它会等中转加入平台，并告诉你结果。之后控制台里这台中转服务器显示在线和负载。一次呼叫的中转按被计费账号的套餐来挑：

1. 优先用账号选定的那台（YCode 里的**设置 › 设备与远程 › 使用的中转节点**）；
2. 否则选被呼叫的电脑测得最近的那台（YCode 主机每 10 分钟测一次各台中转）；
3. 距离差不多时选空闲最多的。

控制台的“重新生成安装命令”会换一个新令牌：旧的立即作废，已经连着的中转会被断开。在那台机器上运行新的命令，它会覆盖旧的服务。

### 不问问题的安装

同一个脚本也接受参数。给了参数就不问，适合 CI、Ansible、cloud-init：

```sh
# 平台，Let's Encrypt 证书
... | sudo sh -s -- --domain plat.example.com --admin you@example.com [--name "我的平台"]
# 放在 TLS 代理后面：对外的域名和端口，本机端口
... | sudo sh -s -- --public plat.example.com --no-tls --port 443 --listen-port 8080 --admin you@example.com
# 自己的证书
... | sudo sh -s -- --public plat.example.com --cert fullchain.pem --key privkey.pem --admin you@example.com
# 给 serve 的更多参数
... | sudo sh -s -- --domain plat.example.com --serve-args "--signup open --relay-capacity 0"
# 中转服务器
... | sudo sh -s -- relay --token ID.SECRET --control wss://plat.example.com/node [--public 203.0.113.7] [--region hk]
# 更新已安装的（平台、中转或两者），或卸载
... | sudo sh -s -- --update
... | sudo sh -s -- --uninstall            # 平台；relay --uninstall 是中转服务器
```

`--port`、`--udp-port` 是对外的端口。`--help` 列出全部参数。

## 用 Docker

镜像在 GHCR 上，有 linux/amd64 和 linux/arm64 两种架构：

- `ghcr.io/yaibest/ycode-platform`：平台；
- `ghcr.io/yaibest/ycode-relay`：中转服务器。

标签：发版时有 `X.Y.Z`、`X.Y`、`latest`；`main` 是主分支最新的构建。

平台：

```sh
docker run -d --name ycode-platform --restart unless-stopped -v ycode-platform:/data \
    -p 443:443 -p 3478:3478/udp -e YCP_DOMAIN=plat.example.com -e YCP_ADMIN=you@example.com \
    ghcr.io/yaibest/ycode-platform:latest
docker logs ycode-platform        # 第一个管理员的密码，只显示一次
```

仓库里的 `compose.yaml` 是同样的配置。设置从环境变量来：

| 变量 | 含义 |
|---|---|
| `YCP_DOMAIN` | 为这个域名申请 Let's Encrypt 证书 |
| `YCP_PUBLIC` | 不用 `YCP_DOMAIN` 时，对外的域名或 IP |
| `YCP_NO_TLS=1` | 在 TLS 代理后面，用明文 HTTP |
| `YCP_DEV_TLS=1` | 自签名证书（测试） |
| `YCP_ADMIN` | 第一个管理员（还没有账号时） |
| `YCP_ACME_EMAIL` | Let's Encrypt 账号的联系邮箱 |
| `YCP_IMAGE` | 控制台的 Docker 命令里写的中转镜像（默认是和平台同版本的中转镜像） |

中转服务器：用控制台给的 Docker 那行，把这台机器的公网地址填进去：

```sh
docker run -d --name ycode-relay --restart unless-stopped -p 443:443 -p 3478:3478/udp \
    -e YCP_JOIN=ID.SECRET -e YCP_CONTROL=wss://plat.example.com/node -e YCP_PUBLIC=203.0.113.7 -e YCP_REGION=hk \
    ghcr.io/yaibest/ycode-relay:latest relay --dev-tls
```

更新：

```sh
docker pull ghcr.io/yaibest/ycode-platform:latest && docker rm -f ycode-platform && docker run ...   # 同一行
docker compose pull && docker compose up -d                                                         # 用 compose 时
```

数据在卷里，会保留。

## 放在反向代理后面

代理在 443 上提供 HTTPS，把所有请求转给平台的本机端口，包括 WebSocket 升级：`/sig` 是信令，`/relay` 是 WS 中转，`/node` 给中转服务器。这些连接会保持很久，不要设一分钟就超时。UDP 3478 直接到平台，不经过代理。

安装时在向导里选*放在我的反向代理后面*，或者用参数 `--public plat.example.com --no-tls --port 443 --listen-port 8080`。

Caddy：

```
plat.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

nginx：

```nginx
map $http_upgrade $connection_upgrade { default upgrade; '' close; }
server {
    listen 443 ssl;
    server_name plat.example.com;
    ssl_certificate     /etc/letsencrypt/live/plat.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/plat.example.com/privkey.pem;
    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        proxy_set_header Host $host;
        proxy_buffering off;
        proxy_read_timeout 1h;
        proxy_send_timeout 1h;
    }
}
```

在代理后面，平台看到的是代理的地址，不是客户端的。这会带来两个后果：

- 按 IP 的限制会把所有人算在一起；
- 对着它安装的中转服务器猜不出自己的公网 IP，要用 `--public` 指定。

## 更新

- **向导**：再运行一次安装命令，选**更新**。
- **不问问题**：`... | sudo sh -s -- --update`。

两种方式都会替换程序（和安装时一样检查签名），然后重启已安装的服务，设置和数据保持原样。重新运行最初的安装命令也会升级，但设置会按它的参数重新写一遍。

先更新平台，再更新中转服务器。

## 备份

所有数据都在 `/var/lib/ycode-platform`（容器里是 `/data`）：

| 文件 | 内容 | 丢了会怎样 |
|---|---|---|
| `keys.json` | 平台的密钥和签名的服务器列表 | 所有电脑和设备都要重新导入平台：**一定要备份** |
| `state.json` | 账号、电脑、设备、套餐、中转服务器、设置 | 原子写入，随时可以复制 |
| `calls.jsonl`、`audit.jsonl` | 呼叫记录、控制台的审计日志 | 只是历史 |
| `acme/` | Let's Encrypt 证书 | 会自动重新申请 |

```sh
tar czf ycode-platform-$(date +%F).tgz -C /var/lib ycode-platform
```

恢复：

1. 用同样的地址装好平台；
2. 停掉它：`systemctl stop ycode-platform`；
3. 把目录放回去（属于 `ycode-platform`，权限 0700）；
4. 再启动。

## 卸载

在向导里选**卸载**，或者用 `--uninstall`（平台）、`relay --uninstall`（中转服务器）。服务和它的设置文件会被删除；两个服务都没有了才删程序。`/var/lib/ycode-platform` 里的数据会保留，确定不要了再自己删。

## 出问题时

| 现象 | 看哪里 |
|---|---|
| 服务起不来 | `systemctl status ycode-platform`，`journalctl -u ycode-platform -n 100` |
| 起来了没有 | `curl -k https://127.0.0.1/healthz`（有域名时：`curl https://plat.example.com/healthz`） |
| Let's Encrypt 申请失败 | 域名是否解析到这里（`dig +short plat.example.com`）；公网能否访问 TCP 443；日志会写原因 |
| 中转服务器加入不了 | `journalctl -u ycode-relay \| grep -i join`；令牌是不是最新的（新令牌会让旧的作废）；`--control` 是平台地址加 `/node`；时钟是否准确 |
| 会话走 WS 中转而不是 UDP | 某处挡了 UDP 3478（防火墙、安全组、客户端的网络）；YCode 状态栏的卡片会写原因 |
| YCode 提示平台变了 | 这个地址现在给的是另一个平台（另一个 `keys.json`）：可能重装时没有恢复备份，或者那不是你的服务器 |
