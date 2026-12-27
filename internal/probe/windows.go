package probe

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// What the modules read on Windows. The commands are PowerShell and answer in
// JSON; only a helper on the host itself runs them.

func onWindows(out map[string]string) bool { return strings.HasPrefix(out["uname"], "Windows ") }

// objects reads the JSON of PowerShell, which leaves the list away around a
// single object, and answers nothing for none. ok: the command worked.
func objects[T any](out map[string]string, id string) (list []T, ok bool) {
	s, there := out[id]
	if !there {
		return nil, false
	}
	s = strings.TrimSpace(strings.TrimPrefix(s, "\ufeff"))
	if s == "" {
		return nil, true
	}
	if !strings.HasPrefix(s, "[") {
		s = "[" + s + "]"
	}
	return list, json.Unmarshal([]byte(s), &list) == nil
}

func object[T any](out map[string]string, id string) (T, bool) {
	list, ok := objects[T](out, id)
	if !ok || len(list) != 1 {
		var none T
		return none, false
	}
	return list[0], true
}

var windowsServer = regexp.MustCompile(`Server (\d{4}(?: R2)?)`)

func systemWindows(out map[string]string, env Env) Values {
	v := Values{}
	name, build := "", ""
	if f := strings.Fields(out["uname"]); len(f) == 4 {
		v["hostname"], v["architecture"], build = f[1], f[3], f[2]
	}
	if r, ok := object[struct {
		DisplayVersion, ReleaseId string
		UBR                       int64
	}](out, "win_release"); ok {
		if build != "" && r.UBR > 0 { // the last number tells the installed updates
			build += "." + strconv.FormatInt(r.UBR, 10)
		}
		v["os_version"] = first(r.DisplayVersion, r.ReleaseId)
	}
	v["kernel"] = "Windows " + build
	if o, ok := object[struct {
		Caption              string
		Memory, Boot         int64
		Manufacturer         string
		Model                string
		LogicalProcessors    int64
		Processor, SerialNum string
	}](out, "win_system"); ok {
		name = strings.TrimSpace(o.Caption)
		if o.Memory > 0 {
			v["memory"] = o.Memory
		}
		if o.Boot > 0 && time.Unix(o.Boot, 0).Before(env.Now.Add(366*24*time.Hour)) {
			v["boot_time"] = o.Boot
		}
		if o.LogicalProcessors > 0 {
			v["cpu_count"] = o.LogicalProcessors
		}
		for field, s := range map[string]string{"cpu_model": strings.Join(strings.Fields(o.Processor), " "), "vendor": o.Manufacturer, "model": o.Model, "serial": o.SerialNum} {
			if s = strings.TrimSpace(s); s != "" {
				v[field] = s
			}
		}
	}
	v["os_name"], v["os_id"] = first(name, "Windows"), "windows"
	if m := windowsServer.FindStringSubmatch(name); m != nil {
		v["os_id"], v["os_version"] = "windows-server", m[1]
	}
	if n, ok := number(out["win_clock"]); ok {
		d := n - env.At["win_clock"].Unix()
		if d >= -2 && d <= 2 {
			d = 0
		}
		v["clock_offset"] = d
	}
	if list, ok := objects[struct {
		InterfaceAlias, IPAddress  string
		PrefixLength, SuffixOrigin int
	}](out, "win_addresses"); ok {
		lines := strings.Builder{}
		for _, a := range list { // in the words of ip, so that one parser decides what counts
			family, temporary := "inet", ""
			if strings.Contains(a.IPAddress, ":") {
				family = "inet6"
			}
			if a.SuffixOrigin == 5 { // random: changes every day
				temporary = " temporary"
			}
			address, _, _ := strings.Cut(a.IPAddress, "%")
			lines.WriteString("0: " + strings.ReplaceAll(a.InterfaceAlias, " ", "\x1f") + " " + family + " " + address + "/" + strconv.Itoa(a.PrefixLength) + temporary + "\n")
		}
		rows := parseAddresses(lines.String())
		for _, r := range rows {
			r["interface"] = strings.ReplaceAll(r["interface"].(string), "\x1f", " ")
		}
		v["addresses"] = rows
	}
	if list, ok := objects[struct {
		DeviceID, FileSystem, VolumeName string
		Size, FreeSpace                  int64
	}](out, "win_disks"); ok {
		rows := []Row{}
		for _, d := range list {
			if d.Size > 0 && d.FreeSpace >= 0 && d.FreeSpace <= d.Size {
				rows = append(rows, Row{"mount": d.DeviceID, "device": d.VolumeName, "type": d.FileSystem, "size": d.Size, "used": d.Size - d.FreeSpace, "free": d.FreeSpace})
			}
		}
		slices.SortFunc(rows, func(a, b Row) int { return strings.Compare(a["mount"].(string), b["mount"].(string)) })
		v["filesystems"] = rows
	}
	return v
}

