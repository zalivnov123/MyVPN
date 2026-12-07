// Package wsconn wraps a WebSocket connection as a net.Conn,
// so the VPN framing protocol works unchanged over it.
package wsconn

import (
	"context"
	"net"
	"time"

	"github.com/coder/websocket"
)

// Dial connects to a wss:// URL and returns a net.Conn.
func Dial(ctx context.Context, url string) (net.Conn, error) {
	c, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		return nil, err
	}
	return FromWS(c), nil
}

// FromWS wraps an accepted (server-side) WebSocket as a net.Conn.
func FromWS(c *websocket.Conn) net.Conn {
	return websocket.NetConn(context.Background(), c, websocket.MessageBinary)
}

// Ping sends periodic pings to keep NAT/proxy mappings alive.
func Ping(ctx context.Context, c *websocket.Conn, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = c.Ping(ctx)
		}
	}
}
