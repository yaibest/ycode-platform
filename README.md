# ycode-platform

A self-hostable platform for libnpf 0.9.28 (MIT), the networking library
ycode's remote mode uses: hosts enrol and get a 9-digit number, devices call
them by number with a pairing password or a share code, and the session runs
end-to-end encrypted (Noise IK / CPace + AnLiu) over this server's relay. The
platform sees numbers, addresses, timing and byte counts; it never sees the
content, the session keys, the pairing passwords or share codes, and it signs
nothing that lets anyone into a host (no hosted trust).

One Go binary, no database: its state is JSON files in a data directory.
It also serves web pages: the users' (their computers, share codes, logins)
at `/` and the operators' console at `/admin` (see "The web pages").
Apache-2.0 (see `LICENSE`).

## Install (one line)

The full guide, the platform and relay servers, Docker, a reverse proxy, updates, backups and troubleshooting:
[`docs/deploy.md`](docs/deploy.md) ([中文](docs/deploy.zh-CN.md)).

Run with no options on a terminal, the script is a guided installer (English or 中文: what is installed here, then
install the platform or a relay server as a Linux service or a Docker container, update or uninstall; behind any
reverse proxy (what it must do printed, then checked from outside; this machine's nginx can have its site written);
each setting asked and checked, a summary to confirm):

```sh
curl -fsSL https://github.com/yaibest/ycode-platform/releases/latest/download/install.sh | sudo sh
```

Or without questions. On a Linux server with systemd, as root (a certificate of its own from Let's
Encrypt, renewed by itself: the name must already point at this server, TCP 443
open):

```sh
curl -fsSL https://github.com/yaibest/ycode-platform/releases/latest/download/install.sh | sudo sh -s -- --domain plat.example.com --admin you@example.com
```

It checks the release's signature (`SHA256SUMS` signed with Ed25519, the public
key in the script, checked by `openssl`) and every file against `SHA256SUMS`,
installs `/usr/local/bin/ycode-platform`, a system user, `/var/lib/ycode-platform`
(0700) and the `ycode-platform` systemd unit, makes the keys, the first
administrator (its password printed once) and prints the link for ycode. The
same line again upgrades. Other ways: `--public HOST --behind-proxy` (a TLS proxy in
front), `--public HOST --cert C.pem --key K.pem`, `--serve-args "..."` (more for
`serve`), `--uninstall` (the data is kept).

With Docker (`compose.yaml` the same):

```sh
docker run -d --name ycode-platform --restart unless-stopped -v ycode-platform:/data \
    -p 443:443 -p 3478:3478/udp -p 3479:3479/udp -e YCP_DOMAIN=plat.example.com -e YCP_ADMIN=you@example.com \
    ghcr.io/yaibest/ycode-platform:latest
docker logs ycode-platform        # the first administrator's password, once
```

The settings come by the environment: `YCP_DOMAIN`, `YCP_PUBLIC`, `YCP_ADMIN`,
`YCP_BEHIND_PROXY=1`, `YCP_TRUST_PROXY`, `YCP_PROBE_UDP`, `YCP_DEV_TLS=1`, `YCP_ACME_EMAIL`; a relay server's `YCP_JOIN`,
`YCP_CONTROL`, `YCP_PUBLIC`, `YCP_REGION`.

**Relay servers**: the console's "add relay server" gives two lines with the join
token ("install command again" gives new ones: a new token, the old one void at
once, a connected node let go; the same line on that machine installs over the
old service). The Linux one takes the script and the program from the platform itself
(`/install.sh`, `/install/`; its HTTPS is the trust, the checksums catch a broken
download), finds the machine's public address (`/api/whoami`) and installs the
`ycode-relay` unit, the token in `/etc/ycode-platform/ycode-relay.env` (0640, not
on a command line):

```sh
curl -fsSL https://plat.example.com/install.sh | sudo sh -s -- relay --token ID.SECRET
```

**Images** (linux/amd64 and linux/arm64, on GHCR): `ghcr.io/yaibest/ycode-platform`
(the platform) and `ghcr.io/yaibest/ycode-relay` (a relay server: the same program,
`relay` its default command; the console's docker line names it, the platform's
own version, unless `--image`/`YCP_IMAGE` says another). Tags: `X.Y.Z`, `X.Y`,
`latest` for a release, `main` and `sha-<commit>` for each push to main.

