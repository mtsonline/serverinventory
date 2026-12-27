package probe

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func services(t *testing.T, out map[string]string) Values {
	t.Helper()
	i := slices.IndexFunc(modules, func(m *Module) bool { return m.ID == "services" })
	for id := range out {
		if !slices.ContainsFunc(modules[i].Commands, func(c Command) bool { return c.ID == id }) {
			t.Fatalf("no command %s", id)
		}
	}
	return modules[i].check(modules[i].parse(out, Env{}))
}

func lines(v any, columns ...string) string {
	rows, _ := v.([]Row)
	out := []string{}
	for _, r := range rows {
		w := []string{}
		for _, c := range columns {
			if r[c] != nil {
				w = append(w, fmt.Sprint(r[c]))
			}
		}
		out = append(out, strings.Join(w, " "))
	}
	return strings.Join(out, "\n")
}

func TestServices(t *testing.T) {
	ss := "udp   UNCONN 0      0      127.0.0.53%lo:53        0.0.0.0:*    users:((\"systemd-resolve\",pid=500,fd=13))\nudp UNCONN 0 0 0.0.0.0:41234 0.0.0.0:* users:((\"avahi\",pid=5,fd=1))\n" +
		"tcp   LISTEN 0      511          0.0.0.0:80         0.0.0.0:*    users:((\"nginx\",pid=12,fd=6),(\"nginx\",pid=11,fd=6))\ntcp   LISTEN 0      511             [::]:80            [::]:*    users:((\"nginx\",pid=12,fd=7))\n" +
		"tcp   LISTEN 0      4096               *:8080             *:*\ntcp   LISTEN 0      128        127.0.0.1:41000      0.0.0.0:*\ntcp LISTEN 0 80 [2001:db8::1]:3306 [::]:* users:((\"mariadbd\",pid=9,fd=1))\n"
	dpkg := "Desired=Unknown/Install/Remove/Purge/Hold\n||/ Name Version Architecture Description\n+++-====-====-====-====\nii  nginx 1.26.3-3+deb13u1 amd64 small, powerful web server\nrc  apache2 2.4.65-1 amd64 Apache HTTP Server\nii  libc6:amd64 2.41-12 amd64 GNU C Library\nhi  redis-server 5:8.0.2-3 amd64 store\n"
	v := services(t, map[string]string{"uname": "Linux 6", "port_range": "32768\t60999\n", "ports": "x", "owners": ss, "dpkg": dpkg,
		"processes": "root nginx\nwww-data nginx\nwww-data nginx\nmysql mariadbd\nroot kworker/0:1-events\n", "failed": "certbot.service loaded failed failed Certbot renewal\n"})
	for what, x := range map[string][2]string{
		"ports":    {lines(v["ports"], "protocol", "port", "address"), "UDP 53 127.0.0.53\nTCP 80 *\nTCP 3306 2001:db8::1\nTCP 8080 *\nTCP 41000 127.0.0.1"},
		"owners":   {lines(v["owners"], "process", "ports"), "mariadbd 3306\nnginx 80\nsystemd-resolve 53/udp"},
		"programs": {lines(v["programs"], "name", "version", "source", "running", "user"), "nginx 1.26.3-3+deb13u1 package yes root, www-data\nMariaDB other yes mysql\nRedis 5:8.0.2-3 package no"},
		"failed":   {lines(v["failed"], "unit", "description"), "certbot.service Certbot renewal"},
	} {
		if x[0] != x[1] {
			t.Errorf("%s:\n%s\nwant:\n%s", what, x[0], x[1])
		}
	}
	// without root: ports, but nothing about the programs behind them
	v = services(t, map[string]string{"ports": ss})
	if v["owners"] != nil || v["programs"] != nil || len(v["ports"].([]Row)) != 5 {
		t.Errorf("%v", v)
	}
	// busybox
	v = services(t, map[string]string{"ports_old": "x", "owners_old": "Active Internet connections (only servers)\nProto Recv-Q Send-Q Local Address           Foreign Address         State       PID/Program name\ntcp        0      0 0.0.0.0:22              0.0.0.0:*               LISTEN      7/sshd [listener]\ntcp        0      0 :::22                   :::*                    LISTEN      7/sshd [listener]\nudp        0      0 127.0.0.1:323           0.0.0.0:*                           12/chronyd\n",
		"processes_old": "USER     COMMAND\nroot     sshd\n", "apk": "openssh-server-10.0_p1-r9\nmusl-1.2.5-r21\n"})
	if got := lines(v["ports"], "protocol", "port", "address") + "\n" + lines(v["owners"], "process", "ports") + "\n" + lines(v["programs"], "name", "version", "running"); got != "TCP 22 *\nUDP 323 127.0.0.1\nchronyd 323/udp\nsshd 22\nOpenSSH-Server 10.0_p1-r9 yes" {
		t.Error(got)
	}
	v = services(t, map[string]string{"processes": "root httpd\n", "rpm": "httpd-2.4.63-4.el10.x86_64\nhttpd-core-2.4.63-4.el10.x86_64\n"})
	if got := lines(v["programs"], "name", "version"); got != "Apache HTTP Server 2.4.63-4.el10" {
		t.Error(got)
	}
}

// Without ps the names come from /proc; who sees only the own processes does
// not know what else runs.
func TestProcesses(t *testing.T) {
	dpkg := "ii  nginx 1.26.3-3 amd64 x\nii  redis-server 5:8.0.2-3 amd64 x\n"
	for what, x := range map[string]struct {
		out        map[string]string
		site, want string
	}{
		"no ps":     {map[string]string{"processes_proc": "/proc/1/comm:systemd\n/proc/20/comm:nginx\n"}, "yes", "nginx yes\nRedis no"},
		"hidden":    {map[string]string{"processes": "inventar sshd\n"}, "<nil>", "nginx\nRedis\nOpenSSH-Server yes"},
		"no ps too": {map[string]string{"processes_proc": "/proc/20/comm:sh\n"}, "<nil>", "nginx\nRedis"},
	} {
		x.out["dpkg"] = dpkg
		v := services(t, x.out)
		expect(t, what, lines(v["programs"], "name", "running"), x.want)
		x.out["nginx"] = named("/etc/nginx/nginx.conf", "server { listen 80; server_name a.example.com; }\n")
		if x.out["processes"] != "" {
			x.out["processes"] = "300 sshd\n"
		}
		w, _ := web(t, x.out)
		expect(t, what+", website", fmt.Sprint(w["sites"].([]Row)[0]["running"]), x.site)
	}
}
