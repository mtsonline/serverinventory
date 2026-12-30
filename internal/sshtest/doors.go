package sshtest

import (
	"fmt"
	"slices"
	"strings"
)

// Doors is who gets into a server and what runs there at set times, as the
// programs of a Debian server show it.
type Doors struct {
	Sudo   []string          // accounts that may do everything
	Docker []string          // members of the group docker
	Keys   map[string]string // file: what ssh-keygen says about its keys
	Cron   map[string]string // file: its lines
	Owned  map[string]string // file: the package it comes from
	Plain  bool              // without root only what everybody can read
	Homes  bool              // that includes the keys in /home
}

// Key is the line of ssh-keygen for a key made up from a letter.
func Key(letter, comment string) string {
	return fmt.Sprintf("256 SHA256:%s %s (ED25519)\n", strings.Repeat(letter, 43), comment)
}

// Answer for one command, false for one that has nothing to do with it.
func (d *Doors) Answer(line string, root bool) (Answer, bool) {
	denied := Answer{Err: "Permission denied\n", Exit: 1}
	missing := Answer{Err: "x: No such file or directory\n", Exit: 1}
	switch {
	case line == "cat /etc/passwd":
		return Answer{Out: "root:x:0:0:root:/root:/bin/bash\nanna:x:1000:1000:Anna:/home/anna:/bin/bash\nbert:x:1001:1001:Bert:/home/bert:/bin/bash\n"}, true
	case line == "cat /etc/group":
		return Answer{Out: "sudo:x:27:" + strings.Join(d.Sudo, ",") + "\ndocker:x:99:" + strings.Join(d.Docker, ",") + "\n"}, true
	case strings.HasPrefix(line, "grep -Rh . /etc/sudoers"):
		if !root || d.Plain {
			return denied, true
		}
		return Answer{Out: "Defaults env_reset\nroot ALL=(ALL:ALL) ALL\n%sudo ALL=(ALL:ALL) ALL\n"}, true
	case line == "cat /etc/doas.conf", strings.HasPrefix(line, "grep -Rhi AuthorizedKeys "), strings.HasPrefix(line, "grep -RH . /var/spool/cron"), strings.HasPrefix(line, "find /etc/cron.hourly "), strings.HasPrefix(line, "grep -RHE ") && strings.HasSuffix(line, " /etc/systemd/system"), strings.HasPrefix(line, "find /etc/systemd/system "):
		return missing, true
	case strings.HasPrefix(line, "find ") && strings.Contains(line, `"authorized_keys*"`):
		files, all := []string{}, root && !d.Plain
		for f := range d.Keys {
			if all || d.Homes && strings.HasPrefix(f, "/home/") {
				files = append(files, f)
			}
		}
		slices.Sort(files)
		switch {
		case !all && len(files) == 0:
			return denied, true
		case !all:
			return Answer{Out: strings.Join(files, "\n") + "\n", Err: "find: '/root/.ssh': Permission denied\n", Exit: 1}, true
		}
		return Answer{Out: strings.Join(files, "\n") + "\n"}, true
	case strings.HasPrefix(line, "ssh-keygen -lf "):
		return Answer{Out: d.Keys[strings.TrimPrefix(line, "ssh-keygen -lf ")]}, true
	case strings.HasPrefix(line, "grep -RH . /etc/crontab "):
		out := ""
		for f, lines := range d.Cron {
			for l := range strings.Lines(lines) {
				out += f + ":" + l
			}
		}
		return Answer{Out: out}, true
	case strings.HasPrefix(line, "dpkg -S "):
		out := ""
		for f := range strings.FieldsSeq(strings.TrimPrefix(line, "dpkg -S ")) {
			if p := d.Owned[f]; p != "" {
				out += p + ": " + f + "\n"
			}
		}
		return Answer{Out: out}, true
	}
	return Answer{}, false
}
