package main

// lght - toggle the lamp of a Wyze floodlight camera over the LAN (TUTK + DTLS).
//
//   WYZ_TIMEOUT=<seconds> caps the run (default 20).
//
//   lght                     read lamp state (camera.conf in this folder)
//   lght on                  lamp on
//   lght off                 lamp off
//   lght discover [ip]       LAN-broadcast for the camera's UDP port
//   lght on other.conf       same, but read the camera from other.conf
//   lght -c other.conf off   same, explicit flag form
//
// A config path may be given as a bare argument or with -c/--conf; without one
// the current directory is used.
//
// Exit code of `lght` is always 0 (even on errors) - the answer is on stdout:
//   1                lamp ON   (AUTO counts as "not off")
//   0                lamp OFF
//   ? reason         no state read, or the send failed / bad config
// `on`/`off` print the state they set (1 / 0).  WYZ_VERBOSE=1 adds the raw ack.
//
// Nothing about the camera is hardcoded here: it is read from a config file.
// Lookup order (see README for how to fill it in):
//   1. the path given on the command line (bare argument, or -c / --conf)
//   2. else $WYZ_CONF
//   3. else ./camera.conf (the current directory)
//   4. else camera.conf next to this executable
// Keys: host uid enr mac model
//   WYZ_HOST WYZ_UID WYZ_ENR WYZ_MAC WYZ_MODEL override single values in code

import (
    "fmt"
    "os"
    "strings"

    "wyzefl/pkg/wyze"
    "wyzefl/pkg/tutk/dtls"
)

// envOr returns the env value for k, or d when unset.
func envOr(k string, d string) string {
    v := os.Getenv(k)
    if v == "" {
        return d
    }
    return v
}

// verbose is WYZ_VERBOSE=1: print the raw reply/ack after the 1/0 token.
func verbose() bool {
    return envOr("WYZ_VERBOSE", "") == "1"
}

// confPath is the config file we will read: the path given on the command line
// (arg, "" if none), else $WYZ_CONF, else ./camera.conf, else camera.conf next
// to the executable (so a Windows double-click works).
func confPath(arg string) string {
    if arg != "" {
        return arg
    }
    p := os.Getenv("WYZ_CONF")
    if p != "" {
        return p
    }
    if b, _ := os.ReadFile("camera.conf"); b != nil {
        return "camera.conf"
    }
    exe, _ := os.Executable()
    i := strings.LastIndexByte(exe, '/')
    j := strings.LastIndexByte(exe, '\\')
    if j > i {
        i = j
    }
    if i > 0 {
        q := exe[0:i+1] + "camera.conf"
        if b, _ := os.ReadFile(q); b != nil {
            return q
        }
    }
    return "camera.conf"
}

// readCfg parses "key = value" lines.  '#' comments, blank lines ignored.
// "WYZ_MAC=..." and "mac = ..." are the same key.
func readCfg(path string) map[string]string {
    out := map[string]string{}
    b, _ := os.ReadFile(path)
    if b == nil {
        return out
    }
    for _, line := range strings.Split(string(b), "\n") {
        line = strings.TrimSpace(line)
        if line == "" || strings.HasPrefix(line, "#") {
            continue
        }
        i := strings.IndexByte(line, '=')
        if i < 0 {
            continue
        }
        k := strings.ToLower(strings.TrimSpace(line[0:i]))
        v := strings.TrimSpace(line[i+1:])
        if strings.HasPrefix(k, "wyz_") {
            k = strings.ToLower(k[4:])
        }
        if v != "" {
            out[k] = v
        }
    }
    return out
}

// pick is a nil-safe map read.
func pick(c map[string]string, k string) string {
    if v, ok := c[k]; ok {
        return v
    }
    return ""
}

