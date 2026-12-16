/* natnode: one libnpf node of the NAT lab (e2e/natlab/run.sh), run inside a home namespace behind a router's NAT.
 *
 *   natnode host DIR       enrols (E2E_MODEL_CRED), publishes "ycode", sets the pairing password, writes its
 *                          number to DIR/number and its NAT profile to DIR/nat; runs until DIR/stop exists
 *   natnode device DIR NUM calls NUM with the password, waits for the session and then for a direct path
 *                          (E2E_WAIT_MS, default 30000), prints one line
 *                          RESULT {"nat":..., "up_ms":..., "direct_ms":..., "path":..., "rounds":...}
 *                          and the round lines libnpf logged, then ends the call (a line CALLING just before it
 *                          calls: the lab counts the NATs' mappings from there)
 *
 * Environment: E2E_ROOT, E2E_LIST (ycode-platform config), E2E_SERIAL (the host's), E2E_LOG=1 libnpf's lines on
 * stderr. */
#define _POSIX_C_SOURCE 200809L
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

#include "npf.h"

#define PASSWORD "pairing-natlab-123"

static pthread_mutex_t mu = PTHREAD_MUTEX_INITIALIZER;
static char nat_line[256], rounds[2048], fail_line[256];
static uint32_t session;
static char spath[32];
static int nrounds;
static uint8_t root[32], list[65536];
static size_t list_len;
static npf_t *g_n;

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

