package probe

import (
	_ "embed"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed modules/system.json
var systemManifest []byte

// keyValues reads lines KEY=value with shell quotes, as in os-release.
func keyValues(s string) map[string]string {
	out := map[string]string{}
	for line := range strings.Lines(s) {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			quote := v[0]
			v = v[1 : len(v)-1]
			if quote == '"' {
				v = strings.NewReplacer(`\"`, `"`, `\\`, `\`, `\$`, `$`, "\\`", "`").Replace(v)
			}
		}
		out[k] = v
	}
	return out
}

func number(s string) (int64, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n, err == nil && n >= 0
}

func first(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func parseSystem(out map[string]string, env Env) Values {
	if onWindows(out) {
		return systemWindows(out, env)
	}
	v := Values{}
	put := func(field string, n int64, ok bool) {
		if ok {
			v[field] = n
		}
	}
	if f := strings.Fields(out["uname"]); len(f) >= 4 {
		// "Linux name 6.12.0 x86_64"; macOS and BSD keep this order as well
		v["hostname"], v["kernel"], v["architecture"] = f[1], f[0]+" "+strings.Join(f[2:len(f)-1], " "), f[len(f)-1]
		v["os_name"], v["os_id"] = f[0], strings.ToLower(f[0])
	}
	if s, ok := out["os_release"]; ok {
		kv := keyValues(s)
		if name := first(kv["PRETTY_NAME"], kv["NAME"]); name != "" {
			v["os_name"], v["os_id"], v["os_version"] = name, first(kv["ID"], "linux"), first(kv["VERSION_ID"], kv["BUILD_ID"])
		}
	} else if s := strings.TrimSpace(out["redhat_release"]); s != "" { // "CentOS release 6.10 (Final)"
		v["os_name"] = s
		name, rest, _ := strings.Cut(s, " release ")
		v["os_id"] = strings.ToLower(first(strings.Split(name, " ")...))
		v["os_version"] = first(strings.Split(rest, " ")...)
	}
	if s := out["macos"]; s != "" { // "ProductName:\tmacOS"
		kv := map[string]string{}
		for line := range strings.Lines(s) {
			k, val, _ := strings.Cut(line, ":")
			kv[strings.TrimSpace(k)] = strings.TrimSpace(val)
		}
		v["os_name"], v["os_id"], v["os_version"] = first(kv["ProductName"]+" "+kv["ProductVersion"]), "macos", kv["ProductVersion"]
	}
	if f := strings.Fields(out["freebsd"]); len(f) == 2 { // kernel and the rest: "15.0-RELEASE-p1"
		v["os_name"], v["os_version"] = "FreeBSD "+f[1], first(strings.Split(f[1], "-")...)
	}
	parseSysctl(out["sysctl_mac"]+out["sysctl_bsd"], v, env)
	if n, ok := number(out["clock"]); ok {
		if d := n - env.At["clock"].Unix(); d >= -2 && d <= 2 { // no more exact than the way to the host
			put("clock_offset", 0, true)
		} else {
			put("clock_offset", d, true)
		}
	}
	n, ok := number(strings.TrimPrefix(strings.TrimSpace(out["boot"]), "btime "))
	put("boot_time", n, ok && n > 0 && time.Unix(n, 0).Before(env.Now.Add(366*24*time.Hour)))
	n, ok = number(out["cpus"])
	put("cpu_count", n, ok && n > 0)
	if _, model, ok := strings.Cut(out["cpu"], ":"); ok {
		v["cpu_model"] = strings.Join(strings.Fields(model), " ")
	}
	for line := range strings.Lines(out["memory"]) { // "MemTotal:       32768 kB"
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		if field, known := map[string]string{"MemTotal:": "memory", "SwapTotal:": "swap"}[f[0]]; known {
			n, ok := number(f[1])
			put(field, n<<10, ok && n < 1<<50)
		}
	}
	if s := strings.TrimSpace(out["virtual"]); s != "" {
		v["virtualization"] = s
	}
	for line := range strings.Lines(out["machine"]) { // "/sys/…/sys_vendor:QEMU"
		path, val, _ := strings.Cut(line, ":")
		switch {
		case strings.HasSuffix(path, "/sys_vendor"):
			v["vendor"] = val
		case strings.HasSuffix(path, "/product_name"):
			v["model"] = val
		}
	}
	if s := strings.TrimSpace(out["serial"]); s != "" {
		v["serial"] = s
	}
	if s, ok := out["addresses"]; ok {
		v["addresses"] = parseAddresses(s)
	}
	if s, ok := out["ifconfig_mac"]; ok {
		v["addresses"] = parseIfconfig(s)
	} else if s, ok := out["ifconfig_bsd"]; ok {
		v["addresses"] = parseIfconfig(s)
	}
	if s, ok := out["disks_mac"]; ok {
		v["filesystems"] = parseDisksPlain(s)
	}
	for _, id := range []string{"disks", "disks_all", "disks_bsd"} {
		if s, ok := out[id]; ok {
			v["filesystems"] = parseDisks(s)
			break
		}
	}
	return v
}

// parseAddresses reads "2: eth0    inet 192.0.2.7/24 brd … scope global eth0\ …".
func parseAddresses(s string) []Row {
	rows := []Row{}
	for line := range strings.Lines(s) {
		f := strings.Fields(line)
		if len(f) < 4 || f[2] != "inet" && f[2] != "inet6" {
			continue
		}
		address, _, _ := strings.Cut(f[3], "/")
		ip, err := netip.ParseAddr(address)
		// temporary addresses change every day
		if err != nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || slices.Contains(f, "temporary") {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimSuffix(f[1], ":"), "@")
		rows = append(rows, Row{"interface": name, "address": f[3]})
	}
	slices.SortStableFunc(rows, func(a, b Row) int {
		return strings.Compare(a["interface"].(string)+"\x00"+a["address"].(string), b["interface"].(string)+"\x00"+b["address"].(string))
	})
	return rows
}

// virtual file systems without storage of their own.
var noDisk = []string{"tmpfs", "devtmpfs", "squashfs", "overlay", "efivarfs", "ramfs", "proc", "sysfs", "devfs", "fdescfs", "procfs", "linprocfs", "linsysfs", "nullfs", "fuse.lxcfs", "fuse.snapfuse", "nsfs", "shm", "none"}

// parseDisks reads "Filesystem Type 1024-blocks Used Available Capacity Mounted on".
func parseDisks(s string) []Row {
	rows := []Row{}
	for line := range strings.Lines(s) {
		f := strings.Fields(line)
		if len(f) < 7 || slices.Contains(noDisk, f[1]) && f[6] != "/" { // "/" counts always: containers have an overlay there
			continue
		}
		size, ok1 := number(f[2])
		used, ok2 := number(f[3])
		free, ok3 := number(f[4])
		if !ok1 || !ok2 || !ok3 || size == 0 || max(size, used, free) > 1<<50 {
			continue
		}
		rows = append(rows, Row{"mount": strings.Join(f[6:], " "), "device": f[0], "type": f[1], "size": size << 10, "used": used << 10, "free": free << 10})
	}
	slices.SortStableFunc(rows, func(a, b Row) int { return strings.Compare(a["mount"].(string), b["mount"].(string)) })
	return rows
}
