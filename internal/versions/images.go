package versions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
)

// registries that anybody may ask, with the place where they hand out the
// anonymous token. Names of images come from the servers: no other address
// is ever contacted because of one.
var registries = map[string]struct{ address, realm string }{
	"docker.io":                  {"https://registry-1.docker.io", "auth.docker.io"},
	"ghcr.io":                    {"https://ghcr.io", "ghcr.io"},
	"quay.io":                    {"https://quay.io", "quay.io"},
	"gcr.io":                     {"https://gcr.io", "gcr.io"},
	"registry.k8s.io":            {"https://registry.k8s.io", "registry.k8s.io"},
	"mcr.microsoft.com":          {"https://mcr.microsoft.com", "mcr.microsoft.com"},
	"public.ecr.aws":             {"https://public.ecr.aws", "public.ecr.aws"},
	"registry.gitlab.com":        {"https://registry.gitlab.com", "gitlab.com"},
	"docker.elastic.co":          {"https://docker.elastic.co", "docker-auth.elastic.co"},
	"lscr.io":                    {"https://ghcr.io", "ghcr.io"},
	"registry.fedoraproject.org": {"https://registry.fedoraproject.org", "registry.fedoraproject.org"},
}

var (
	imagePath   = regexp.MustCompile(`^[a-z0-9]+(?:[._-]+[a-z0-9]+)*(?:/[a-z0-9]+(?:[._-]+[a-z0-9]+)*)*$`)
	imageTag    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	imageDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// reference takes the name of an image apart the way Docker does.
func reference(image string) (registry, name, tag string, ok bool) {
	if strings.Contains(image, "@") || len(image) > 400 {
		return "", "", "", false
	}
	registry, name = "docker.io", image
	if first, rest, more := strings.Cut(image, "/"); more && (strings.ContainsAny(first, ".:") || first == "localhost") {
		registry, name = first, rest
	}
	if registry == "index.docker.io" {
		registry = "docker.io"
	}
	tag = "latest"
	if i := strings.LastIndexByte(name, ':'); i >= 0 {
		name, tag = name[:i], name[i+1:]
	}
	if registry == "docker.io" && !strings.Contains(name, "/") {
		name = "library/" + name
	}
	return registry, name, tag, imagePath.MatchString(name) && imageTag.MatchString(tag)
}

// images asks the registries what they deliver now, each name once a day.
func (s *Service) images(ctx context.Context) error {
	for range 20 {
		var image string
		// only images that came from a registry: the name of one that was built there is nobody's business
		err := s.Pool.QueryRow(ctx, `UPDATE images SET tried_at=now() WHERE name = (SELECT i.name FROM images i
			WHERE (i.tried_at IS NULL OR i.tried_at < now() - CASE WHEN i.error='failed' THEN `+again+` ELSE `+fresh+` END) AND i.name NOT LIKE '%@%'
			AND EXISTS (SELECT 1 FROM containers c JOIN hosts h ON h.id=c.host_id WHERE c.image=i.name AND c.gone_at IS NULL AND h.deleted_at IS NULL AND cardinality(c.image_digests) > 0)
			ORDER BY i.tried_at NULLS FIRST, i.name LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING name`).Scan(&image)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		digest, problem := "", ""
		registry, name, tag, ok := reference(image)
		if _, public := registries[registry]; !ok || !public {
			problem = "private"
		} else if digest, err = s.digest(ctx, registry, name, tag); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			problem = "failed"
			if errors.Is(err, errUnknown) {
				problem = "missing"
			} else {
				slog.Warn("image", "registry", registry, "err", err)
			}
		}
		// after a failure the last answer still counts, but not when it is gone there
		if _, err := s.Pool.Exec(ctx, `UPDATE images SET error=$2, digest=CASE WHEN $2='failed' THEN digest ELSE $3 END, known_at=CASE WHEN $2='' THEN now() ELSE known_at END WHERE name=$1`, image, problem, digest); err != nil {
			return err
		}
		if problem == "" || problem == "failed" {
			if _, err := s.Pool.Exec(ctx, `UPDATE version_lists SET tried_at=now(), error=$1, fetched_at=CASE WHEN $1='' THEN now() ELSE fetched_at END WHERE id='images'`, problem); err != nil {
				return err
			}
		}
	}
	return nil
}

// kinds of answers: first the lists for several architectures, whose digest
// is what "docker pull" notes.
const manifests = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"

func (s *Service) digest(ctx context.Context, registry, name, tag string) (string, error) {
	r := registries[registry]
	if registry == "docker.io" && s.DockerHub != "" {
		r.address = s.DockerHub
		if u, err := url.Parse(s.DockerHub); err == nil {
			r.realm = u.Host
		}
	}
	token := ""
	for range 2 {
		req, err := http.NewRequestWithContext(ctx, "HEAD", r.address+"/v2/"+name+"/manifests/"+url.PathEscape(tag), nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", "serverinventory")
		req.Header.Set("Accept", manifests)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := s.Client.Do(req)
		if err != nil {
			return "", err
		}
		_ = res.Body.Close()
		switch {
		case res.StatusCode == http.StatusOK:
			d := res.Header.Get("Docker-Content-Digest")
			if !imageDigest.MatchString(d) {
				return "", errors.New("no digest in the answer")
			}
			return d, nil
		case res.StatusCode == http.StatusUnauthorized && token == "":
			if token, err = s.token(ctx, r.realm, res.Header.Get("WWW-Authenticate"), name); err != nil {
				return "", err
			}
		case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
			return "", errUnknown // not there, or only with a login
		default:
			return "", fmt.Errorf("status %d", res.StatusCode)
		}
	}
	return "", errUnknown
}

var parameter = regexp.MustCompile(`(realm|service)="([^"]*)"`)

// token gets the one for reading that everybody gets.
func (s *Service) token(ctx context.Context, realm, challenge, name string) (string, error) {
	p := map[string]string{}
	for _, f := range parameter.FindAllStringSubmatch(challenge, -1) {
		p[f[1]] = f[2]
	}
	u, err := url.Parse(p["realm"])
	if err != nil || u.Host != realm || u.Scheme != "https" && s.DockerHub == "" {
		return "", errors.New("unexpected place for the token")
	}
	u.RawQuery = url.Values{"service": {p["service"]}, "scope": {"repository:" + name + ":pull"}}.Encode()
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "serverinventory")
	res, err := s.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return "", errUnknown
	default:
		return "", fmt.Errorf("status %d for the token", res.StatusCode)
	}
	var in struct {
		Token  string `json:"token"`
		Access string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&in); err != nil {
		return "", err
	}
	if in.Token == "" {
		in.Token = in.Access
	}
	if in.Token == "" {
		return "", errors.New("no token in the answer")
	}
	return in.Token, nil
}