static size_t unb64(const char *s, uint8_t *out, size_t cap)
{
    size_t o = 0;
    uint32_t acc = 0;
    int bits = 0, v;
    for (; *s; s++) {
        char c = *s;
        v = c >= 'A' && c <= 'Z' ? c - 'A' : c >= 'a' && c <= 'z' ? c - 'a' + 26 : c >= '0' && c <= '9' ? c - '0' + 52
            : c == '-' ? 62 : c == '_' ? 63 : -1;
        if (v < 0)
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

/* a JSON-safe copy (the lines go into RESULT) */
static void jcopy(char *out, size_t cap, const char *s)
{
    size_t o = 0;
    for (; *s && o + 2 < cap; s++)
        if (*s != '"' && *s != '\\' && (unsigned char)*s >= 32)
            out[o++] = *s;
    out[o] = 0;
}

static void on_log(void *user, int level, const char *line)
{
    const char *p;
    (void)user;
    pthread_mutex_lock(&mu);
    if ((p = strstr(line, "nat: udp=")))
        jcopy(nat_line, sizeof nat_line, p);
    if ((p = strstr(line, "punch round")) || (p = strstr(line, "direct path")) || (p = strstr(line, "punching failed"))
        || (p = strstr(line, "S2B: the peer")) || (p = strstr(line, "S2: the")) || (p = strstr(line, "let go"))
        || (p = strstr(line, "busy until"))) {
        size_t l = strlen(rounds);
        char t[200];
        jcopy(t, sizeof t, p);
        nrounds += strstr(line, "punch round") != NULL;
        if (l + strlen(t) + 4 < sizeof rounds)
            snprintf(rounds + l, sizeof rounds - l, "%s%s", l ? " | " : "", t);
        if (strstr(line, "punching failed"))
            jcopy(fail_line, sizeof fail_line, p);
    }
    pthread_mutex_unlock(&mu);
    if (getenv("E2E_LOG") && level >= NPF_LEVEL_INFO)
        fprintf(stderr, "%s\n", line);
}

static void on_event(void *user, const char *name, const char *json)
{
    (void)user;
    if (getenv("E2E_LOG"))
        fprintf(stderr, "event %s %s\n", name, json);
}

static void on_session(void *user, uint32_t s, int up, const char *info)
{
    const char *p;
    (void)user;
    pthread_mutex_lock(&mu);
    if (up) {
        session = s;
        if ((p = strstr(info, "\"path\":\""))) {
            p += 8;
            snprintf(spath, sizeof spath, "%.*s", (int)strcspn(p, "\""), p);
        }
    } else if (session == s)
        session = 0;
    pthread_mutex_unlock(&mu);
}

static void on_service(void *user, uint32_t s, uint32_t service, const char *res, const char *svc, const char *proto,
                       const char *can, const char *body)
{
    uint32_t ch = 0;
    (void)user, (void)s, (void)svc, (void)can, (void)body, (void)proto;
    npf_service_answer(g_n, service, !strcmp(res, "ycode"), NULL, NULL, 0, &ch);
}

static npf_t *make(const char *dir, int role, const char *cred)
{
    npf_options o;
    npf_setup s;
    npf_callbacks cb;
    char err[256];
    npf_t *n = NULL;
    mkdir(dir, 0700);
    npf_setup_init(&s);
    s.roots = (const uint8_t (*)[32])root;
    s.nroots = 1;
    s.serverlist = list;
    s.serverlist_len = list_len;
    s.no_portmap = 1;
    s.no_hosted_trust = 1;
    if (role == NPF_ROLE_NODE && cred) {
        s.model_cred = cred;
        s.serial = getenv("E2E_SERIAL") ? getenv("E2E_SERIAL") : "natlab-host";
        s.hw_info = "natlab-board|natlab-disk|natlab-mac";
        s.model = "ycode";
        s.machine_peers = 1;
    }
    npf_callbacks_init(&cb);
    cb.log = on_log;
    cb.event = on_event;
    cb.session = on_session;
    cb.service_request = on_service;
    npf_options_init(&o);
    o.role = role;
    o.data_dir = dir;
    o.setup = &s;
    o.cb = &cb;
    o.app_name = "ycode";
    o.app_ver = "0.0.1-natlab";
    o.log_level = NPF_LEVEL_INFO;
    o.overrides = "remote_admin = off\n";
    if (npf_create(&o, &n, err, sizeof err) != NPF_OK) {
        fprintf(stderr, "natnode: npf_create: %s\n", err);
        exit(1);
    }
    g_n = n;
    return n;
}

static int online(npf_t *n, uint64_t *num)
{
    npf_node_info ni;
    if (npf_node_get(n, &ni) != NPF_OK || !ni.online)
        return 0;
    if (num)
        *num = ni.number;
    return 1;
}

static int have_nat(void)
{
    int r;
    pthread_mutex_lock(&mu);
    r = nat_line[0] != 0;
    pthread_mutex_unlock(&mu);
    return r;
}

static int path_now(npf_t *n)
{
    npf_session_info si;
    uint32_t s;
    pthread_mutex_lock(&mu);
    s = session;
    pthread_mutex_unlock(&mu);
    return s && npf_session_get(n, s, &si) == NPF_OK ? si.path : 0;
}

static void write_file(const char *dir, const char *name, const char *text)
{
    char p[600], t[620];
    FILE *f;
    snprintf(p, sizeof p, "%s/%s", dir, name);
    snprintf(t, sizeof t, "%s.tmp", p);
    if ((f = fopen(t, "w"))) {
        fputs(text, f);
        fclose(f);
        rename(t, p);
    }
}

static int host(const char *dir)
{
    npf_t *n = make(dir, NPF_ROLE_NODE, getenv("E2E_MODEL_CRED"));
    npf_resource r;
    static const char *const proto[] = {"ycode/1"};
    char err[256], num[32], stop[600];
    uint64_t number = 0;
    struct stat st;
    npf_resource_init(&r);
    r.type = NPF_RES_APP;
    r.name = r.svc = "ycode";
    r.proto = proto;
    r.nproto = 1;
    npf_resource_put(n, &r, err, sizeof err);
    npf_start(n);
    WAIT_UNTIL(online(n, &number) && number && have_nat(), 40000);
    if (!number) {
        fprintf(stderr, "natnode host: not online\n");
        return 1;
    }
    npf_pairing_password_set(n, PASSWORD, err, sizeof err);
    pthread_mutex_lock(&mu);
    write_file(dir, "nat", nat_line);
    pthread_mutex_unlock(&mu);
    snprintf(num, sizeof num, "%llu", (unsigned long long)number);
    write_file(dir, "number", num);
    snprintf(stop, sizeof stop, "%s/stop", dir);
    while (stat(stop, &st) != 0)
        sleep_ms(100);
    pthread_mutex_lock(&mu);
    write_file(dir, "rounds", rounds);
    pthread_mutex_unlock(&mu);
    npf_stop(n);
    npf_destroy(n);
    return 0;
}

static int device(const char *dir, const char *number)
{
    npf_t *n = make(dir, NPF_ROLE_NODE, NULL);
    npf_peer_opt po;
    uint32_t peer = 0;
    char err[256];
    int64_t t0, up = -1, direct = -1;
    int wait = getenv("E2E_WAIT_MS") ? atoi(getenv("E2E_WAIT_MS")) : 30000, p;
    npf_start(n);
    WAIT_UNTIL(online(n, NULL) && have_nat(), 40000);
    npf_peer_opt_init(&po);
    po.target = NPF_TARGET_NUMBER;
    po.number = strtoull(number, NULL, 10);
    po.password = PASSWORD;
    po.connect = NPF_CONNECT_ONCE;
    po.flags = NPF_CONFIGURED;
    printf("CALLING\n");   /* (the lab counts the NATs' mappings from here) */
    t0 = now_ms();
    if (npf_peer_create(n, &po, &peer, err, sizeof err) != NPF_OK) {
        printf("RESULT {\"error\":\"npf_peer_create\"}\n");
        return 1;
    }
    WAIT_UNTIL(path_now(n) != 0, 40000);
    if (path_now(n))
        up = now_ms() - t0;
    WAIT_UNTIL(path_now(n) == NPF_PATH_DIRECT, wait);
    if ((p = path_now(n)) == NPF_PATH_DIRECT)
        direct = now_ms() - t0;
    sleep_ms(1500);     /* (the callee's result reaches the platform) */
    pthread_mutex_lock(&mu);
    printf("RESULT {\"nat\":\"%s\",\"up_ms\":%lld,\"direct_ms\":%lld,\"path\":\"%s\",\"rounds\":%d,\"log\":\"%s\"}\n", nat_line,
           (long long)up, (long long)direct,
           p == NPF_PATH_DIRECT ? "direct" : p == NPF_PATH_UDP_RELAY ? "udp relay" : p == NPF_PATH_WS_RELAY ? "ws relay" : "none",
           nrounds, rounds);
    pthread_mutex_unlock(&mu);
    fflush(stdout);
    npf_peer_remove(n, peer);
    sleep_ms(1000);
    npf_stop(n);
    npf_destroy(n);
    return 0;
}

int main(int argc, char **argv)
{
    if (argc < 3 || !getenv("E2E_ROOT") || !getenv("E2E_LIST")) {
        fprintf(stderr, "usage: natnode host DIR | natnode device DIR NUMBER (E2E_ROOT, E2E_LIST set)\n");
        return 2;
    }
    if (unb64(getenv("E2E_ROOT"), root, sizeof root) != 32 || !(list_len = unb64(getenv("E2E_LIST"), list, sizeof list))) {
        fprintf(stderr, "natnode: E2E_ROOT / E2E_LIST\n");
        return 2;
    }
    setvbuf(stdout, NULL, _IOLBF, 0);
    if (!strcmp(argv[1], "host"))
        return host(argv[2]);
    if (!strcmp(argv[1], "device") && argc > 3)
        return device(argv[2], argv[3]);
    return 2;
}