**CI** (`.github/workflows/`): `ci.yml` on each push and pull request (gofmt,
vet, the tests, the Linux builds; `web/dist` built again from `web/src` must come
out the same; both images built, pushed on main). `release.yml` on a tag
`vX.Y.Z` (`vX.Y.Z-rc.N` a prerelease): the tests, then the two images tagged
with the version, and once both are pushed `deploy/build-release.sh` with the
secret `RELEASE_KEY` (the Ed25519 key, PEM) and a GitHub release of its files
(the binaries, `SHA256SUMS`, `SHA256SUMS.sig`, `install.sh`).

**Releases**: `deploy/build-release.sh OUT VERSION KEY.pem BASE_URL` builds
linux/amd64 and linux/arm64, `SHA256SUMS`, its signature, and the `install.sh`
with that base and key. Keep `KEY.pem` (`openssl genpkey -algorithm ed25519`)
secret. ycode's `tools/orb-e2e.sh` installs from such a release (a key of its run)
on OrbStack machines, a relay server by the console's line, refuses a release
changed after signing, and runs the image.

## Run it by hand

```sh
go build -o ycode-platform ./cmd/ycode-platform
./ycode-platform serve --data ./data --public platform.example.com --dev-tls
```

On the first start (no `data/keys.json` yet) it makes the platform's keys,
the model credential and the signed server list for `wss://platform.example.com:443/sig`
with the UDP relay at `platform.example.com:3478`, then serves:

| Port | What |
|---|---|
| TCP 443 (`--listen`) | WSS: signaling at `/sig` (Noise XK inside), the WS relay at `/relay`; the web pages and their API (`/`, `/admin`, `/api`); `/install.sh` and `/install/` for relay servers; `/.well-known/ycode-platform.json`: the platform's config, which a ycode client fetches when given only this address (`ycode remote platform set plat.example.com`: it shows the name and the fingerprint, and warns when an address it knew gives another root) |
| UDP 3478 (`--udp`, default `:<udp-port>`; `-` none) | the UDP relay, and the NAT probe's first endpoint (E1) on the same socket |
| UDP 3479 (`--probe-udp`, default `:3479`; `-` none) | the NAT probe's second endpoint (E2): the same IP, another port. Without it a host still learns whether it has UDP and its public address, not its port allocation or filtering. Only with a UDP relay |

Then give ycode the platform config (the same file on the host and on the device):

```sh
./ycode-platform config --data ./data            # JSON
./ycode-platform config --data ./data --link     # ycode://platform/<base64url of that JSON>
```

### TLS

libnpf does not verify the server's TLS certificate (libnpf security.md 7.1):
the security is the Noise XK handshake inside, against the server key in the
signed server list. So `--dev-tls` (a self-signed certificate made at start)
is safe for ycode; `--cert FILE --key FILE` with a real certificate only makes the
server look like an ordinary website. **The web pages need a real certificate**
(browsers refuse a self-signed one): give `--domain NAME` (Let's Encrypt by
ACME tls-alpn-01 on the same port, kept in `data/acme`), `--cert`/`--key`, or run
`--behind-proxy` behind a reverse proxy that has one (any kind: nginx, Caddy, a WAF, a CDN):
it listens in plain HTTP and the server list keeps `wss://` on the public port, the
proxy terminating TLS. `--trust-proxy IP,CIDR` then names the proxies whose
`X-Forwarded-For` tells the client's address (without it every client is the
proxy); with `--behind-proxy` this machine's own addresses (`127.0.0.1`, Docker's
bridge, its public IP: a proxy here connecting to a bridge address comes from that)
count as proxies too. `--no-tls` is plain `ws://` everywhere (a test).

### Commands

