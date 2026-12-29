/* End to end against the real libnpf 0.9.28: a host (NODE) enrols with the
 * platform's model credential and gets a number, publishes the app resource
 * "ycode" (proto "ycode/1"); a device (CLIENT) calls it by number with the
 * pairing password, opens the service, and bytes go both ways on its main
 * channel over the relay. Then the platform restarts (E2E_RESTART), the
 * host logs in again, and the device calls again (pinned key now: IK).
 * Then a share code: the host makes one, the device resolves its locator
 * and pairs with it (a second device).
 * The NAT probe: the packets the platform's Go tests made (vectors_probe.h)
 * are checked with libnpf's own code first; with the UDP relay each node's
 * profile must come out udp=1, and a session moved to the WS relay must come
 * back to the UDP relay (UDP back: NPF_TEST_WS_FILE; the relay reachable
 * again: NPF_TEST_UDP_AGAIN_MS).
 *
 * Environment (e2e/run.sh sets it from `ycode-platform config`):
 *   E2E_ROOT        the root public key, base64url
 *   E2E_LIST        the signed server list, base64url
 *   E2E_MODEL_CRED  NPFV2...
 *   E2E_DIR         a scratch directory (host/, dev/, dev2/ made in it)
 *   E2E_RESTART     a shell command restarting the platform ("" skips that part)
 *   E2E_SHARE       1: also the share code part
 *   E2E_LOG         1: libnpf's log lines (info) to stderr
 *   E2E_PROBE       1: the platform probes NAT (it has a UDP relay): udp=1 expected
 *   E2E_P2P         1: only the hole punching part (run.sh starts the platform again for it with
 *                   --test-one-host and a third probe endpoint, --test-probe-e3): a host and a device,
 *                   both with test_one_host, measure EIM, punch S1 and go direct; the UDP relay is
 *                   released after its standby; the call record (E2E_CALLS) has the round
 *   E2E_P2P_STRATEGY  S1 (default), or the strategy the platform was started to force (--test-force-strategy:
 *                   S2, S3, S4): the round is that one, the caller (the device) opens the sockets, the host sprays
 *                   (on loopback the spray at the platform's own IP is refused, the candidates' probes punch); the
 *                   record has its numbers, within nat-traversal.md 8's limits
 */
#define _POSIX_C_SOURCE 200809L
#include <pthread.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

#include "npf.h"
#include "npf/bind.h"           /* libnpf's internals: the probe packets (vectors below) */
#include "vectors_probe.h"      /* the platform's (internal/npf/testdata, made by its Go tests) */

/* libnpf's internal (npf/sys.h, by npf/bind.h; linked from libnpf_common.a):
 * the sockets' hook. A test on 127.0.0.1 on a machine whose default route is
 * a VPN: libnpf would bind its sockets to the physical interface
 * (connect_mode p2p), which cannot reach the loopback address */
static int no_bypass(int fd, int family, void *arg) { (void)fd, (void)family, (void)arg; return 0; }

#ifdef E2E_MODULE
/* E2E_BY_LOGIN: a module that says its user logs in on it (npf/module.h
 * by_login, as npf's console): the owner is the account logged in here */
#include "npf/module.h"
static int by_login_create(npf_t *n, char *err, size_t errcap)
{
    (void)err, (void)errcap;
    n->by_login = 1;
    return 0;
}
static const npf_module by_login_module = {.name = "e2e_by_login", .create = by_login_create};
#endif

static int fails;
static pthread_mutex_t mu = PTHREAD_MUTEX_INITIALIZER;

static void check(int ok, const char *fmt, ...)
{
    va_list ap;
    printf("%s ", ok ? "PASS" : "FAIL");
    va_start(ap, fmt);
    vprintf(fmt, ap);
    va_end(ap);
    printf("\n");
    fflush(stdout);
    fails += !ok;
}

static void sleep_ms(int ms)
{
    struct timespec ts = {ms / 1000, (long)(ms % 1000) * 1000000L};
    nanosleep(&ts, NULL);
}

static int64_t now_ms(void)
{
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (int64_t)t.tv_sec * 1000 + t.tv_nsec / 1000000;
}

#define WAIT_UNTIL(cond, ms) do { int64_t end_ = now_ms() + (ms); while (!(cond) && now_ms() < end_) sleep_ms(20); } while (0)

static int b64val(char c)
{
    if (c >= 'A' && c <= 'Z') return c - 'A';
    if (c >= 'a' && c <= 'z') return c - 'a' + 26;
    if (c >= '0' && c <= '9') return c - '0' + 52;
    if (c == '-') return 62;
    if (c == '_') return 63;
    return -1;
}

static size_t unb64(const char *s, uint8_t *out, size_t cap)
{
    size_t o = 0;
    uint32_t acc = 0;
    int bits = 0, v;
    for (; *s; s++) {
        if ((v = b64val(*s)) < 0)
            return 0;
        acc = acc << 6 | (uint32_t)v;
        if ((bits += 6) >= 8) {
            if (o == cap)
                return 0;
            out[o++] = (uint8_t)(acc >> (bits -= 8));
        }
    }
    return o;
}

static const char *env(const char *k, const char *def)
{
    const char *v = getenv(k);
    return v && *v && strcmp(v, "0") ? v : def;
}

/* ---- one instance and what its callbacks saw ---- */

typedef struct inst {
    const char *name;
    npf_t      *n;
    int         online, enrolled, offlines;
    uint64_t    number;
    uint32_t    session;            /* the last session up */
    char        path[32];
    int         sessions_up;
    uint32_t    channel;            /* host: the service's main channel */
    char        rx[4096];           /* channel bytes received */
    size_t      rxlen;
    size_t      rxtotal;            /* every channel byte received */
    int         requests;
    char        nat[200];           /* its last "nat: ..." log line */
    int         released;           /* "relay released" lines (the caller: direct for 30 s) */
    int         rounds;             /* "punch round" lines */
    char        round1[160];        /* the first "punch round" line */
    int         port_info;          /* S2: the peer's measured port came (punch_info port) */
    int         s2_measured;        /* S2's hard side measured its fresh mapping */
} inst;

static const char *overrides = "remote_admin = off\n";

static int list_taken;                      /* a host log line said a new server list was taken */

