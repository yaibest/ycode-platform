# Contract: ycode ↔ ycode-platform (libnpf 0.9.28)

The contract is libnpf 0.9.28's protocol. This file says how ycode fills
libnpf's API for this platform, what the platform config file holds, and what
behaves differently from what ycode's design (`docs/design/remote/`) assumed.
Everything marked *tested* is exercised by `e2e/run.sh` (the real libnpf);
the rest is read from libnpf's code.

## 1. The platform config

One JSON file, the same on the host and on the device; `ycode-platform config
--data DIR` prints it, `--link` prints `ycode://platform/<base64url(JSON)>`
(base64url without padding, of the compact JSON).

```json
{
  "format": "ycode-platform/1",
  "name": "My platform",
  "roots": ["<base64url, 32 bytes>"],
  "serverlist": "<base64url of the signed server list>",
  "serverlist_serial": 1797185572,
  "model_cred": "NPFV2.<base64url>",
  "model": "ycode",
  "server_url": "wss://platform.example.com:443/sig",
  "server_pub": "<base64url, 32 bytes>"
}
```

| Field | Use |
|---|---|
| `format` | `ycode-platform/1`; refuse others |
| `name` | shown in ycode |
| `roots` | the root Ed25519 public keys (1, up to `NPF_ROOTS_MAX` = 2): `npf_setup.roots` / `nroots` |
| `serverlist` | the signed server list blob: `npf_setup.serverlist` / `serverlist_len` (decode it). libnpf keeps newer lists the platform sends in `serverlist_saved` (default `data_dir/serverlist-saved.bin`) and uses the higher serial of the two |
| `serverlist_serial` | informational (which list the file carries) |
| `model_cred` | the host's `npf_setup.model_cred`; not used on a device |
| `model` | the host's `npf_setup.model` |
| `server_url`, `server_pub` | informational only. libnpf's `npf_setup.server_url` / `server_pub` are a test override ("this one server instead of the list"): do not set them in ycode, the signed list carries the URL and the key |

A config is only as trustworthy as its source: whoever gives a device a config
decides which root it trusts. The hosts and devices still verify everything
against that root (the list's signature, the server's Noise key).

## 2. The host (`ycode --remote-host`)

```c
npf_setup s;  npf_setup_init(&s);
s.roots = roots;  s.nroots = 1;                    /* config.roots */
s.serverlist = list;  s.serverlist_len = list_len; /* config.serverlist, decoded */
s.model_cred = config.model_cred;                  /* enrols at the first start: a number */
s.serial = NULL;     /* libnpf makes "hw-" + 24 hex of BLAKE2b(key = model seed, machine id)
                        (MachineGuid / IOPlatformUUID / /etc/machine-id, else the smallest MAC):
                        the machine-id hash of remote.md, nothing raw goes to the platform */
s.hw_info = NULL;    /* libnpf reads the hardware items itself (MACs, board, eMMC, SoC; the
                        machine id when there is nothing else); a container may need hw_info */
s.model = "ycode";
s.no_hosted_trust = 1;                             /* hosted_trust = 0 */
s.machine_peers = 1;                               /* devices without accounts: let in by key */
npf_options o;  npf_options_init(&o);
o.role = NPF_ROLE_NODE;  o.data_dir = ".../remote/npf";  o.setup = &s;
o.app_name = "ycode";  o.app_ver = YCODE_VERSION;
o.overrides = "remote_admin = off\n";
```

Then (all *tested*):

- `npf_start`; the event `enrolled` `{number}` comes once, then `online`.
  `npf_node_get` → `number` (9 digits, Damm check digit). The number and the
  identity stay in `data_dir`; a host that loses `data_dir` enrols again and
  gets **its old number back with a new key** if most hardware items match
  and the old identity has been offline 5 minutes (devices then see the host
  key changed: remote.md "主机换了密钥时设备不自动连").
- `npf_resource_put` an `NPF_RES_APP`: `name = "ycode"`, `svc = "ycode"`,
  `proto = {"ycode/1"}`; nothing else (no tcp/net/socks resources).
- The pairing password: `npf_pairing_password_set` (8..127 bytes) or read the
  generated default with `npf_pairing_password_get`.
- `service_request` callback → `npf_service_answer(n, service, 1, ...)`; the
  main channel's bytes come to `channel_data`.

### The host's account (owner) — needs a `by_login` module

