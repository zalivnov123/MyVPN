// Package config loads JSON configuration files for client and server.
package config

import (
	"encoding/json"
	"fmt"
	"os"
)

type ServerConfig struct {
	ListenAddr    string            `json:"listen_addr"`    // e.g. "127.0.0.1:8443" (reached via SSH forward)
	WSAddr        string            `json:"ws_addr"`        // e.g. "127.0.0.1:8444" (WebSocket via nginx/Cloudflare)
	WSPath        string            `json:"ws_path"`        // e.g. "/ws-a8f3"
	TunName       string            `json:"tun_name"`       // e.g. "vpn0"
	TunCIDR       string            `json:"tun_cidr"`       // e.g. "10.8.0.1/24"
	Token         string            `json:"token"`          // legacy single shared secret (user "default")
	Users         map[string]string `json:"users"`          // username -> token; one active session per user
	BypassDomains []string          `json:"bypass_domains"` // sent to clients in the assignment frame
}

type ClientConfig struct {
	SSHAddr       string   `json:"ssh_addr"`        // e.g. "64.176.74.108:442"
	SSHAddrs      []string `json:"ssh_addrs"`       // fallback list, tried in order
	SSHExtraAddrs []string `json:"ssh_extra_addrs"` // domain/IPv6 fallbacks (qrgen appends to ssh_addrs)
	SSHUser       string   `json:"ssh_user"`        // e.g. "vpn"
	SSHKeyFile    string   `json:"ssh_key_file"`    // desktop: path to private key
	SSHKeyDataB64 string   `json:"ssh_key_data"`    // mobile: PEM key, base64-encoded
	SSHHostKeyB64 string   `json:"ssh_host_key"`    // server host public key, base64 (ed25519)
	VPNAddr       string   `json:"vpn_addr"`        // server-side address via SSH forward, e.g. "127.0.0.1:8443"
	TunName       string   `json:"tun_name"`        // e.g. "MyVPN"
	TunIP         string   `json:"tun_ip"`          // e.g. "10.8.0.2/24"
	TunGateway    string   `json:"tun_gateway"`     // e.g. "10.8.0.1"
	DNS           string   `json:"dns"`             // e.g. "1.1.1.1"
	Token         string   `json:"token"`
	BypassRU      bool     `json:"bypass_ru"`      // route Russian IP ranges directly, without VPN
	BypassDomains []string `json:"bypass_domains"` // route these domains directly (e.g. ozon.ru)
	WSURL         string   `json:"ws_url"`         // e.g. "wss://dota2memes.lol/ws-a8f3" (fallback via Cloudflare)
}

func Load(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read config %s: %w", path, err)
	}
	return Parse(data, v)
}

// Parse loads config from raw JSON bytes (used by the mobile library).
func Parse(data []byte, v any) error {
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("parse config: %w", err)
	}
	return nil
}