static void on_log(void *user, int level, const char *line)
{
    inst *i = user;
    const char *nat = strstr(line, "nat: udp=");
    if (nat) {
        pthread_mutex_lock(&mu);
        snprintf(i->nat, sizeof i->nat, "%s", nat);
        pthread_mutex_unlock(&mu);
    }
    if (strstr(line, "relay released") || strstr(line, "punch round")) {
        pthread_mutex_lock(&mu);
        i->released += strstr(line, "relay released") != NULL;
        i->rounds += strstr(line, "punch round") != NULL;
        if (strstr(line, "punch round") && strstr(line, "peer candidates") && !i->round1[0])
            snprintf(i->round1, sizeof i->round1, "%s", strstr(line, "punch round"));
        pthread_mutex_unlock(&mu);
    }
    if (strstr(line, "S2: the peer's sockets take the ports after") || strstr(line, "S2: the fresh socket's mapping is port")) {
        pthread_mutex_lock(&mu);
        i->port_info += strstr(line, "the peer's sockets take") != NULL;
        i->s2_measured += strstr(line, "fresh socket's mapping") != NULL;
        pthread_mutex_unlock(&mu);
    }
    if (strstr(line, "server list: serial") && !strcmp(i->name, "host")) {
        pthread_mutex_lock(&mu);
        list_taken++;
        pthread_mutex_unlock(&mu);
    }
    if (getenv("E2E_LOG") && level >= NPF_LEVEL_INFO)
        fprintf(stderr, "[%s] %s\n", i->name, line);
}

static void on_event(void *user, const char *name, const char *json)
{
    inst *i = user;
    pthread_mutex_lock(&mu);
    if (!strcmp(name, "online"))
        i->online = 1;
    else if (!strcmp(name, "offline")) {
        i->online = 0;
        i->offlines++;
    } else if (!strcmp(name, "enrolled"))
        i->enrolled = 1;
    pthread_mutex_unlock(&mu);
    if (getenv("E2E_LOG"))
        fprintf(stderr, "[%s] event %s %s\n", i->name, name, json);
}

static void json_str(const char *json, const char *key, char *out, size_t cap)
{
    char k[64];
    const char *p;
    size_t l = 0;
    snprintf(k, sizeof k, "\"%s\":\"", key);
    out[0] = 0;
    if (!(p = strstr(json, k)))
        return;
    p += strlen(k);
    while (p[l] && p[l] != '"' && l + 1 < cap)
        l++;
    memcpy(out, p, l);
    out[l] = 0;
}

static void on_session(void *user, uint32_t session, int up, const char *info)
{
    inst *i = user;
    pthread_mutex_lock(&mu);
    if (up) {
        i->session = session;
        i->sessions_up++;
        json_str(info, "path", i->path, sizeof i->path);
    } else if (i->session == session) {
        i->session = 0;
    }
    pthread_mutex_unlock(&mu);
    if (getenv("E2E_LOG"))
        fprintf(stderr, "[%s] session %u %s %s\n", i->name, session, up ? "up" : "down", info);
}

static void on_service(void *user, uint32_t session, uint32_t service, const char *res, const char *svc,
                       const char *proto, const char *can, const char *body)
{
    inst *i = user;
    uint32_t ch = 0;
    int ok = !strcmp(res, "ycode") && proto && !strcmp(proto, "ycode/1");
    (void)session, (void)svc, (void)can, (void)body;
    npf_service_answer(i->n, service, ok ? 1 : 0, NULL, NULL, 0, &ch);
    pthread_mutex_lock(&mu);
    i->requests++;
    if (ok)
        i->channel = ch;
    pthread_mutex_unlock(&mu);
}

static void on_channel_data(void *user, uint32_t channel, const void *buf, size_t len)
{
    inst *i = user;
    pthread_mutex_lock(&mu);
    i->rxtotal += len;
    if (i->rxlen + len < sizeof i->rx) {
        memcpy(i->rx + i->rxlen, buf, len);
        i->rxlen += len;
        i->rx[i->rxlen] = 0;
    }
    pthread_mutex_unlock(&mu);
    /* the host answers each message: "re: " and what came */
    if (!strcmp(i->name, "host")) {
        char out[600];
        int l = snprintf(out, sizeof out, "re: %.*s", (int)(len > 500 ? 500 : len), (const char *)buf);
        npf_channel_send(i->n, channel, out, (size_t)l);
    }
}

static int get_int(int *p)
{
    int v;
    pthread_mutex_lock(&mu);
    v = *p;
    pthread_mutex_unlock(&mu);
    return v;
}

static uint32_t get_u32(uint32_t *p)
{
    uint32_t v;
    pthread_mutex_lock(&mu);
    v = *p;
    pthread_mutex_unlock(&mu);
    return v;
}

static size_t get_size(size_t *p)
{
    size_t v;
    pthread_mutex_lock(&mu);
    v = *p;
    pthread_mutex_unlock(&mu);
    return v;
}

static int rx_has(inst *i, const char *s)
{
    int r;
    pthread_mutex_lock(&mu);
    r = strstr(i->rx, s) != NULL;
    pthread_mutex_unlock(&mu);
    return r;
}

void svc_cb(void *user, int rc, uint32_t service, const char *body, const npf_slot *slots, size_t nslots,
            uint32_t channel);
int svc_done(uint32_t *ch, int *rc);

static uint8_t root[32], list[65536];
static size_t list_len;

static npf_t *make(inst *i, const char *dir, int role, const char *model_cred, const char *serial)
{
    npf_options o;
    npf_setup s;
    npf_callbacks cb;
    char err[256];
    npf_t *n = NULL;
    int rc;
    mkdir(dir, 0700);
    npf_setup_init(&s);
    s.roots = (const uint8_t (*)[32])root;
    s.nroots = 1;
    s.serverlist = list;
    s.serverlist_len = list_len;
    s.no_portmap = 1;
    s.no_hosted_trust = 1;
    if (role == NPF_ROLE_NODE) {
        s.model_cred = model_cred;
        s.serial = serial;
        s.hw_info = "e2e-board|e2e-disk|e2e-mac";  /* the hardware items (a test machine's) */
        s.model = "ycode";
        s.machine_peers = 1;                      /* devices without accounts: known by their key */
    }
    npf_callbacks_init(&cb);
    cb.user = i;
    cb.log = on_log;
    cb.event = on_event;
    cb.session = on_session;
    cb.service_request = on_service;
    cb.channel_data = on_channel_data;
    npf_options_init(&o);
    o.role = role;
    o.data_dir = dir;
    o.setup = &s;
    o.cb = &cb;
    o.app_name = "ycode";
    o.app_ver = "0.0.1-e2e";
    o.log_level = NPF_LEVEL_INFO;
    o.overrides = overrides;
    rc = npf_create(&o, &n, err, sizeof err);
    check(rc == NPF_OK, "%s: npf_create (%s)", i->name, rc == NPF_OK ? "ok" : err);
    i->n = n;
    return n;
}

