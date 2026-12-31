// Command serverinventory runs the server and a few administration commands.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/backups"
	"github.com/mtsonline/serverinventory/internal/collect"
	"github.com/mtsonline/serverinventory/internal/config"
	"github.com/mtsonline/serverinventory/internal/connect"
	_ "github.com/mtsonline/serverinventory/internal/core"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/directory"
	"github.com/mtsonline/serverinventory/internal/doors"
	"github.com/mtsonline/serverinventory/internal/folders"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/layout"
	"github.com/mtsonline/serverinventory/internal/mail"
	"github.com/mtsonline/serverinventory/internal/manage"
	"github.com/mtsonline/serverinventory/internal/model"
	"github.com/mtsonline/serverinventory/internal/notice"
	"github.com/mtsonline/serverinventory/internal/plugin"
	"github.com/mtsonline/serverinventory/internal/privacy"
	"github.com/mtsonline/serverinventory/internal/push"
	"github.com/mtsonline/serverinventory/internal/remote"
	"github.com/mtsonline/serverinventory/internal/scim"
	"github.com/mtsonline/serverinventory/internal/secret"
	"github.com/mtsonline/serverinventory/internal/server"
	"github.com/mtsonline/serverinventory/internal/sources"
	"github.com/mtsonline/serverinventory/internal/vault"
	"github.com/mtsonline/serverinventory/internal/versions"
	"github.com/mtsonline/serverinventory/internal/warn"
	"github.com/mtsonline/serverinventory/web"
)

// version is set when building (-ldflags "-X main.version=…").
var version = "dev"

