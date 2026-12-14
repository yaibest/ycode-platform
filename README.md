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

## Run it (one command)

```sh
go build -o ycode-platform ./cmd/ycode-platform
./ycode-platform serve --data ./data --public platform.example.com --dev-tls
```

On the first start (no `data/keys.json` yet) it makes the platform's keys,
the model credential and the signed server list for `wss://platform.example.com:443/sig`
with the UDP relay at `platform.example.com:3478`, then serves:

| Port | What |
|---|---|
| TCP 443 (`--listen`) | WSS: signaling at `/sig` (Noise XK inside), the WS relay at `/relay`; the web pages and their API (`/`, `/admin`, `/api`) |
| UDP 3478 (`--udp`, default `:<udp-port>`) | the UDP relay |

Then give ycode the platform config (the same file on the host and on the device):

```sh
./ycode-platform config --data ./data            # JSON
./ycode-platform config --data ./data --link     # ycode://platform/<base64url of that JSON>
```

With Docker:

```sh
docker build -t ycode-platform .
docker run -d -v ycode-platform:/data -p 443:443/tcp -p 3478:3478/udp ycode-platform \
    serve --data /data --listen :443 --public platform.example.com --dev-tls
```

(The Dockerfile has not been built in this repository's tests; the binary it
builds is the one the tests use.)

### TLS

libnpf does not verify the server's TLS certificate (libnpf security.md 7.1):
the security is the Noise XK handshake inside, against the server key in the
signed server list. So `--dev-tls` (a self-signed certificate made at start)
is safe for ycode; `--cert FILE --key FILE` with a real certificate only makes the
server look like an ordinary website. **The web pages need a real certificate**
(browsers refuse a self-signed one): give `--cert`/`--key`, or run `--no-tls`
behind a proxy that has one (Caddy, nginx). `--no-tls` serves plain `ws://` for a
TLS-terminating proxy in front (then `init --no-tls` so the list says `ws://`,
or keep `wss://` in the list and let the proxy terminate it).

### Commands

| Command | Does |
|---|---|
| `serve --data DIR [--public HOST] [--listen :443] [--udp ADDR,...] [TLS] [policy]` | runs the platform (makes the keys first when there are none and `--public` is given) |
| `init --data DIR --public HOST [--name NAME] [--port 443] [--udp-port 3478] [--no-tls]` | makes the keys only |
| `serverlist --data DIR [--url wss://...] [--relay-ws wss://...] [--relay-udp IP:PORT,...\|-]` | signs a new server list (a higher serial: nodes refuse a lower one); restart `serve` to hand it out (nodes get it at their next login) |
| `config --data DIR [--link]` | the platform config for ycode |
| `model-cred --data DIR` | the model credential `NPFV2...` alone |
| `account add --data DIR --login LOGIN --password PW [--name NAME] [--admin]` | an account (works while `serve` runs: the server reads the file again); `--admin`: it may use the console |
| `account admin --data DIR LOGIN on\|off` | give or take the console |

Policy flags of `serve`: `--share-needs-owner` (default `true`: a host makes
share codes only when an account is its owner; ycode's design),
`--relay-needs-owner` (default `false`: everyone gets relays, the one free
tier), `--redirect ID` (every login is told to move to server `ID`;
maintenance and tests). Set `YCODE_PLATFORM_DEBUG=1` to log every relayed
datagram.

### The web pages

`web/` is a React app (Vite, TypeScript, React Router, TanStack Query,
Tailwind) in the look of ycode's website; `pnpm -C web build` writes `web/dist`,
which the binary embeds (`web/embed.go`). `web/dist` is committed, so a plain
`go build` serves the pages; rebuild it after changing `web/src`. Node is only
needed to build them, never to run the platform.

| Who | Path | What |
|---|---|---|
| everyone | `/` | what the platform is, its link for ycode, the three steps |
| a user | `/account` | their computers (rename, take out of the account), the computers' share codes (void), where they are logged in (sign out), their web sessions, profile and password |
| an admin | `/admin` | the numbers now (hosts and devices online, sessions, relay allocations, bytes relayed today), devices (search, disable, unfreeze, clear the owner), accounts (create, reset the password, disable, admin, delete), invites, call records, settings (sign-up), the audit log |

The first admin: `ycode-platform account add --admin ...` or `account admin LOGIN on`.
Sign-up (`--signup`, then the console's setting): `invite` (default: a link
from the console), `open` or `off`. No email is sent. The web session is an
HttpOnly cookie (its SHA-256 kept in `state.json`); every change carries a
CSRF value and a same-site Origin; the console wants a login from the last 12
hours; logins are rate limited; every console change goes to `audit.jsonl`.

`pnpm -C web dev` serves the app with `/api` proxied to a running platform
(`PLATFORM=https://127.0.0.1:8443`).

### The data directory

| File | |
|---|---|
| `keys.json` (0600) | every key (seeds, base64url) and certificate: `root` (signs only the intermediates: keep a copy offline), `issuer` (signs node and account certificates and server lists: needed online), `vendor_issuer`, `vendor`, `models[]` (the `ycode` model credential), `server` (the Noise key whose public half is in the server list), the URLs and the current signed list |
| `state.json` (0600) | nodes (number, key, serial, hardware item hashes, key generation, owner), accounts (argon2id password hashes, their terminals' logins, admin, disabled), share locators, the web sessions (SHA-256 of their tokens), invites (hashes), the settings |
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
  the 20 s answer limit, call records. No hole punching: no `probe` endpoints
  in `welcome`, no `punch_start`, candidates not passed on, so sessions stay
  on the relay. `grant_get` and `auth: grant` are refused (no hosted trust).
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
account's `admin` and `disabled` (refused at every login, signaling included).

Not implemented (later): UDP signaling carriage, NAT probing and hole
punching, plans and quotas (one free tier), multiple servers, hosted trust
(`grant`), terminal approval and primary devices, device lists and binding,
public mappings, hosted services, `node_enroll`.

## Tests

```sh
go test ./...        # libnpf's own cross-language vectors (tests/unit/vectors_go.h) and server tests
e2e/run.sh           # the real libnpf (built from its sources into e2e/build) against this server
```

`e2e/run.sh` builds libnpf (CMake, `LIBNPF_SRC`, default ycode's vendored
copy), this server and `e2e/e2e.c`, starts the server on 127.0.0.1 with a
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
with `relay_switch`. Variants: `E2E_RELAY=ws` (no UDP relay at all),
`E2E_ACCOUNT=` (no account: share codes then allowed without an owner),
`E2E_RACE=1` (the server built with the race detector), `E2E_LOG=1`
(libnpf's log lines).

`CONTRACT.md` says how ycode fills libnpf's `npf_setup` against this platform.
