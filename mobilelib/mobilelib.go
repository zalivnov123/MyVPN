// Package mobilelib exposes the VPN client core to Android via gomobile.
// Lifecycle: SetProtector -> SetEvents -> Connect -> StartPump -> Stop.
// Kotlin side owns the VpnService interface and reconnection policy.
package mobilelib

import (
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"personalvpn/internal/config"
	"personalvpn/internal/protocol"
	"personalvpn/internal/wsconn"
)

// Protector is implemented in Kotlin: VpnService.protect(fd) keeps the SSH
// socket outside the VPN interface (otherwise the tunnel loops into itself).
type Protector interface {
	Protect(fd int32) bool
}

// Events receives state changes and log lines.
type Events interface {
	OnLog(msg string)
	OnStateChange(state string)
}

var (
	protector Protector
	events    Events

	mu      sync.Mutex
	conn    net.Conn
	sshConn *ssh.Client
	tunDev  *os.File
	running bool
	gen     int64 // connection generation: stale sessions must not kill new ones
)

func SetProtector(p Protector) { mu.Lock(); protector = p; mu.Unlock() }
func SetEvents(e Events)       { mu.Lock(); events = e; mu.Unlock() }

func logf(format string, args ...any) {
	mu.Lock()
	e := events
	mu.Unlock()
	if e != nil {
		e.OnLog(fmt.Sprintf(format, args...))
	}
}

func setState(s string) {
	mu.Lock()
	e := events
	mu.Unlock()
	if e != nil {
		e.OnStateChange(s)
	}
}

// IsRunning reports whether a pump loop is active.
func IsRunning() bool {
	mu.Lock()
	defer mu.Unlock()
	return running
}

// connectVia performs one full connection attempt to a specific address.
func connectVia(cfg config.ClientConfig, addr string, signer ssh.Signer, pubKey ssh.PublicKey) (net.Conn, *ssh.Client, string, error) {
	protect := func(fd uintptr) {
		mu.Lock()
		p := protector
		mu.Unlock()
		if p != nil && !p.Protect(int32(fd)) {
			logf("warning: protect(%d) failed", fd)
		}
	}
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	// protect via Control is applied separately after dial to avoid
	// blocking inside Dial if the Java callback stalls.
	rawConn, err := dialer.Dial("tcp", addr)
	if err != nil {
		return nil, nil, "", err
	}
	logf("dial ok: %s", addr)
	if tc, ok := rawConn.(*net.TCPConn); ok {
		if sc, err := tc.SyscallConn(); err == nil {
			sc.Control(func(fd uintptr) { protect(fd) })
		}
	}
	logf("protect done: %s", addr)
	// Deadline for the handshake+auth phase: NewClientConn has no built-in
	// timeout, and a carrier proxy that completes TCP but blocks data would
	// hang us forever otherwise.
	rawConn.SetDeadline(time.Now().Add(12 * time.Second))
	sshCfg := &ssh.ClientConfig{
		User:              cfg.SSHUser,
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback:   ssh.FixedHostKey(pubKey),
		HostKeyAlgorithms: []string{ssh.KeyAlgoED25519},
		Timeout:           10 * time.Second,
	}
	sc, chans, reqs, err := ssh.NewClientConn(rawConn, addr, sshCfg)
	if err != nil {
		rawConn.Close()
		return nil, nil, "", fmt.Errorf("ssh handshake: %w", err)
	}
	client := ssh.NewClient(sc, chans, reqs)

	vpnConn, err := client.Dial("tcp", cfg.VPNAddr)
	if err != nil {
		client.Close()
		return nil, nil, "", fmt.Errorf("ssh forward to %s: %w", cfg.VPNAddr, err)
	}
	if err := protocol.WritePacket(vpnConn, []byte(cfg.Token)); err != nil {
		vpnConn.Close()
		client.Close()
		return nil, nil, "", err
	}
	vpnConn.SetReadDeadline(time.Now().Add(10 * time.Second))
	abuf := make([]byte, 2048)
	an, err := protocol.ReadPacket(vpnConn, abuf)
	vpnConn.SetReadDeadline(time.Time{})
	if err != nil {
		vpnConn.Close()
		client.Close()
		return nil, nil, "", fmt.Errorf("ip assignment: %w", err)
	}
	assigned, ok := strings.CutPrefix(string(abuf[:an]), "ip:")
	if !ok {
		vpnConn.Close()
		client.Close()
		return nil, nil, "", fmt.Errorf("unexpected server greeting")
	}
	rawConn.SetDeadline(time.Time{})
	// assigned may carry extras: "10.8.0.3/24;bypass=dom1,dom2"
	return vpnConn, client, assigned, nil
}

