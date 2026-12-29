# 部署平台和中转服务器

[English](deploy.md)

YCode 平台只有一个程序 `ycode-platform`，它做两件事：

- **平台**（`serve`）：账号、网页和控制台、YCode 远程的信令，以及它自己的 UDP 中转和 WebSocket 中转。
- **中转服务器**（`relay`）：放在别的机器、别的地区的更多中转。它用控制台给的令牌加入一个平台，自己不存数据，中转什么由平台告诉它。

两者都可以装成 **Linux 服务**（systemd，程序在 `/usr/local/bin`）或 **Docker 容器**（GHCR 上的镜像），安装程序两种都会。

会话在两台 YCode 电脑之间端到端加密（Noise）。中转只转发它读不了的字节，证书是什么都一样。

## 需要什么

| | 平台 | 中转服务器 |
|---|---|---|
| 系统 | 有 systemd 或 Docker 的 Linux（amd64 或 arm64；没有 Docker 时安装程序可以帮你装） | 同左 |
| 端口 | TCP 443（网页、信令、WS 中转），UDP 3478（UDP 中转、NAT 探测），UDP 3479（NAT 探测的第二个端口） | TCP 443，UDP 3478（换别的也行） |
| 名字 | 解析到它的域名（自动申请 Let's Encrypt 证书），或前面放 WAF / 反向代理，或你自己的证书；测试时用 IP 加自签名证书 | IP 或域名，不需要证书 |

在防火墙和云服务商的安全组里放行这两个端口：

```sh
ufw allow 443/tcp && ufw allow 3478/udp && ufw allow 3479/udp          # 用 ufw 的 Ubuntu、Debian
firewall-cmd --permanent --add-port=443/tcp --add-port=3478/udp --add-port=3479/udp && firewall-cmd --reload   # RHEL、Fedora
```

（中转服务器只要 TCP 443 和 UDP 3478。）

**另一个公网 IP 上的中转服务器让 NAT 探测完整。** 电脑测 NAT 要三个地址：平台的 UDP 3478、3479，以及一台公网 IP
和平台不同的中转服务器的 UDP 3478。没有这样的中转服务器时，路由器对平台两个端口给同一个映射的电脑分不出自己是好打通的
NAT（与目标无关的映射）还是更难的，只能按难的处理，能直连的呼叫就少。有了（你在别处运行的任意一台中转服务器，不用多开端口，
但它的 UDP 3478 要能从外网访问），电脑就能测出完整的画像：平台给每台电脑分一台这样的中转服务器（有几台时分散开），
有中转服务器加入或离开时 30 秒内通知在线的电脑。平台只把当天的探测密钥发给中转服务器，不发平台的秘密。中转服务器的时钟要准
（NTP，systemd 的 timesyncd 默认就开着）：和它自己的时间差超过 60 秒的探测它不应答。

UDP 3478 不通时 YCode 照样能用：会话改走 TCP 443 上的 WebSocket 中转。走 UDP 更快。YCode 的电脑登录时向 UDP 3478 和
3479 测自己的 NAT（UDP 通不通，路由器怎么分配端口：以后直连要用）；3479 不通时仍能知道 UDP 通，其余测不出。

## 安装向导

在服务器上用 root 运行：

```sh
curl -fsSL https://github.com/yaibest/ycode-platform/releases/latest/download/install.sh | sudo sh
```

在终端上不带任何参数运行时，它是一个向导：

1. **语言**：English 或中文（按 `LANG` 猜，`--lang zh|en` 直接指定）。
2. **这台机器上有什么**：平台和中转服务器各自是没装、服务还是容器，版本或镜像，在不在运行。
3. **要做什么**：安装平台、安装中转服务器、更新、卸载。
4. **安装方式**：Linux 服务或 Docker 容器。没有 systemd 时只能选 Docker；没有 Docker 时，你确认后会先用官方脚本（`get.docker.com`）装上。
5. **一步一步填设置**：每个回答输入时就检查（域名、端口、文件、令牌、IP 地址），端口被别的程序占用时会提醒。
6. **最后确认**：列出要做的事，你答“是”之前什么都不改。

