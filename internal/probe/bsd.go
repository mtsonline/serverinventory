package probe

import (
	"net/netip"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// What is different on macOS and FreeBSD.

var bootSecond = regexp.MustCompile(`\bsec = (\d+)`)

// parseSysctl reads "hw.ncpu: 4" and "kern.boottime: { sec = 1766800000, usec = 5 } …".
func parseSysctl(s string, v Values, env Env) {
	kv := map[string]string{}
	for line := range strings.Lines(s) {
		if k, val, ok := strings.Cut(line, ": "); ok {
			kv[k] = strings.TrimSpace(val)
		}
	}
	if n, ok := number(first(kv["hw.logicalcpu"], kv["hw.ncpu"])); ok && n > 0 {
		v["cpu_count"] = n
	}
	if n, ok := number(first(kv["hw.memsize"], kv["hw.physmem"])); ok && n > 0 {
		v["memory"] = n
	}
	if m := bootSecond.FindStringSubmatch(kv["kern.boottime"]); m != nil {
		if n, ok := number(m[1]); ok && n > 0 && time.Unix(n, 0).Before(env.Now.Add(366*24*time.Hour)) {
			v["boot_time"] = n
		}
	}
	if model := kv["machdep.cpu.brand_string"]; model != "" { // there hw.model is the machine
		v["cpu_model"], v["model"], v["vendor"] = model, kv["hw.model"], "Apple"
	} else if kv["hw.model"] != "" {
		v["cpu_model"] = kv["hw.model"]
	}
}

// parseIfconfig reads the addresses, in the words of ip for the parser of those.
func parseIfconfig(s string) []Row {
	lines, name := strings.Builder{}, ""
	for line := range strings.Lines(s) {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if line[0] != '\t' && line[0] != ' ' {
			name = strings.TrimSuffix(f[0], ":")
			continue
		}
		if f[0] != "inet" && f[0] != "inet6" || len(f) < 4 {
			continue
		}
		bits := ""
		for i := 2; i+1 < len(f); i++ {
			switch f[i] {
			case "prefixlen":
				bits = f[i+1]
			case "netmask": // 0xffffff00
				if n, err := strconv.ParseUint(strings.TrimPrefix(f[i+1], "0x"), 16, 32); err == nil {
					a := netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}) // #nosec G115 -- the bytes of a mask
					ones := 0
					for _, b := range a.AsSlice() {
						for ; b&0x80 != 0; b <<= 1 {
							ones++
						}
					}
					bits = strconv.Itoa(ones)
				}
			}
		}
		address, _, _ := strings.Cut(f[1], "%")
		if bits == "" {
			continue
		}
		lines.WriteString("0: " + name + " " + f[0] + " " + address + "/" + bits)
		if slices.Contains(f, "temporary") {
			lines.WriteString(" temporary")
		}
		lines.WriteString("\n")
	}
	return parseAddresses(lines.String())
}

// parseDisksPlain reads df without a column for the type, as on macOS. The
// volumes of the system and of the memory are left out.
func parseDisksPlain(s string) []Row {
	lines := strings.Builder{}
	for line := range strings.Lines(s) {
		device, rest, ok := strings.Cut(line, " ")
		if ok && strings.HasPrefix(device, "/dev/") && !strings.Contains(rest, " /System/Volumes/") {
			lines.WriteString(device + " - " + rest)
		}
	}
	rows := parseDisks(lines.String())
	for _, r := range rows {
		delete(r, "type")
	}
	return rows
}

var pkgLine = regexp.MustCompile(`^(\S+)-([^-\s]+)\s+<\s+needs updating \(remote has ([^)\s]+)\)`)

// parsePkg reads "nginx-1.28.0,3   <   needs updating (remote has 1.28.1,3)".
func parsePkg(s string) []Row {
	rows := []Row{}
	for line := range strings.Lines(s) {
		if f := pkgLine.FindStringSubmatch(line); f != nil {
			rows = append(rows, Row{"name": f[1], "kind": "normal", "installed": f[2], "available": f[3]})
		}
	}
	return rows
}

// parseSoftwareUpdate reads "* Label: macOS Tahoe 26.1-25B78" with the details in the next line.
func parseSoftwareUpdate(s string) []Row {
	rows := []Row{}
	for line := range strings.Lines(s) {
		line = strings.TrimSpace(line)
		if label, ok := strings.CutPrefix(line, "* Label: "); ok {
			rows = append(rows, Row{"name": label, "kind": "normal"})
			continue
		}
		if len(rows) == 0 || !strings.HasPrefix(line, "Title: ") {
			continue
		}
		for part := range strings.SplitSeq(line, ", ") {
			if v, ok := strings.CutPrefix(part, "Version: "); ok {
				rows[len(rows)-1]["available"] = v
			}
		}
	}
	return rows
}

// parseSockstat reads "www nginx 912 6 tcp4 *:80 *:*" and turns it into the words of ss.
func parseSockstat(s string) string {
	out := strings.Builder{}
	for line := range strings.Lines(s) {
		f := strings.Fields(line)
		if len(f) < 7 || !strings.HasPrefix(f[4], "tcp") && !strings.HasPrefix(f[4], "udp") {
			continue
		}
		out.WriteString(f[4] + " LISTEN 0 0 " + f[5] + " " + f[6] + ` users:(("` + f[1] + "\",pid=1))\n")
	}
	return out.String()
}

// parseLsof reads "nginx 912 root 6u IPv4 0x… 0t0 TCP *:80 (LISTEN)" and turns it into the words of ss.
func parseLsof(s string) string {
	out := strings.Builder{}
	for line := range strings.Lines(s) {
		f := strings.Fields(line)
		if len(f) < 9 || f[7] != "TCP" && f[7] != "UDP" || strings.Contains(f[8], "->") {
			continue
		}
		out.WriteString(strings.ToLower(f[7]) + " LISTEN 0 0 " + f[8] + ` *:* users:(("` + strings.ReplaceAll(f[0], `\x20`, " ") + "\",pid=1))\n")
	}
	return out.String()
}

// baseNames shortens "root /usr/sbin/sshd" to "root sshd": there ps shows the whole path.
func baseNames(s string) string {
	out := strings.Builder{}
	for line := range strings.Lines(s) {
		user, name, ok := strings.Cut(strings.TrimSpace(line), " ")
		if ok {
			out.WriteString(user + " " + path.Base(strings.TrimSpace(name)) + "\n")
		}
	}
	return out.String()
}
