//go:build !windows

package helper

import (
	"io/fs"
	"os"
	"os/user"
	"strconv"
)

const (
	accounts = true // the service can run as another account

	// Program is where the program is installed.
	Program = "/usr/local/sbin/" + Name
)

func swap(from, to string) error { return os.Rename(from, to) }

func chown(dir string, u *user.User) error {
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return err
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	return fs.WalkDir(r.FS(), ".", func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return r.Lchown(p, uid, gid)
	})
}

func removeProgram() error {
	if err := os.Remove(Program); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func write(file, text string, mode os.FileMode) error {
	if err := os.WriteFile(file, []byte(text), mode); err != nil { // #nosec G306 -- service files hold no secret
		return err
	}
	return os.Chmod(file, mode)
}
