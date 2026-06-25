package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"cluster-tumbler/internal/config"
	"cluster-tumbler/internal/app"
	"cluster-tumbler/internal/version"
)

type repeatedFlag []string

func (f *repeatedFlag) String() string  { return strings.Join(*f, ",") }
func (f *repeatedFlag) Set(v string) error { *f = append(*f, v); return nil }

func main() {
	var cfgPaths repeatedFlag
	flag.Var(&cfgPaths, "config", "path to config file (repeatable, files are merged)")
	var etcdEndpoints repeatedFlag
	flag.Var(&etcdEndpoints, "etcd", "etcd endpoint address:port (repeatable, overrides etcd.endpoints)")
	disableAPI := flag.Bool("disable-api", false, "do not start HTTP API and Web UI (overrides node.disable_api)")
	disableController := flag.Bool("disable-controller", false, "do not participate in leader election (overrides node.disable_controller)")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version.String())
		os.Exit(0)
	}

	if len(cfgPaths) == 0 {
		cfgPaths = repeatedFlag{"config.yaml"}
	}

	cfg, err := config.LoadMultiple([]string(cfgPaths))
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}

	if len(etcdEndpoints) > 0 {
		cfg.Etcd.Endpoints = []string(etcdEndpoints)
	}
	if *disableAPI {
		cfg.Node.DisableAPI = true
	}
	if *disableController {
		cfg.Node.DisableController = true
	}

	rt, err := app.New(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "app init error: %v\n", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := rt.Run(ctx); err != nil && err != context.Canceled {
		fmt.Fprintf(os.Stderr, "app error: %v\n", err)
		os.Exit(1)
	}
}
