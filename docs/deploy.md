# Deploying the platform and relay servers

[中文](deploy.zh-CN.md)

A YCode platform is one program, `ycode-platform`. It does two jobs:

- **The platform** (`serve`): accounts, the web pages and the console, signaling for YCode's remote, and a UDP
  relay and a WebSocket relay of its own.
- **A relay server** (`relay`): more relays on other machines, in other regions. It joins a platform with a token
  from the console. It keeps no data: the platform tells it what to relay.

Each can run as a **Linux service** (systemd; the program in `/usr/local/bin`) or as a **Docker container** (the
images on GHCR). The installer does either.

Sessions are end-to-end encrypted between the two YCode computers (Noise). A relay only forwards bytes it cannot
read, whatever its certificate.

## What you need

| | The platform | A relay server |
|---|---|---|
| System | Linux (amd64 or arm64) with systemd, or with Docker (the installer can install Docker) | the same |
| Ports | TCP 443 (web, signaling, the WS relay), UDP 3478 (the UDP relay, the NAT probe), UDP 3479 (the NAT probe's second port) | TCP 443, UDP 3478 (any others will do) |
| A name | a domain pointing at it (for a Let's Encrypt certificate), or a reverse proxy in front (of any kind), or your own certificate; an IP and a self-signed certificate for a test | an IP or a name, no certificate needed |

Open the ports in the firewall and in your cloud provider's security group:

```sh
ufw allow 443/tcp && ufw allow 3478/udp && ufw allow 3479/udp          # Ubuntu, Debian with ufw
firewall-cmd --permanent --add-port=443/tcp --add-port=3478/udp --add-port=3479/udp && firewall-cmd --reload   # RHEL, Fedora
```

(A relay server needs only TCP 443 and UDP 3478.)

**A relay server on another public IP completes the NAT probe.** A computer measures its NAT against three
addresses: the platform's UDP 3478 and 3479, and UDP 3478 of a relay server whose public IP is not the platform's.
Without one, a computer whose router keeps one mapping for both of the platform's ports cannot tell an easy NAT
(endpoint-independent) from a harder one, so it is treated as hard and fewer calls go direct. With one (any relay
server you run elsewhere; it needs no extra port, but its UDP 3478 must be reachable from the internet), computers
get their full profile: the platform gives each computer one such relay server (spread over them if you have
several) and tells the online computers within 30 seconds when one joins or goes away. The platform sends a relay
server only the day's probe keys, never its secrets. Keep the relay server's clock right (NTP, as systemd's
timesyncd does by default): it ignores probes more than 60 seconds off its own time.

When UDP 3478 is blocked YCode still works: sessions move to the WebSocket relay on TCP 443. UDP is faster. YCode
computers measure their NAT against UDP 3478 and 3479 when they log in (whether UDP works, and how their router maps
ports: what direct connections will need); with 3479 blocked they still find UDP, not the rest.

## The guided installer

On the server, as root:

```sh
curl -fsSL https://github.com/yaibest/ycode-platform/releases/latest/download/install.sh | sudo sh
```

With no options on a terminal, it is a wizard:

1. **The language**: English or 中文 (guessed from `LANG`; `--lang zh|en` sets it).
2. **What is on this machine**: the platform and the relay server, each not installed, a service, or a container;
   the version or image; running or stopped.
3. **What to do**: install the platform, install a relay server, update, or uninstall.
4. **How to install it**: a Linux service or a Docker container. Without systemd only Docker is offered. Without
   Docker it offers to install Docker (the official script, `get.docker.com`) once you confirm.
5. **The settings, one step at a time.** Each answer is checked as it is typed: host names, ports, files, the
   token, IP addresses. It warns when a port is taken by another program.
6. **A summary to confirm.** Nothing changes before you say yes.

The answers are read from the terminal (`/dev/tty`), so `curl | sh` works. With options, nothing is asked (see
[Without questions](#without-questions)). `--interactive` asks even with options given.

The installer checks every download of the program: `SHA256SUMS` is signed with the release key (Ed25519, checked
by `openssl`), and each file must match it. Containers use the images of the same release
(`ghcr.io/yaibest/ycode-platform:X.Y.Z`, `ghcr.io/yaibest/ycode-relay:X.Y.Z`).

What it installs:

| | As a service | As a container |
|---|---|---|
| the program | `/usr/local/bin/ycode-platform` | the image |
| the data (keys, accounts, call records) | `/var/lib/ycode-platform`, 0700, the system user `ycode-platform` | the Docker volume `ycode-platform` (a relay server keeps none) |
| the settings | `/etc/ycode-platform/ycode-platform.env`, `ycode-relay.env` (0640: a relay's token is in it) | `/etc/ycode-platform/ycode-platform.docker.env`, `ycode-relay.docker.env` (0600) |
| how it runs | systemd units `ycode-platform`, `ycode-relay` | containers `ycode-platform`, `ycode-relay` (restart unless stopped), made by `/etc/ycode-platform/<name>-docker.sh` |

### Installing the platform

The wizard asks:

1. **A service or a container.**
2. **How it is reached.**
   - *My domain, a certificate from Let's Encrypt*: the domain must already point at this server, and TCP 443 must
     be reachable from the internet (Let's Encrypt checks on that port: `tls-alpn-01`, no port 80 needed). The
     certificate renews itself.
   - *Behind a reverse proxy*: any kind (nginx, Caddy, Traefik, a WAF, a load balancer, a CDN). It has the
     certificate and gives HTTPS; the platform listens in plain HTTP on a local port (8080 by default). When nginx
     is installed on this machine, the wizard offers to write its site. See
     [Behind a reverse proxy](#behind-a-reverse-proxy).
   - *My own certificate files*: a PEM certificate (the full chain) and its key. They are copied into the data
     folder (a container: `/etc/ycode-platform/tls`, mounted read-only).
   - *A test: a self-signed certificate*: an IP address is enough. Browsers warn; YCode takes it by the platform's
     link (printed at the end).
3. **The address and the ports**: TCP 443, UDP 3478 and 3479 by default. Behind a proxy: the public name and HTTPS port,
   the local port, and whether the proxy is on this machine.
4. **The platform's name** (shown in YCode) and **the first administrator's email**. Its password is printed once,
   at the end. When the machine already has a platform, its keys and accounts are kept and no administrator is
   made.
5. **Who may sign up** on the web pages: by invitation (the default), open, or off. The console can change it
   later.

At the end it prints the web address, the administrator's password, and what to enter in YCode. On the computer
to be reached (the host): **Settings › Devices & remote › This computer as a host › the platform**, its address.
YCode fetches `/.well-known/ycode-platform.json` from it, shows the platform's name and fingerprint, and asks before
using it. With a self-signed certificate the installer prints the platform's link instead, to paste there. Then
the host makes a share code or a pairing link on the same page. A device connects with it: **Connect to remote… ›
Platform**.

**Keep a copy of the data somewhere offline**, `keys.json` above all ([Backups](#backups)). It is the platform's
identity: with a new one, every computer and device has to import the platform again.

### Installing a relay server

First, in the platform's console: **Relay servers › Add**. Give it a name, a region (a label, such as `hk` or
`us-west`), and the plans whose sessions may use it. The console shows the join token once, inside two lines: one
for Linux, one for Docker.

Then, on the relay server, either paste one of the console's lines as it is:

```sh
curl -fsSL https://plat.example.com/install.sh | sudo sh -s -- relay --token ID.SECRET --region hk
```

or run the wizard and choose **Install a relay server**. It asks:

1. **A service or a container.**
2. **The platform**: its address, or paste either of the console's lines whole (the token, the region and the
   platform's address are taken from it). It checks that the platform answers.
3. **The join token**, if it was not in the line. It is not shown as you type, and it goes into the settings file,
   never onto a command line.
4. **This server's public IP or name**, as devices reach it. The platform says what IP it sees, and that is the
   suggestion.
5. **The region** and **the ports**.

It waits for the relay to join the platform and says so. In the console, the relay server is then online, with
its load. A call's relays go to a relay server of the billed account's plan: the one the account chose (**Settings ›
Devices & remote › Relay nodes** in YCode), else the nearest by what the called computer measured (YCode hosts probe
the relay servers every 10 minutes), then the one with the most room.

The platform relays calls itself too, and is managed like a relay server: **Servers › This server › Edit**. **On**: it
is chosen like the relay servers; **fallback only**: only when no relay server can take a call (offline, full, not in
the plan); **off**: never, and a call no relay server can take goes on by hole punching only. It also has the plans
that may use it, a capacity (allocations, two a call; full, it takes no more) and a region. New calls follow at once;
the sessions on it keep their relays, and its UDP 3478 stays open for the NAT probe whatever the mode. Until it is set
there, `--relay-capacity` decides (above 0: on with that capacity; 0: fallback only). With relay servers to carry
the sessions, fallback only or off keeps the platform's bandwidth for signaling.

A relay server connects to the platform's `/node` over WebSocket, so it works when the platform is behind a WAF
too. Its own ports (TCP 443, UDP 3478) are reached by devices directly: don't put a relay server behind a WAF. On a
public IP other than the platform's, its UDP 3478 also answers the computers' NAT probes (the third address, above);
a relay server disabled in the console is not used for that.

"Install command again" in the console makes a new token. The old one stops working at once, and a connected relay
server is let go. Run the new line on that machine; it installs over the old one.

### Without questions

The same script takes options. Nothing is asked when options are given (CI, Ansible, cloud-init):

```sh
# the platform, a certificate from Let's Encrypt
... | sudo sh -s -- --domain plat.example.com --admin you@example.com [--name "My platform"]
# behind a reverse proxy on this machine: plain HTTP on 172.17.0.1:8080 (Docker's bridge; 127.0.0.1 without Docker)
... | sudo sh -s -- --public plat.example.com --behind-proxy --admin you@example.com
#   the proxy on another machine: --bind 0.0.0.0 --trust-proxy 10.0.0.5        another local port: --listen-port 9000
#   this machine's nginx too: --nginx --cert fullchain.pem --key privkey.pem   (nginx's certificate)
# your own certificate
... | sudo sh -s -- --public plat.example.com --cert fullchain.pem --key privkey.pem --admin you@example.com
# more options for `serve`
... | sudo sh -s -- --domain plat.example.com --serve-args "--signup open --relay-capacity 0"   # (the platform's own relay: fallback only until the console sets it)
# a relay server
... | sudo sh -s -- relay --token ID.SECRET --control wss://plat.example.com/node [--public 203.0.113.7] [--region hk]
# as a container instead of a service: add --docker (Docker must be installed)
... | sudo sh -s -- --docker --domain plat.example.com --admin you@example.com
# update what is installed (the platform, a relay server, or both; services and containers), or remove one
... | sudo sh -s -- --update
... | sudo sh -s -- --uninstall            # the platform;  relay --uninstall: the relay server
```

`--port` and `--udp-port` are the public ports. `--image-tag` and `--image-repo` pick other images. `--help` lists
all the options.

## Logging in with GitHub

In the console, Registration › Ways to log in: copy the authorization callback URL, make an OAuth app on GitHub
(Settings › Developer settings › OAuth Apps) with it, and paste its Client ID and a client secret. New accounts
made with GitHub follow the sign-up rules (off, invite, open; the e-mail domains; approval; the default plan).
Users link GitHub to an existing account under Security.

To allow only GitHub, turn off the sign-up with a password and the login with a password. The second needs GitHub
set up and linked to your own admin account first, so you cannot lock yourself out. YCode then logs in with a claim
code from the web page (Add a computer). Behind a proxy, the callback is built from `X-Forwarded-Proto` and the
Host header: make sure the address shown is the public one.

## Behind a reverse proxy

Any reverse proxy can be in front: nginx, Caddy, Traefik, HAProxy, a WAF, a cloud load balancer, a CDN. The
platform only needs it to do a few things. The proxy has the certificate and serves HTTPS on 443, and forwards
everything to the platform's local port in plain HTTP, WebSocket upgrades included: `/sig` (signaling), `/relay`
(the WS relay), `/node` (relay servers). UDP 3478 and 3479 go to the platform directly, never through the proxy.

What the platform does behind one (`serve --behind-proxy`):

- It listens in plain HTTP, and the URLs it gives YCode stay `wss://` on the public port.
- It believes `X-Forwarded-For` only from the proxies named by `--trust-proxy` (`YCP_TRUST_PROXY`). From those, the
  client is the rightmost address that is not a proxy of yours. Anything a client writes into the header itself is
  further left and ignored. Without a trusted proxy every client would look like the proxy: limits per IP would
  count everyone together, and relay servers could not tell their address. This machine's own addresses are
  believed too, named or not: a proxy here may connect from any of them (a WAF in the host's network reaching
  `172.17.0.1:8080` comes from the server's public IP).
- Where it listens, the wizard asks where the proxy runs:
  - **On this machine, with Docker here**: on Docker's bridge address, `172.17.0.1:8080` (the address `docker0`
    has: `172.17.0.1` unless Docker was set up otherwise). The upstream is `http://172.17.0.1:8080` for every kind of
    proxy. A program on this machine reaches that address, and so does a container on any Docker network: a proxy
    in a container (a WAF, Nginx Proxy Manager, Traefik, ...) cannot use `127.0.0.1`, which is the container's own.
    The internet does not reach it. It trusts `127.0.0.1` and Docker's networks (`172.16.0.0/12`, plus any Docker
    network here in `192.168.x` or `10.x`): a proxy in a container connects from its own network's address. The
    service starts after Docker (the address is Docker's); a container uses the host's network and listens there
    itself.
  - **On this machine, no Docker**: `127.0.0.1:8080`, trusting `127.0.0.1`.
  - **On another machine**: `--bind 0.0.0.0 --trust-proxy <its IP>`. Then firewall the local port so only the proxy
    reaches it.
  - **Your own**: the address to listen on and the proxies to believe.
- **ufw**: its deny-incoming also stops a container reaching this machine. When ufw is on, the installer offers to
  allow Docker's networks to that one port (`ufw allow from 172.16.0.0/12 to 172.17.0.1 port 8080 proto tcp`), and
  an uninstall removes the rule again.
- Without questions: `--behind-proxy` listens on Docker's bridge when there is one, else on `127.0.0.1`;
  `--bind ADDRESS` (or `--bind docker0`) and `--trust-proxy LIST` say otherwise.

### What the proxy must do

The installer prints this list with your addresses filled in:

1. **A site** for your domain with its certificate (HTTPS), everything forwarded to the platform: `http://172.17.0.1:8080`
   (or `http://127.0.0.1:8080` on a machine without Docker; the installer prints the one it chose).
2. **WebSocket upgrades passed** and kept open: an idle timeout of an hour, not a minute.
3. **The client's address in `X-Forwarded-For`.**
4. **If the proxy also protects** (a WAF, bot checks, challenges, rate limits, a CDN's security rules): let these
   paths through. They are YCode's and relay servers' encrypted WebSocket and API calls; they are not browsers, so
   they cannot answer a challenge:
   `/sig`, `/relay`, `/node`, `/.well-known/ycode-platform.json`, `/api/link/`, `/api/whoami`, `/install.sh`,
   `/install/`, `/healthz`. The web pages (`/`, `/app`, `/admin` and the rest of `/api/`) can keep their protection.
5. **UDP 3478 and 3479** to this machine directly: a reverse proxy does not carry them.

**After installing, the wizard checks it from outside**, the way YCode and a browser reach it:

- the web page;
- the config YCode fetches;
- a WebSocket upgrade on `/sig` (it must answer `101`);
- whether the client's address comes through.

First it asks the platform at its upstream address from this machine, so a failure is told apart: the platform, or
the proxy. Set the proxy up, then press Enter to check (`s` skips). Each check that fails says what to look at.
From the server itself, a containerized proxy may see the request after Docker's address translation, so the
client's address can show a local one there. Then open `https://your-domain/api/whoami` on another computer: it
must show that computer's public IP.

### Examples

**nginx.** When nginx is installed on this machine and the proxy is local, the wizard offers to write its site
(or `--nginx --cert C --key K` without questions). It writes `/etc/nginx/conf.d/ycode-platform.conf` (or
`sites-available` plus a link), backing up a file already there. It checks the file with `nginx -t` before a
reload; if nginx refuses it, the file is set aside as `.failed` and nothing else in nginx changes. Then it checks
through it at once. The site, to write yourself as well (`proxy_pass` to where the platform listens: `172.17.0.1`
with Docker here, `127.0.0.1` without):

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

**Caddy** (it passes WebSocket and sets `X-Forwarded-For` by itself):

```
plat.example.com {
    reverse_proxy 172.17.0.1:8080
}
```

**A WAF with a console** (often running in Docker on the same machine): add the site and its certificate, set
the upstream to `http://172.17.0.1:8080`, turn WebSocket on with a long timeout, and add an allow rule for the paths
in step 4.

**A CDN** (such as Cloudflare): trust its address ranges with `--trust-proxy`, or put a proxy of yours in between.
Keep UDP 3478 and 3479 on an address the CDN does not proxy.

## With Docker

The images are on GHCR, for linux/amd64 and linux/arm64:

- `ghcr.io/yaibest/ycode-platform`: the platform;
- `ghcr.io/yaibest/ycode-relay`: a relay server.

Tags: `X.Y.Z`, `X.Y` and `latest` for releases; `main` for the newest build of the main branch.

The installer makes the containers for you (choose *Docker container*, or `--docker`). To run them by hand, the
platform:

```sh
docker run -d --name ycode-platform --restart unless-stopped -v ycode-platform:/data \
    -p 443:443 -p 3478:3478/udp -p 3479:3479/udp -e YCP_DOMAIN=plat.example.com -e YCP_ADMIN=you@example.com \
    ghcr.io/yaibest/ycode-platform:latest
docker logs ycode-platform        # the first administrator's password, once
```

Behind a proxy on this machine (the host's network, listening on Docker's bridge address):

```sh
docker run -d --name ycode-platform --restart unless-stopped -v ycode-platform:/data --network host \
    -e YCP_PUBLIC=plat.example.com -e YCP_BEHIND_PROXY=1 -e YCP_TRUST_PROXY=127.0.0.1,::1,172.16.0.0/12 \
    -e YCP_ADMIN=you@example.com ghcr.io/yaibest/ycode-platform:latest \
    serve --data /data --listen 172.17.0.1:8080 --udp :3478 --probe-udp :3479
```

`compose.yaml` in the repository is the first one. The settings come from the environment:

| Variable | Meaning |
|---|---|
| `YCP_DOMAIN` | a certificate from Let's Encrypt for this name |
| `YCP_PUBLIC` | the public name or IP, when not `YCP_DOMAIN` |
| `YCP_BEHIND_PROXY=1` | behind a TLS-terminating WAF or proxy: plain HTTP, the URLs stay `wss://`; this machine's own addresses count as proxies |
| `YCP_TRUST_PROXY` | the proxies whose `X-Forwarded-For` names the client (IPs or CIDRs, comma-separated) |
| `YCP_PROBE_UDP` | the NAT probe's second port (default `:3479`; published under the same number; `-` none) |
| `YCP_DEV_TLS=1` | a self-signed certificate (a test) |
| `YCP_NO_TLS=1` | plain `ws://` everywhere (a test) |
| `YCP_ADMIN` | the first administrator (with no account yet) |
| `YCP_ACME_EMAIL` | the Let's Encrypt account's contact |
| `YCP_IMAGE` | the relay image the console's Docker line names (by default the relay image of the platform's own version) |

A relay server: the console's Docker line, with this server's public address filled in:

```sh
docker run -d --name ycode-relay --restart unless-stopped -p 443:443 -p 3478:3478/udp \
    -e YCP_JOIN=ID.SECRET -e YCP_CONTROL=wss://plat.example.com/node -e YCP_PUBLIC=203.0.113.7 -e YCP_REGION=hk \
    ghcr.io/yaibest/ycode-relay:latest relay --dev-tls
```

## Updating

- **The wizard**: run the install line again and choose **Update**.
- **Without questions**: `... | sudo sh -s -- --update`.

Either way, everything installed on the machine moves to this release, and the settings and data stay as they
were:

- a service: the program is replaced (checked like an install) and the service restarted;
- a container: it is made again on this release's image; when the image cannot be downloaded, nothing changes and it
  says so (exit status 1).

Running the original install line again also upgrades, but it sets the settings again from its options.

Containers you made by hand: `docker pull` the new image, `docker rm -f` the container and run the same line again;
with compose, `docker compose pull && docker compose up -d`. The data is in the volume, so it is kept.

Update the platform first, then its relay servers.

## Backups

Everything is in `/var/lib/ycode-platform` (a container: the volume `ycode-platform`, `/data` inside):

| File | What | Lost? |
|---|---|---|
| `keys.json` | the platform's keys and its signed server list | every computer and device must import the platform again: **back it up** |
| `state.json` | accounts, computers, devices, plans, relay servers, settings | written atomically: copy it any time |
| `calls.jsonl`, `audit.jsonl` | call records, the console's audit log | history only |
| `acme/` | the Let's Encrypt certificate | made again on its own |

```sh
tar czf ycode-platform-$(date +%F).tgz -C /var/lib ycode-platform                                   # a service
docker run --rm -v ycode-platform:/data -v "$PWD":/b alpine tar czf /b/ycode-platform-$(date +%F).tgz -C /data .   # a container
```

To restore: install the platform with the same address, stop it (`systemctl stop ycode-platform`, or
`docker stop ycode-platform`), put the files back (a service: owned by `ycode-platform`, 0700), and start it again.

## Uninstalling

Run the wizard and choose **Uninstall**, or use `--uninstall` (the platform) or `relay --uninstall` (a relay
server).

- **A service**: the unit and its settings file are removed. The program is removed too once neither service is
  left.
- **A container**: the container and its script and settings are removed.

The data stays: delete `/var/lib/ycode-platform` or the volume yourself (`docker volume rm ycode-platform`) if you
mean to.

## When something is wrong

| What you see | Look at |
|---|---|
| the service does not start | `systemctl status ycode-platform`, `journalctl -u ycode-platform -n 100` (a container: `docker logs ycode-platform`) |
| is it up? | `curl -k https://127.0.0.1/healthz`; behind a proxy `curl http://172.17.0.1:8080/healthz` (or `127.0.0.1`), then `curl https://plat.example.com/healthz` |
| Let's Encrypt fails | the domain points here (`dig +short plat.example.com`); TCP 443 is reachable from outside; the log says why |
| behind a WAF: YCode cannot connect | the WebSocket check: `curl -i -H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Version: 13' -H 'Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==' https://plat.example.com/sig` must answer `101`; a challenge page or `403` means the WAF blocks YCode's paths (allow them) |
| the platform sees the proxy's address | `curl https://plat.example.com/api/whoami` shows the proxy: it must set `X-Forwarded-For`, and `--trust-proxy` must name its address unless it is one of this machine's own (with `--behind-proxy` they are believed: loopback, Docker's bridge, the public IP); a platform in a container behind a proxy outside it: Docker's bridge in `--trust-proxy` |
| a relay server does not join | its log (`journalctl -u ycode-relay`, `docker logs ycode-relay`): the token is the newest one (a new one voids the old); `--control` is the platform's address with `/node`; the clocks are right |
| sessions are on the WS relay, not UDP | UDP 3478 is blocked somewhere (the firewall, the security group, the client's network); YCode's status bar card says why |
| YCode's log says `nat: udp=0` | the computer's NAT probe got no answer on UDP 3478: the firewall or the security group, or the platform runs with `--udp -` (no UDP relay: no probe) |
| YCode says the platform changed | the address now gives another platform (another `keys.json`): it was reinstalled without the backup, or it is not your server |