// writeHost caches the ip:port a dial actually used by rewriting the `host` line
// of the config file (comments and every other key stay as they are). This is the
// port cache: discovering the port needs a LAN search, and the camera answers that
// only under sparse probing, so it is looked up once and reused by later runs.
func writeHost(cf string, ip string, port int) {
    b, _ := os.ReadFile(cf)
    if b == nil {
        return
    }
    s := string(b)
    out := ""
    changed := false
    for {
        i := strings.IndexByte(s, '\n')
        line := s
        if i >= 0 {
            line = s[0:i]
            s = s[i+1:]
        }
        t := line
        for len(t) > 0 && (t[0] == ' ' || t[0] == '\t') {
            t = t[1:]
        }
        if strings.HasPrefix(t, "host") {
            j := strings.IndexByte(t, '=')
            if j >= 0 {
                cr := ""
                if len(t) > 0 && t[len(t)-1] == '\r' {
                    cr = "\r"
                }
                line = line[0 : len(line)-len(t)] + "host = " + ip + ":" + fmt.Sprintf("%d", port) + cr
                changed = true
            }
        }
        if i >= 0 {
            out += line + "\n"
        } else {
            out += line
            break
        }
    }
    if changed {
        _ = os.WriteFile(cf, []byte(out), 0o644)
    }
}

// camera returns host uid enr mac model from the config file cf; env wins.
func camera(conf string) map[string]string {
    c := readCfg(conf)
    out := map[string]string{}
    for _, k := range []string{"host", "uid", "enr", "mac", "model"} {
        out[k] = envOr("WYZ_" + strings.ToUpper(k), pick(c, k))
    }
    return out
}

// stripPort drops the ":port" part of a host value ("" if there is none).
func stripPort(h string) string {
    i := strings.IndexByte(h, ':')
    if i > 0 {
        return h[0:i]
    }
    return h
}

func url(c map[string]string) string {
    u := "udp://" + pick(c, "host") +
        "?dtls=true&uid=" + pick(c, "uid") +
        "&enr=" + pick(c, "enr") +
        "&mac=" + pick(c, "mac") +
        "&model=" + pick(c, "model")
    if verbose() {
        u += "&verbose=true"      // frame/transport trace on stdout, after the token
    }
    return u
}

func state(s string) string {
    switch s {
    case "1":
        return "ON"
    case "2":
        return "OFF"
    case "3":
        return "AUTO"
    }
    return "?"
}

// isIP is a bare dotted quad, e.g. 192.168.1.10 (no port).
func isIP(s string) bool {
    dots := 0
    for i := 0; i < len(s); i++ {
        if s[i] == '.' {
            dots++
            continue
        }
        if s[i] < '0' || s[i] > '9' {
            return false
        }
    }
    return dots == 3
}

// findPort sweeps for the camera's current local-P2P UDP port (DiscoverPort in
// pkg/tutk/dtls) and caches it in the config file. The camera ignores the LAN
// search relay on some models, so the sweep is the only reliable way to learn the
// number -- and it is cached precisely so that later runs do not pay it again.
func findPort(cf string, c map[string]string, ipIn string, loud bool) int {
    ip := stripPort(ipIn)
    if ip == "" {
        ip = stripPort(pick(c, "host"))
    }
    key := string(dtls.CalculateAuthKey(pick(c, "enr"), pick(c, "mac")))
    lo := envNum("WYZ_PORT_LO", 1024)
    hi := envNum("WYZ_PORT_HI", 65535)
    secs := envNum("WYZ_SWEEP_SEC", 120)
    a, e := dtls.DiscoverPort(ip, pick(c, "uid"), key, pick(c, "enr"), lo, hi, secs)
    if a == nil {
        if loud {
            fmt.Printf("? port sweep failed: %v\n", e)
        }
        return 0
    }
    if loud {
        fmt.Printf("host=%s:%d\n", a.IP.String(), a.Port)
    }
    writeHost(cf, a.IP.String(), a.Port)
    return a.Port
}

// envNum reads an integer env var, falling back to d.
func envNum(k string, d int) int {
    v := envOr(k, "")
    n := 0
    for i := 0; i < len(v); i++ {
        if v[i] >= '0' && v[i] <= '9' {
            n = n*10 + int(v[i]-'0')
        }
    }
    if n > 0 {
        return n
    }
    return d
}

