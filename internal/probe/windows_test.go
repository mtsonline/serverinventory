package probe

import (
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestReadsOnly: PowerShell can do everything, so its words are checked: only
// those that read.
func TestReadsOnly(t *testing.T) {
	verb := regexp.MustCompile(`\b([A-Z][A-Za-z]+)-[A-Z][A-Za-z]+\b`)
	reads := []string{"Get", "Select", "Where", "ForEach", "ConvertTo", "New", "Test", "Import"}
	for _, m := range modules {
		for _, c := range m.Commands {
			if c.System != "Windows" {
				continue
			}
			for _, f := range verb.FindAllStringSubmatch(c.Run, -1) {
				if !slices.Contains(reads, f[1]) || f[1] == "New" && f[0] != "New-Object" || f[1] == "Import" && f[0] != "Import-Module" {
					t.Errorf("%s/%s: %s", m.ID, c.ID, f[0])
				}
			}
			if regexp.MustCompile(`(?i)commandline|pathname|invoke|\biex\b|download|\.install`).MatchString(c.Run) {
				t.Errorf("%s/%s: %s", m.ID, c.ID, c.Run)
			}
		}
	}
}

func equal(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %v\nwant %v", what, got, want)
	}
}

func TestSystemWindows(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	v := parseSystem(map[string]string{"uname": "Windows SRV1 10.0.26100 x86_64\n", "win_clock": "1800000090\r\n",
		"win_release":   `{"DisplayVersion":"24H2","ReleaseId":"2009","UBR":1742}`,
		"win_system":    `{"Caption":"Microsoft Windows Server 2025 Standard ","Memory":17179262976,"Boot":1799990000,"Manufacturer":"QEMU","Model":"Standard PC","LogicalProcessors":4,"Processor":"Intel  Xeon ","SerialNum":" "}`,
		"win_disks":     `{"DeviceID":"C:","FileSystem":"NTFS","VolumeName":"System","Size":1000,"FreeSpace":400}`,
		"win_addresses": `[{"InterfaceAlias":"Ethernet 2","IPAddress":"192.0.2.7","PrefixLength":24,"SuffixOrigin":3},{"InterfaceAlias":"Ethernet 2","IPAddress":"fe80::1%5","PrefixLength":64,"SuffixOrigin":4},{"InterfaceAlias":"Ethernet 2","IPAddress":"2001:db8::7","PrefixLength":64,"SuffixOrigin":5},{"InterfaceAlias":"Loopback","IPAddress":"127.0.0.1","PrefixLength":8,"SuffixOrigin":1}]`,
	}, Env{Now: now, At: map[string]time.Time{"win_clock": now}})
	equal(t, "system", v, Values{"hostname": "SRV1", "architecture": "x86_64", "kernel": "Windows 10.0.26100.1742", "os_name": "Microsoft Windows Server 2025 Standard", "os_id": "windows-server", "os_version": "2025",
		"memory": int64(17179262976), "boot_time": int64(1799990000), "cpu_count": int64(4), "cpu_model": "Intel Xeon", "vendor": "QEMU", "model": "Standard PC", "clock_offset": int64(90),
		"filesystems": []Row{{"mount": "C:", "device": "System", "type": "NTFS", "size": int64(1000), "used": int64(600), "free": int64(400)}},
		"addresses":   []Row{{"interface": "Ethernet 2", "address": "192.0.2.7/24"}}})
	// nothing but the name: still a system
	v = parseSystem(map[string]string{"uname": "Windows PC 10.0.26100 aarch64\n"}, Env{Now: now})
	equal(t, "bare", v, Values{"hostname": "PC", "architecture": "aarch64", "kernel": "Windows 10.0.26100", "os_name": "Windows", "os_id": "windows"})
}

