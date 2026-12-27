package probe

import (
	_ "embed"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

//go:embed modules/services.json
var servicesManifest []byte

// program is something the app knows by name. packages: the packages it is
// installed from; processes: how it shows up when it runs. A star at the end
// stands for anything.
type program struct {
	name      string
	packages  []string
	processes []string
}

func one(names ...string) []string { return names }

// programs in the order they are recognized: the first that fits counts.
var programs = []program{
	{"Apache HTTP Server", one("apache2", "httpd"), one("apache2", "httpd", "httpd-prefork", "httpd-worker", "httpd-event")},
	{"nginx", one("nginx", "nginx-core", "nginx-light", "nginx-full", "nginx-extras"), one("nginx")},
	{"Apache Tomcat", one("tomcat", "tomcat8", "tomcat9", "tomcat10", "tomcat11"), nil},
	{"Caddy", one("caddy"), one("caddy")},
	{"lighttpd", one("lighttpd"), one("lighttpd")},
	{"HAProxy", one("haproxy"), one("haproxy")},
	{"Varnish", one("varnish"), one("varnishd")},
	{"Squid", one("squid"), one("squid")},
	{"Traefik", one("traefik"), one("traefik")},
	{"PHP-FPM", one("php-fpm", "php*-fpm"), one("php-fpm*")},
	{"MariaDB", one("mariadb-server", "mariadb"), one("mariadbd")},
	{"MySQL", one("mysql-server", "mysql-server-*", "mysql-community-server"), one("mysqld")},
	{"PostgreSQL", one("postgresql-server", "postgresql*-server", "postgresql-1*", "postgresql1*", "postgresql9*"), one("postgres")},
	{"Redis", one("redis-server", "redis"), one("redis-server")},
	{"Valkey", one("valkey-server", "valkey"), one("valkey-server")},
	{"Memcached", one("memcached"), one("memcached")},
	{"MongoDB", one("mongodb-org-server", "mongodb-server"), one("mongod")},
	{"Elasticsearch", one("elasticsearch"), nil},
	{"OpenSearch", one("opensearch"), nil},
	{"RabbitMQ", one("rabbitmq-server"), nil},
	{"PHP", one("php7*-cli", "php8*-cli", "php-cli"), nil},
	{"Node.js", one("nodejs"), one("node")},
	{"Docker", one("docker-ce", "docker.io", "docker", "moby-engine"), one("dockerd")},
	{"Podman", one("podman"), nil},
	{"containerd", one("containerd.io", "containerd"), one("containerd")},
	{"Kubernetes (kubelet)", one("kubelet"), one("kubelet")},
	{"libvirt", one("libvirt-daemon", "libvirt-daemon-system"), one("libvirtd")},
	{"Postfix", one("postfix"), one("master")},
	{"Exim", one("exim4-base", "exim"), one("exim4", "exim")},
	{"Dovecot", one("dovecot-core", "dovecot"), one("dovecot")},
	{"BIND", one("bind9", "bind"), one("named")},
	{"Unbound", one("unbound"), one("unbound")},
	{"dnsmasq", one("dnsmasq", "dnsmasq-base"), one("dnsmasq")},
	{"OpenLDAP", one("slapd", "openldap-servers", "openldap2"), one("slapd")},
	{"Samba", one("samba"), one("smbd")},
	{"NFS-Server", one("nfs-kernel-server"), nil},
	{"ProFTPD", one("proftpd-core", "proftpd"), one("proftpd")},
	{"vsftpd", one("vsftpd"), one("vsftpd")},
	{"CUPS", one("cups-daemon", "cups"), one("cupsd")},
	{"OpenVPN", one("openvpn"), one("openvpn")},
	{"Grafana", one("grafana", "grafana-enterprise"), one("grafana", "grafana-server")},
	{"Prometheus", one("prometheus"), one("prometheus")},
	{"Zabbix-Agent", one("zabbix-agent", "zabbix-agent2"), one("zabbix_agentd", "zabbix_agent2")},
	{"Zabbix-Server", one("zabbix-server-*"), one("zabbix_server")},
	{"GitLab", one("gitlab-ce", "gitlab-ee"), nil},
	{"Jenkins", one("jenkins"), nil},
	{"Fail2ban", one("fail2ban", "fail2ban-server"), one("fail2ban-server")},
	{"OpenSSH-Server", one("openssh-server", "openssh"), one("sshd")},
}

func fits(patterns []string, s string) bool {
	return slices.ContainsFunc(patterns, func(p string) bool {
		if head, tail, star := strings.Cut(p, "*"); star {
			return len(s) >= len(head)+len(tail) && strings.HasPrefix(s, head) && strings.HasSuffix(s, tail)
		}
		return p == s
	})
}

// How the programs in the search path tell their version. Only those: what
// runs from any other folder is never started to ask, because somebody else
// could have put a program there.
var (
	ownCommands = map[string]string{"nginx": "own_nginx", "Apache HTTP Server": "own_httpd", "Redis": "own_redis", "PostgreSQL": "own_postgres",
		"MySQL": "own_mysqld", "MariaDB": "own_mysqld", "Node.js": "own_node", "PHP": "own_php"}
	ownVersion = regexp.MustCompile(`(?:^|[ /=]|v=?|Ver )(\d+\.\d+(?:\.\d+)?)`)
)

type installed struct{ name, version string }

var (
	// "nginx-1.26.3-1.el10.x86_64": name, version-release, architecture
	rpmName = regexp.MustCompile(`^(\S+)-([^-\s]+-[^-\s]+)\.[^.\s]+$`)
	// "nginx-1.28.0-r3"
	apkName = regexp.MustCompile(`^(\S+)-(\d[^-\s]*-r\d+)$`)
)

// packagesOf reads the installed packages. ok: a package manager answered.
func packagesOf(out map[string]string) (list []installed, ok bool) {
	for line := range strings.Lines(out["dpkg"]) { // "ii  nginx:amd64  1.26.3-3  amd64  description"; "rc" is removed
		if f := strings.Fields(line); len(f) >= 4 && len(f[0]) >= 2 && f[0][1] == 'i' {
			name, _, _ := strings.Cut(f[1], ":")
			if name == "php-cli" { // only points to the package with the version
				continue
			}
			list = append(list, installed{name, f[2]})
		}
	}
	for id, re := range map[string]*regexp.Regexp{"rpm": rpmName, "apk": apkName} {
		for line := range strings.Lines(out[id]) {
			if f := re.FindStringSubmatch(strings.TrimSpace(line)); f != nil {
				list = append(list, installed{f[1], f[2]})
			}
		}
	}
	for line := range strings.Lines(out["pkg_info"]) { // "nginx-1.28.0,3   Robust and small WWW server"
		if name, _, ok := strings.Cut(line, " "); ok {
			if i := strings.LastIndex(name, "-"); i > 0 {
				list = append(list, installed{name[:i], name[i+1:]})
			}
		}
	}
	for line := range strings.Lines(out["pacman"]) {
		if f := strings.Fields(line); len(f) == 2 {
			list = append(list, installed{f[0], f[1]})
		}
	}
	return list, len(list) > 0
}

type port struct {
	protocol, address string
	number            int64
	processes         []string
}

var (
	ssProcess      = regexp.MustCompile(`\("([^"]+)",pid=`)
	netstatProcess = regexp.MustCompile(`\s\d+/([^\s/:]+)`)
)

// endpoint splits "[::]:80", "*:80", "127.0.0.53%lo:53" or ":::80".
func endpoint(s string) (address string, number int64, ok bool) {
	i := strings.LastIndex(s, ":")
	if i < 0 {
		return "", 0, false
	}
	n, err := strconv.ParseUint(s[i+1:], 10, 16)
	if err != nil || n == 0 {
		return "", 0, false
	}
	host, _, _ := strings.Cut(strings.Trim(s[:i], "[]"), "%")
	if host == "*" {
		return host, int64(n), true
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return "", 0, false
	}
	if a.IsUnspecified() { // every address, IPv4 and IPv6 are told together
		return "*", int64(n), true
	}
	return a.String(), int64(n), true
}

// parsePorts reads ss and netstat: the protocol comes first, the local
// address is the fifth or the fourth word.
func parsePorts(s string, word int, process *regexp.Regexp) []port {
	list := []port{}
	for line := range strings.Lines(s) {
		f := strings.Fields(line)
		if len(f) <= word || !strings.HasPrefix(f[0], "tcp") && !strings.HasPrefix(f[0], "udp") {
			continue
		}
		address, n, ok := endpoint(f[word])
		if !ok {
			continue
		}
		p := port{protocol: strings.ToUpper(f[0][:3]), address: address, number: n}
		for _, m := range process.FindAllStringSubmatch(line, -1) {
			p.processes = append(p.processes, m[1])
		}
		i := slices.IndexFunc(list, func(o port) bool {
			return o.protocol == p.protocol && o.address == p.address && o.number == p.number
		})
		if i < 0 {
			list = append(list, p)
		} else {
			list[i].processes = append(list[i].processes, p.processes...)
		}
	}
	for i := range list {
		slices.Sort(list[i].processes)
		list[i].processes = slices.Compact(list[i].processes)
	}
	slices.SortFunc(list, func(a, b port) int {
		if a.number != b.number {
			return int(a.number - b.number)
		}
		return strings.Compare(a.protocol+a.address, b.protocol+b.address)
	})
	return list
}

func parseServices(out map[string]string, _ Env) Values {
	if onWindows(out) {
		return servicesWindows(out)
	}
	for id, read := range map[string]func(string) string{"sockstat": parseSockstat, "lsof": parseLsof} {
		if s, ok := out[id]; ok {
			out["owners"], out["port_range"] = read(s), "49152 65535"
		}
	}
	for _, id := range []string{"ps_mac", "ps_bsd"} {
		if s, ok := out[id]; ok {
			out["processes"] = baseNames(s)
		}
	}
	v := Values{}
	var ports []port
	read, owned := false, false
	for _, x := range []struct {
		id      string
		word    int
		process *regexp.Regexp
		owners  bool
	}{{"owners", 4, ssProcess, true}, {"ports", 4, ssProcess, false}, {"owners_old", 3, netstatProcess, true}, {"ports_old", 3, netstatProcess, false}} {
		if s, ok := out[x.id]; ok && !read {
			ports, read = parsePorts(s, x.word, x.process), true
			owned = x.owners
		}
	}
	if read {
		// a UDP port the system chose by itself belongs to a question on its way, not to a service
		low, high := int64(32768), int64(60999)
		if f := strings.Fields(out["port_range"]); len(f) == 2 {
			a, ok1 := number(f[0])
			b, ok2 := number(f[1])
			if ok1 && ok2 && a <= b {
				low, high = a, b
			}
		}
		rows, behind := []Row{}, map[string][]string{}
		for _, p := range ports {
			if p.protocol == "UDP" && p.number >= low && p.number <= high {
				continue
			}
			rows = append(rows, Row{"protocol": p.protocol, "port": p.number, "address": p.address})
			for _, name := range p.processes {
				label := strconv.FormatInt(p.number, 10)
				if p.protocol == "UDP" {
					label += "/udp"
				}
				if !slices.Contains(behind[name], label) {
					behind[name] = append(behind[name], label)
				}
			}
		}
		v["ports"] = rows
		if owned { // on its own: without the right to see it the last known stays, and the ports are still up to date
			owners := []Row{}
			for _, name := range slices.Sorted(maps.Keys(behind)) {
				owners = append(owners, Row{"process": name, "ports": strings.Join(behind[name], ", ")})
			}
			v["owners"] = owners
		}
	}

	packages, managed := packagesOf(out)
	accounts, seen := map[string][]string{}, false // by process name
	all := false                                   // not only the own processes, as with hidepid
	for _, id := range []string{"processes", "processes_old"} {
		for line := range strings.Lines(out[id]) {
			if user, name, ok := strings.Cut(strings.TrimSpace(line), " "); ok && user != "USER" {
				name = strings.TrimSpace(name)
				accounts[name], seen = append(accounts[name], user), true
				all = all || user == "root"
			}
		}
	}
	for line := range strings.Lines(out["processes_proc"]) { // a server without ps
		if pid, name, ok := strings.Cut(strings.TrimSpace(line), "/comm:"); ok {
			accounts[name], seen, all = append(accounts[name], ""), true, all || pid == "/proc/1"
		}
	}
	if seen {
		v["programs"] = known(packages, managed, accounts, all, out)
	}
	if s, ok := out["failed"]; ok {
		rows := []Row{}
		for line := range strings.Lines(s) { // "nginx.service loaded failed failed A web server"
			if f := strings.Fields(strings.TrimLeft(line, "●* ")); len(f) >= 4 && f[2] == "failed" {
				rows = append(rows, Row{"unit": f[0], "description": strings.Join(f[4:], " ")})
			}
		}
		slices.SortFunc(rows, func(a, b Row) int { return strings.Compare(a["unit"].(string), b["unit"].(string)) })
		v["failed"] = rows
	}
	return v
}

// known lists the programs that are installed or running.
func known(packages []installed, managed bool, accounts map[string][]string, all bool, out map[string]string) []Row {
	rows := []Row{}
	for _, p := range programs {
		versions := []string{}
		for _, i := range packages {
			if fits(p.packages, i.name) {
				versions = append(versions, i.version)
			}
		}
		slices.Sort(versions)
		versions = slices.Compact(versions)
		users := []string{}
		for name, u := range accounts {
			if fits(p.processes, name) {
				users = append(users, u...)
			}
		}
		own := ""
		if f := ownVersion.FindStringSubmatch(out[ownCommands[p.name]]); f != nil && len(versions) == 0 {
			own = f[1]
			if p.name == "MySQL" && strings.Contains(out["own_mysqld"], "MariaDB") {
				own = ""
			}
		}
		// PHP has no process of its own: that it answers is enough
		if len(versions) == 0 && len(users) == 0 && (own == "" || p.processes != nil) {
			continue
		}
		row := Row{"name": p.name, "version": strings.Join(versions, ", ")}
		if own != "" {
			row["version"] = own
		}
		if len(versions) > 0 {
			row["source"] = "package"
		} else if managed {
			row["source"] = "other"
		}
		if len(p.processes) > 0 && all {
			row["running"] = "no"
		}
		if len(users) > 0 {
			slices.Sort(users)
			row["running"], row["user"] = "yes", strings.Join(slices.Compact(users), ", ")
		}
		rows = append(rows, row)
	}
	return rows
}