回答是从终端（`/dev/tty`）读的，所以 `curl | sh` 也能用。带了参数就不问（见[不问问题的安装](#不问问题的安装)），带 `--interactive` 时即使给了参数也会问。

程序的每个下载都会检查：`SHA256SUMS` 由发布密钥签名（Ed25519，用 `openssl` 验），每个文件都要和它对上。容器用同一个版本的镜像（`ghcr.io/yaibest/ycode-platform:X.Y.Z`、`ghcr.io/yaibest/ycode-relay:X.Y.Z`）。

装好的东西：

| | 服务 | 容器 |
|---|---|---|
| 程序 | `/usr/local/bin/ycode-platform` | 镜像 |
| 数据（密钥、账号、呼叫记录） | `/var/lib/ycode-platform`，0700，系统用户 `ycode-platform` | Docker 卷 `ycode-platform`（中转服务器没有数据） |
| 设置 | `/etc/ycode-platform/ycode-platform.env`、`ycode-relay.env`（0640：中转的令牌在里面） | `/etc/ycode-platform/ycode-platform.docker.env`、`ycode-relay.docker.env`（0600） |
| 运行方式 | systemd 单元 `ycode-platform`、`ycode-relay` | 容器 `ycode-platform`、`ycode-relay`（除非手动停止否则自动重启），由 `/etc/ycode-platform/<名字>-docker.sh` 创建 |

### 安装平台

向导会问：

1. **服务还是容器**。
2. **访问方式**
   - *我的域名，自动申请 Let's Encrypt 证书*：域名要已经解析到这台服务器，而且公网能访问它的 TCP 443（Let's Encrypt 在这个端口上验证，用的是 `tls-alpn-01`，不需要 80 端口）。证书自动续期。
   - *放在反向代理后面*：任何一种都行（nginx、Caddy、Traefik、WAF、负载均衡、CDN）。证书在代理那里，由它提供 HTTPS；平台在本机端口（默认 8080）上用明文 HTTP。这台机器装了 nginx 时，向导会问要不要替你写好站点配置。见[放在反向代理后面](#放在反向代理后面)。
   - *使用我自己的证书文件*：PEM 证书（完整链）和私钥，会复制进数据目录（容器：`/etc/ycode-platform/tls`，只读挂载）。
   - *测试：自签名证书*：只有 IP 也行。浏览器会警告；YCode 用平台链接导入（最后会打出来）。
3. **地址和端口**：默认 TCP 443、UDP 3478 和 3479。在代理后面时：对外的域名和 HTTPS 端口、本机端口、代理是不是在这台机器上。
4. **平台名称**（YCode 里显示）和**第一个管理员的邮箱**。密码在最后显示一次。机器上已经有平台时，密钥和账号都保留，不再创建管理员。
5. **注册方式**：仅限邀请（默认）、开放注册、关闭。之后可以在控制台修改。

结束时打印网页地址、管理员密码，以及在 YCode 里要填什么：

1. 在要被连接的电脑（主机）上：**设置 › 设备与远程 › 本机作为主机 › 平台**，填平台地址。YCode 会从这个地址取 `/.well-known/ycode-platform.json`，显示平台名称和指纹，你确认后才用。自签名证书时安装程序改为打印平台链接，粘贴到同一个地方。
2. 主机在同一页生成分享码或配对链接。
3. 设备用它连接：**连接到远程… › 平台**。

**把数据另存一份到离线的地方**，尤其是 `keys.json`（见[备份](#备份)）。它是平台的身份：换了它，所有电脑和设备都要重新导入平台。

### 安装中转服务器

先在平台控制台：**中转服务器 › 添加**。填名字、地区（一个标签，例如 `hk`、`us-west`），以及哪些套餐的会话可以用它。控制台只显示一次加入令牌，放在两行命令里：一行用于 Linux，一行用于 Docker。

然后在中转服务器上，二选一：

- 直接粘贴控制台给的其中一行：

  ```sh
  curl -fsSL https://plat.example.com/install.sh | sudo sh -s -- relay --token ID.SECRET --region hk
  ```

- 或者运行向导，选**安装中转服务器**。它会问：
  1. **服务还是容器**。
  2. **要加入的平台**：平台地址，或者直接粘贴控制台给的任意一整行（令牌、地区和平台地址会从里面取出来）。它会检查平台连不连得上。
  3. **加入令牌**（整行里没有时才问）：输入时不显示，写进设置文件，不会出现在命令行上。
  4. **这台机器的公网 IP 或域名**：设备连它用的地址。平台告诉它看到的 IP，作为默认值。
  5. **地区**和**端口**。

装好后它会等中转加入平台，并告诉你结果。之后控制台里这台中转服务器显示在线和负载。一次呼叫的中转按被计费账号的套餐来挑：

1. 优先用账号选定的那台（YCode 里的**设置 › 设备与远程 › 使用的中转节点**）；
2. 否则选被呼叫的电脑测得最近的那台（YCode 主机每 10 分钟测一次各台中转）；
3. 距离差不多时选空闲最多的。

平台自己也中转，和中转服务器一样在控制台管：**服务器 › 这台服务器 › 编辑**。**启用**：和中转服务器一起参与选择；**仅兜底**：只在没有中转服务器能接时才用（离线、满了、不在套餐里）；**关闭**：不接，中转服务器都接不了的呼叫只靠打洞。还能指定哪些套餐可以用、容量（分配数，一次呼叫两个；满了就不再接）和地区。改了以后新呼叫马上照新的走；已经在它上面的会话照旧，它的 UDP 3478 不管哪种都照常开着，给 NAT 探测用。控制台没设置过时按 `--relay-capacity`（大于 0：启用，容量就是它；0：仅兜底）。有中转服务器分担会话时，设成仅兜底或关闭，平台的带宽就留给信令。

中转服务器通过 WebSocket 连平台的 `/node`，所以平台在 WAF 后面时也能加入。中转自己的端口（TCP 443、UDP 3478）是设备直接连的：不要把中转服务器放到 WAF 后面。公网 IP 和平台不同时，它的 UDP 3478 也应答电脑的 NAT 探测（上面说的第三个地址）；在控制台停用的中转服务器不做这件事。

控制台的“重新生成安装命令”会换一个新令牌：旧的立即作废，已经连着的中转会被断开。在那台机器上运行新的命令，它会覆盖旧的安装。

### 不问问题的安装

同一个脚本也接受参数。给了参数就不问，适合 CI、Ansible、cloud-init：

```sh
# 平台，Let's Encrypt 证书
... | sudo sh -s -- --domain plat.example.com --admin you@example.com [--name "我的平台"]
# 放在这台机器上的反向代理后面：明文 HTTP 监听 172.17.0.1:8080（Docker 网桥；没有 Docker 时 127.0.0.1）
... | sudo sh -s -- --public plat.example.com --behind-proxy --admin you@example.com
#   代理在另一台机器上：--bind 0.0.0.0 --trust-proxy 10.0.0.5      换本机端口：--listen-port 9000
#   顺便写好这台机器的 nginx：--nginx --cert fullchain.pem --key privkey.pem（nginx 用的证书）
# 自己的证书
... | sudo sh -s -- --public plat.example.com --cert fullchain.pem --key privkey.pem --admin you@example.com
# 给 serve 的更多参数
... | sudo sh -s -- --domain plat.example.com --serve-args "--signup open --relay-capacity 0"   # （平台自己的中转：控制台设置前只兜底）
# 中转服务器
... | sudo sh -s -- relay --token ID.SECRET --control wss://plat.example.com/node [--public 203.0.113.7] [--region hk]
# 装成容器而不是服务：加 --docker（需要已经装好 Docker）
... | sudo sh -s -- --docker --domain plat.example.com --admin you@example.com
# 更新已安装的（平台、中转或两者；服务和容器都行），或卸载
... | sudo sh -s -- --update
... | sudo sh -s -- --uninstall            # 平台；relay --uninstall 是中转服务器
```

`--port`、`--udp-port` 是对外的端口。`--image-tag`、`--image-repo` 换用别的镜像。`--help` 列出全部参数。

## 用 GitHub 登录

在后台“注册 › 登录方式”里复制授权回调地址，在 GitHub 上建一个 OAuth App（Settings › Developer settings ›
OAuth Apps）填上这个回调，再把它的 Client ID 和一个 Client secret 填回来。用 GitHub 新建的账号遵守注册规则（关闭、
邀请、开放；邮箱域名；审核；默认套餐）。已有账号可以在“安全”页面绑定 GitHub。

只允许 GitHub：关闭“密码注册”和“密码登录”。关闭密码登录前必须先配置好 GitHub，并且你自己的管理员账号已经绑定
GitHub，免得把自己锁在外面。之后 YCode 用网页上的认领码登录（添加电脑）。放在反向代理后面时，回调地址由
`X-Forwarded-Proto` 和 Host 头算出，确认显示的是公网地址。

## 放在反向代理后面

前面可以是任何一种反向代理：nginx、Caddy、Traefik、HAProxy、WAF、云负载均衡、CDN。平台只要它做到几件事：证书在代理那里，由它在 443 上提供 HTTPS；它用明文 HTTP 把所有请求转给平台的本机端口，包括 WebSocket 升级，即 `/sig`（信令）、`/relay`（WS 中转）、`/node`（中转服务器）。UDP 3478 和 3479 直接到平台，不经过代理。

平台在代理后面时（`serve --behind-proxy`）是这样工作的：

- 它用明文 HTTP 监听，给 YCode 的地址仍然是对外端口上的 `wss://`。
- 它只信任 `--trust-proxy`（`YCP_TRUST_PROXY`）里列出的代理发来的 `X-Forwarded-For`。对这些请求，客户端是从右往左第一个不属于你的代理的地址；客户端自己往这个头里写的东西在更左边，不会被采信。没有可信代理时，所有客户端看起来都是代理：按 IP 的限制会把所有人算在一起，中转服务器也猜不出自己的地址。这台机器自己的地址不用列出也信任：本机的代理可能从其中任何一个连过来（主机网络里的 WAF 连 `172.17.0.1:8080` 时，来源是服务器的公网 IP）。
- 监听在哪里，向导会先问代理在哪里运行：
  - **这台机器上，并且装了 Docker**：监听 Docker 的网桥地址 `172.17.0.1:8080`（`docker0` 的地址，没改过 Docker 配置时就是 `172.17.0.1`）。不管是哪种代理，上游都填 `http://172.17.0.1:8080`。本机的程序能访问这个地址，任何 Docker 网络里的容器也能访问；代理在容器里时（WAF、Nginx Proxy Manager、Traefik 等）不能用 `127.0.0.1`，那是容器自己的回环地址。外网访问不到这个地址。信任 `127.0.0.1` 和 Docker 的网段（`172.16.0.0/12`，以及这台机器上 `192.168.x`、`10.x` 的 Docker 网络），因为容器里的代理用的是它自己网络里的地址。服务在 Docker 之后启动（这个地址是 Docker 建的）；装成容器时使用主机网络，自己监听这个地址。
  - **这台机器上，没有 Docker**：监听 `127.0.0.1:8080`，信任 `127.0.0.1`。
  - **另一台机器上**：用 `--bind 0.0.0.0 --trust-proxy <它的 IP>`，并用防火墙限定只有代理能访问这个本机端口。
  - **自己填**：监听地址和信任的代理。
- **ufw**：它的默认拒绝入站也会拦住容器访问这台机器。ufw 启用时，安装程序会提议只给这一个端口放行 Docker 网段（`ufw allow from 172.16.0.0/12 to 172.17.0.1 port 8080 proto tcp`），卸载时再删掉这条规则。
- 不问问题时：`--behind-proxy` 有 Docker 网桥时监听它，否则监听 `127.0.0.1`；用 `--bind 地址`（或 `--bind docker0`）和 `--trust-proxy 列表` 指定别的。

### 代理要做到什么

安装程序会把下面这份清单和你的地址一起打印出来：

1. **一个站点**：你的域名，配好证书（HTTPS），所有请求转发到平台：`http://172.17.0.1:8080`（没有 Docker 的机器上是 `http://127.0.0.1:8080`；安装程序会打印它选的那个）。
2. **转发 WebSocket 升级**并保持连接：空闲超时设成一小时，不要一分钟。
3. **把客户端地址放进 `X-Forwarded-For`**。
4. **如果代理还带防护**（WAF、人机验证、挑战、频率限制、CDN 的安全规则）：放行下面这些路径。它们是 YCode 和中转服务器的加密 WebSocket 和接口调用，不是浏览器，答不了验证：
   `/sig`、`/relay`、`/node`、`/.well-known/ycode-platform.json`、`/api/link/`、`/api/whoami`、`/install.sh`、`/install/`、`/healthz`。网页（`/`、`/app`、`/admin` 和 `/api/` 的其余部分）可以继续防护。
5. **UDP 3478 和 3479** 直接到这台机器：反向代理不转 UDP。

**装好后向导会从外面检查一遍**，和 YCode、浏览器访问的方式一样：

- 网页能不能打开；
- YCode 取的平台配置能不能取到；
- `/sig` 上的 WebSocket 升级（必须返回 `101`）；
- 客户端地址能不能传过来。

检查之前，它先在本机按上游地址访问一次平台，这样出问题时能分清是平台还是代理。配好代理后按回车检查（`s` 跳过）。哪一项没过，它会说该看哪里。在服务器本机检查时，容器里的代理看到的请求可能经过了 Docker 的地址转换，客户端地址会显示成本地地址；这时请在另一台电脑上打开 `https://你的域名/api/whoami`，显示的应是那台电脑的公网 IP。

### 示例

**nginx**：这台机器装了 nginx、代理又在本机时，向导会问要不要替你写站点配置（不问问题时用 `--nginx --cert 证书 --key 私钥`）。它会：

1. 写入 `/etc/nginx/conf.d/ycode-platform.conf`（或 `sites-available` 加链接）；那里已经有文件时先备份；
2. 用 `nginx -t` 检查后才重新加载；nginx 不接受时，这份文件改名为 `.failed` 放在一边，nginx 的其他配置不动；
3. 马上经它检查一遍。

自己写也可以照这份（`proxy_pass` 填平台监听的地址：装了 Docker 时是 `172.17.0.1`，没有时是 `127.0.0.1`）：

```nginx
map $http_upgrade $ycode_connection_upgrade { default upgrade; '' close; }
server {
    listen 443 ssl;
    listen [::]:443 ssl;
    server_name plat.example.com;
    ssl_certificate     /etc/letsencrypt/live/plat.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/plat.example.com/privkey.pem;
    client_max_body_size 8m;
    location / {
        proxy_pass http://172.17.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $ycode_connection_upgrade;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-Proto https;
        proxy_buffering off;
        proxy_read_timeout 1h;
        proxy_send_timeout 1h;
    }
}
```

**Caddy**（它自己会转发 WebSocket、设置 `X-Forwarded-For`）：

```
plat.example.com {
    reverse_proxy 172.17.0.1:8080
}
```

**有控制台的 WAF**（常常和平台在同一台机器的 Docker 里）：添加站点和证书，上游填 `http://172.17.0.1:8080`，开启 WebSocket 并把超时设长，再给第 4 步里的路径加一条放行规则。

**CDN**（例如 Cloudflare）：用 `--trust-proxy` 信任它的地址段，或者中间再放一层你自己的代理。UDP 3478 和 3479 放在不经 CDN 代理的地址上。

## 用 Docker

镜像在 GHCR 上，有 linux/amd64 和 linux/arm64 两种架构：

- `ghcr.io/yaibest/ycode-platform`：平台；
- `ghcr.io/yaibest/ycode-relay`：中转服务器。

标签：发版时有 `X.Y.Z`、`X.Y`、`latest`；`main` 是主分支最新的构建。

安装程序会替你建好容器（选 *Docker 容器*，或用 `--docker`）。手动运行时，平台：

```sh
docker run -d --name ycode-platform --restart unless-stopped -v ycode-platform:/data \
    -p 443:443 -p 3478:3478/udp -p 3479:3479/udp -e YCP_DOMAIN=plat.example.com -e YCP_ADMIN=you@example.com \
    ghcr.io/yaibest/ycode-platform:latest
docker logs ycode-platform        # 第一个管理员的密码，只显示一次
```

放在这台机器上的代理后面（主机网络，监听 Docker 的网桥地址）：

```sh
docker run -d --name ycode-platform --restart unless-stopped -v ycode-platform:/data --network host \
    -e YCP_PUBLIC=plat.example.com -e YCP_BEHIND_PROXY=1 -e YCP_TRUST_PROXY=127.0.0.1,::1,172.16.0.0/12 \
    -e YCP_ADMIN=you@example.com ghcr.io/yaibest/ycode-platform:latest \
    serve --data /data --listen 172.17.0.1:8080 --udp :3478 --probe-udp :3479
```

仓库里的 `compose.yaml` 是第一种。设置从环境变量来：

| 变量 | 含义 |
|---|---|
| `YCP_DOMAIN` | 为这个域名申请 Let's Encrypt 证书 |
| `YCP_PUBLIC` | 不用 `YCP_DOMAIN` 时，对外的域名或 IP |
| `YCP_BEHIND_PROXY=1` | 在负责 TLS 的 WAF / 代理后面：明文 HTTP，地址仍是 `wss://`；本机自己的地址都算代理 |
| `YCP_TRUST_PROXY` | 信任哪些代理的 `X-Forwarded-For`（IP 或 CIDR，逗号分隔） |
| `YCP_PROBE_UDP` | NAT 探测的第二个端口（默认 `:3479`；对外映射成同一个端口号；`-` 不开） |
| `YCP_DEV_TLS=1` | 自签名证书（测试） |
| `YCP_NO_TLS=1` | 全程明文 `ws://`（测试） |
| `YCP_ADMIN` | 第一个管理员（还没有账号时） |
| `YCP_ACME_EMAIL` | Let's Encrypt 账号的联系邮箱 |
| `YCP_IMAGE` | 控制台的 Docker 命令里写的中转镜像（默认是和平台同版本的中转镜像） |

中转服务器：用控制台给的 Docker 那行，把这台机器的公网地址填进去：

```sh
docker run -d --name ycode-relay --restart unless-stopped -p 443:443 -p 3478:3478/udp \
    -e YCP_JOIN=ID.SECRET -e YCP_CONTROL=wss://plat.example.com/node -e YCP_PUBLIC=203.0.113.7 -e YCP_REGION=hk \
    ghcr.io/yaibest/ycode-relay:latest relay --dev-tls
```

## 更新

- **向导**：再运行一次安装命令，选**更新**。
- **不问问题**：`... | sudo sh -s -- --update`。

两种方式都会把这台机器上装的所有东西换到这个版本，设置和数据保持原样：

- 服务：替换程序（和安装时一样检查签名），重启服务；
- 容器：用这个版本的镜像重新创建；镜像下载不到时什么都不改，并给出提示（退出码 1）。

重新运行最初的安装命令也会升级，但设置会按它的参数重新写一遍。

手动建的容器：`docker pull` 新镜像，`docker rm -f` 删掉容器，再运行同一行；用 compose 时 `docker compose pull && docker compose up -d`。数据在卷里，会保留。

先更新平台，再更新中转服务器。

## 备份

所有数据都在 `/var/lib/ycode-platform`（容器：卷 `ycode-platform`，容器里的 `/data`）：

| 文件 | 内容 | 丢了会怎样 |
|---|---|---|
| `keys.json` | 平台的密钥和签名的服务器列表 | 所有电脑和设备都要重新导入平台：**一定要备份** |
| `state.json` | 账号、电脑、设备、套餐、中转服务器、设置 | 原子写入，随时可以复制 |
| `calls.jsonl`、`audit.jsonl` | 呼叫记录、控制台的审计日志 | 只是历史 |
| `acme/` | Let's Encrypt 证书 | 会自动重新申请 |

```sh
tar czf ycode-platform-$(date +%F).tgz -C /var/lib ycode-platform                                   # 服务
docker run --rm -v ycode-platform:/data -v "$PWD":/b alpine tar czf /b/ycode-platform-$(date +%F).tgz -C /data .   # 容器
```

恢复：

1. 用同样的地址装好平台；
2. 停掉它：`systemctl stop ycode-platform`，或 `docker stop ycode-platform`；
3. 把文件放回去（服务：属于 `ycode-platform`，权限 0700）；
4. 再启动。

## 卸载

在向导里选**卸载**，或者用 `--uninstall`（平台）、`relay --uninstall`（中转服务器）。

- **服务**：删除单元和它的设置文件；两个服务都没有了才删程序。
- **容器**：删除容器和它的脚本、设置。

数据会保留：确定不要了，再自己删 `/var/lib/ycode-platform` 或卷（`docker volume rm ycode-platform`）。

## 出问题时

| 现象 | 看哪里 |
|---|---|
| 服务起不来 | `systemctl status ycode-platform`，`journalctl -u ycode-platform -n 100`（容器：`docker logs ycode-platform`） |
| 起来了没有 | `curl -k https://127.0.0.1/healthz`；在代理后面时先 `curl http://172.17.0.1:8080/healthz`（或 `127.0.0.1`），再 `curl https://plat.example.com/healthz` |
| Let's Encrypt 申请失败 | 域名是否解析到这里（`dig +short plat.example.com`）；公网能否访问 TCP 443；日志会写原因 |
| 在 WAF 后面 YCode 连不上 | 检查 WebSocket：`curl -i -H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Version: 13' -H 'Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==' https://plat.example.com/sig` 必须返回 `101`；返回验证页或 `403` 说明 WAF 拦了 YCode 的路径（放行它们） |
| 平台看到的是代理的地址 | `curl https://plat.example.com/api/whoami` 显示的是代理：代理要设置 `X-Forwarded-For`，`--trust-proxy` 要包含它的地址，除非是本机自己的地址（`--behind-proxy` 时信任：回环、Docker 网桥、公网 IP）；平台在容器里、代理在容器外时，`--trust-proxy` 要包含 Docker 网桥 |
| 中转服务器加入不了 | 看它的日志（`journalctl -u ycode-relay`、`docker logs ycode-relay`）：令牌是不是最新的（新令牌会让旧的作废）；`--control` 是平台地址加 `/node`；时钟是否准确 |
| 会话走 WS 中转而不是 UDP | 某处挡了 UDP 3478（防火墙、安全组、客户端的网络）；YCode 状态栏的卡片会写原因 |
| YCode 的日志里是 `nat: udp=0` | 电脑的 NAT 探测在 UDP 3478 上没有回应：防火墙或安全组，或者平台用了 `--udp -`（没有 UDP 中转就不探测） |
| YCode 提示平台变了 | 这个地址现在给的是另一个平台（另一个 `keys.json`）：可能重装时没有恢复备份，或者那不是你的服务器 |