static uint64_t number_of(npf_t *n)
{
    npf_node_info ni;
    return npf_node_get(n, &ni) == NPF_OK ? ni.number : 0;
}

static int is_online(npf_t *n)
{
    npf_node_info ni;
    return npf_node_get(n, &ni) == NPF_OK && ni.online;
}

/* the device calls the host and talks on the service's main channel; 1 ok */
static int call_and_talk(inst *dev, inst *host, const char *password, const char *tag)
{
    npf_peer_opt po;
    uint32_t peer = 0, svc = 0, ch;
    char err[256], msg[128], want[160];
    int before = get_int(&dev->sessions_up), rc, ok = 1;
    static uint32_t answer_ch;
    static int answered, answer_rc;
    npf_peer_opt_init(&po);
    po.target = NPF_TARGET_NUMBER;
    po.number = host->number;
    po.password = password;
    po.connect = NPF_CONNECT_ONCE;
    po.flags = NPF_CONFIGURED;              /* machine to machine: no account here */
    rc = npf_peer_create(dev->n, &po, &peer, err, sizeof err);
    if (rc == NPF_EEXIST) {                 /* the peer from before: try it again */
        npf_peer_connect_now(dev->n, peer);
        rc = NPF_OK;
    }
    check(rc == NPF_OK, "%s: %s calls %llu (%s)", tag, dev->name, (unsigned long long)host->number,
          rc == NPF_OK ? "ok" : err);
    WAIT_UNTIL(get_int(&dev->sessions_up) > before && get_u32(&dev->session), 40000);
    check(get_u32(&dev->session) != 0, "%s: the session is up (path %s)", tag, dev->path);
    if (!get_u32(&dev->session))
        return 0;
    answered = 0;
    rc = npf_service_open(dev->n, get_u32(&dev->session), "ycode", "ycode/1", "{\"hello\":1}", svc_cb, NULL, &svc);
    check(rc == NPF_OK, "%s: npf_service_open %d", tag, rc);
    WAIT_UNTIL(svc_done(&answer_ch, &answer_rc), 15000);
    answered = svc_done(&answer_ch, &answer_rc);
    check(answered && answer_rc == NPF_OK && answer_ch, "%s: the host accepted the service (rc %d, main channel %u)",
          tag, answer_rc, answer_ch);
    if (!answered || answer_rc != NPF_OK)
        return 0;
    ch = answer_ch;
    snprintf(msg, sizeof msg, "hello from the device (%s)", tag);
    snprintf(want, sizeof want, "re: %s", msg);
    pthread_mutex_lock(&mu);
    dev->rxlen = 0;
    dev->rx[0] = 0;
    host->rxlen = 0;                        /* (its 4 KB filled up by the bursts of the calls before) */
    host->rx[0] = 0;
    pthread_mutex_unlock(&mu);
    rc = npf_channel_send(dev->n, ch, msg, strlen(msg));
    check(rc == NPF_OK, "%s: the device sends on the main channel", tag);
    WAIT_UNTIL(rx_has(host, msg), 15000);
    check(rx_has(host, msg), "%s: the host got \"%s\"", tag, msg);
    ok &= rx_has(host, msg);
    WAIT_UNTIL(rx_has(dev, want), 15000);
    check(rx_has(dev, want), "%s: the device got the host's answer \"%s\"", tag, want);
    ok &= rx_has(dev, want);
    /* a bigger burst both ways: 256 KB from the device, the host echoes each piece's head */
    {
        static char big[16384];
        int k, sent = 0;
        size_t h0, d0;
        pthread_mutex_lock(&mu);
        h0 = host->rxtotal;
        d0 = dev->rxtotal;
        pthread_mutex_unlock(&mu);
        memset(big, 'x', sizeof big);
        for (k = 0; k < 16; k++) {
            int64_t end = now_ms() + 10000;
            while ((rc = npf_channel_send(dev->n, ch, big, sizeof big)) == NPF_EBUSY && now_ms() < end)
                sleep_ms(20);
            sent += rc == NPF_OK;
        }
        check(sent == 16, "%s: 256 KB queued from the device", tag);
        WAIT_UNTIL(get_size(&host->rxtotal) - h0 >= sizeof big * 16, 30000);
        check(get_size(&host->rxtotal) - h0 == sizeof big * 16, "%s: the host received all %zu bytes", tag,
              get_size(&host->rxtotal) - h0);
        WAIT_UNTIL(get_size(&dev->rxtotal) - d0 > 0, 10000);
        check(get_size(&dev->rxtotal) > d0, "%s: the device received the host's echoes (%zu bytes)", tag,
              get_size(&dev->rxtotal) - d0);
        ok &= get_size(&host->rxtotal) - h0 == sizeof big * 16;
    }
    npf_peer_remove(dev->n, peer);
    WAIT_UNTIL(get_u32(&dev->session) == 0, 10000);
    return ok;
}

static pthread_mutex_t smu = PTHREAD_MUTEX_INITIALIZER;
static int s_done, s_rc;
static uint32_t s_ch;

void svc_cb(void *user, int rc, uint32_t service, const char *body, const npf_slot *slots, size_t nslots,
            uint32_t channel)
{
    (void)user, (void)service, (void)body, (void)slots, (void)nslots;
    pthread_mutex_lock(&smu);
    s_done = 1;
    s_rc = rc;
    s_ch = channel;
    pthread_mutex_unlock(&smu);
}

int svc_done(uint32_t *ch, int *rc)
{
    int d;
    pthread_mutex_lock(&smu);
    d = s_done;
    if (d) {
        *ch = s_ch;
        *rc = s_rc;
    }
    pthread_mutex_unlock(&smu);
    return d;
}

static void svc_reset(void)
{
    pthread_mutex_lock(&smu);
    s_done = 0;
    pthread_mutex_unlock(&smu);
}

/* share codes */
static pthread_mutex_t shmu = PTHREAD_MUTEX_INITIALIZER;
static int sh_done, sh_rc;
static char sh_code[NPF_SHARE_CODE_LEN + 1];

