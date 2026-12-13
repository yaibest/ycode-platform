/* End to end against the real libnpf 0.9.28: a host (NODE) enrols with the
 * platform's model credential and gets a number, publishes the app resource
 * "ycode" (proto "ycode/1"); a device (CLIENT) calls it by number with the
 * pairing password, opens the service, and bytes go both ways on its main
 * channel over the relay. Then the platform restarts (E2E_RESTART), the
 * host logs in again, and the device calls again (pinned key now: IK).
 * Then a share code: the host makes one, the device resolves its locator
 * and pairs with it (a second device).
 *
 * Environment (e2e/run.sh sets it from `ycode-platform config`):
 *   E2E_ROOT        the root public key, base64url
 *   E2E_LIST        the signed server list, base64url
 *   E2E_MODEL_CRED  NPFV2...
 *   E2E_DIR         a scratch directory (host/, dev/, dev2/ made in it)
 *   E2E_RESTART     a shell command restarting the platform ("" skips that part)
 *   E2E_SHARE       1: also the share code part
 *   E2E_LOG         1: libnpf's log lines (info) to stderr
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

/* libnpf's internal (npf/sys.h, linked from libnpf_common.a): the sockets'
 * hook. A test on 127.0.0.1 on a machine whose default route is a VPN:
 * libnpf would bind its sockets to the physical interface (connect_mode
 * p2p), which cannot reach the loopback address */
typedef int (*npf_udp_hook_fn)(int fd, int family, void *arg);
void npf_udp_hook_set(npf_udp_hook_fn fn, void *arg);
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
} inst;

static int list_taken;                      /* a host log line said a new server list was taken */

static void on_log(void *user, int level, const char *line)
{
    inst *i = user;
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
    o.overrides = "remote_admin = off\n";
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
    dev->rxlen = 0;
    dev->rx[0] = 0;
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

out:
    if (dev2.n) { npf_stop(dev2.n); npf_destroy(dev2.n); }
    if (dev.n) { npf_stop(dev.n); npf_destroy(dev.n); }
    if (host.n) { npf_stop(host.n); npf_destroy(host.n); }
    printf("%s: %d failed\n", fails ? "FAIL" : "PASS", fails);
    return fails ? 1 : 0;
}
