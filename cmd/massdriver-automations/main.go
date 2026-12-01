// massdriver-automations runs Massdriver automations in one process.
//
//	massdriver-automations list
//	massdriver-automations run [name...]
//	massdriver-automations test <name> [args]
//
// `run` with no names runs every automation that has a section in the config file.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/massdriver-cloud/massdriver-automations/automations"
	"github.com/massdriver-cloud/massdriver-automations/pkg/automation"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	args := os.Args[1:]
	switch {
	case len(args) == 1 && args[0] == "list":
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tEVENTS\tDESCRIPTION")
		for _, d := range automations.All {
			fmt.Fprintf(w, "%s\t%s\t%s\n", d.Name, strings.Join(d.Events, ","), d.Description)
		}
		_ = w.Flush()
	case len(args) >= 1 && args[0] == "run":
		os.Exit(run(args[1:]))
	case len(args) >= 2 && args[0] == "test":
		os.Exit(test(args[1], args[2:]))
	default:
		fmt.Fprintln(os.Stderr, "usage: massdriver-automations list | run [name...] | test <name> [args]")
		os.Exit(2)
	}
}

func definition(name string) (automation.Definition, bool) {
	for _, d := range automations.All {
		if d.Name == name {
			return d, true
		}
	}
	return automation.Definition{}, false
}

func run(names []string) int {
	log, err := automation.NewLogger(os.Stderr, automation.Env("LOG_FORMAT", "auto"), automation.Env("LOG_LEVEL", "info"))
	if err != nil {
		slog.New(slog.NewJSONHandler(os.Stderr, nil)).Error("invalid log config", "version", version, "err", err)
		return 1
	}
	log = log.With("version", version)
	// SetDefault also sends the standard library's log package through this logger.
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	shutdownTracing, err := automation.StartTracing(ctx, version)
	if err != nil {
		log.Error("invalid tracing config", "err", err)
		return 1
	}
	if automation.TracingConfigured() {
		log.Info("tracing on")
	}
	defer func() {
		// ctx is already done at shutdown; the flush needs its own deadline.
		fctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := shutdownTracing(fctx); err != nil {
			log.Warn("trace flush failed", "err", automation.RedactURL(err))
		}
	}()

	mounts, err := start(ctx, log, automation.ConfigPath(), names)
	if err != nil {
		var se *startError
		var ce *automation.ConfigError
		switch {
		case errors.As(err, &se) && errors.As(se.err, &ce):
			log.Error("invalid config", "automation", se.name, "err", se.err)
		case errors.As(err, &se):
			log.Error("start failed", "automation", se.name, "err", se.err)
		case errors.As(err, &ce):
			log.Error("invalid config", "err", err)
		default:
			log.Error("start failed", "err", err)
		}
		return 1
	}
	if err := automation.Serve(ctx, ":"+automation.Env("PORT", "8080"), mounts...); err != nil {
		log.Error("exit", "err", err)
		return 1
	}
	return 0
}

// startError is an automation that did not start.
type startError struct {
	name string
	err  error
}

func (e *startError) Error() string { return e.name + ": " + e.err.Error() }
func (e *startError) Unwrap() error { return e.err }

// start starts the automations names, or every automation with a section in the config file when names is empty.
func start(ctx context.Context, log *slog.Logger, path string, names []string) ([]automation.Mount, error) {
	file, err := automation.ReadConfigFile(path)
	if err != nil {
		return nil, err
	}
	for _, n := range file.Names() {
		if _, ok := definition(n); !ok {
			return nil, &automation.ConfigError{Path: path, Err: fmt.Errorf("%s is not an automation; run `massdriver-automations list`", n)}
		}
	}
	if len(names) == 0 {
		names = file.Names()
		if len(names) == 0 {
			return nil, &automation.ConfigError{Path: path, Err: errors.New("no automations: add a section for each automation to run, or name them after `run`")}
		}
	}

	var mounts []automation.Mount
	for _, name := range names {
		if slices.ContainsFunc(mounts, func(m automation.Mount) bool { return m.Name == name }) {
			continue
		}
		d, ok := definition(name)
		if !ok {
			return nil, fmt.Errorf("unknown automation %q; run `massdriver-automations list`", name)
		}
		cfg, err := file.Config(name)
		if err != nil {
			return nil, &startError{name, err}
		}
		env := cmp.Or(cfg.SigningSecretEnv, automation.DefaultSigningSecretEnv(name))
		secret, err := automation.SigningSecretFromEnv(env)
		if err != nil {
			return nil, &startError{name, err}
		}
		alog := log.With("automation", name)
		a, err := d.New(automation.WithLogger(ctx, alog), cfg)
		if err != nil {
			return nil, &startError{name, err}
		}
		mounts = append(mounts, automation.Mount{Name: name, Automation: a, SigningSecret: secret, Log: alog})
		alog.Info("started", "path", "/"+name+"/")
	}
	return mounts, nil
}

func test(name string, args []string) int {
	d, ok := definition(name)
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown automation %q; run `massdriver-automations list`\n", name)
		return 2
	}
	if d.Test == nil {
		fmt.Fprintf(os.Stderr, "%s has no test mode\n", name)
		return 2
	}
	if err := d.Test(args, os.Stdin, os.Stdout); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, err)
		}
		return 1
	}
	return 0
}