// cmdWord is the argument if it is one of the four verbs, else "" (then the
// argument is a config path or an ip).
func cmdWord(s string) string {
    switch s {
    case "status":
        return "status"
    case "on":
        return "on"
    case "off":
        return "off"
    case "discover":
        return "discover"
    }
    return ""
}

func main() {
    what := "status"
    confArg := ""
    dip := ""
    a := os.Args
    for i := 1; i < len(a); i++ {
        s := a[i]
        if s == "-c" || s == "--conf" {
            if i+1 < len(a) {
                confArg = a[i+1]
                i++
            }
            continue
        }
        if s == "" {
            continue
        }
        if isIP(s) {
            dip = s
            continue
        }
        w := cmdWord(s)
        if w != "" {
            what = w
            continue
        }
        if confArg == "" {
            confArg = s
        }
    }
    cf := confPath(confArg)
    if confArg != "" {
        if b, _ := os.ReadFile(cf); b == nil {
            fmt.Printf("? no config file at %s\n", cf)
            return
        }
    }
    c := camera(cf)
    for _, k := range []string{"host", "uid", "enr", "mac", "model"} {
        if pick(c, k) == "" {
            fmt.Printf("? missing '%s' in %s - see README (or wyzevars.py)\n", k, cf)
            return
        }
    }
    if what == "discover" {
        ip := pick(c, "host")
        if dip != "" {
            ip = dip
        }
        findPort(cf, c, ip, true)
        return
    }
    var sw string
    switch what {
    case "on":
        sw = "1"
    case "off":
        sw = "2"
    default:
        sw = ""
    }
    budget := 20
    t := envOr("WYZ_TIMEOUT", "20")
    n := 0
    for i := 0; i < len(t); i++ {
        if t[i] >= '0' && t[i] <= '9' {
            n = n*10 + int(t[i] - '0')
        }
    }
    if n > 0 {
        budget = n
    }
    // Cache the port every dial resolves, so runs after the first skip the LAN
    // search (see writeHost and lanEveryMS in pkg/tutk/dtls/).
    wyze.SetPortFn(func(ip string, port int) {
        writeHost(cf, ip, port)
    })
    cur, wr, err := wyze.Light(url(c), sw, budget)
    if err != nil && pick(c, "host") != stripPort(pick(c, "host")) {
        // The cached port may be stale (a rebooted camera gets a new UDP port):
        // sweep once to learn the current one -- findPort caches it -- then retry
        // with that number.
        p := findPort(cf, c, pick(c, "host"), verbose())
        if p > 0 {
            c["host"] = stripPort(pick(c, "host")) + ":" + fmt.Sprintf("%d", p)
            left := budget / 2
            if left < 8 {
                left = 8
            }
            cur2, wr2, err2 := wyze.Light(url(c), sw, left)
            if err2 == nil {
                cur = cur2
                wr = wr2
                err = err2
            }
        }
    }
    if err != nil {
        fmt.Printf("? %v (budget %ds, set WYZ_TIMEOUT to change)\n", err, budget)
        return
    }
    // one token on stdout: 1 = lamp on, 0 = lamp off, ? = no state / send failed
    if sw == "1" {
        fmt.Printf("1\n")
        detail(wr, cur)
        return
    }
    if sw == "2" {
        fmt.Printf("0\n")
        detail(wr, cur)
        return
    }
    if cur == "1" || cur == "3" {
        fmt.Printf("1\n")           // ON (AUTO counts as "not off")
        detail(wr, cur)
        return
    }
    if cur == "2" {
        fmt.Printf("0\n")
        detail(wr, cur)
        return
    }
    fmt.Printf("? no switch in reply\n")
}

// detail prints the raw ack/state AFTER the 1/0 token, only under WYZ_VERBOSE=1,
// so `head -1` of the output is always the state.
func detail(wr string, cur string) {
    if !verbose() {
        return
    }
    if wr != "" {
        fmt.Printf("sent: %s\n", wr)
    }
    if cur != "" {
        fmt.Printf("switch=%s -> %s\n", cur, state(cur))
    }
}
