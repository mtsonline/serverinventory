// Package sshtest is a small SSH server for the tests: it plays a host with
// fixed answers. It never executes anything.
package sshtest

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
)

// Answer of a command.
type Answer struct {
	Out, Err string
	Exit     uint32
	Hang     bool // never answers
	Drop     bool // breaks the connection
}

// Host is one played host. Change its fields only under Lock.
type Host struct {
	sync.Mutex
	Keys      map[string][]string // user -> accepted public keys (authorized_keys lines)
	AnyKey    string              // this user gets in with every key
	Passwords map[string]string
	Commands  map[string]Answer                // by the command of the manifest; unknown ones do not exist there
	More      func(line string) (Answer, bool) // asked first
	Sudo      string                           // password sudo asks for; "": sudo works without one, "no": it is refused
	AsRoot    bool                             // the command More is asked about came with sudo
	Forward   func(address string) (net.Conn, error)
	Key       ssh.Signer // host key
	Ran       []string   // what was executed, as it came in
	Logins    []string   // refused and accepted logins: "user key ok"
	Open      int        // connections that are open
	Total     int        // connections there were
	listener  net.Listener
}

// NewKey makes a host key.
func NewKey() ssh.Signer {
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	s, err := ssh.NewSignerFromKey(k)
	if err != nil {
		panic(err)
	}
	return s
}

// Listen starts the host; "" is a free port on 127.0.0.1.
func (h *Host) Listen(address string) error {
	if address == "" {
		address = "127.0.0.1:0"
	}
	if h.Key == nil {
		h.Key = NewKey()
	}
	l, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	h.listener = l
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go h.serve(c)
		}
	}()
	return nil
}

// Port it listens on.
func (h *Host) Port() int { return h.listener.Addr().(*net.TCPAddr).Port }

// Close stops it.
func (h *Host) Close() { _ = h.listener.Close() }

func (h *Host) login(user, how string, ok bool) error {
	h.Lock()
	defer h.Unlock()
	if ok {
		h.Logins = append(h.Logins, user+" "+how+" ok")
		return nil
	}
	h.Logins = append(h.Logins, user+" "+how+" refused")
	return errors.New("refused")
}

func (h *Host) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(m ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
			h.Lock()
			ok := h.AnyKey != "" && m.User() == h.AnyKey
			for _, k := range h.Keys[m.User()] {
				ok = ok || k == line
			}
			h.Unlock()
			return nil, h.login(m.User(), "key", ok)
		},
		PasswordCallback: func(m ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			h.Lock()
			want, ok := h.Passwords[m.User()]
			h.Unlock()
			return nil, h.login(m.User(), "password", ok && want == string(pw))
		},
	}
	h.Lock()
	cfg.AddHostKey(h.Key)
	h.Open++
	h.Total++
	h.Unlock()
	defer func() { h.Lock(); h.Open--; h.Unlock() }()
	conn, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for n := range chans {
		switch n.ChannelType() {
		case "session":
			ch, reqs, err := n.Accept()
			if err != nil {
				return
			}
			go h.session(conn, ch, reqs)
		case "direct-tcpip":
			go h.forward(n)
		default:
			_ = n.Reject(ssh.UnknownChannelType, "no")
		}
	}
}

func (h *Host) forward(n ssh.NewChannel) {
	var to struct {
		Address string
		Port    uint32
		From    string
		FromP   uint32
	}
	if h.Forward == nil || ssh.Unmarshal(n.ExtraData(), &to) != nil {
		_ = n.Reject(ssh.Prohibited, "no forwarding")
		return
	}
	out, err := h.Forward(net.JoinHostPort(to.Address, strconv.Itoa(int(to.Port))))
	if err != nil {
		_ = n.Reject(ssh.ConnectionFailed, "connection refused")
		return
	}
	ch, reqs, err := n.Accept()
	if err != nil {
		_ = out.Close()
		return
	}
	go ssh.DiscardRequests(reqs)
	go func() { _, _ = io.Copy(ch, out); _ = ch.Close() }()
	_, _ = io.Copy(out, ch)
	_ = out.Close()
}