static void share_cb(void *user, int rc, const char *code, const npf_share_info *s)
{
    (void)user, (void)s;
    pthread_mutex_lock(&shmu);
    sh_done = 1;
    sh_rc = rc;
    snprintf(sh_code, sizeof sh_code, "%s", code ? code : "");
    pthread_mutex_unlock(&shmu);
}

static int rq_done, rq_ok;
static char rq_reply[2048];

static void reply_cb(void *user, int ok, const char *reply)
{
    (void)user;
    pthread_mutex_lock(&shmu);
    rq_done = 1;
    rq_ok = ok;
    snprintf(rq_reply, sizeof rq_reply, "%s", reply ? reply : "(none)");
    pthread_mutex_unlock(&shmu);
}

static int locked_int(int *p)
{
    int v;
    pthread_mutex_lock(&shmu);
    v = *p;
    pthread_mutex_unlock(&shmu);
    return v;
}

/* ---- the NAT probe ---- */

static size_t unhex(const char *s, uint8_t *out, size_t cap)
{
    size_t n = 0;
    unsigned v;
    while (s[0] && s[1] && n < cap && sscanf(s, "%2x", &v) == 1) {
        out[n++] = (uint8_t)v;
        s += 2;
    }
    return n;
}

/* the platform's packets against libnpf's code: the requests libnpf seals
 * are byte for byte the Go ones, the Go answers open and parse here */
static void probe_vectors(void)
{
    uint8_t key[32], ticket[NPF_TICKET_SIZE], txid[12], txid2[12], proof[NPF_ADDR_PROOF_SIZE], ip[4];
    uint8_t want[NPF_PKT_MAX], got[NPF_PKT_MAX], plain[NPF_PKT_MAX], body[64];
    size_t wl;
    npf_siv_keys k;
    npf_pkt pkt;
    npf_bind_resp resp;
    const struct sockaddr_in *m = (const struct sockaddr_in *)&resp.mapped;
    unhex(V_PROBE_KEY, key, sizeof key);
    unhex(V_TICKET, ticket, sizeof ticket);
    unhex(V_PROBE_TXID, txid, sizeof txid);
    unhex(V_PROBE_TXID2, txid2, sizeof txid2);
    unhex(V_PROOF, proof, sizeof proof);
    unhex(V_PROOF_IP, ip, sizeof ip);
    npf_siv_derive(&k, key, NPF_SIV_LABEL_PROBE);

    wl = unhex(V_BIND_REQ, want, sizeof want);
    check(npf_pkt_seal(&k, NPF_DIR_REQ, NPF_PKT_BIND_REQ, txid, V_PROBE_TS, ticket, sizeof ticket, wl, got) == (int)wl
          && !memcmp(got, want, wl), "probe vectors: libnpf's BIND_REQ is the platform's (%zu bytes)", wl);
    memcpy(body, ticket, sizeof ticket);
    body[28] = 4;
    body[29] = (uint8_t)V_PROBE_PORT2;
    body[30] = (uint8_t)(V_PROBE_PORT2 >> 8);
    memcpy(body + 31, ip, 4);
    memcpy(body + 35, txid2, 12);
    wl = unhex(V_BOUNCE_REQ, want, sizeof want);
    check(npf_pkt_seal(&k, NPF_DIR_REQ, NPF_PKT_BOUNCE_REQ, txid, V_PROBE_TS, body, 47, wl, got) == (int)wl
          && !memcmp(got, want, wl), "probe vectors: libnpf's BOUNCE_REQ is the platform's (%zu bytes)", wl);

    wl = unhex(V_BIND_RESP, want, sizeof want);
    check(npf_pkt_open(&k, NPF_DIR_RESP, want, wl, plain, &pkt) == 0 && npf_bind_resp_parse(&pkt, &resp) == 0
          && pkt.type == NPF_PKT_BIND_RESP && !memcmp(pkt.txid, txid, 12) && pkt.ts_ms == V_PROBE_TS
          && resp.mapped.ss_family == AF_INET && !memcmp(&m->sin_addr, ip, 4) && ntohs(m->sin_port) == V_PROBE_PORT
          && resp.srv_time_ms == V_PROBE_SRV_MS && resp.has_proof && !memcmp(resp.proof, proof, sizeof proof),
          "probe vectors: the platform's BIND_RESP opens and parses in libnpf (mapped, srv_time_ms, proof)");
    check(npf_pkt_open(&k, NPF_DIR_REQ, want, wl, plain, &pkt) < 0, "probe vectors: a BIND_RESP does not open as a request");
    want[wl / 2] ^= 1;
    check(npf_pkt_open(&k, NPF_DIR_RESP, want, wl, plain, &pkt) < 0, "probe vectors: a changed BIND_RESP does not open");

    wl = unhex(V_BOUNCE_ACK, want, sizeof want);
    check(wl == 47 && npf_pkt_open(&k, NPF_DIR_RESP, want, wl, plain, &pkt) == 0 && npf_bind_resp_parse(&pkt, &resp) == 0
          && !resp.has_proof && !memcmp(pkt.txid, txid, 12) && ntohs(m->sin_port) == V_PROBE_PORT,
          "probe vectors: the bounce's acknowledgement (47 bytes, no proof)");
    wl = unhex(V_BOUNCE_TO, want, sizeof want);
    check(npf_pkt_open(&k, NPF_DIR_RESP, want, wl, plain, &pkt) == 0 && npf_bind_resp_parse(&pkt, &resp) == 0
          && !resp.has_proof && !memcmp(pkt.txid, txid2, 12) && ntohs(m->sin_port) == V_PROBE_PORT2,
          "probe vectors: the bounce to the target (its txid, its address)");
}

/* its last "nat: ..." line into out; 1 when there is one */
static int nat_of(inst *i, char *out, size_t cap)
{
    pthread_mutex_lock(&mu);
    snprintf(out, cap, "%s", i->nat);
    pthread_mutex_unlock(&mu);
    return out[0] != 0;
}

static int path_of(inst *i)
{
    npf_session_info si;
    uint32_t s = get_u32(&i->session);
    return s && npf_session_get(i->n, s, &si) == NPF_OK ? si.path : 0;
}

static const char *path_name(int p)
{
    return p == NPF_PATH_UDP_RELAY ? "udp relay" : p == NPF_PATH_WS_RELAY ? "ws relay" : p == NPF_PATH_DIRECT ? "direct" : "none";
}

