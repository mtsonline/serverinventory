// Command helper runs on a server and reports about it to Serverinventar.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/mtsonline/serverinventory/internal/helper"
	"github.com/mtsonline/serverinventory/internal/probe"
)

// version is set when building (-ldflags "-X main.version=…").
var version = "dev"

const usage = `serverinventory-helper setup --server URL   set the helper up on this server; asks for the code
      --ca FILE       also trust this certificate authority
      --user NAME     run as this existing account instead of with all rights
      --sudo, --doas  the account may get more rights this way (the app shows the rules)
      --replace       forget an older setup
      --no-service    do not make a service; start “run” yourself
serverinventory-helper update             put this version in the place of the installed one
serverinventory-helper remove [--force]   tell the inventory and remove everything
serverinventory-helper run                ask and report (this is what the service does)
serverinventory-helper show               read this server and print the result, without sending it
serverinventory-helper commands           print every command the helper may execute here
serverinventory-helper version            print the version
The code can also be piped in: serverinventory-helper setup --server URL < file`

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if len(os.Args) < 2 {
		fmt.Println(usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch os.Args[1] {
	case "setup":
		err = setup(ctx, os.Args[2:])
	case "update":
		err = helper.Update(ctx)
	case "remove":
		f := flag.NewFlagSet("remove", flag.ExitOnError)
		force := f.Bool("force", false, "")
		_ = f.Parse(os.Args[2:])
		err = helper.Uninstall(ctx, version, *force)
	case "run":
		err = helper.AsService(ctx, run)
	case "show":
		err = show(ctx)
	case "commands":
		commands()
	case "version":
		fmt.Println(version)
	default:
		fmt.Println(usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func setup(ctx context.Context, args []string) error {
	in := helper.Setup{Version: version}
	f := flag.NewFlagSet("setup", flag.ExitOnError)
	f.Usage = func() { fmt.Fprintln(os.Stderr, usage) }
	f.StringVar(&in.Server, "server", "", "")
	f.StringVar(&in.CA, "ca", "", "")
	f.StringVar(&in.User, "user", "", "")
	f.BoolVar(&in.Replace, "replace", false, "")
	f.BoolVar(&in.NoService, "no-service", false, "")
	sudo, doas := f.Bool("sudo", false, ""), f.Bool("doas", false, "")
	_ = f.Parse(args)
	if f.NArg() > 0 {
		return errors.New("unknown: " + f.Arg(0) + " (the code is asked for, so that it does not show up in the list of processes)")
	}
	switch {
	case *sudo && *doas:
		return errors.New("either --sudo or --doas")
	case *sudo:
		in.Privilege = "sudo"
	case *doas:
		in.Privilege = "doas"
	}
	return helper.Install(ctx, in, func() (string, error) {
		fmt.Print("Code from the inventory: ")
		line, err := bufio.NewReader(io.LimitReader(os.Stdin, 1000)).ReadString('\n')
		if line = strings.TrimSpace(line); line == "" {
			return "", errors.Join(errors.New("no code"), err)
		}
		return line, nil
	}, os.Stdout)
}

// run never ends on its own: after the server has thrown the helper out it
// asks only once an hour, in case that was a mistake or an older backup.
func run(ctx context.Context) {
	for {
		h, err := helper.Open(helper.StateDir, version)
		if err == nil {
			slog.Info("helper started", "version", version, "server", h.Server)
			err = h.Run(ctx)
		}
		if ctx.Err() != nil {
			return
		}
		slog.Error("not reporting; trying again in an hour", "err", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}

func show(ctx context.Context) error {
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", "  ")
	return helper.Show(ctx, func(r probe.Result) error { return e.Encode(r) })
}

func commands() {
	system := map[string]string{"linux": "Linux", "darwin": "Darwin", "freebsd": "FreeBSD", "windows": "Windows"}[runtime.GOOS]
	for _, m := range probe.Manifests() {
		for _, c := range m.Commands {
			if c.System == "" && system != "Windows" || c.System == system {
				root := ""
				if c.Root {
					root = " (all rights)"
				}
				fmt.Printf("%s%s: %s\n", m.ID, root, c.Run)
			}
		}
	}
}