func TestUpdatesWindows(t *testing.T) {
	out := map[string]string{"uname": "Windows 10.0.26100\n", "win_searched": "1799990000\n", "win_reboot": "False\r\nTrue\r\n",
		"win_updates": `[{"Title":"Treiber","KB":"","Severity":"","Categories":["x"]},{"Title":"2026-12 Kumulatives Update","KB":"5072033, 1","Severity":"","Categories":["0fa1201d-4330-4fa8-8ae9-b877473b6441"]}]`}
	v := parseUpdates(out, Env{})
	equal(t, "updates", v, Values{"manager": "Windows Update", "lists": "ok", "lists_at": int64(1799990000), "security_known": "yes", "updates": int64(2), "security": int64(1), "reboot": "yes",
		"packages": []Row{{"name": "2026-12 Kumulatives Update", "kind": "security", "available": "KB5072033, KB1"}, {"name": "Treiber", "kind": "normal"}}})
	out["win_updates"] = "" // looked, and nothing is missing
	if v = parseUpdates(out, Env{}); v["updates"] != int64(0) {
		t.Errorf("none: %v", v)
	}
	delete(out, "win_searched") // never looked: that is not "nothing is missing"
	if v = parseUpdates(out, Env{}); v["updates"] != nil || v["lists"] != "missing" {
		t.Errorf("never: %v", v)
	}
}

func TestServicesWindows(t *testing.T) {
	v := parseServices(map[string]string{"uname": "Windows 10.0.26100\n",
		"win_services": `[{"Name":"W3SVC","DisplayName":"WWW","State":"Running","StartMode":"Auto","StartName":"LocalSystem","ProcessId":9,"ExitCode":0},
			{"Name":"MSSQL$DB","DisplayName":"SQL","State":"Running","StartMode":"Auto","StartName":"NT SERVICE\\MSSQL","ProcessId":5,"ExitCode":0},
			{"Name":"DNS","DisplayName":"DNS","State":"Stopped","StartMode":"Disabled","StartName":"x","ProcessId":0,"ExitCode":1077},
			{"Name":"Broken","DisplayName":"Etwas","State":"Stopped","StartMode":"Auto","StartName":"x","ProcessId":0,"ExitCode":5}]`,
		"win_processes": `[{"Id":4,"ProcessName":"System","ProductVersion":null},{"Id":5,"ProcessName":"sqlservr","ProductVersion":"16.0.1000.6"},{"Id":9,"ProcessName":"svchost","ProductVersion":"10.0.1"},{"Id":7,"ProcessName":"nginx","ProductVersion":""}]`,
		"win_tcp":       `[{"LocalAddress":"::","LocalPort":80,"OwningProcess":4},{"LocalAddress":"0.0.0.0","LocalPort":80,"OwningProcess":4},{"LocalAddress":"127.0.0.1","LocalPort":1433,"OwningProcess":5},{"LocalAddress":"0.0.0.0","LocalPort":49664,"OwningProcess":9},{"LocalAddress":"0.0.0.0","LocalPort":50000,"OwningProcess":7}]`,
		"win_udp":       `{"LocalAddress":"0.0.0.0","LocalPort":53000,"OwningProcess":7}`}, Env{})
	equal(t, "services", v, Values{"failed": []Row{{"unit": "Broken", "description": "Etwas"}},
		"ports":  []Row{{"protocol": "TCP", "port": int64(80), "address": "*"}, {"protocol": "TCP", "port": int64(1433), "address": "127.0.0.1"}, {"protocol": "TCP", "port": int64(50000), "address": "*"}},
		"owners": []Row{{"process": "System", "ports": "80"}, {"process": "nginx", "ports": "50000"}, {"process": "sqlservr", "ports": "1433"}},
		"programs": []Row{{"name": "Microsoft IIS", "running": "yes", "user": "LocalSystem", "version": ""}, {"name": "Microsoft SQL Server", "running": "yes", "user": `NT SERVICE\MSSQL`, "version": "16.0.1000.6"},
			{"name": "Microsoft DNS-Server", "running": "no", "user": "", "version": ""}, {"name": "nginx", "running": "yes", "user": "", "version": ""}}})
}