/* one message on a service's main channel and the host's answer; 1 ok */
static int echo(inst *dev, inst *host, const char *tag)
{
    uint32_t svc, ch = 0;
    int rc = -1, ok;
    char msg[128], want[160];
    svc_reset();
    if ((rc = npf_service_open(dev->n, get_u32(&dev->session), "ycode", "ycode/1", "{}", svc_cb, NULL, &svc)) != NPF_OK) {
        printf("echo (%s): npf_service_open %d\n", tag, rc);
        return 0;
    }
    WAIT_UNTIL(svc_done(&ch, &rc), 15000);
    if (!svc_done(&ch, &rc) || rc != NPF_OK) {
        printf("echo (%s): the service's answer %d\n", tag, svc_done(&ch, &rc) ? rc : -1);
        return 0;
    }
    snprintf(msg, sizeof msg, "echo (%s)", tag);
    snprintf(want, sizeof want, "re: %s", msg);
    pthread_mutex_lock(&mu);
    dev->rxlen = 0;
    dev->rx[0] = 0;
    pthread_mutex_unlock(&mu);
    npf_channel_send(dev->n, ch, msg, strlen(msg));
    WAIT_UNTIL(rx_has(dev, want), 15000);
    ok = rx_has(dev, want);
    (void)host;
    return ok;
}

/* a session the device keeps (not removed): its peer, or 0 */
static uint32_t call_keep(inst *dev, inst *host, const char *password, const char *tag)
{
    npf_peer_opt po;
    uint32_t peer = 0;
    char err[256];
    int before = get_int(&dev->sessions_up), rc;
    npf_peer_opt_init(&po);
    po.target = NPF_TARGET_NUMBER;
    po.number = host->number;
    po.password = password;
    po.connect = NPF_CONNECT_ONCE;
    po.flags = NPF_CONFIGURED;
    rc = npf_peer_create(dev->n, &po, &peer, err, sizeof err);
    check(rc == NPF_OK, "%s: %s calls %llu (%s)", tag, dev->name, (unsigned long long)host->number, rc == NPF_OK ? "ok" : err);
    WAIT_UNTIL(get_int(&dev->sessions_up) > before && get_u32(&dev->session), 40000);
    check(get_u32(&dev->session) != 0, "%s: the session is up", tag);
    return get_u32(&dev->session) ? peer : 0;
}

/* the hole punching part (E2E_P2P): a host and a device on one host (test_one_host), E3 there too: EIM both,
 * an S1 round, a direct path; the UDP relay released after 30 s direct; the record has it */
static int p2p_part(const char *dir, const char *cred)
{
    static inst host = {.name = "host"}, dev = {.name = "device"};   /* ("host": it answers on the channel) */
    static const char *const proto[] = {"ycode/1"};
    char hdir[512], ddir[512], nat[200], err[256], line[8192];
    const char *calls = env("E2E_CALLS", NULL), *strat = env("E2E_P2P_STRATEGY", "S1");
    int forced = strcmp(strat, "S1") != 0;
    char want[32], r1[160];
    npf_resource r;
    uint32_t peer;
    int p, found = 0;
    int64_t t0;
    overrides = "remote_admin = off\ntest_one_host = 1\n";
    snprintf(hdir, sizeof hdir, "%s/p2p-host", dir);
    snprintf(ddir, sizeof ddir, "%s/p2p-dev", dir);
    /* S2's port goes from the device's measurement by the platform to the host's round; on loopback the candidates
     * punch as soon as the host starts, 100 ms after the device: on a slow machine the round was over before the port
     * came, and libnpf drops it then. The host starts later: the port is there first (kept for the round). (read by
     * npf_create) */
    if (!strcmp(strat, "S2"))
        setenv("NPF_TEST_PUNCH_DELAY", "2000", 1);
    if (!make(&host, hdir, NPF_ROLE_NODE, cred, "hw-e2e0123456789abcdef02"))
        return 1;
    unsetenv("NPF_TEST_PUNCH_DELAY");
    npf_resource_init(&r);
    r.type = NPF_RES_APP;
    r.name = "ycode";
    r.svc = "ycode";
    r.proto = proto;
    r.nproto = 1;
    npf_resource_put(host.n, &r, err, sizeof err);
    npf_start(host.n);
    WAIT_UNTIL(is_online(host.n) && number_of(host.n) && nat_of(&host, nat, sizeof nat), 30000);
    host.number = number_of(host.n);
    check(host.number != 0, "p2p: host enrolled and online, number %llu", (unsigned long long)host.number);
    check(strstr(nat, "udp=1 map=EIM") != NULL, "p2p: host's NAT profile with E3 (%s)", nat);
    npf_pairing_password_set(host.n, "pairing-e2e-123", err, sizeof err);
    if (!make(&dev, ddir, NPF_ROLE_NODE, NULL, NULL))
        return 1;
    npf_start(dev.n);
    WAIT_UNTIL(is_online(dev.n) && nat_of(&dev, nat, sizeof nat), 20000);
    check(strstr(nat, "udp=1 map=EIM") != NULL, "p2p: device's NAT profile with E3 (%s)", nat);
    t0 = now_ms();
    if ((peer = call_keep(&dev, &host, "pairing-e2e-123", "p2p"))) {
        WAIT_UNTIL(path_of(&dev) == NPF_PATH_DIRECT, 30000);
        p = path_of(&dev);
        check(p == NPF_PATH_DIRECT, "p2p: the device's session went direct (%s, %lld ms after the call, %d rounds)",
              path_name(p), (long long)(now_ms() - t0), get_int(&dev.rounds));
        WAIT_UNTIL(path_of(&host) == NPF_PATH_DIRECT, 10000);
        check(path_of(&host) == NPF_PATH_DIRECT, "p2p: the host's too (%s)", path_name(path_of(&host)));
        if (forced) {   /* the forced strategy: the device (the caller) opens the sockets, the host sprays */
            pthread_mutex_lock(&mu);
            snprintf(r1, sizeof r1, "%s", dev.round1);
            pthread_mutex_unlock(&mu);
            snprintf(want, sizeof want, "%s hard", strat);
            check(strstr(r1, want) != NULL, "p2p %s: the device's round is the hard side's (%s)", strat, r1);
            pthread_mutex_lock(&mu);
            snprintf(r1, sizeof r1, "%s", host.round1);
            pthread_mutex_unlock(&mu);
            snprintf(want, sizeof want, "%s easy", strat);
            check(strstr(r1, want) != NULL, "p2p %s: the host's round is the easy side's (%s)", strat, r1);
            if (!strcmp(strat, "S2")) {  /* the hard side's fresh mapping measured and passed on (punch_info port) */
                WAIT_UNTIL(get_int(&host.port_info) > 0, 3000);
                check(get_int(&dev.s2_measured) > 0 && get_int(&host.port_info) > 0,
                      "p2p S2: the device measured its fresh mapping, the host got the port (punch_info)");
            }
        }
        check(echo(&dev, &host, "direct"), "p2p: bytes both ways on the direct path");
        WAIT_UNTIL(get_int(&dev.released) > 0, 60000);
        check(get_int(&dev.released) > 0, "p2p: the UDP relay released after its standby (%lld ms after the call)",
              (long long)(now_ms() - t0));
        check(path_of(&dev) == NPF_PATH_DIRECT && echo(&dev, &host, "direct, no relay"),
              "p2p: still direct, bytes both ways without the relay");
        npf_peer_remove(dev.n, peer);
        WAIT_UNTIL(get_u32(&dev.session) == 0, 10000);
        sleep_ms(1000);
        if (calls) {   /* the call record: the round, the path */
            FILE *f = fopen(calls, "r");
            while (f && fgets(line, sizeof line, f))
            {
                const char *r;
                snprintf(want, sizeof want, "\"s\":\"%s", strat);
                if (strstr(line, "\"path\":\"p2p\"") && strstr(line, "\"r\":\"ok\"") && (r = strstr(line, want))
                    && strstr(line, "\"relay_off\":")) {
                    int sock = 0, m = 0, sa = -1, sb = -1;
                    const char *x;
                    found = 1;
                    printf("call record: %.900s", line);
                    if (forced) {   /* its numbers: the caller opens, within section 8's limits (sockets, probes) */
                        if ((x = strstr(r, "\"sock\":")))
                            sock = atoi(x + 7);
                        if ((x = strstr(r, "\"m\":")))
                            m = atoi(x + 4);
                        if ((x = strstr(r, "\"sent\":[")))
                            sscanf(x + 8, "%d,%d", &sa, &sb);
                        check(strstr(r, "\"hard\":\"a\"") != NULL && sock > 0 && sock <= 256 && m > 0 && m <= 2000,
                              "p2p %s: the record's numbers (the caller's %d sockets, %d probes to spray)", strat, sock, m);
                        check(sa >= 0 && sb >= 0 && sb <= m + 200,
                              "p2p %s: the probes the sides sent (%d / %d) within the spray's %d and the candidates' few", strat,
                              sa, sb, m);
                    }
                }
            }
            if (f)
                fclose(f);
            check(found, "p2p: the call record has the %s round, the direct path and the relays' release", strat);
        }
    }
    npf_stop(dev.n);
    npf_destroy(dev.n);
    npf_stop(host.n);
    npf_destroy(host.n);
    printf("%s: %d failed\n", fails ? "FAIL" : "PASS", fails);
    return fails ? 1 : 0;
}

