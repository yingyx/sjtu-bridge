package cli

import (
	"context"
	"os"
	"runtime"
	"time"

	"github.com/yingyx/sjtu-bridge/client"
	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/local"
)

func ensureBroker(ctx context.Context, path string) (map[string]any, error) {
	if path == "" {
		return nil, contracts.Fail("CONNECTION_PATH_INVALID", "Broker ensure requires --connection")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, contracts.Fail("BROKER_START_FAILED", "Cannot locate the current CLI")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	b, started, err := client.EnsureBroker(ctx, path, exe)
	if err != nil {
		return nil, err
	}
	return map[string]any{"connection": "authenticated", "started": started, "broker": b, "cli": local.Build()}, nil
}

func diagnose(ctx context.Context, path string) (map[string]any, error) {
	result := map[string]any{
		"version": "0.3.0", "os": runtime.GOOS, "arch": runtime.GOARCH,
		"cli": local.Build(), "network_probed": false, "connection": "not_checked",
	}
	if path == "" {
		return result, nil
	}
	c, err := client.OpenWithBroker(path, "")
	if err != nil {
		return nil, err
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	b, err := c.Diagnose(ctx)
	if err != nil {
		return nil, err
	}
	result["connection"] = "authenticated"
	result["broker"] = b
	return result, nil
}