| Command | Does |
|---|---|
| `serve --data DIR [--public HOST] [--listen :443] [--udp ADDR,...\|-] [--probe-udp ADDR\|-] [TLS] [policy]` | runs the platform (makes the keys first when there are none and `--public` is given) |
| `init --data DIR --public HOST [--name NAME] [--port 443] [--udp-port 3478] [--no-tls]` | makes the keys only |
| `serverlist --data DIR [--url wss://...] [--relay-ws wss://...] [--relay-udp IP:PORT,...\|-]` | signs a new server list (a higher serial: nodes refuse a lower one); restart `serve` to hand it out (nodes get it at their next login) |
| `config --data DIR [--link]` | the platform config for ycode |
| `model-cred --data DIR` | the model credential `NPFV2...` alone |
| `account add --data DIR --login LOGIN --password PW [--name NAME] [--admin]` | an account (works while `serve` runs: the server reads the file again); `--admin`: it may use the console |
| `account admin --data DIR LOGIN on\|off` | give or take the console |
| `version` | the release it is |
| `relay --join ID.SECRET --control wss://PLATFORM/node --public HOST [--listen ADDR] [--port N] [--udp ADDR] [--udp-port N] [--region R] [--capacity N] [TLS]` | a relay server on another machine (the console's 中转服务器 page makes the join token) |

More of `serve`: `--domain NAME` (a certificate from Let's Encrypt), `--acme-email`, `--admin EMAIL` (with no account yet: an administrator, its password logged once), `--image` (the image the console's relay line names). Policy flags of `serve`: `--share-needs-owner` (default `true`: a host makes
share codes only when an account is its owner; ycode's design),
`--relay-needs-owner` (default `false`: everyone gets relays, the one free
tier), `--redirect ID` (every login is told to move to server `ID`;
maintenance and tests), `--signup off|invite|open` (the first value; the
console's setting wins after that), `--relay-capacity N` (the default for the
platform's own relay until the console sets it: above 0 on with that capacity, 0 fallback only). Tests only: `--test-one-host` (security.md 11.1's
`test_one_host`: the nodes on this host, loopback candidates count as LAN ones) and `--test-probe-e3 ADDR` (a third
probe endpoint on this host, so that the nodes measure their mapping; set, it is E3 for everyone in place of the relay
servers'). Set `YCODE_PLATFORM_DEBUG=1` to log every relayed
datagram.

### The web pages

`web/` is a React app (Vite, TypeScript, React Router, TanStack Query,
Tailwind, shadcn/ui on Radix, lucide icons, recharts, sonner) in the colours of
ycode's website, English and Chinese; `pnpm -C web build` writes `web/dist`,
which the binary embeds (`web/embed.go`). `web/dist` is committed, so a plain
`go build` serves the pages; rebuild it after changing `web/src`. Node is only
needed to build them, never to run the platform.

| Who | Path | What |
|---|---|---|
| everyone | `/` | what the platform is, its link for ycode, the plans |
| everyone | `/login`, `/signup`, `/forgot`, `/reset`, `/verify` | logging in (by login or email), signing up, the password by email, the email's verification |
| a user | `/app` | a sidebar app: an overview (plan, traffic this month, computers online), computers (rename, take out), **add a computer** (a claim code; `/app/link`: a computer's browser login allowed or denied), share codes, the plan (traffic history, the plans, the subscriptions), security (password, web sessions, where they are logged in), settings |
| an admin | `/admin` | the console: the numbers now, accounts (by status: pending, disabled, admins; approve, reject, verify, reset the password, a plan), devices, invites, plans (traffic, relay speed, computers, prices), subscriptions, relay servers (add, join token, disable), calls, sign-up settings (mode, email verification, approval, email domains, the default plan, the proof-of-work check, SMTP and a test mail), platform settings, the audit log |

**Plans** (libnpf's 流量额度): a plan has a monthly traffic quota, a relay
speed and a number of computers; prices are shown but nothing is charged (no
payment yet: an admin sets an account's plan and its end; the plan page shows
the contact). Relayed bytes are billed to the owner of the called host, by
month from the plan's start; the first 15 s of a call are free (at most 30 s a
minute, 1800 s a day per account). With the quota used up, the account's
relays slow to 128 kbit/s and new calls get `quota`. Speed is a token bucket
(2 s burst); a datagram over it waits at most 250 ms, else it is dropped (500 ms
measured: the round trip under load doubled, the startup's loss the same). A free
start ends without a cliff: the rate falls from what the side sent in its last
free second to the plan's over 10 s, which the sender's congestion control follows
(cut at once, a full-speed transfer lost half its datagrams for seconds). An
ended plan falls back to the free one (level 0) and is logged as `expired`.

**User groups and custom plans**: the console keeps user groups (a name, a note,
members by login or e-mail). A plan's scope is public (the pricing page and every
account's plan page), custom (offered only to the accounts and groups it names,
on their plan page) or internal (the console only). There is no payment: the
console assigns plans; a custom plan given to an account it is not for asks
first (`force`). A deleted group or account leaves the plans that named it.

**Adding a computer**: by the browser, YCode's "Log in with the browser" (or
`ycode remote link`) asks `POST /api/link/start` (no session) for a device
code (its secret, kept hashed) and a user code, and opens `/app/link?code=…`:
the user, logged in, sees which computer asks (its name, address, time),
compares the code and allows it; YCode polls `POST /api/link/poll` and is
handed a claim code. Links last 10 minutes, in memory only, rate limited by
address, 2000 at once. Or by hand: the account page makes a claim code
(`XXXX-XXXX-XXXX`, 15 minutes, one use, kept hashed); on the host,
`ycode remote claim CODE` (an `account_login` with login `#claim`) makes the
account its owner, within the plan's number of computers.

**Sign-up**: `invite` (default: a link from the console), `open` or `off`;
with SMTP set, email verification (24 h links), password reset (1 h), allowed
email domains, approval by an admin, the default plan; the proof-of-work check
(an HMAC-signed challenge, 18 bits, 5 minutes, one use; the browser solves it
in a worker) guards sign-up and reset, and logins after 3 failures from an IP.
The web session is an HttpOnly cookie (its SHA-256 kept in `state.json`);
every change carries a CSRF value and a same-site Origin; the console wants a
login from the last 12 hours; logins are rate limited; every console change
goes to `audit.jsonl`.

**Relay nodes by plan, regions**: a node names the plans whose calls may use it
(none: every plan; this server's own relay is every plan's); a call's relays go
only to the nodes of the plan of the account it is billed to. A node's region is
picked from the region library (the console's Regions: a code, English and
Chinese names, an order) or typed: a typed one not there is added (case and spaces
aside); a region a node is in cannot be deleted. (Before 2026-12-14 nodes had
tiers and plans named tiers: they migrate to plans once at start.) Every relay
(this server's and the nodes') answers a UDP probe on its relay port (16 bytes
`YCPROBE1`+nonce, answered with `YCPROBR`|load|nonce, never bigger, 20 a second
per address); a host gets the list by the app request `relay_nodes`, probes them
and reports with `probe_report`; `GET /api/nodes` and the users' "Relay nodes"
page show the nodes (the region in the page's language) and what each of their
computers measured.

**The relay node choice**: an account chooses one (`relay_pref`), only from a
computer of the account (its app request `relay_pref_set`, over its authenticated
signaling; the web page shows it and cannot change it); who, when and the one
before are kept. Its calls' relays go
there when it can take them, else to the automatic one (the nearest by what the
called computer measured, then the one with the most room), the choice then shown
as `fallback`. Every computer of the account follows from its next call; calls
running stay where they are (libnpf has no platform-initiated relay move).

**Relay servers**: the console adds one and shows a join token; on that
machine `ycode-platform relay --join TOKEN --control wss://PLATFORM/node`
connects back (a challenge, then every message sealed with XChaCha20-Poly1305
under a key from the token's secret, so TLS is not trusted alone). The
platform keeps the signaling; calls' relay allocations go to the least loaded
node online, nodes report their load every 5 s, and quotas and speeds are applied on the node. The
platform's own relay is managed like a relay server (console › Servers › This server, `POST
/api/admin/local-relay`, kept in `state.json`'s settings, `localrelay.go`): **on** (a choice like the
nodes: the account's choice, the nearest, the most room), **fallback** (only when no node can take a call)
or **off**; the plans that may use it, its capacity (allocations, two a call) and region. A call nothing may
take goes on without relays (punching only); the calls on it keep their relays; its UDP port stays open for
the NAT probe. Not set in the console: `--relay-capacity`'s default.

The pages follow `docs/web.md`: every list that can grow is paged on the
server (`?p=`, `?n=` 20/50/100, `?q=`, `?sort=`; the answer carries the total),
its state in the address; new and edit forms open in a drawer.

`pnpm -C web dev` serves the app with `/api` proxied to a running platform
(`PLATFORM=https://127.0.0.1:8443`).

### The data directory

| File | |
|---|---|
| `keys.json` (0600) | every key (seeds, base64url) and certificate: `root` (signs only the intermediates: keep a copy offline), `issuer` (signs node and account certificates and server lists: needed online), `vendor_issuer`, `vendor`, `models[]` (the `ycode` model credential), `server` (the Noise key whose public half is in the server list), the URLs and the current signed list |
| `state.json` (0600) | nodes (number, key, serial, hardware item hashes, key generation, owner), accounts (argon2id password hashes, their terminals' logins, admin, disabled, email, verified, pending, plan), share locators, the web sessions (SHA-256 of their tokens), invites, claim codes and email tokens (hashes), the settings (sign-up, SMTP), plans, the subscription log, traffic by month (12 months), relay servers |
| `audit.jsonl` | the console's changes: time, who, what, on what, from which IP |
| `calls.jsonl` | one call record per line: start, accept, end, reason, who ended it, both sides' identity and source IP, the program, relay modes, relayed bytes each way |

Back up `keys.json`: without it every host must enrol again and every device
import a new config.

## What it implements (first version)

Against libnpf 0.9.28's protocol (`docs/protocol/signaling.md`,
`data-channel.md`, `docs/design/security.md` in libnpf):

- **Access**: WSS with `Noise_XK_25519_ChaChaPoly_BLAKE2b` (prologue `npf-ws-v1`),
  binary messages only, `login` and its `welcome` (`time`, `server_id`,
  `ping_s`, `client_id`, `acct: 2`, `cert` renewal, `server_list` when the
  node's serial is lower), the host digest round (`host_required`), keepalive
  (the nodes' WebSocket pings; 70 s without anything closes), `replaced`
  (a second login of the same identity), clone detection (more than 10
  replacements in an hour freezes the number for an hour), `redirect`.
  The UDP carriage of signaling is not implemented: the server list has no
  `udp`, so libnpf uses the WebSocket only.
- **NAT probing** (nat-traversal.md 4.1, 4.2, 6.4): `welcome` and the daily
  `keys` event (pushed in the hour before UTC midnight, each connection at its
  own second) carry the `ticket` (the node's number or the client id, 24 h),
  `ticket_expires`, today's and tomorrow's `probe_keys` (from `probe_master` in
  `keys.json`) and `probe`: E1 the UDP relay's first public address (its socket:
  a packet the relay does not authenticate as its own and of 96–200 bytes is
  tried as a probe), E2 the same IP on `--probe-udp`. `BIND_REQ` gets the
  source address, the server's time and the address proof; `BOUNCE_REQ` an
  acknowledgement and one `BIND_RESP` to the requester's other mapping (its IP
  only), the two no longer than the request; today's or yesterday's key, a
  ticket of ours, `ts_ms` within 60 s, 20 a second per ticket and 200 per IP
  (bursts of twice that); anything else is dropped unanswered. `nat_report`
  keeps the profile, and `pub_ip` counts as seen when its `pub_proof` checks
  (hole punching uses it).
- **E3 from relay servers** (design PN2; `internal/server/probee3.go`): the
  third `probe` endpoint is the UDP relay address of a relay server that is
  online, not disabled in the console, and on an IPv4 other than E1's (a name
  is resolved when it connects). The eligible ones are sorted by id and a
  connection gets entry (its node number or client id) mod their count:
  spread over them, stable while the set is unchanged (at most 256 listed).
  The set is made again when a relay server connects or goes and every 5 s;
  when it changes, each online connection whose endpoints changed gets a
  `probe` event at its own random moment within 30 s (one timer per
  connection at most; a push finding the endpoints unchanged is not sent).
  Without such a relay server there is no E3: a host whose E1 and E2 mappings
  are the same has mapping `UNKNOWN`. A relay server answers the probes on its
  UDP relay ports with the same code (the same demux as E1: what its
  allocations do not claim, of a probe's length, is tried as a probe), but
  it gets only the day keys from the platform (`probe_keys` on the sealed
  node connection, today's and tomorrow's, at connect and in the first sweep
  after each UTC midnight; it keeps the latest 4 days): it checks the
  envelope, the window (by its own clock: it must be within 60 s of the
  devices', which follow the platform's) and the length, limits 200 a second
  per source IP, accepts any ticket bytes and gives no address proof (libnpf
  keeps only E1's, and takes the server time from E1 only). `--test-probe-e3`
  (tests), when set, is every connection's E3 instead.
- **Enrolment** (`enroll`, one model `ycode`): the vendor chain (vendor issuer
  intermediate → vendor certificate → model certificate) and the
  registration, both signatures over the handshake hash, the hardware
  fingerprint, 9-digit Damm numbers, node certificates (1 year), the same key
  again getting its number, a lost identity's number moving to a new key
  (`key_gen + 1`) when most hardware items match and the old one has been
  offline 5 minutes (`clone` while online, `wait` before that, `conflict`
  when most items differ), rate limits by serial, hardware fingerprint and
  source IP (5 / 5 / 30 an hour, in memory).
- **Server list**: signed by the issuer intermediate under the root, serial
  always increasing, pushed in `welcome`; `redirect` events.
- **Calls**: `call` → `incoming` → `call_accepted` / `call_rejected`, the
  handshake carried (`hs`, `cpace`, `handshake` step 3, at most 8 messages of
  512 bytes), `handshake_done`, `call_established`, `call_end` / `call_ended`,
  the 20 s answer limit, call records. `grant_get` and `auth: grant` are refused (no hosted trust). A session moved to
  the WS relay comes back to the UDP relay once the NAT probe says UDP works.
- **Hole punching** (`punchaddr.go`, `punchplan.go`, `punchparams.go`, `punchhard.go`, `punchsched.go`, `punch.go`;
  libnpf nat-traversal.md 4.5, 7, 8, 9):
  each side's candidates (`call`, the `incoming` answer, `punch_update`, `punch_request`'s answers) pass the entry
  check and go to the other side filtered for the call (`incoming.cand`, `call_accepted.cand`, `punch_start`'s
  `peer.cand`): an IP the platform saw the side at (signaling, its relay bind R, its spare's R, a proven `pub_ip`) of
  any type, private and CGNAT ones only between sides sharing a seen IP, never other public IPv4 or the platform's own;
  the side's srflx is where the relay saw it bind (R; `punch_info{cand}` when it comes or moves in a round). The
  planner is the whole decision table (7.1, S1 by filtering, UNKNOWN as hard, the same public IP's host4 round
  first, S0 for IPv6, S4's receiver the smaller port block or the callee) and **every strategy runs**: S1 / S0 (no
  `start_at` unless a side has `lead`), S2 (the hard side measures q0 each round, `punch_info{port}`; the easy side
  sprays `pred`'s range before it, `peer_delta`, `peer_n`), S3 (the hard side 256 sockets, 1/8 of a port block in
  [16, 256]; the easy side 2000 probes at 200/s over every port, a port block widened by 256, or a range seen), S4
  (the same with a hard sprayer: at most half its own block), S2B (W 32, 4 passes, the other side's step); timeouts
  150 ms + M / rate + 1.5 s (S2, S3, S4), 8 s (S1), 12 s (S2B); `start_at` the larger one-way delay (half the
  connection's WebSocket ping round trip, 150 ms unknown) + 100 ms, the hard side 100 ms earlier, `lead` 300 ms
  later; section 8's limits applied to whatever the numbers come to. `seen` (7.8): two ports within 4096, or one
  outside a measured block, give that NAT's range toward the peer, sprayed from then on in the call and kept a day
  (in memory, 4096 at most) by "public IP | mapping | allocation > peer public IP"; a guessed range (a block, S2's
  pred) that missed means every port afterwards for the call, S2 that failed S3. The caller's hard side: one round
  at a time on this platform (another call's waits, woken when it ends), its rounds 15 s apart for 10 min after a
  `pressure` (`punch_result{busy}`: `punch_info{stop}` to the callee, again after min(`ends_in_ms`, 2 s)). Brute
  force (S3, S4) can be turned off for the platform (`settings.brute_off`, `POST /api/admin/settings/punch`) or an
  account (`brute_off`, `POST /api/admin/accounts/{id}/brute-off` / `brute-on`): those cells get `skip:
  no_strategy`. `skip: no_strategy` where nothing works. The scheduler is section 9's table (backoff 10 s, 30 s, 1 min, 2 min, every 3 min; 10 counted rounds and
  14 not; `punch_request` to the callee before each round after the first, 2 s apart; `busy`, `early`, `path_lost`,
  `network`, `peer_silent` / `peer_back`, the WS relay and `udp_back`). A call made before its NAT was measured
  has no candidates yet: its round is asked for again in 2 s, or goes as soon as `punch_update{why: profile}` brings
  them. `punch_info` from a node: only `{round,
  port}` goes on, made again. After 30 s direct the caller's `relay_release` frees both allocations; a lost direct
  path then gets a new pair (`relay_switch{mode: udp}`). The call record has `rounds` (`n`, `s`, `r`, `ms`, `path`,
  at most 32; S2 / S3 / S4's `hard` side, `sock`, `m`, `range`, and the `sent` probes each side reported), `p2p`,
  `p2p_at`, `p2p_ms` (from accepted to the first direct path), `punch` (why the rounds stopped; `brute_off`; no round:
  `no_udp`, `ws_relay`, `deferred:<s>`), `relay_off` and the final `path` (`p2p` / `relay`). The console's
  **Hole punching** page (`GET /api/admin/punch?days=1|7|30`, `punchstats.go`): of the calls accepted in the
  period, the share that went direct (of those that punched, and of all), P50 / P95 from accepted to direct
  (`p2p_ms`; older records are not timed), the direct paths lost later, each strategy's rounds and wins, why the
  others did not punch, the online connections' NAT profiles (mapping, allocation, filtering, public IP proven),
  and the brute force switch; it reads the records file's last 2 MB and says when the period goes back further.
  A device's page shows its profile; a call list's **Path** column the round that won. Not yet: R of allocations
  on relay servers (they do not report binds).
- **Relays**: per side allocations made before the `incoming` (the caller's in
  the call's reply); the UDP relay (`RELAY_BIND` with the cookie challenge,
  `kseq` replay protection, the bind rate limit, `RELAY_DATA` headers
  authenticated with SipHash, the 64-packet replay window, challenges to a
  moved source, 64 KiB queued per unbound side for 5 s, 64 KiB per side before
  the accept), the WS relay (`/relay`: the bind as the first message, `PAIRED`,
  `PAIRED_UDP`, `PEER_GONE`, `ANL` datagrams), the two bridged when the sides
  differ, `relay_switch` (`mode: ws` / `udp` reallocates that side), idle
  allocations freed after 120 s. `home_open` gives a spare UDP allocation that
  the node binds (it keeps the NAT mapping warm) but calls do not take spares
  yet, and the relay never sends `RELAY_PING` (no keepalive learning).
- **Accounts (minimal)**: accounts made by the operator; `account_login` (with
  libnpf's key proof) issues the account certificate (30 days) in the
  `account` event and makes the account the owner of the node it logs in on;
  every terminal counts as approved; no account keys, no recovery codes, no
  registration, no email or SMS, no third-party login. `account_logout`, the
  `logout` settled at login, `owner_reset`, `list_names`, `node_name`.
- **Share codes**: `share_new` (an owner needed, 16 live a node), `share_del`,
  `share_sync`, `share_resolve` (10 a minute per connection and per IP;
  unknown, expired and an owner changed are the same `not_found`).

The web pages (above): accounts made by sign-up or in the console as well, an
account's `admin`, `disabled`, `pending` and unverified (refused at every
login, signaling included); plans and quotas, claim codes, relay servers.

Not implemented (later): UDP signaling carriage, the console's page for
the brute-force switch (its API is there), payment (plans are set by an admin), multiple signaling servers, hosted trust
(`grant`), terminal approval and primary devices, device lists and binding,
public mappings, hosted services, `node_enroll`.

## Tests

```sh
tools/check.sh       # what CI looks at but the e2e run and the images: gofmt, vet, tests, the web pages (40 s)
go test ./...        # libnpf's own cross-language vectors (tests/unit/vectors_go.h) and server tests
e2e/run.sh           # the real libnpf (built from its sources into e2e/build) against this server
```

`e2e/run.sh` needs git, CMake, a C compiler, Go, python3 and nc, and nothing
beside this checkout; CI runs it on each push and pull request (Linux). The
libnpf it builds is the clients', at the commit fixed in `e2e/deps.sh`
(`LIBNPF_COMMIT`), fetched once from `github.com/yaibest/libnpf` into
`e2e/build/src`, with the Monocypher of `github.com/yaibest/ycode`
(`MONOCYPHER_COMMIT`). **When the clients take another libnpf (their submodule
`third_party/libnpf`), change `LIBNPF_COMMIT` here too** and run it. To test a
libnpf being changed, give the working copy (its Monocypher is the one beside
it, or `MONOCYPHER_SRC`):

```sh
LIBNPF_SRC=../ycode/third_party/libnpf e2e/run.sh
```

It builds libnpf, this server and `e2e/e2e.c`, starts the server on 127.0.0.1 with a
self-signed certificate, and checks: a host enrols with the model credential
and gets a number, publishes the app resource `ycode` (`ycode/1`), logs in
to an account that becomes its owner; a device calls it by number with the
pairing password over the UDP relay, opens the service and exchanges bytes
both ways on its main channel (a short message each way, then 256 KB); the
platform restarts (and signs a new server list meanwhile): the host and the
device log in again, the host takes the new list, the device calls again
with the pinned key (IK); the device restarts and calls again without a
password; the host makes a share code, a second device resolves it and pairs
with it; a device without UDP goes through the WS relay bridged to the host's
UDP allocation; a device whose UDP relay is unreachable moves to the WS relay
with `relay_switch`; every call there stays on the relay (no E3: the mapping
`UNKNOWN`). Then the platform starts again with `--test-one-host` and
`--test-probe-e3` (a third probe port on 127.0.0.1): a host and a device with
libnpf's `test_one_host` measure EIM, get an S1 round, go direct (P2P), keep
going after the caller's `relay_release` 30 s later, and the call record has
the round (`E2E_P2P=0` skips this part); then with `--test-force-strategy` S3 and S2 (TESTS ONLY: every round
that strategy, the caller opening the sockets, the callee spraying): libnpf runs the round as the hard and the easy
side (S2: the hard side measures its fresh mapping, the easy side gets the port by `punch_info`), it punches on
loopback through the candidates' probes, and the record's numbers are within section 8's limits (`E2E_FORCE`, default
`S3 S2`). Variants: `E2E_RELAY=ws` (no UDP relay at all),
`E2E_ACCOUNT=` (no account: share codes then allowed without an owner),
`E2E_RACE=1` (the server built with the race detector), `E2E_LOG=1`
(libnpf's log lines).

`e2e/natlab/run.sh` (macOS with OrbStack; not in CI; the same libnpf and `LIBNPF_SRC`) is the NAT lab: a Linux machine made for the run (`ycode-e2e-natlab`,
deleted after it), two homes in network namespaces, each behind a router namespace doing NAT (Linux's MASQUERADE,
`--random-fully`, or `e2e/natlab/natsim`, a userspace NAT on a TUN device for sequential ports, port blocks, EIF and
ADF), the platform on a bridge with two public IPs (E3 on the second: the test flag's port, or in the `*-e3relay` cases
a real `relay` process joined to the platform, whose measured mappings are checked); for each case the strategy 7.1 gives, direct or
not, the time, and section 8's limits (the record's sockets and probes, the mappings each NAT made). `lab.sh` has
what each case runs.

**Before a release's tag**: `e2e/upgrade/run.sh` (macOS with OrbStack) updates real machines: on virtual machines made
for the run (`ycp-upgrade-*`, deleted after it) the last public release is installed as its users did, given an account,
a computer, settings and a relay server, then updated by this checkout's own `install.sh --update`, as a service and as
containers. The accounts, numbers, owners, settings, configs and files must be what they were, the old relay server must
work with the new platform before it is updated too, and the new release must install on an empty machine (its install
line and the wizard). `YCP_KEEP=1` keeps the machines; the script's head has the rest.

`CONTRACT.md` says how ycode fills libnpf's `npf_setup` against this platform.