// Categories of Windows Update have the same numbers in every language.
const (
	securityUpdates = "0fa1201d-4330-4fa8-8ae9-b877473b6441"
	criticalUpdates = "e6cf1350-c01b-414d-a61f-263d14d133b4"
)

// updatesWindows tells what the last search of Windows itself has found. It
// starts no search of its own.
func updatesWindows(out map[string]string) Values {
	v := Values{"manager": "Windows Update", "lists": "missing"}
	at, searched := number(out["win_searched"])
	list, ok := objects[struct {
		Title, KB, Severity string
		Categories          []string
	}](out, "win_updates")
	if searched && at > 0 {
		v["lists"], v["lists_at"], v["security_known"] = "ok", at, "yes"
		if ok {
			rows, security := []Row{}, int64(0)
			for _, u := range list {
				kind := "normal"
				if u.Severity != "" || slices.Contains(u.Categories, securityUpdates) || slices.Contains(u.Categories, criticalUpdates) {
					kind = "security"
					security++
				}
				row := Row{"name": u.Title, "kind": kind}
				if u.KB != "" {
					row["available"] = "KB" + strings.ReplaceAll(u.KB, ", ", ", KB")
				}
				rows = append(rows, row)
			}
			slices.SortFunc(rows, func(a, b Row) int { return strings.Compare(a["name"].(string), b["name"].(string)) })
			v["updates"], v["security"], v["packages"] = int64(len(rows)), security, rows
		}
	}
	if s, ok := out["win_reboot"]; ok {
		v["reboot"] = "no"
		if strings.Contains(s, "True") {
			v["reboot"] = "yes"
		}
	}
	return v
}

// windowsRoles are programs that show up as a service of Windows. A star at
// the end stands for anything.
var windowsRoles = []struct {
	name     string
	services []string
}{
	{"Microsoft IIS", one("W3SVC")},
	{"Microsoft SQL Server", one("MSSQLSERVER", "MSSQL$*")},
	{"Microsoft Exchange", one("MSExchangeIS")},
	{"Active Directory", one("NTDS")},
	{"Active Directory Certificate Services", one("CertSvc")},
	{"Active Directory Federation Services", one("adfssrv")},
	{"Microsoft DNS-Server", one("DNS")},
	{"Microsoft DHCP-Server", one("DHCPServer")},
	{"Hyper-V", one("vmms")},
	{"WSUS", one("WsusService")},
	{"Microsoft Defender", one("WinDefend")},
	{"Remote Desktop Services", one("TermService")},
}

type windowsService struct {
	Name, State, StartMode, StartName, DisplayName string
	ProcessId, ExitCode                            int64
}

type windowsProcess struct {
	Id                          int64
	ProcessName, ProductVersion string
}

// ports of these are chosen anew at each start, from this one on
const windowsDynamic = 49152

var (
	windowsSystem = []string{"lsass", "wininit", "svchost", "services", "spoolsv", "System"}
	neverStarted  = int64(1077)
	plainVersion  = regexp.MustCompile(`^\d+(\.\d+)+`)
)

func servicesWindows(out map[string]string) Values {
	v := Values{}
	services, ok1 := objects[windowsService](out, "win_services")
	processes, ok2 := objects[windowsProcess](out, "win_processes")
	names, version := map[int64]string{}, map[int64]string{}
	for _, p := range processes {
		names[p.Id], version[p.Id] = p.ProcessName, plainVersion.FindString(p.ProductVersion)
	}
	if ok1 {
		failed := []Row{}
		for _, s := range services {
			if s.StartMode == "Auto" && s.State == "Stopped" && s.ExitCode != 0 && s.ExitCode != neverStarted {
				failed = append(failed, Row{"unit": s.Name, "description": s.DisplayName})
			}
		}
		slices.SortFunc(failed, func(a, b Row) int { return strings.Compare(a["unit"].(string), b["unit"].(string)) })
		v["failed"] = failed
	}
	if ok1 && ok2 {
		v["programs"] = windowsPrograms(services, processes, version)
	}
	type listening struct {
		LocalAddress             string
		LocalPort, OwningProcess int64
	}
	tcp, ok1 := objects[listening](out, "win_tcp")
	udp, ok2 := objects[listening](out, "win_udp")
	if !ok1 || !ok2 {
		return v
	}
	// in the words of ss, so that one parser puts them together
	lines := strings.Builder{}
	for protocol, list := range map[string][]listening{"tcp": tcp, "udp": udp} {
		for _, l := range list {
			name := first(names[l.OwningProcess], "?")
			if l.LocalPort >= windowsDynamic && (protocol == "udp" || slices.Contains(windowsSystem, name)) {
				continue
			}
			lines.WriteString(protocol + " LISTEN 0 0 [" + l.LocalAddress + "]:" + strconv.FormatInt(l.LocalPort, 10) + ` *:* users:(("` + strings.ReplaceAll(name, `"`, "") + "\",pid=1))\n")
		}
	}
	read := parseServices(map[string]string{"owners": lines.String(), "port_range": strconv.Itoa(windowsDynamic) + " 65535"}, Env{})
	v["ports"], v["owners"] = read["ports"], read["owners"]
	return v
}

