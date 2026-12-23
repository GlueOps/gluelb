package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	frplog "github.com/fatedier/frp/pkg/util/log"

	"github.com/glueops/gluelb/internal/agent"
	"github.com/glueops/gluelb/internal/controller"
	"github.com/glueops/gluelb/internal/edge"
	"github.com/glueops/gluelb/internal/kube"
	"github.com/glueops/gluelb/internal/names"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func run(ctx context.Context) error {
	if len(os.Args) < 2 {
		return fmt.Errorf("usage: gluelb edge | agent | controller")
	}
	if os.Args[1] == "edge" {
		cfg, err := edge.LoadConfig(env("CONFIG", "/etc/gluelb/edge.yaml"))
		if err != nil {
			return err
		}
		return edge.Run(ctx, cfg)
	}
	zone := names.Normalize(os.Getenv("ZONE"))
	if zone == "" {
		return fmt.Errorf("ZONE is required")
	}
	ns, err := kube.ParseNamespaces(os.Getenv("NAMESPACES"))
	if err != nil {
		return fmt.Errorf("NAMESPACES: %w", err)
	}
	sel := kube.Selector{Namespaces: ns, Default: os.Getenv("DEFAULT") == "true"}
	kc, err := kube.Client()
	if err != nil {
		return err
	}
	switch os.Args[1] {
	case "agent":
		return agent.Run(ctx, agent.Config{Zone: zone, Node: os.Getenv("NODE"), NodeIP: os.Getenv("NODE_IP"), Select: sel, KeyFile: "/key/" + kube.SeedKey, CAFile: env("CA_FILE", "/etc/ssl/certs/ca-certificates.crt"), MetricsAddr: os.Getenv("METRICS_ADDR")}, kc)
	case "controller":
		every, err := time.ParseDuration(env("POLL_INTERVAL", "15s"))
		if err != nil {
			return fmt.Errorf("POLL_INTERVAL: %w", err)
		}
		return controller.Run(ctx, controller.Config{Zone: zone, Namespace: os.Getenv("POD_NAMESPACE"), Secret: env("KEY_SECRET", "gluelb-key"), CreateKey: os.Getenv("CREATE_KEY") == "true", Select: sel, Interval: every, MetricsAddr: os.Getenv("METRICS_ADDR")}, kc)
	}
	return fmt.Errorf("unknown command %q", os.Args[1])
}

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, nil)))
	frplog.InitLogger("console", env("FRP_LOG_LEVEL", "warn"), 0, true)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("exiting", "err", err)
		os.Exit(1)
	}
}
