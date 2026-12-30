// Package config reads the start settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mtsonline/serverinventory/internal/secret"
)

// Config are the start settings.
type Config struct {
	DatabaseURL  string // SI_DATABASE_URL
	Listen       string // SI_LISTEN, default :8080
	BaseURL      *url.URL
	SMTP         string // SI_SMTP_URL: smtp://user:pass@host:587, smtps://…:465 or file:///dir (development)
	MailFrom     string // SI_MAIL_FROM, with SI_MAIL_NAME as the shown name if set
	TrustProxy   bool   // SI_TRUST_PROXY=true: client address from X-Forwarded-For (only behind a proxy)
	AdminEmail   string // SI_ADMIN_EMAIL: becomes administrator at start, but only while there is no administrator yet
	OIDCSecret   string // SI_OIDC_CLIENT_SECRET: client secret for OpenID Connect (wins over the one in the settings)
	LDAPPassword string // SI_LDAP_BIND_PASSWORD: password of the directory service account (wins over the one in the settings)
	EndOfLife    string // SI_ENDOFLIFE_URL: a mirror of endoflife.date
	WordPress    string // SI_WORDPRESS_URL: a mirror of api.wordpress.org
	Downloads    string // SI_WORDPRESS_DOWNLOADS_URL: a mirror of downloads.wordpress.org
	OSV          string // SI_OSV_URL: a mirror of the lists of known flaws
	DockerHub    string // SI_DOCKERHUB_URL: a mirror of registry-1.docker.io
	Helpers      string // SI_HELPER_DIR: folder with the helper programs to download, default /helpers
	SecretKey    []byte // SI_SECRET_KEY or SI_SECRET_KEY_FILE: encrypts the secrets in the database
	SecretKeyOld []byte // SI_SECRET_KEY_OLD or SI_SECRET_KEY_OLD_FILE: the previous key, while changing it
}

// Load reads and checks the environment.
func Load() (*Config, error) {
	c := &Config{
		DatabaseURL:  os.Getenv("SI_DATABASE_URL"),
		Listen:       env("SI_LISTEN", ":8080"),
		SMTP:         os.Getenv("SI_SMTP_URL"),
		MailFrom:     os.Getenv("SI_MAIL_FROM"),
		TrustProxy:   os.Getenv("SI_TRUST_PROXY") == "true",
		AdminEmail:   strings.TrimSpace(os.Getenv("SI_ADMIN_EMAIL")),
		OIDCSecret:   os.Getenv("SI_OIDC_CLIENT_SECRET"),
		Helpers:      env("SI_HELPER_DIR", "/helpers"),
		LDAPPassword: os.Getenv("SI_LDAP_BIND_PASSWORD"),
	}
	var errs []error
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("SI_DATABASE_URL is required"))
	}
	u, err := url.Parse(os.Getenv("SI_BASE_URL"))
	switch {
	case err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http"):
		errs = append(errs, errors.New("SI_BASE_URL must be the public address, e.g. https://inventar.example.com"))
	case u.Scheme == "http" && u.Hostname() != "localhost":
		errs = append(errs, errors.New("SI_BASE_URL must use https (http only for localhost); passkeys need a domain name, not an IP address"))
	default:
		u.Path = strings.TrimRight(u.Path, "/")
		c.BaseURL = u
	}
	if c.SMTP == "" || c.MailFrom == "" {
		errs = append(errs, errors.New("SI_SMTP_URL and SI_MAIL_FROM are required (login works by e-mail)"))
	} else if from, err := withMailName(c.MailFrom, os.Getenv("SI_MAIL_NAME")); err != nil {
		errs = append(errs, err)
	} else {
		c.MailFrom = from
	}
	if c.SecretKey, err = keyFrom("SI_SECRET_KEY"); err != nil {
		errs = append(errs, err)
	} else if c.SecretKey == nil {
		errs = append(errs, errors.New("SI_SECRET_KEY (or SI_SECRET_KEY_FILE) is required: 32 random bytes in base64, e.g. from openssl rand -base64 32; keep a copy apart from the database backup"))
	}
	if c.SecretKeyOld, err = keyFrom("SI_SECRET_KEY_OLD"); err != nil {
		errs = append(errs, err)
	}
	for name, to := range map[string]*string{"SI_ENDOFLIFE_URL": &c.EndOfLife, "SI_WORDPRESS_URL": &c.WordPress, "SI_WORDPRESS_DOWNLOADS_URL": &c.Downloads, "SI_OSV_URL": &c.OSV, "SI_DOCKERHUB_URL": &c.DockerHub} {
		*to = strings.TrimRight(os.Getenv(name), "/")
		if u, err := url.Parse(*to); *to != "" && (err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http")) {
			errs = append(errs, fmt.Errorf("%s must be an address with https://, without a password", name))
		}
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("configuration: %w", errors.Join(errs...))
	}
	return c, nil
}

// Collector are the start settings of the collector. It gets no other
// secrets than it needs.
type Collector struct {
	DatabaseURL string // SI_DATABASE_URL
	KeyFile     string // SI_COLLECTOR_KEY_FILE: opens the credentials for the hosts
	Sources     string // SI_SOURCES_DIR: folder with texts about the hosts, one folder per source
	Model       string // SI_MODEL_SOCKET: socket of the language model, empty: none
	App         string // SI_APP_URL: the web part, where the collector meets the outposts
}

// LoadCollector reads them from the environment.
func LoadCollector() (*Collector, error) {
	c := &Collector{DatabaseURL: os.Getenv("SI_DATABASE_URL"), KeyFile: os.Getenv("SI_COLLECTOR_KEY_FILE"), Sources: env("SI_SOURCES_DIR", "/sources"), Model: os.Getenv("SI_MODEL_SOCKET"), App: strings.TrimRight(env("SI_APP_URL", "http://app:8080"), "/")}
	if c.DatabaseURL == "" || c.KeyFile == "" {
		return nil, errors.New("configuration: SI_DATABASE_URL and SI_COLLECTOR_KEY_FILE are required")
	}
	return c, nil
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// withMailName sets the shown sender name (SI_MAIL_NAME), so mail
// programs do not show the bare address. Without a name, from stays as is.
func withMailName(from, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return from, nil
	}
	if utf8.RuneCountInString(name) > 100 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", errors.New("SI_MAIL_NAME: at most 100 characters, no line breaks")
	}
	a, err := mail.ParseAddress(from)
	if err != nil {
		return "", fmt.Errorf("SI_MAIL_FROM: %w", err)
	}
	a.Name = name
	return a.String(), nil
}

// keyFrom reads a key from NAME or from the file named by NAME_FILE.
func keyFrom(name string) ([]byte, error) {
	v, file := os.Getenv(name), os.Getenv(name+"_FILE")
	if v != "" && file != "" {
		return nil, fmt.Errorf("set only one of %s and %s_FILE", name, name)
	}
	if file != "" {
		b, err := os.ReadFile(file) // #nosec G304 G703 -- path from the administrator's environment
		if err != nil {
			return nil, fmt.Errorf("%s_FILE: %w", name, err)
		}
		v = string(b)
	}
	if strings.TrimSpace(v) == "" {
		if file != "" {
			return nil, fmt.Errorf("%s_FILE is empty", name)
		}
		return nil, nil
	}
	k, err := secret.ParseKey(v)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return k, nil
}