func TestWebWindows(t *testing.T) {
	v := parseWeb(map[string]string{"uname": "Windows 10.0.26100\n",
		"win_sites": `[{"Name":"Shop","State":"Started","Path":"C:\\web\\shop\\","Readable":true,"Files":["wp-includes/","index.php"],"Bindings":["http *:80:shop.example.com ","https [::1]:8443:shop.example.com 0a1b","https 192.0.2.1:443:www.example.com 0a1b"]},
			{"Name":"FTP","State":"Started","Path":"C:\\ftp","Readable":true,"Files":[],"Bindings":["ftp *:21: "]},
			{"Name":"Alt","State":"Stopped","Path":"D:\\weg","Readable":false,"Files":[],"Bindings":["http *:81: "]}]`,
		"win_certificates": `{"Thumbprint":"0A1B","Issuer":"CN=R11, O=\"Let's, Encrypt\", C=US","Until":1810000000,"Names":["shop.example.com","www.example.com"]}`}, Env{})
	equal(t, "sites", v, Values{"sites": []Row{
		{"name": "shop.example.com", "aliases": "www.example.com", "kind": "wordpress", "version": "", "server": "iis", "directory": `C:\web\shop`, "target": "", "config": "Shop", "tls": "yes", "ports": "80, 443, 8443", "running": "yes",
			"certificate_until": int64(1810000000), "certificate_issuer": "Let's, Encrypt R11", "certificate_names": "shop.example.com, www.example.com"},
		{"name": "*:81", "kind": "unknown", "version": "", "server": "iis", "directory": `D:\weg`, "target": "", "config": "Alt", "tls": "no", "ports": "81", "running": "no"}}})
}

