//go:build !windows

package peer

import (
	"context"
	"net"

	"github.com/yingyx/sjtu-bridge/internal/local"
)

func Endpoint() (string, error)                                   { return local.Endpoint() }
func Check(path string) error                                     { return local.Check(path) }
func Dial(ctx context.Context, endpoint string) (net.Conn, error) { return local.Dial(ctx, endpoint) }
