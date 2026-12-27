package sshtest

import (
	"fmt"
	"strings"
)

// Folder is what the commands for a watched folder answer, with one file for
// each "name:x" (x: a hexadecimal digit, the content) or "name:x:mode".
func Folder(path string, files ...string) string {
	out := "41ed 0:0 0 1 root:root " + path + "\n"
	for _, f := range files {
		name, sum, _ := strings.Cut(f, ":")
		sum, mode, ok := strings.Cut(sum, ":")
		if !ok {
			mode = "81a4"
		}
		out += fmt.Sprintf("%s 0:0 1 1 root:root %s/%s\n%s  %s/%s\n", mode, path, name, strings.Repeat(sum, 64), path, name)
	}
	return out
}