func TestBSD(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	v := parseSystem(map[string]string{"uname": "FreeBSD bsd1 15.0-RELEASE-p1 amd64\n", "freebsd": "15.0-RELEASE-p1\n15.0-RELEASE-p2\n",
		"sysctl_bsd":   "hw.ncpu: 2\nhw.physmem: 4294967296\nhw.model: Intel Xeon\nkern.boottime: { sec = 1799990000, usec = 5 } Mon Jan  4\n",
		"disks_bsd":    "Filesystem Type 1024-blocks Used Avail Capacity Mounted on\nzroot/ROOT/default zfs 1000 400 600 40% /\ndevfs devfs 1 1 0 100% /dev\n",
		"ifconfig_bsd": "vtnet0: flags=8863<UP> metric 0 mtu 1500\n\tinet 192.0.2.8 netmask 0xffffff80 broadcast 192.0.2.127\n\tinet6 fe80::1%vtnet0 prefixlen 64 scopeid 0x1\nlo0: flags\n\tinet 127.0.0.1 netmask 0xff000000\n"}, Env{Now: now})
	equal(t, "freebsd", v, Values{"hostname": "bsd1", "architecture": "amd64", "kernel": "FreeBSD 15.0-RELEASE-p1", "os_name": "FreeBSD 15.0-RELEASE-p2", "os_id": "freebsd", "os_version": "15.0",
		"cpu_count": int64(2), "cpu_model": "Intel Xeon", "memory": int64(4294967296), "boot_time": int64(1799990000),
		"filesystems": []Row{{"mount": "/", "device": "zroot/ROOT/default", "type": "zfs", "size": int64(1000 << 10), "used": int64(400 << 10), "free": int64(600 << 10)}},
		"addresses":   []Row{{"interface": "vtnet0", "address": "192.0.2.8/25"}}})
	v = parseUpdates(map[string]string{"uname": "FreeBSD 15.0", "pkg_lists": "1799990000 /var/db/pkg/repos/FreeBSD/db.sqlite\n", "kernel_bsd": "15.0-RELEASE-p2\n15.0-RELEASE-p1\n",
		"pkg": "curl-8.17.0                        =   up-to-date with remote\nnginx-1.28.0,3                     <   needs updating (remote has 1.28.1,3)\n"}, Env{})
	equal(t, "updates", v, Values{"manager": "pkg", "lists": "ok", "lists_at": int64(1799990000), "security_known": "no", "updates": int64(1), "reboot": "yes", "reboot_for": "15.0-RELEASE-p2",
		"packages": []Row{{"name": "nginx", "kind": "normal", "installed": "1.28.0,3", "available": "1.28.1,3"}}})
	v = parseServices(map[string]string{"uname": "FreeBSD 15.0", "sockstat": "USER COMMAND PID FD PROTO LOCAL FOREIGN\nroot sshd 900 4 tcp4 *:22 *:*\nroot sshd 900 3 tcp6 *:22 *:*\nntpd ntpd 7 2 udp4 *:123 *:*\n",
		"ps_bsd": "root init\nroot /usr/sbin/sshd\nwww nginx\n", "pkg_info": "nginx-1.28.0,3   Robust web server\n"}, Env{})
	equal(t, "services", v, Values{"ports": []Row{{"protocol": "TCP", "port": int64(22), "address": "*"}, {"protocol": "UDP", "port": int64(123), "address": "*"}},
		"owners":   []Row{{"process": "ntpd", "ports": "123/udp"}, {"process": "sshd", "ports": "22"}},
		"programs": []Row{{"name": "nginx", "version": "1.28.0,3", "source": "package", "running": "yes", "user": "www"}, {"name": "OpenSSH-Server", "version": "", "source": "other", "running": "yes", "user": "root"}}})

	v = parseSystem(map[string]string{"uname": "Darwin mac 25.1.0 arm64\n", "macos": "ProductName:\t\tmacOS\nProductVersion:\t\t26.1\n",
		"sysctl_mac": "hw.logicalcpu: 8\nhw.memsize: 17179869184\nhw.model: Mac16,10\nmachdep.cpu.brand_string: Apple M4\nkern.boottime: { sec = 1799990000, usec = 1 } x\n",
		"disks_mac":  "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/disk3s1s1 1000 100 900 10% /\n/dev/disk3s6 1000 1 900 1% /System/Volumes/VM\nmap auto_home 0 0 0 100% /x\n"}, Env{Now: now})
	equal(t, "macos", v, Values{"hostname": "mac", "architecture": "arm64", "kernel": "Darwin 25.1.0", "os_name": "macOS 26.1", "os_id": "macos", "os_version": "26.1", "cpu_count": int64(8), "cpu_model": "Apple M4", "model": "Mac16,10", "vendor": "Apple",
		"memory": int64(17179869184), "boot_time": int64(1799990000), "filesystems": []Row{{"mount": "/", "device": "/dev/disk3s1s1", "size": int64(1000 << 10), "used": int64(100 << 10), "free": int64(900 << 10)}}})
	v = parseUpdates(map[string]string{"uname": "Darwin 25.1.0", "mac_searched": "2026-12-26 10:00:00 +0000\n", "mac": "Software Update found the following new or updated software:\n* Label: macOS Tahoe 26.2-25C56\n\tTitle: macOS Tahoe 26.2, Version: 26.2, Size: 1KiB, Recommended: YES, Action: restart, \n"}, Env{})
	equal(t, "mac updates", v["packages"], []Row{{"name": "macOS Tahoe 26.2-25C56", "kind": "normal", "available": "26.2"}})
	v = parseServices(map[string]string{"uname": "Darwin 25.1.0", "lsof": "COMMAND PID USER FD TYPE DEVICE SIZE/OFF NODE NAME\nnginx 12 root 6u IPv4 0x1 0t0 TCP *:80 (LISTEN)\nnginx 12 root 7u IPv6 0x1 0t0 TCP [::1]:81 (LISTEN)\n"}, Env{})
	equal(t, "mac ports", fmt.Sprint(v["ports"]), "[map[address:* port:80 protocol:TCP] map[address:::1 port:81 protocol:TCP]]")
	if s := baseNames("root /Applications/My App/x\n"); strings.TrimSpace(s) != "root x" {
		t.Error(s)
	}
}