The platform makes an account the owner of the node it logs in on
(`account_login` on the node's connection), and with ycode's policy
(`--share-needs-owner`, the default) share codes need that owner. **libnpf
refuses a platform-named owner on a host that is not `by_login`**: a
model-credential device takes its owner only from a bind statement
(`bind_begin` / `bind_approve` / `bind_commit`), logs "the platform names
account N the owner: no bind statement in force for it here, refused" and
sends `owner_reset` (*tested*: then `share_new` fails with `no_owner`). With a
module whose `create` sets `n->by_login = 1` (`npf/module.h`,
`npf_register_module` before `npf_create`; the build target `npf_common`,
internal ABI) the owner is the account logged in, the share codes work, and
the session comes back after restarts (*tested*):

```c
static int by_login_create(npf_t *n, char *err, size_t errcap) { n->by_login = 1; return 0; }
static const npf_module ycode_module = {.name = "ycode", .create = by_login_create};
npf_register_module(&ycode_module);                /* once, before npf_create */
...
npf_request(n, "account_login", "{\"login\":\"...\",\"password\":\"...\"}", 1 /* key proof */, cb, user);
```

`by_login` has other effects in libnpf (the peers a user adds become the
account's; `NPF_EACCOUNT` for peers without an account unless
`NPF_CONFIGURED`): harmless on the host, which adds no peers. libnpf's comment
says by_login is "not for a device with a vendor credential"; it worked here
with the model credential. The alternative is the platform's own policy
switch `--share-needs-owner=false`: share codes recorded under the device
itself (what libnpf's docs describe for model-credential devices), no account
on the host at all.

Accounts are made by the operator (`ycode-platform account add`); there is no
`account_register`, no verification codes, no third-party login. Every
terminal counts as approved; `kgen` stays 0 and `establish` false, so libnpf
never runs `primary_init` (no account key, no recovery code).

### Share codes (host)

`npf_share_new(n, &opt, cb, ...)` → `cb(rc, "XXXX-XXXX-XXXX", info)` (*tested*).
The platform keeps the first group (the locator), the node, its owner, expiry
and uses; at most 16 live a node; they go when the owner changes. Compose
`ycode://pair/<platform>/<number>/<code>` from the number and the code.

## 3. The device (the window: `link_remote`)

As remote.md decided: **the node role without any credential** (no number;
it logs in as a client) so that `local.json` and the pinned host keys survive
a restart (*tested*: after the device's restart it calls with IK, no
password). `NPF_ROLE_CLIENT` also calls fine (*tested* in the other e2e
devices) but, per `npf.h` (`npf_create`), does not restore `local.json`, so
its pinned key is gone after a restart (not tested here).

```c
npf_setup s;  npf_setup_init(&s);
s.roots = roots;  s.nroots = 1;  s.serverlist = list;  s.serverlist_len = list_len;
s.no_hosted_trust = 1;
/* no cred, no model_cred: no number */
o.role = NPF_ROLE_NODE;  o.data_dir = ".../remote/<env>/npf";  o.setup = &s;
o.app_name = "ycode";  o.app_ver = YCODE_VERSION;
o.overrides = "remote_admin = off\n";
```

- **By number and password** (*tested*): `npf_peer_create` with
  `target = NPF_TARGET_NUMBER`, `number`, `password` (the host's pairing
  password, the first time only; NULL after: the pinned key, IK),
  `connect = NPF_CONNECT_KEEP` (or `ONCE`), `flags = NPF_CONFIGURED` (machine
  to machine: no account here). The `session` callback says `up` with
  `"path": "relay"` (UDP relay) or `"ws relay"`.
- **By share code** (*tested*): `npf_request(n, "share_resolve",
  "{\"locator\":\"XXXX\"}", 0, cb, user)` → `{"data":{"node":"<number>"}}`, then
  `npf_peer_create` as above with `password` = the whole code
  (`XXXX-XXXX-XXXX`): libnpf sees it is a share code, pairs with CPace on it
  and the locator; the host records the device as a member.
- **The service** (*tested*): `npf_service_open(n, session, "ycode",
  "ycode/1", body, cb, user, &service)` → `cb(rc = NPF_OK, ..., channel)`;
  `npf_channel_send` / `channel_data` both ways.

## 4. What ycode must know / do differently

1. **A VPN on the default route breaks reaching a platform on loopback or
   reachable only through the VPN.** libnpf binds its UDP sockets and the
   signaling TCP to the physical interface when a VPN has the default route
   (connect_mode p2p, `src/platform/vpnbypass.c`, `src/ws/tcp.c:98`). On this
   test machine (a `utun` default route) the host could not reach
   `wss://127.0.0.1:…`: `npf_ws_connect` fails synchronously, and
   `node_sig_connect` (`src/node/node_signal.c`, the "cannot connect" branch)
   schedules the reconnect **without** flipping `sig_via_vpn` (only an
   asynchronous failure in `sig_failed` flips it), so it never tries through
   the VPN. The e2e test sets a no-op `npf_udp_hook_set` hook (internal API)
   to keep the sockets on the default route. For ycode: a platform on a
   public address is fine; one on a LAN/loopback/Tailscale address behind a
   default-route VPN is not reachable until libnpf is patched (flip
   `sig_via_vpn` on that branch too, or don't bypass for private and
   loopback destinations). `relays_only` (connect_mode secure) also avoids
   the bypass but changes the session policy.
2. **libnpf keeps a pointer into the environment for string test hooks**
   (`npf_th_read`, `NPF_TEST_BLOCK_RELAY` and the other `S(...)` hooks): a
   test that `unsetenv`s one after `npf_create` leaves a dangling pointer.
   Only matters for ycode's own tests that use these switches.
3. **Owner on the host needs `by_login`** (section 2), or the platform's
   `--share-needs-owner=false`.
4. **Hole punching: every strategy of the table** (ycode plan 16 steps 3,
   4). The platform passes each side's candidates on, filtered for the call,
   and plans every round (nat-traversal.md 7.1, 8 and 9): S1, S0, S2, S3, S4
   and S2B, with each side's numbers in `punch_start` as libnpf's executors
   read them (README "Hole punching"); brute force (S3, S4) can be turned off
   for the platform or an account. The NAT probe: E1 on the UDP relay's
   port, E2 on `--probe-udp`, E3 the UDP relay port of an online relay server
   on another public IP (ycode plan 16 step 2, PN2: nodes spread over such
   relay servers by number, a `probe` event within 30 s when that set
   changes). With no such relay server there are only E1 and E2 and a node's
   mapping is `APDM` or `UNKNOWN` (planned as hard): S3 / S4 / S2B where the
   table has them, the relay where two hard sides measured APDF; a node on a
   public IP or with a router mapping (`open`, `mapped`) and the
   same-public-IP case go direct.
   **What a relay server gets**: over its sealed control connection, only the
   day keys (today's and tomorrow's `probe_key`, at connect and after each UTC
   midnight); never `probe_master` or `ticket_secret`. So as E3 it checks the
   envelope (the day key), `ts_ms` (60 s), the length (96–200), 200 a second
   per source IP, answers no longer than the request, takes any ticket bytes
   (it cannot check them) and gives no address proof (libnpf keeps only E1's:
   `natprobe.c` takes `has_proof` from the first endpoint's answer). It also
   answers `BOUNCE_REQ` (E3's filtering test). A compromised relay server can
   answer probes, not sign tickets or vouch for a seen IP.
   E1 shares the UDP
   relay's address: an
   unpatched libnpf 0.9.28 hands every datagram from a probe endpoint's
   address to a running probe (`npf_natprobe_input` returns 1 also for what is
   not a `BIND_RESP`), so while a node measures its NAT (login, a network
   change; up to 2.2 s with the filtering test) the relay's datagrams to it
   are lost and AnLiu sends them again. ycode's libnpf has the fix (its
   `patches/0005-natprobe-input-only-bind-resp.patch`); the e2e builds that
   copy. Relay traffic is not limited (one free tier); `calls.jsonl`
   records the bytes and the rounds.
5. **No UDP signaling**: the server list has no `udp`, so libnpf uses WSS only
   (its documented fallback; `npf_node_udp_sig` then reports `off`).
6. Clients without an account get relays here (libnpf's author's platform
   gives none to anonymous callers; libnpf's caller side uses whatever
   allocation comes). `--relay-needs-owner` restricts relays to callees with
   an owner.
7. The platform refuses `auth: grant` calls and `grant_get` (`unavailable`):
   with `no_hosted_trust = 1` nothing needs them.

## 4b. YRemote (2026-12-19)

YRemote (a remote desktop on the same libnpf) is a second **model** on the same platform: the same accounts,
numbers, relays and share codes; its own model credential, relay terms and device list filter.

- **Models**: `serve --models ycode,yremote` (the default, `YCP_MODELS`) issues a missing model's credential at the
  start and keeps it in `keys.json`. `config --model yremote` and `GET /.well-known/ycode-platform.json?model=yremote`
  give the config with that model's `model_cred` and `model` (no `model`: ycode's; an unknown one: 404). A host
  enrols with them as before; the node record keeps its model.
- **Per-model terms**: a plan's `models: {"yremote": {"monthly_bytes", "relay_kbps"}}` give the hosts of that model
  their own relay rate and monthly bytes (`0` unlimited); a model not there uses the plan's own and its bytes count
  there. Usage keeps `by_model`; a quota used up slows only the relays billed to it (the account and the model). The
  free level gets YRemote's default once (3 Mbit/s, 10 GB); the console's plan editor has the two fields.
- **`device_list`** (libnpf signaling.md): a connection logged in to an account lists that account's computers:
  `{limit (20, at most 50), cursor, model}` → `{devices: [{device_id, name, model, role: "owner", online,
  last_seen}], complete, next_cursor}` by number; not logged in: `unauthenticated`. `model` (an extension) keeps only
  that model's.
- **A computer's desk node** (2026-12-23, ycode's remote desktop: a second node of the `yremote` model on the same
  machine). `claim_new` (`npf_request`, from a host with an owner; data `{"kind": "desk", "number": "<the desk node's>"}`) → `{code, expires}`: a
  claim code for the owner's account that only the node of that number, of the `yremote` model and another one than
  the host, may log in with (`account_login`, login `#claim`; else `forbidden` / `desk`). That node is then the account's: its relays are
  billed there under `yremote`'s terms and it may make share codes. It is marked as the host's desk node: one a host
  (a new one's claim takes the last one out of the account), not counted in `max_hosts`, not in `device_list` nor on
  the user's pages (the console shows it, `kind` and `of`), and it leaves the account with its host. Codes: 15
  minutes, one use, one live a host. A host without an owner: `unauthenticated` / `need_account`; a platform before
  this: `unsupported_type`.
- A caller logged in to the host's owner account shows on the host as `npf_session_info.role == NPF_SESSION_OWNER`
  (libnpf): YRemote lets it in without asking (unattended, the same account).

## 5. Versions

The platform answers libnpf 0.9.28 (messages `v: 1`, `acct: 2`). A newer
libnpf in ycode needs this platform updated first (platform.md). The vectors
in `internal/npf/testdata/vectors_go.h` are libnpf 0.9.28's
`tests/unit/vectors_go.h` (there is no `tests/api/vectors_go.h` in 0.9.28).

### Which client needs which platform

The oldest platform release each client release works with. A newer platform serves the older clients.

| Client | Platform, at least | What it uses there |
|---|---|---|
| YCode up to 0.6.0 | none | no platform in it |
| YCode 0.7.0 to 0.9.0 | 0.1.0 | the config by its address, a number, the account (`account_login`, `#claim`, `/api/link`), share codes, relays (`relay_nodes`, `relay_pref_set`, `probe_report`) |
| YCode 0.10.0, without its remote desktop | 0.1.0 | the same |
| YCode 0.10.0, its remote desktop | **0.1.6** | `?model=yremote` for the desk node's number, `claim_new` for its account (4b). Before 0.1.6 the config comes back as `ycode`'s: YCode refuses it, and the desktop is only direct (no number, no relay) |
| YRemote 0.1.0, 0.1.1 | **0.1.6** | `?model=yremote`, `device_list`, the model's relay terms (4b). Before 0.1.6 it takes the `ycode` config it is given: its computers enrol as `ycode`'s, under that model's relay terms, and "My devices" stays empty |

- Direct connections (hole punching) need a platform of 0.1.3; before it every session stays on the relay, whatever
  the client.
- A host keeps the model it enrolled with: one YRemote enrolled on a platform before 0.1.6 stays `ycode`'s after the
  update, also with the `yremote` config; only a new identity (its node folder removed) enrols as `yremote`, with a new
  number.
- **The rule**: a change of what a client asks of the platform (a message, a field, an HTTP path, a model) changes this
  table in the same commit.

*Tested* (2026-12-29): YCode 0.10.0's host and desk node on 0.1.0, 0.1.5 and this version; YRemote 0.1.1's code on
0.1.5 and this version; v0.1.5's data under this version (`TestUpgradeFrom015`). The other rows are read from the
code at the tags.