// Connect dials the server over SSH, trying each address from ssh_addrs
// in order, authenticates and returns the assigned tunnel IP CIDR.
// configJSON is the full client.json.
func Connect(configJSON string) (string, error) {
	var cfg config.ClientConfig
	if err := config.Parse([]byte(configJSON), &cfg); err != nil {
		return "", err
	}
	key, err := base64.StdEncoding.DecodeString(cfg.SSHKeyDataB64)
	if err != nil {
		key = []byte(cfg.SSHKeyDataB64) // not base64: treat as raw PEM
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		return "", fmt.Errorf("parse ssh key: %w", err)
	}
	hostKey, err := base64.StdEncoding.DecodeString(cfg.SSHHostKeyB64)
	if err != nil {
		return "", fmt.Errorf("decode ssh_host_key: %w", err)
	}
	pubKey, err := ssh.ParsePublicKey(hostKey)
	if err != nil {
		return "", fmt.Errorf("parse ssh_host_key: %w", err)
	}

	addrs := cfg.SSHAddrs
	if len(addrs) == 0 {
		addrs = []string{cfg.SSHAddr}
	}
	var vpnConn net.Conn
	var client *ssh.Client
	var assigned string
	var lastErr error
	for _, addr := range addrs {
		logf("trying %s ...", addr)
		vpnConn, client, assigned, lastErr = connectVia(cfg, addr, signer, pubKey)
		if lastErr == nil {
			// assigned may be "10.8.0.3/24;bypass=..." — log only the CIDR part.
			cidr, _, _ := strings.Cut(assigned, ";")
			logf("connected via %s, assigned %s", addr, cidr)
			break
		}
		logf("port %s failed: %v", addr, lastErr)
	}
	// WebSocket fallback (Cloudflare-fronted) when direct SSH is blocked.
	if vpnConn == nil && cfg.WSURL != "" {
		logf("trying ws %s ...", cfg.WSURL)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		wc, err := wsconn.Dial(ctx, cfg.WSURL)
		cancel()
		if err == nil {
			vpnConn = wc
			if err := protocol.WritePacket(wc, []byte(cfg.Token)); err == nil {
				wc.SetReadDeadline(time.Now().Add(10 * time.Second))
				abuf := make([]byte, 2048)
				an, rerr := protocol.ReadPacket(wc, abuf)
				wc.SetReadDeadline(time.Time{})
				if rerr == nil {
					if rest, ok := strings.CutPrefix(string(abuf[:an]), "ip:"); ok {
						assigned = rest
						logf("connected via ws, assigned %s", assigned)
					}
				}
			}
			if assigned == "" {
				vpnConn.Close()
				vpnConn = nil
				lastErr = fmt.Errorf("ws handshake failed")
			}
		} else {
			lastErr = err
		}
	}
	if vpnConn == nil {
		return "", lastErr
	}

	mu.Lock()
	conn = vpnConn
	sshConn = client
	gen++
	myGen := gen
	mu.Unlock()

	// SSH keepalive: detect dead connections while the phone sleeps.
	if client == nil {
		// WebSocket transport: no SSH keepalive (dead links surface via pump errors).
		return assigned, nil
	}
	go func(sc *ssh.Client, g int64) {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			<-t.C
			mu.Lock()
			current := sshConn == sc && gen == g
			mu.Unlock()
			if !current {
				return
			}
			if _, _, err := sc.SendRequest("keepalive@openssh.com", true, nil); err != nil {
				logf("keepalive failed: %v", err)
				stopIfCurrent(g)
				setState("lost")
				return
			}
		}
	}(client, myGen)

	return assigned, nil
}

// StartPump starts forwarding packets between the Android VPN interface
// (tunFD) and the server. Returns immediately; watch Events for state.
func StartPump(tunFD int) error {
	mu.Lock()
	c := conn
	g := gen
	mu.Unlock()
	if c == nil {
		return fmt.Errorf("not connected: call Connect first")
	}
	dev := os.NewFile(uintptr(tunFD), "tun")
	if dev == nil {
		return fmt.Errorf("bad tun fd %d", tunFD)
	}
	mu.Lock()
	tunDev = dev
	running = true
	mu.Unlock()
	setState("running")

	go func() {
		errc := make(chan error, 2)

		// TUN -> server
		go func() {
			buf := make([]byte, protocol.MaxPacketSize)
			for {
				n, err := dev.Read(buf)
				if err != nil {
					errc <- fmt.Errorf("read tun: %w", err)
					return
				}
				if err := protocol.WritePacket(c, buf[:n]); err != nil {
					errc <- fmt.Errorf("write conn: %w", err)
					return
				}
			}
		}()

		// server -> TUN
		go func() {
			buf := make([]byte, protocol.MaxPacketSize)
			for {
				n, err := protocol.ReadPacket(c, buf)
				if err != nil {
					errc <- fmt.Errorf("read conn: %w", err)
					return
				}
				if _, err := dev.Write(buf[:n]); err != nil {
					errc <- fmt.Errorf("write tun: %w", err)
					return
				}
			}
		}()

		err := <-errc
		logf("pump stopped: %v", err)
		stopIfCurrent(g)
		setState("lost")
	}()
	return nil
}

// stopIfCurrent tears down the session only if it is still the current one
// (a kicked/ended old session must not kill a fresh connection).
func stopIfCurrent(g int64) {
	mu.Lock()
	if gen != g {
		mu.Unlock()
		return
	}
	gen++
	c, sc, td := conn, sshConn, tunDev
	conn, sshConn, tunDev, running = nil, nil, nil, false
	mu.Unlock()
	if c != nil {
		c.Close()
	}
	if sc != nil {
		sc.Close()
	}
	if td != nil {
		td.Close()
	}
}

// Stop closes the session.
func Stop() {
	mu.Lock()
	g := gen
	mu.Unlock()
	stopIfCurrent(g)
	setState("stopped")
}
