package server

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/connect"
)

// Program is the helper for one kind of system, ready to download.
type Program struct {
	Name   string `json:"name"`
	System string `json:"system"` // linux, windows, darwin, freebsd
	Arch   string `json:"arch"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

var programName = regexp.MustCompile(`^serverinventory-helper-(linux|windows|darwin|freebsd)-([a-z0-9]+)(\.exe)?$`)

// readPrograms lists the programs in a folder. They come with the image and
// do not change while the server runs.
func readPrograms(dir string) ([]Program, error) {
	list := []Program{}
	if dir == "" {
		return list, nil
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return list, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		m := programName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		f, err := os.Open(filepath.Join(dir, e.Name())) // #nosec G304 -- listed in the folder of the administrator
		if err != nil {
			return nil, err
		}
		sum := sha256.New()
		n, err := io.Copy(sum, f)
		_ = f.Close()
		if err != nil {
			return nil, err
		}
		list = append(list, Program{Name: e.Name(), System: m[1], Arch: m[2], Size: n, SHA256: hex.EncodeToString(sum.Sum(nil))})
	}
	return list, nil
}

func (s *Server) helperPrograms(w http.ResponseWriter, _ *http.Request, p *auth.Principal) error {
	if !p.Has(connect.PermEdit) {
		return apperr.Forbidden("err.forbidden")
	}
	list, err := s.programs()
	return answer(w, list, err)
}

// helperProgram is open to all: the host that needs it has no login, and the
// program holds no secret.
func (s *Server) helperProgram(w http.ResponseWriter, r *http.Request) error {
	list, err := s.programs()
	if err != nil {
		return err
	}
	for _, p := range list {
		if p.Name != r.PathValue("name") {
			continue
		}
		f, err := os.Open(filepath.Join(s.Helpers, p.Name)) // #nosec G304 -- one of the listed names
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Minute))
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="`+strings.ReplaceAll(p.Name, `"`, "")+`"`)
		http.ServeContent(w, r, "", time.Time{}, f)
		return nil
	}
	return apperr.NotFound("err.not_found")
}
