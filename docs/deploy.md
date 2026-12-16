# Deploying the platform and relay servers

[中文](deploy.zh-CN.md)

A YCode platform is one program, `ycode-platform`. It does two jobs:

- **The platform** (`serve`): accounts, the web pages and the console, signaling for YCode's remote, and a UDP
  relay and a WebSocket relay of its own.
- **A relay server** (`relay`): more relays on other machines, in other regions. It joins a platform with a token
  from the console. It keeps no data: the platform tells it what to relay.

Sessions are end-to-end encrypted between the two YCode computers (Noise). A relay only forwards bytes it cannot
read, whatever its certificate.

## What you need

| | The platform | A relay server |
|---|---|---|
| System | Linux with systemd (amd64 or arm64), or Docker | the same |
| Ports | TCP 443 (web, signaling, the WS relay), UDP 3478 (the UDP relay) | TCP 443, UDP 3478 |
| A name | a domain pointing at it (for a Let's Encrypt certificate), or a reverse proxy, or your own certificate; an IP and a self-signed certificate for a test | an IP or a name, no certificate needed |

Open the ports in the firewall and in your cloud provider's security group:

```sh
ufw allow 443/tcp && ufw allow 3478/udp                      # Ubuntu, Debian with ufw
firewall-cmd --permanent --add-port=443/tcp --add-port=3478/udp && firewall-cmd --reload   # RHEL, Fedora
```

When UDP 3478 is blocked YCode still works: sessions move to the WebSocket relay on TCP 443. UDP is faster.

## The guided installer

On the server, as root:

```sh
curl -fsSL https://github.com/yaibest/ycode-platform/releases/latest/download/install.sh | sudo sh
```

With no options on a terminal, it is a wizard:

1. **The language**: English or 中文 (guessed from `LANG`; `--lang zh|en` sets it).
2. **What is on this machine**: the platform and the relay server, installed or not, their version, running or
   stopped.
3. **What to do**: install the platform, install a relay server, update, or uninstall.
4. **The settings, one step at a time.** Each answer is checked as it is typed: host names, ports, files, the
   token. It warns when a port is taken by another program.
5. **A summary to confirm.** Nothing changes before you say yes.

The answers are read from the terminal (`/dev/tty`), so `curl | sh` works. With options, nothing is asked (see
[Without questions](#without-questions)). `--interactive` asks even with options given.

The installer checks every download: `SHA256SUMS` is signed with the release key (Ed25519, checked by `openssl`),
and each file must match it. It installs:

| What | Where |
|---|---|
| the program | `/usr/local/bin/ycode-platform` |
| the data (keys, accounts, call records) | `/var/lib/ycode-platform`, 0700, owned by the system user `ycode-platform` |
| the settings | `/etc/ycode-platform/ycode-platform.env` and `ycode-relay.env` (0640: the relay's token is in it) |
| the services | systemd units `ycode-platform` and `ycode-relay` |

### Installing the platform

The wizard asks:

1. **How it is reached.**
   - *My domain, a certificate from Let's Encrypt*: the domain must already point at this server, and TCP 443 must
     be reachable from the internet (Let's Encrypt checks on that port: `tls-alpn-01`, no port 80 needed). The
     certificate renews itself.
   - *Behind my reverse proxy*: the proxy gives HTTPS, and the platform listens on a local port (8080 by default)
     in plain HTTP. See [Behind a reverse proxy](#behind-a-reverse-proxy).
   - *My own certificate files*: a PEM certificate (the full chain) and its key. They are copied into the data
     folder.
   - *A test: a self-signed certificate*: an IP address is enough. Browsers warn; YCode takes it by the platform's
     link (printed at the end).
2. **The address and the ports**: TCP 443 and UDP 3478 by default.
3. **The platform's name** (shown in YCode) and **the first administrator's email**. Its password is printed once,
   at the end. When the machine already has a platform, its keys and accounts are kept and no administrator is
   made.
4. **Who may sign up** on the web pages: by invitation (the default), open, or off. The console can change it
   later.

At the end it prints the web address, the administrator's password, and what to enter in YCode. On the computer
to be reached (the host): **Settings › Devices & remote › This computer as a host › the platform**, its address.
YCode fetches `/.well-known/ycode-platform.json` from it, shows the platform's name and fingerprint, and asks before
using it. With a self-signed certificate the installer prints the platform's link instead, to paste there. Then
the host makes a share code or a pairing link on the same page. A device connects with it: **Connect to remote… ›
Platform**.

**Keep a copy of `/var/lib/ycode-platform/keys.json` somewhere offline.** It is the platform's identity: with a new
one, every computer and device has to import the platform again.

### Installing a relay server

First, in the platform's console: **Relay servers › Add**. Give it a name, a region (a label, such as `hk` or
`us-west`), and the plans whose sessions may use it. The console shows the join token once, inside two lines: one
for Linux, one for Docker.

Then, on the relay server, either paste the console's Linux line as it is:

```sh
curl -fsSL https://plat.example.com/install.sh | sudo sh -s -- relay --token ID.SECRET --region hk
```

or run the wizard and choose **Install a relay server**. It asks:

1. **The platform**: its address, or paste the console's whole line (the token and the region are taken from it).
   It checks that the platform answers.
2. **The join token**, if it was not in the line. It is not shown as you type, and it goes into
   `/etc/ycode-platform/ycode-relay.env`, never onto a command line.
3. **This server's public IP or name**, as devices reach it. The platform says what IP it sees, and that is the
   suggestion.
4. **The region** and **the ports**.

It waits for the relay to join the platform and says so. In the console, the relay server is then online, with
its load. A call's relays go to a relay server of the billed account's plan: the one the account chose (**Settings ›
Devices & remote › Relay nodes** in YCode), else the nearest by what the called computer measured (YCode hosts probe
the relay servers every 10 minutes), then the one with the most room.

"Install command again" in the console makes a new token. The old one stops working at once, and a connected relay
server is let go. Run the new line on that machine; it installs over the old service.

### Without questions

The same script takes options. Nothing is asked when options are given (CI, Ansible, cloud-init):

```sh
# the platform, a certificate from Let's Encrypt
... | sudo sh -s -- --domain plat.example.com --admin you@example.com [--name "My platform"]
# behind a TLS proxy: the public name and port, the local port
... | sudo sh -s -- --public plat.example.com --no-tls --port 443 --listen-port 8080 --admin you@example.com
# your own certificate
... | sudo sh -s -- --public plat.example.com --cert fullchain.pem --key privkey.pem --admin you@example.com
# more options for `serve`
... | sudo sh -s -- --domain plat.example.com --serve-args "--signup open --relay-capacity 0"
# a relay server
... | sudo sh -s -- relay --token ID.SECRET --control wss://plat.example.com/node [--public 203.0.113.7] [--region hk]
# update what is installed (the platform, a relay server, or both), or remove one
... | sudo sh -s -- --update
... | sudo sh -s -- --uninstall            # the platform;  relay --uninstall: the relay server
```

`--port` and `--udp-port` are the public ports. `--help` lists them all.

## With Docker

The images are on GHCR, for linux/amd64 and linux/arm64:

- `ghcr.io/yaibest/ycode-platform`: the platform;
- `ghcr.io/yaibest/ycode-relay`: a relay server.

Tags: `X.Y.Z`, `X.Y` and `latest` for releases; `main` for the newest build of the main branch.

The platform:

```sh
docker run -d --name ycode-platform --restart unless-stopped -v ycode-platform:/data \
    -p 443:443 -p 3478:3478/udp -e YCP_DOMAIN=plat.example.com -e YCP_ADMIN=you@example.com \
    ghcr.io/yaibest/ycode-platform:latest
docker logs ycode-platform        # the first administrator's password, once
```

`compose.yaml` in the repository is the same. The settings come from the environment:

| Variable | Meaning |
|---|---|
| `YCP_DOMAIN` | a certificate from Let's Encrypt for this name |
| `YCP_PUBLIC` | the public name or IP, when not `YCP_DOMAIN` |
| `YCP_NO_TLS=1` | plain HTTP behind a TLS proxy |
| `YCP_DEV_TLS=1` | a self-signed certificate (a test) |
| `YCP_ADMIN` | the first administrator (with no account yet) |
| `YCP_ACME_EMAIL` | the Let's Encrypt account's contact |
| `YCP_IMAGE` | the relay image the console's Docker line names (by default the relay image of the platform's own version) |

A relay server: the console's Docker line, with this server's public address filled in:

```sh
docker run -d --name ycode-relay --restart unless-stopped -p 443:443 -p 3478:3478/udp \
    -e YCP_JOIN=ID.SECRET -e YCP_CONTROL=wss://plat.example.com/node -e YCP_PUBLIC=203.0.113.7 -e YCP_REGION=hk \
    ghcr.io/yaibest/ycode-relay:latest relay --dev-tls
```

Updating:

```sh
docker pull ghcr.io/yaibest/ycode-platform:latest && docker rm -f ycode-platform && docker run ...   # the same line
docker compose pull && docker compose up -d                                                         # with compose
```

The data is in the volume, so it is kept.

## Behind a reverse proxy

The proxy gives HTTPS on 443 and forwards everything to the platform's local port, WebSocket upgrades included
(`/sig`: signaling, `/relay`: the WS relay, `/node`: relay servers). The connections are long-lived, so don't time
them out after a minute. UDP 3478 goes straight to the platform, not through the proxy.

Install with *Behind my reverse proxy* in the wizard, or `--public plat.example.com --no-tls --port 443
--listen-port 8080`.

Caddy:

```
plat.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

nginx:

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

Behind a proxy the platform sees the proxy's address, not the clients'. Limits per IP then count everyone together,
and a relay server installed against it cannot tell its own public IP: give it `--public`.

## Updating

- **The wizard**: run the install line again and choose **Update**.
- **Without questions**: `... | sudo sh -s -- --update`.

Either way the program is replaced (checked like an install) and the installed services are restarted on it. Their
settings and the data stay as they were. Running the original install line again also upgrades, but it sets the
settings again from its options.

Update the platform first, then its relay servers.

## Backups

Everything is in `/var/lib/ycode-platform` (`/data` in the container):

| File | What | Lost? |
|---|---|---|
| `keys.json` | the platform's keys and its signed server list | every computer and device must import the platform again: **back it up** |
| `state.json` | accounts, computers, devices, plans, relay servers, settings | written atomically: copy it any time |
| `calls.jsonl`, `audit.jsonl` | call records, the console's audit log | history only |
| `acme/` | the Let's Encrypt certificate | made again on its own |

```sh
tar czf ycode-platform-$(date +%F).tgz -C /var/lib ycode-platform
```

To restore: install the platform with the same address, stop it (`systemctl stop ycode-platform`), put the folder
back (owned by `ycode-platform`, 0700), and start it again.

## Uninstalling

Run the wizard and choose **Uninstall**, or use `--uninstall` (the platform) or `relay --uninstall` (a relay
server). The service and its settings file are removed. The program is removed too once neither service is left.
The data in `/var/lib/ycode-platform` is kept: delete it yourself if you mean to.

## When something is wrong

| What you see | Look at |
|---|---|
| the service does not start | `systemctl status ycode-platform`, `journalctl -u ycode-platform -n 100` |
| is it up? | `curl -k https://127.0.0.1/healthz` (with a domain: `curl https://plat.example.com/healthz`) |
| Let's Encrypt fails | the domain points here (`dig +short plat.example.com`); TCP 443 is reachable from outside; the log says why |
| a relay server does not join | `journalctl -u ycode-relay \| grep -i join`; the token is the newest one (a new one voids the old); `--control` is the platform's address with `/node`; the clocks are right |
| sessions are on the WS relay, not UDP | UDP 3478 is blocked somewhere (the firewall, the security group, the client's network); YCode's status bar card says why |
| YCode says the platform changed | the address now gives another platform (another `keys.json`): it was reinstalled without the backup, or it is not your server |