func (h *Host) session(conn *ssh.ServerConn, ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer func() { _ = ch.Close() }()
	for r := range reqs {
		if r.Type != "exec" {
			_ = r.Reply(false, nil)
			continue
		}
		var x struct{ Command string }
		_ = ssh.Unmarshal(r.Payload, &x)
		_ = r.Reply(true, nil)
		h.Lock()
		h.Ran = append(h.Ran, x.Command)
		a := h.answer(x.Command, ch)
		h.Unlock()
		if a.Drop {
			_ = conn.Close()
			return
		}
		if a.Hang {
			continue
		}
		_, _ = io.WriteString(ch.Stderr(), a.Err)
		_, _ = io.WriteString(ch, a.Out)
		_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{a.Exit}))
		return
	}
}

// answer finds the answer to a line like "env LC_ALL=C … PATH=… sudo -n -- cat file".
func (h *Host) answer(line string, in io.Reader) Answer {
	_, line, _ = strings.Cut(line, " PATH=")
	_, line, _ = strings.Cut(line, " ")
	root := strings.HasPrefix(line, "sudo ")
	if cmd, ok := strings.CutPrefix(line, "sudo -n -- "); ok {
		if h.Sudo != "" {
			return Answer{Err: "sudo: a password is required\n", Exit: 1}
		}
		line = cmd
	} else if cmd, ok := strings.CutPrefix(line, "sudo -S -k -p '' -- "); ok {
		b, _ := io.ReadAll(in)
		if string(b) != h.Sudo+"\n" {
			return Answer{Err: "sudo: 1 incorrect password attempt\n", Exit: 1}
		}
		line = cmd
	} else if cmd, ok := strings.CutPrefix(line, "doas -n "); ok {
		line = cmd
	}
	if h.More != nil {
		h.AsRoot = root
		if a, ok := h.More(line); ok {
			return a
		}
	}
	a, ok := h.Commands[line]
	if !ok {
		return Answer{Err: "sh: not found\n", Exit: 127}
	}
	return a
}

