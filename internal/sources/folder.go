package sources

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"unicode"

	"github.com/mtsonline/serverinventory/internal/plaintext"
)

// CleanFolder checks the path of a folder inside a source: relative, with
// slashes, without a way out. "" is the source itself.
func CleanFolder(s string) (string, bool) {
	s = strings.Trim(strings.TrimSpace(s), "/")
	if s == "" {
		return "", true
	}
	s = path.Clean(s)
	return s, fs.ValidPath(s) && s != "." && len(s) <= 500 && !strings.ContainsFunc(s, unicode.IsControl) && !strings.Contains(s, `\`)
}

// ReadFolder reads the texts of a folder below root. It cannot leave root,
// also not through a link.
func ReadFolder(ctx context.Context, root, folder string) (*Reading, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, &Problem{"no_folder", err}
	}
	defer func() { _ = r.Close() }()
	if folder == "" {
		folder = "."
	}
	in := r.FS()
	out := &Reading{}
	seen := 0
	err = fs.WalkDir(in, folder, func(name string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if name == folder {
				return err
			}
			out.Skipped = append(out.Skipped, name) // a folder that may not be opened
			return nil
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == "vendor") {
			return fs.SkipDir
		}
		if seen++; seen > 200_000 {
			return errLarge
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			out.Skipped = append(out.Skipped, name)
			return nil
		}
		out.take(name, info.Size(), func() ([]byte, error) {
			f, err := in.Open(name)
			if err != nil {
				return nil, err
			}
			defer func() { _ = f.Close() }()
			b, err := io.ReadAll(io.LimitReader(f, plaintext.MaxFile+1))
			if len(b) > plaintext.MaxFile { // it grew
				return nil, errLarge
			}
			return b, err
		})
		return nil
	})
	switch {
	case err == nil:
		return out, nil
	case errors.Is(err, fs.ErrNotExist):
		return nil, &Problem{"no_folder", err}
	case errors.Is(err, fs.ErrPermission):
		return nil, &Problem{"denied", err}
	case errors.Is(err, errLarge):
		return nil, &Problem{"too_large", err}
	}
	return nil, &Problem{"error", err}
}