func windowsPrograms(services []windowsService, processes []windowsProcess, version map[int64]string) []Row {
	rows := []Row{}
	account := map[int64]string{}
	for _, s := range services {
		if s.ProcessId != 0 {
			account[s.ProcessId] = s.StartName
		}
	}
	for _, r := range windowsRoles {
		row := Row{"name": r.name, "running": "no"}
		found, users, versions := false, map[string]bool{}, map[string]bool{}
		for _, s := range services {
			if !fits(r.services, s.Name) {
				continue
			}
			found = true
			if s.State == "Running" {
				row["running"], users[s.StartName] = "yes", true
				if n := version[s.ProcessId]; n != "" && r.name != "Microsoft IIS" { // that one runs inside svchost
					versions[n] = true
				}
			}
		}
		if !found {
			continue
		}
		delete(users, "")
		row["user"], row["version"] = strings.Join(slices.Sorted(maps.Keys(users)), ", "), strings.Join(slices.Sorted(maps.Keys(versions)), ", ")
		rows = append(rows, row)
	}
	for _, p := range programs {
		if p.name == "Postfix" { // "master" may be anything here
			continue
		}
		found, users, versions := false, map[string]bool{}, map[string]bool{}
		for _, x := range processes {
			if fits(p.processes, x.ProcessName) {
				found, users[account[x.Id]], versions[version[x.Id]] = true, true, true
			}
		}
		if !found {
			continue
		}
		delete(users, "")
		delete(versions, "")
		rows = append(rows, Row{"name": p.name, "running": "yes", "user": strings.Join(slices.Sorted(maps.Keys(users)), ", "), "version": strings.Join(slices.Sorted(maps.Keys(versions)), ", ")})
	}
	return rows
}

// webWindows reads the sites of IIS.
func webWindows(out map[string]string) Values {
	v := Values{}
	sites, ok := objects[struct {
		Name, State, Path string
		Readable          bool
		Bindings, Files   []string
	}](out, "win_sites")
	if !ok {
		return v
	}
	type certificate struct {
		Thumbprint, Issuer string
		Until              int64
		Names              []string
	}
	certs := map[string]certificate{}
	list, _ := objects[certificate](out, "win_certificates")
	for _, c := range list {
		certs[strings.ToUpper(c.Thumbprint)] = c
	}
	rows := []Row{}
	for _, x := range sites {
		s := &site{server: "iis", dir: strings.TrimRight(x.Path, `\`), config: x.Name}
		var cert *certificate
		for _, b := range x.Bindings { // "https *:443:shop.example.com 0A1B…"; the address may be IPv6
			f := strings.Split(b, " ")
			if len(f) < 2 || f[0] != "http" && f[0] != "https" {
				continue
			}
			i := strings.LastIndex(f[1], ":")
			if i < 0 {
				continue
			}
			host := f[1][i+1:]
			_, port, _ := strings.Cut(strings.TrimPrefix(f[1][:i], "["), "]:")
			if port == "" {
				port = f[1][strings.LastIndex(f[1][:i], ":")+1 : i]
			}
			if n, err := strconv.ParseUint(port, 10, 16); err == nil {
				s.listen(listen{port: int(n)})
			}
			if host != "" && !slices.Contains(s.names, host) {
				s.names = append(s.names, host)
			}
			if f[0] == "https" {
				s.tls = true
				if len(f) > 2 && cert == nil {
					if c, ok := certs[strings.ToUpper(f[2])]; ok {
						cert = &c
					}
				}
			}
		}
		if len(s.listens) == 0 { // FTP or something else
			continue
		}
		kind := "unknown"
		if x.Readable {
			kind, _ = kindOf(s.dir, x.Files)
		}
		row := s.row(kind, "")
		if row["running"] = "no"; x.State == "Started" {
			row["running"] = "yes"
		}
		if cert != nil {
			row["certificate_until"], row["certificate_issuer"], row["certificate_names"] = cert.Until, distinguished(cert.Issuer), strings.Join(cert.Names, ", ")
		}
		rows = append(rows, row)
	}
	v["sites"] = rows
	return v
}

var nameParts = regexp.MustCompile(`(?:^|, )(CN|O)=("(?:[^"]|"")*"|[^,]*)`)

// distinguished shortens "CN=R11, O=Let's Encrypt, C=US" to "Let's Encrypt R11".
func distinguished(s string) string {
	part := map[string]string{}
	for _, m := range nameParts.FindAllStringSubmatch(s, -1) {
		if part[m[1]] == "" {
			part[m[1]] = strings.Trim(m[2], `" `)
		}
	}
	return first(strings.TrimSpace(part["O"]+" "+part["CN"]), s)
}