const usage = `serverinventory serve              start the server (runs pending migrations first)
serverinventory collect            start the collector, which reads the hosts over SSH (a process of its own)
serverinventory collector-key      make a new key file for the collector (never replaces one)
serverinventory admin EMAIL [NAME] create or promote an administrator
serverinventory login-link EMAIL  print a login link (when no mail can be sent)
serverinventory model FOLDER       fetch the small language model for the notes (2.7 GB) into a folder
serverinventory version            print the version
Settings come from environment variables, see README.`

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if len(os.Args) < 2 {
		fmt.Println(usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch os.Args[1] {
	case "serve":
		err = serve(ctx)
	case "collect":
		err = runCollector(ctx)
	case "collector-key":
		err = collectorKey()
	case "admin":
		err = admin(ctx, os.Args[2:])
	case "login-link":
		err = loginLink(ctx, os.Args[2:])
	case "model":
		if len(os.Args) != 3 {
			err = errors.New("usage: serverinventory model FOLDER")
			break
		}
		err = model.Fetch(ctx, model.Chosen, os.Args[2])
	case "version":
		fmt.Println(version)
	default:
		fmt.Println(usage)
		os.Exit(2)
	}
	if err != nil {
		slog.Error("failed", "err", err)
		os.Exit(1)
	}
}

type app struct {
	auth   *auth.Service
	manage *manage.Service
	sender *mail.Sender
	push   *push.Service
	inv    *inventory.Service
	dir    *directory.Service
}

// openDB connects and runs pending migrations.
func openDB(ctx context.Context, url string) (*pgxpool.Pool, error) {
	pool, err := db.Open(ctx, url)
	if err != nil {
		return nil, err
	}
	sources := []db.Source{db.CoreSource()}
	for _, p := range plugin.All() {
		if p.Migrations != nil {
			sources = append(sources, db.Source{Name: "plugin:" + p.Manifest.ID, Files: p.Migrations})
		}
	}
	return pool, db.Migrate(ctx, pool, sources)
}

func runCollector(ctx context.Context) error {
	cfg, err := config.LoadCollector()
	if err != nil {
		return err
	}
	pool, err := openDB(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	key, err := collect.LoadKey(ctx, pool, cfg.KeyFile)
	if err != nil {
		return err
	}
	c := &collect.Collector{Pool: pool, Key: key, Version: version, App: cfg.App, Sources: cfg.Sources}
	if cfg.Model != "" {
		c.Model = model.New(cfg.Model)
	}
	return c.Run(ctx)
}

func collectorKey() error {
	cfg, err := config.LoadCollector()
	if err != nil {
		return err
	}
	k, err := vault.Create(cfg.KeyFile)
	if err != nil {
		return err
	}
	fmt.Println("New key:", k.Public().Fingerprint())
	return nil
}

func setup(ctx context.Context) (*config.Config, *app, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, err
	}
	var old [][]byte
	if cfg.SecretKeyOld != nil {
		old = append(old, cfg.SecretKeyOld)
	}
	if err := secret.Use(cfg.SecretKey, old...); err != nil {
		return nil, nil, err
	}
	pool, err := openDB(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, nil, err
	}
	// a wrong key must stop the start, not show up later as lost settings
	if n, err := secret.Renew(ctx, pool); err != nil {
		return nil, nil, err
	} else if n > 0 {
		slog.Info("secrets encrypted with the new key; SI_SECRET_KEY_OLD can be removed", "count", n)
	}
	sender, err := mail.NewSender(pool, cfg.SMTP, cfg.MailFrom, cfg.BaseURL.Hostname())
	if err != nil {
		return nil, nil, err
	}
	as, err := auth.New(pool, sender, cfg.BaseURL)
	if err != nil {
		return nil, nil, err
	}
	as.OIDCSecret = cfg.OIDCSecret
	if err := as.EnsureRoles(ctx); err != nil {
		return nil, nil, err
	}
	ps := push.New(pool, cfg.BaseURL.Scheme+"://"+cfg.BaseURL.Host)
	return cfg, &app{auth: as, manage: &manage.Service{Pool: pool}, sender: sender, push: ps, inv: inventory.New(pool),
		dir: &directory.Service{Pool: pool, Password: cfg.LDAPPassword}}, nil
}

func serve(ctx context.Context) error {
	cfg, a, err := setup(ctx)
	if err != nil {
		return err
	}
	if cfg.AdminEmail != "" {
		if made, err := a.auth.BootstrapFirst(ctx, cfg.AdminEmail); err != nil {
			return fmt.Errorf("SI_ADMIN_EMAIL: %w", err)
		} else if made {
			slog.Info("administrator created from SI_ADMIN_EMAIL; log in with the e-mail link")
		}
	}
	go a.sender.Run(ctx)
	go a.push.Run(ctx)
	go a.inv.Run(ctx)
	warnings := &warn.Service{Pool: a.manage.Pool}
	go warnings.Run(ctx)
	online := versions.New(a.manage.Pool)
	online.EndOfLife, online.WordPress = cmp.Or(cfg.EndOfLife, online.EndOfLife), cmp.Or(cfg.WordPress, online.WordPress)
	online.Downloads = cmp.Or(cfg.Downloads, online.Downloads)
	online.OSV, online.DockerHub = cmp.Or(cfg.OSV, online.OSV), cfg.DockerHub
	go online.Run(ctx)
	wake := func() { a.sender.Wake(); a.push.Wake() }
	notices := &notice.Service{Pool: a.manage.Pool, Auth: a.auth, BaseURL: strings.TrimRight(cfg.BaseURL.String(), "/"), Wake: wake}
	go notices.Run(ctx)
	layouts := &layout.Service{Pool: a.manage.Pool, Auth: a.auth, BaseURL: notices.BaseURL, Wake: wake}
	go func() { // directory sync on its schedule (off until an admin switches it on)
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			if err := a.dir.RunDue(ctx); err != nil && ctx.Err() == nil {
				slog.Error("directory sync", "err", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	helpers := &remote.Service{Pool: a.manage.Pool}
	traces := &folders.Service{Pool: a.manage.Pool}
	entries := &doors.Service{Pool: a.manage.Pool}
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			if err := a.auth.Cleanup(ctx); err != nil && ctx.Err() == nil {
				slog.Error("cleanup", "err", err)
			}
			if err := a.manage.Purge(ctx); err != nil && ctx.Err() == nil {
				slog.Error("purge", "err", err)
			}
			if err := helpers.Purge(ctx); err != nil && ctx.Err() == nil {
				slog.Error("purge codes of helpers", "err", err)
			}
			if err := a.inv.PurgeTrash(ctx); err != nil && ctx.Err() == nil {
				slog.Error("purge trash", "err", err)
			}
			if err := traces.Purge(ctx); err != nil && ctx.Err() == nil {
				slog.Error("purge traces", "err", err)
			}
			if err := entries.Purge(ctx); err != nil && ctx.Err() == nil {
				slog.Error("purge accounts, keys and jobs", "err", err)
			}
			if err := a.inv.PurgeContacts(ctx); err != nil && ctx.Err() == nil {
				slog.Error("purge contacts", "err", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	protection := &privacy.Service{Pool: a.manage.Pool}
	s := &server.Server{Auth: a.auth, Manage: a.manage, Web: web.Public(), OpenAPI: web.OpenAPI, Version: version,
		TrustProxy: cfg.TrustProxy, Wake: wake, Push: a.push, Directory: a.dir, SCIM: &scim.Service{Pool: a.manage.Pool, BaseURL: cfg.BaseURL}, Inventory: a.inv, Connect: &connect.Service{Pool: a.manage.Pool}, Remote: helpers, Helpers: cfg.Helpers, Warn: warnings, Folders: &folders.Service{Pool: a.manage.Pool}, Doors: entries, Backups: &backups.Service{Pool: a.manage.Pool}, Privacy: protection, Sources: &sources.Service{Pool: a.manage.Pool, Inventory: a.inv, Privacy: protection}, Versions: online, Notice: notices, Layout: layouts}
	handler := s.Handler() // it also tells the reports how to read the lists
	go layouts.Run(ctx)
	srv := &http.Server{Addr: cfg.Listen, Handler: handler, ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second}
	go func() { // #nosec G118 -- shutdown after the signal: the request contexts are already gone
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	slog.Info("listening", "addr", cfg.Listen, "url", cfg.BaseURL.String(), "version", version)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func admin(ctx context.Context, args []string) error {
	if len(args) < 1 {
		return errors.New("usage: serverinventory admin EMAIL [NAME]")
	}
	name := ""
	if len(args) > 1 {
		name = args[1]
	}
	_, a, err := setup(ctx)
	if err != nil {
		return err
	}
	if _, err := a.auth.Bootstrap(ctx, args[0], name); err != nil {
		return err
	}
	fmt.Println("Administrator ready. Log in with the e-mail link on the start page.")
	return nil
}

func loginLink(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: serverinventory login-link EMAIL")
	}
	_, a, err := setup(ctx)
	if err != nil {
		return err
	}
	link, err := a.auth.EmergencyLink(ctx, args[0])
	if err != nil {
		return err
	}
	fmt.Println(link)
	fmt.Println("The link works once and for 15 minutes. Do not pass it on.")
	return nil
}
