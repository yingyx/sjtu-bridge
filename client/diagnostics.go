package client

import (
	"context"
	"encoding/hex"
	"errors"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/local"
)

// EnsureBroker starts the configured executable only for a missing endpoint,
// then authenticates the application. It never changes grants or credentials.
func EnsureBroker(ctx context.Context, path, executable string) (contracts.BridgeBuild, bool, error) {
	l := &local.Launcher{Executable: executable}
	c, err := open(path, l)
	if err != nil {
		return contracts.BridgeBuild{}, false, err
	}
	defer c.Close()
	b, err := c.Diagnose(ctx)
	return b, l.Started.Load(), err
}

// Diagnose verifies this application with the local Broker. It neither
// requests the grant catalog nor exercises any campus capability.
func (c *Client) Diagnose(ctx context.Context) (contracts.BridgeBuild, error) {
	var b contracts.BridgeBuild
	err := c.call(ctx, "/v1/doctor", nil, &b)
	if err != nil {
		// Older brokers reject unregistered paths. Do not echo remote diagnostic
		// messages, request IDs or response fields in the user-facing report.
		var e *contracts.Error
		if errors.As(err, &e) {
			switch e.Code {
			case "CLIENT_UNAUTHORIZED":
				return contracts.BridgeBuild{}, contracts.Fail(e.Code, "Broker rejected the application connection")
			case "BROKER_START_FAILED", "BROKER_ACCESS_DENIED", "BROKER_UNAVAILABLE", "TIMEOUT", "CANCELED", "RESPONSE_INCOMPLETE", "RESPONSE_TOO_LARGE":
				return contracts.BridgeBuild{}, contracts.Fail(e.Code, "Local Broker check failed")
			case "PERMISSION_DENIED":
				return contracts.BridgeBuild{}, contracts.Fail("BROKER_INCOMPATIBLE", "Broker does not support connection diagnostics")
			}
		}
		return contracts.BridgeBuild{}, contracts.Fail("BROKER_UNAVAILABLE", "Cannot verify local Broker")
	}
	if b.Revision != "unknown" {
		if _, e := hex.DecodeString(b.Revision); len(b.Revision) != 12 || e != nil {
			return contracts.BridgeBuild{}, contracts.Fail("RESPONSE_INCOMPLETE", "Invalid Broker build information")
		}
	}
	return b, nil
}