// Debian answers like a Debian server.
func Debian(name string) map[string]Answer {
	return map[string]Answer{
		"uname -snrm":                                    {Out: "Linux " + name + " 6.12.48+deb13-amd64 x86_64\n"},
		"cat /etc/os-release":                            {Out: "PRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\nNAME=\"Debian GNU/Linux\"\nVERSION_ID=\"13\"\nID=debian\n"},
		"date -u +%s":                                    {Out: "1700000000\n"},
		"grep '^btime ' /proc/stat":                      {Out: "btime 1700000000\n"},
		"grep -c '^processor' /proc/cpuinfo":             {Out: "4\n"},
		"grep -m1 '^model name' /proc/cpuinfo":           {Out: "model name\t: Example CPU  @ 2.40GHz\n"},
		"grep -E '^(MemTotal|SwapTotal):' /proc/meminfo": {Out: "MemTotal:        8130564 kB\nSwapTotal:             0 kB\n"},
		"df -PkTl": {Out: "Filesystem     Type     1024-blocks    Used Available Capacity Mounted on\nudev           devtmpfs     4031232       0   4031232       0% /dev\n" +
			"/dev/sda1      ext4        40973536 8123456  30735616      21% /\n/dev/sdb1      xfs        104857600  524288 104333312       1% /srv/data store\n"},
		"ip -o addr show": {Out: "1: lo    inet 127.0.0.1/8 scope host lo\\       valid_lft forever\n2: eth0    inet 192.0.2.10/24 brd 192.0.2.255 scope global eth0\\       valid_lft forever\n" +
			"2: eth0    inet6 2001:db8::10/64 scope global \\       valid_lft forever\n2: eth0    inet6 fe80::1/64 scope link \\       valid_lft forever\n"},
		"systemd-detect-virt": {Out: "kvm\n"},
		"grep -s '' /sys/class/dmi/id/sys_vendor /sys/class/dmi/id/product_name": {Out: "/sys/class/dmi/id/sys_vendor:Example Inc.\n/sys/class/dmi/id/product_name:Virtual Machine\n"},
		"cat /sys/class/dmi/id/product_serial":                                   {Out: "SN-0001\n"},
		"uname -sr":                                                              {Out: "Linux 6.12.48+deb13-amd64\n"},
		"find /var/lib/apt/lists -maxdepth 1 -name '*Release' -exec stat -c '%Z %n' {} +": {Out: "1700000000 /var/lib/apt/lists/deb.debian.org_debian_dists_trixie_InRelease\n1700000000 /var/lib/apt/lists/security.debian.org_debian-security_dists_trixie-security_InRelease\n"},
		"apt-get -s -o Debug::NoLocking=true dist-upgrade":                                {Out: "Calculating upgrade...\nInst openssl [3.5.1-1] (3.5.1-1+deb13u1 Debian-Security:13/stable-security [amd64])\nInst tzdata [2025a-1] (2025b-1 Debian:13.1/stable-updates [all])\nConf tzdata (2025b-1 Debian:13.1/stable-updates [all])\n"},
		"apt list --upgradable -a":                                                        {Out: "Listing...\nopenssl/stable-security 3.5.1-1+deb13u1 amd64 [upgradable from: 3.5.1-1]\nopenssl/stable,now 3.5.1-1 amd64 [installed,upgradable to: 3.5.1-1+deb13u1]\n\ntzdata/stable-updates 2025b-1 all [upgradable from: 2025a-1]\ntzdata/stable,now 2025a-1 all [installed,upgradable to: 2025b-1]\n"},
		"cat /proc/sys/net/ipv4/ip_local_port_range":                                      {Out: "32768\t60999\n"},
		"ss -Hltun":             {Out: "udp   UNCONN 0      0      127.0.0.1:323       0.0.0.0:*\ntcp   LISTEN 0      511      0.0.0.0:80         0.0.0.0:*\ntcp   LISTEN 0      128      0.0.0.0:22         0.0.0.0:*\n"},
		"ss -Hltunp":            {Out: "udp   UNCONN 0      0      127.0.0.1:323       0.0.0.0:*    users:((\"chronyd\",pid=600,fd=5))\ntcp   LISTEN 0      511      0.0.0.0:80         0.0.0.0:*    users:((\"nginx\",pid=701,fd=6),(\"nginx\",pid=700,fd=6))\ntcp   LISTEN 0      128      0.0.0.0:22         0.0.0.0:*    users:((\"sshd\",pid=650,fd=3))\n"},
		"ps -eo user:64=,comm=": {Out: "root systemd\nroot nginx\nwww-data nginx\nroot sshd\n_chrony chronyd\n"},
		"dpkg -l":               {Out: "ii  nginx          1.26.3-3+deb13u1  amd64  small, powerful, scalable web/proxy server\nii  openssh-server 1:10.0p1-7        amd64  secure shell (SSH) server\nii  redis-server   5:8.0.2-3         amd64  Persistent key-value database\n"},
		`grep -E '^(Package: |Status: |Version: |Source: |Maintainer: |$)' /var/lib/dpkg/status`: {Out: "Package: openssl\nStatus: install ok installed\nVersion: 3.5.1-1\n\nPackage: libssl3t64\nStatus: install ok installed\nSource: openssl\nVersion: 3.5.1-1\n\n" +
			"Package: nginx\nStatus: install ok installed\nVersion: 1.26.3-3+deb13u1\n\nPackage: redis-server\nStatus: deinstall ok config-files\nSource: redis\nVersion: 5:8.0.2-3\n"},
		"systemctl list-units --state=failed --no-legend --plain --no-pager": {Out: "certbot.service loaded failed failed Certbot\n"},
		"cat /etc/passwd":    {Out: "root:x:0:0:root:/root:/bin/bash\nanna:x:1000:1000:Anna:/home/anna:/bin/bash\n"},
		"cat /etc/group":     {Out: "root:x:0:\nsudo:x:27:anna\n"},
		"ls -1 /lib/modules": {Out: "6.12.43+deb13-amd64\n6.12.48+deb13-amd64\n"},
	}
}