int main(void)
{
    const char *dir = env("E2E_DIR", NULL), *cred = env("E2E_MODEL_CRED", NULL), *restart = env("E2E_RESTART", "");
    char hdir[512], ddir[512], d2dir[512];
    inst host = {.name = "host"}, dev = {.name = "device"}, dev2 = {.name = "device2"};
    static const char *const proto[] = {"ycode/1"};
    npf_resource r;
    char err[256];
    int rc, dev_role = !strcmp(env("E2E_DEV_ROLE", "node"), "client") ? NPF_ROLE_CLIENT : NPF_ROLE_NODE;
    if (!dir || !cred || !getenv("E2E_ROOT") || !getenv("E2E_LIST")) {
        fprintf(stderr, "e2e: E2E_DIR, E2E_MODEL_CRED, E2E_ROOT and E2E_LIST are needed (e2e/run.sh)\n");
        return 2;
    }
    check(unb64(getenv("E2E_ROOT"), root, sizeof root) == 32, "the platform config's root key");
    list_len = unb64(getenv("E2E_LIST"), list, sizeof list);
    check(list_len > 100, "the platform config's server list (%zu bytes)", list_len);
    snprintf(hdir, sizeof hdir, "%s/host", dir);
    snprintf(ddir, sizeof ddir, "%s/dev", dir);
    snprintf(d2dir, sizeof d2dir, "%s/dev2", dir);
    printf("libnpf %s\n", npf_version());
    npf_udp_hook_set(no_bypass, NULL);
    if (env("E2E_P2P", NULL))
        return p2p_part(dir, cred);
    probe_vectors();
#ifdef E2E_MODULE
    if (env("E2E_BY_LOGIN", NULL))
        check(npf_register_module(&by_login_module) == 0, "a by_login module registered");
#endif

    /* ---- the host: enrols, gets a number, publishes ycode ---- */
    if (!make(&host, hdir, NPF_ROLE_NODE, cred, "hw-e2e0123456789abcdef01"))
        return 1;
    npf_resource_init(&r);
    r.type = NPF_RES_APP;
    r.name = "ycode";
    r.svc = "ycode";
    r.proto = proto;
    r.nproto = 1;
    rc = npf_resource_put(host.n, &r, err, sizeof err);
    check(rc == NPF_OK || rc == NPF_ESAVE, "host: the app resource ycode (ycode/1) published (%s)", rc == NPF_OK ? "ok" : err);
    check(npf_start(host.n) == NPF_OK, "host: started");
    WAIT_UNTIL(is_online(host.n) && number_of(host.n), 30000);
    host.number = number_of(host.n);
    check(host.number != 0 && is_online(host.n), "host: enrolled and online, number %llu", (unsigned long long)host.number);
    check(get_int(&host.enrolled), "host: the event enrolled came");
    {   /* the NAT probe at login (the welcome's ticket, probe_keys, probe: E1 on the UDP relay's port, E2) */
        npf_node_info ni;
        char nat[200];
        int probe = env("E2E_PROBE", NULL) != NULL;
        WAIT_UNTIL(nat_of(&host, nat, sizeof nat), 15000);
        npf_node_get(host.n, &ni);
        if (probe)
            /* one probe server (E1, E2: no E3) leaves the mapping UNKNOWN when M1 = M2, as here */
            check(!strncmp(nat, "nat: udp=1 ", 11) && !strstr(nat, "alloc=UNKNOWN") && !strstr(nat, "filter=UNKNOWN")
                  && ni.public_addr[0], "host: NAT profile measured (%s; public %s)", nat, ni.public_addr);
        else
            check(!ni.public_addr[0], "host: no NAT probe without a UDP relay (%s)", nat);
    }
    if (!host.number)
        goto out;
    rc = npf_pairing_password_set(host.n, "pairing-e2e-123", err, sizeof err);
    check(rc == NPF_OK || rc == NPF_ESAVE, "host: pairing password set");

    /* ---- an account logged in on the host: its owner (share codes need one) ---- */
    if (env("E2E_ACCOUNT", NULL)) {
        char data[256], *st;
        snprintf(data, sizeof data, "{\"login\":\"%s\",\"password\":\"%s\"}", env("E2E_ACCOUNT", ""),
                 env("E2E_PASSWORD", ""));
        rc = npf_request(host.n, "account_login", data, 1, reply_cb, NULL);
        WAIT_UNTIL(locked_int(&rq_done), 10000);
        check(rc == NPF_OK && rq_ok, "host: account_login %s", rq_reply);
        sleep_ms(1500);                     /* the owner as the host takes it (or refuses it: owner_reset) */
        st = npf_status_json(host.n);
        {
            const char *o = st ? strstr(st, "\"owner\":") : NULL;
            printf("host status: %.40s\n", o ? o : "(no owner key)");
        }
        npf_free(st);
        pthread_mutex_lock(&shmu);
        rq_done = 0;
        pthread_mutex_unlock(&shmu);
    }


    /* ---- the device calls by number with the password: E2E_DEV_ROLE=node a NODE
     * without a credential (no number: logs in as a client, keeps local.json), else a CLIENT ---- */
    if (!make(&dev, ddir, dev_role, NULL, NULL))
        goto out;
    check(npf_start(dev.n) == NPF_OK, "device: started");
    WAIT_UNTIL(is_online(dev.n), 20000);
    check(is_online(dev.n) && number_of(dev.n) == 0, "device: online (%s role, no number)",
          dev_role == NPF_ROLE_NODE ? "node" : "client");
    svc_reset();
    check(call_and_talk(&dev, &host, "pairing-e2e-123", "first call (password pairing)"), "first call: bytes both ways");

    /* ---- the platform restarts: the host logs in again; a call again (pinned key) ---- */
    if (*restart && strcmp(restart, "0")) {
        int offs = get_int(&host.offlines);
        printf("restarting the platform: %s\n", restart);
        fflush(stdout);
        rc = system(restart);
        check(rc == 0, "the platform restarted");
        WAIT_UNTIL(get_int(&host.offlines) > offs, 15000);
        check(get_int(&host.offlines) > offs, "host: went offline with the platform");
        WAIT_UNTIL(is_online(host.n), 60000);
        check(is_online(host.n) && number_of(host.n) == host.number, "host: online again, the same number");
        if (env("E2E_ACCOUNT", NULL)) {
            npf_node_info ni;
            check(npf_node_get(host.n, &ni) == NPF_OK && ni.account_id != 0,
                  "host: its account session again after the restart (account %llu)", (unsigned long long)ni.account_id);
        }
        WAIT_UNTIL(is_online(dev.n), 60000);
        check(is_online(dev.n), "device: online again");
        check(get_int(&list_taken) > 0, "host: took the server list signed again meanwhile (a higher serial)");
        svc_reset();
        check(call_and_talk(&dev, &host, NULL, "second call (after the restart, pinned key)"),
              "second call: bytes both ways");
    }

    /* ---- the device restarts (ycode's window: a NODE without a credential keeps
     * its pinned host keys in data_dir): no password needed ---- */
    if (env("E2E_DEV_RESTART", NULL)) {
        npf_stop(dev.n);
        npf_destroy(dev.n);
        memset(&dev, 0, sizeof dev);
        dev.name = "device";
        if (!make(&dev, ddir, dev_role, NULL, NULL))
            goto out;
        npf_start(dev.n);
        WAIT_UNTIL(is_online(dev.n), 20000);
        check(is_online(dev.n) && number_of(dev.n) == 0, "device: started again, online, still no number");
        svc_reset();
        check(call_and_talk(&dev, &host, NULL, "device restarted (pinned key from data_dir)"),
              "device restart: bytes both ways without a password");
    }

    /* ---- a share code: the host makes one, a second device resolves and pairs ---- */
    if (env("E2E_SHARE", NULL)) {
        npf_share_opt so;
        char loc[8], data[64], node[24];
        npf_share_opt_init(&so);
        so.uses = 1;
        rc = npf_share_new(host.n, &so, share_cb, NULL, err, sizeof err);
        check(rc == NPF_OK, "host: npf_share_new (%s)", rc == NPF_OK ? "ok" : err);
        WAIT_UNTIL(locked_int(&sh_done), 10000);
        check(locked_int(&sh_done) && sh_rc == NPF_OK && strlen(sh_code) == 14, "host: share code %s", sh_code);
        if (sh_rc == NPF_OK && strlen(sh_code) == 14) {
            if (!make(&dev2, d2dir, NPF_ROLE_CLIENT, NULL, NULL))
                goto out;
            npf_start(dev2.n);
            WAIT_UNTIL(is_online(dev2.n), 20000);
            snprintf(loc, sizeof loc, "%.4s", sh_code);
            snprintf(data, sizeof data, "{\"locator\":\"%s\"}", loc);
            rc = npf_request(dev2.n, "share_resolve", data, 0, reply_cb, NULL);
            WAIT_UNTIL(locked_int(&rq_done), 10000);
            json_str(rq_reply, "node", node, sizeof node);
            check(rc == NPF_OK && rq_ok && strtoull(node, NULL, 10) == host.number, "device2: share_resolve %s -> %s",
                  loc, node);
            svc_reset();
            check(call_and_talk(&dev2, &host, sh_code, "share code pairing"), "share code call: bytes both ways");
        }
    }

    /* ---- a device without UDP: the WS relay on its side, bridged to the host's UDP allocation ---- */
    if (env("E2E_BRIDGE", NULL)) {
        static inst dev3 = {.name = "device3"};
        char d3dir[512];
        snprintf(d3dir, sizeof d3dir, "%s/dev3", dir);
        setenv("NPF_NO_UDP", "1", 1);            /* read by npf_create */
        make(&dev3, d3dir, NPF_ROLE_CLIENT, NULL, NULL);
        unsetenv("NPF_NO_UDP");
        if (dev3.n) {
            npf_start(dev3.n);
            WAIT_UNTIL(is_online(dev3.n), 20000);
            svc_reset();
            check(call_and_talk(&dev3, &host, "pairing-e2e-123", "no UDP (WS relay)"), "no UDP: bytes both ways");
            check(!strcmp(dev3.path, "ws relay"), "no UDP: the device's path is the WS relay (%s)", dev3.path);
            npf_stop(dev3.n);
            npf_destroy(dev3.n);
        }
    }

    /* ---- a device whose UDP relay is unreachable: relay_switch to the WS relay ---- */
    if (env("E2E_SWITCH", NULL)) {
        static inst dev4 = {.name = "device4"};
        char d4dir[512];
        snprintf(d4dir, sizeof d4dir, "%s/dev4", dir);
        /* (libnpf keeps a pointer into the environment: set while the instance lives) */
        setenv("NPF_TEST_BLOCK_RELAY", env("E2E_SWITCH", ""), 1);
        make(&dev4, d4dir, NPF_ROLE_CLIENT, NULL, NULL);
        if (dev4.n) {
            npf_start(dev4.n);
            WAIT_UNTIL(is_online(dev4.n), 20000);
            svc_reset();
            check(call_and_talk(&dev4, &host, "pairing-e2e-123", "UDP relay unreachable (relay_switch)"),
                  "relay_switch: bytes both ways");
            check(!strcmp(dev4.path, "ws relay"), "relay_switch: the device moved to the WS relay (%s)", dev4.path);
            npf_stop(dev4.n);
            npf_destroy(dev4.n);
        }
        unsetenv("NPF_TEST_BLOCK_RELAY");
    }

    /* ---- a session on the WS relay comes back to the UDP relay ----
     * UDP gone and back (NPF_TEST_WS_FILE: the node's no_udp while the file
     * is there): the session moves to the WS relay and back (udp_back); it
     * needs a NAT profile with udp=1 (path_mgr.c PM_IN_UDP), the probe's */
    if (env("E2E_SWITCH", NULL) && env("E2E_PROBE", NULL)) {
        static inst dev5 = {.name = "device5"};
        char d5dir[512], wsf[600];
        FILE *f;
        char nat[200];
        int p;
        snprintf(d5dir, sizeof d5dir, "%s/dev5", dir);
        snprintf(wsf, sizeof wsf, "%s/dev5.no-udp", dir);
        setenv("NPF_TEST_WS_FILE", wsf, 1);
        make(&dev5, d5dir, NPF_ROLE_CLIENT, NULL, NULL);
        if (dev5.n) {
            npf_start(dev5.n);
            WAIT_UNTIL(is_online(dev5.n) && nat_of(&dev5, nat, sizeof nat), 20000);
            check(!strncmp(nat, "nat: udp=1 ", 11), "UDP back: the device's profile (%s)", nat);
            if (call_keep(&dev5, &host, "pairing-e2e-123", "UDP back")) {
                WAIT_UNTIL(path_of(&dev5) == NPF_PATH_UDP_RELAY, 10000);
                p = path_of(&dev5);
                check(p == NPF_PATH_UDP_RELAY, "UDP back: on the UDP relay first (%s)", path_name(p));
                if ((f = fopen(wsf, "w")) != NULL)
                    fclose(f);
                WAIT_UNTIL(path_of(&dev5) == NPF_PATH_WS_RELAY, 20000);
                p = path_of(&dev5);
                check(p == NPF_PATH_WS_RELAY, "UDP back: UDP gone, the session on the WS relay (%s)", path_name(p));
                check(echo(&dev5, &host, "on the WS relay"), "UDP back: bytes both ways on the WS relay");
                remove(wsf);
                WAIT_UNTIL(path_of(&dev5) == NPF_PATH_UDP_RELAY, 20000);
                p = path_of(&dev5);
                check(p == NPF_PATH_UDP_RELAY, "UDP back: UDP again, the same session back on the UDP relay (%s)", path_name(p));
                check(echo(&dev5, &host, "back on the UDP relay"), "UDP back: bytes both ways back on the UDP relay");
            }
            npf_stop(dev5.n);
            npf_destroy(dev5.n);
        }
        unsetenv("NPF_TEST_WS_FILE");
    }

    /* the UDP relay unreachable, then reachable again (NPF_TEST_BLOCK_RELAY
     * changed in place: libnpf keeps the pointer getenv gave): on the WS
     * relay while UDP works, the UDP relay is tried again after udp_again
     * (NPF_TEST_UDP_AGAIN_MS, 300 s by default) */
    if (env("E2E_SWITCH", NULL) && env("E2E_PROBE", NULL)) {
        static inst dev6 = {.name = "device6"};
        char d6dir[512], *blk;
        int p;
        snprintf(d6dir, sizeof d6dir, "%s/dev6", dir);
        setenv("NPF_TEST_BLOCK_RELAY", env("E2E_SWITCH", ""), 1);
        setenv("NPF_TEST_UDP_AGAIN_MS", "4000", 1);
        make(&dev6, d6dir, NPF_ROLE_CLIENT, NULL, NULL);
        if (dev6.n) {
            npf_start(dev6.n);
            WAIT_UNTIL(is_online(dev6.n), 20000);
            if (call_keep(&dev6, &host, "pairing-e2e-123", "UDP again")) {
                WAIT_UNTIL(path_of(&dev6) == NPF_PATH_WS_RELAY, 20000);
                p = path_of(&dev6);
                check(p == NPF_PATH_WS_RELAY, "UDP again: the UDP relay blocked, on the WS relay (%s)", path_name(p));
                if ((blk = getenv("NPF_TEST_BLOCK_RELAY")) != NULL)
                    blk[0] = '#';                   /* no longer the relay's address */
                WAIT_UNTIL(path_of(&dev6) == NPF_PATH_UDP_RELAY, 30000);
                p = path_of(&dev6);
                check(p == NPF_PATH_UDP_RELAY, "UDP again: the UDP relay reachable, the session back on it after udp_again (%s)", path_name(p));
                check(echo(&dev6, &host, "UDP again"), "UDP again: bytes both ways");
            }
            npf_stop(dev6.n);
            npf_destroy(dev6.n);
        }
        unsetenv("NPF_TEST_UDP_AGAIN_MS");
        unsetenv("NPF_TEST_BLOCK_RELAY");
    }

out:
    if (dev2.n) { npf_stop(dev2.n); npf_destroy(dev2.n); }
    if (dev.n) { npf_stop(dev.n); npf_destroy(dev.n); }
    if (host.n) { npf_stop(host.n); npf_destroy(host.n); }
    printf("%s: %d failed\n", fails ? "FAIL" : "PASS", fails);
    return fails ? 1 : 0;
}
