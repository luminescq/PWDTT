package backend

import (
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
)

// validWGConfig — минимальный wg-quick-конфиг, который присылает WDTT-сервер.
func validWGConfig() string {
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	return "[Interface]\n" +
		"PrivateKey = " + key + "\n" +
		"Address = 10.66.0.2/24\n" +
		"DNS = 1.1.1.1\n" +
		"MTU = 1280\n" +
		"\n" +
		"[Peer]\n" +
		"PublicKey = " + key + "\n" +
		"AllowedIPs = 0.0.0.0/0\n" +
		"Endpoint = 127.0.0.1:9000\n" +
		"PersistentKeepalive = 25\n"
}

func TestParseWgQuick_Valid(t *testing.T) {
	cfg, err := parseWgQuick(validWGConfig())
	if err != nil {
		t.Fatalf("parseWgQuick: %v", err)
	}
	if cfg.privateKeyHex == "" || cfg.peerPublicHex == "" {
		t.Error("ключи должны быть сконвертированы в hex")
	}
	if len(cfg.privateKeyHex) != 64 {
		t.Errorf("privateKeyHex length = %d, want 64", len(cfg.privateKeyHex))
	}
	if len(cfg.addresses) != 1 || cfg.addresses[0].String() != "10.66.0.2" {
		t.Errorf("addresses = %v", cfg.addresses)
	}
	if cfg.mtu != 1280 {
		t.Errorf("mtu = %d, want 1280", cfg.mtu)
	}
	if cfg.endpoint != "127.0.0.1:9000" {
		t.Errorf("endpoint = %q", cfg.endpoint)
	}
	if cfg.keepalive != 25 {
		t.Errorf("keepalive = %d, want 25", cfg.keepalive)
	}
	if len(cfg.allowedIPs) != 1 || cfg.allowedIPs[0] != "0.0.0.0/0" {
		t.Errorf("allowedIPs = %v", cfg.allowedIPs)
	}
}

func TestParseWgQuick_Defaults(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	conf := "[Interface]\nPrivateKey = " + key + "\nAddress = 10.66.0.2/24\n" +
		"[Peer]\nPublicKey = " + key + "\nEndpoint = 127.0.0.1:9000\n"
	cfg, err := parseWgQuick(conf)
	if err != nil {
		t.Fatalf("parseWgQuick: %v", err)
	}
	if len(cfg.allowedIPs) != 1 || cfg.allowedIPs[0] != "0.0.0.0/0" {
		t.Errorf("default allowedIPs = %v", cfg.allowedIPs)
	}
	if len(cfg.dns) != 1 || cfg.dns[0].String() != "1.1.1.1" {
		t.Errorf("default dns = %v", cfg.dns)
	}
	if cfg.keepalive != 25 {
		t.Errorf("default keepalive = %d, want 25", cfg.keepalive)
	}
	if cfg.mtu != 1280 {
		t.Errorf("default mtu = %d, want 1280", cfg.mtu)
	}
}

func TestParseWgQuick_Errors(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	cases := map[string]string{
		"empty":               "",
		"missing private key": "[Interface]\nAddress = 10.0.0.2/24\n[Peer]\nPublicKey = " + key + "\nEndpoint = 1.2.3.4:1\n",
		"missing public key":  "[Interface]\nPrivateKey = " + key + "\nAddress = 10.0.0.2/24\n[Peer]\nEndpoint = 1.2.3.4:1\n",
		"missing address":     "[Interface]\nPrivateKey = " + key + "\n[Peer]\nPublicKey = " + key + "\nEndpoint = 1.2.3.4:1\n",
		"missing endpoint":    "[Interface]\nPrivateKey = " + key + "\nAddress = 10.0.0.2/24\n[Peer]\nPublicKey = " + key + "\n",
		"bad private key":     "[Interface]\nPrivateKey = notbase64!\nAddress = 10.0.0.2/24\n[Peer]\nPublicKey = " + key + "\nEndpoint = 1.2.3.4:1\n",
		"short private key":   "[Interface]\nPrivateKey = " + base64.StdEncoding.EncodeToString([]byte("short")) + "\nAddress = 10.0.0.2/24\n[Peer]\nPublicKey = " + key + "\nEndpoint = 1.2.3.4:1\n",
		"bad mtu":             "[Interface]\nPrivateKey = " + key + "\nAddress = 10.0.0.2/24\nMTU = abc\n[Peer]\nPublicKey = " + key + "\nEndpoint = 1.2.3.4:1\n",
		"bad keepalive":       "[Interface]\nPrivateKey = " + key + "\nAddress = 10.0.0.2/24\n[Peer]\nPublicKey = " + key + "\nEndpoint = 1.2.3.4:1\nPersistentKeepalive = -1\n",
	}
	for name, conf := range cases {
		if _, err := parseWgQuick(conf); err == nil {
			t.Errorf("%s: ожидалась ошибка", name)
		}
	}
}

func TestWgQuickConfig_IPCRequest(t *testing.T) {
	cfg := &wgQuickConfig{
		privateKeyHex: strings.Repeat("ab", 32),
		peerPublicHex: strings.Repeat("cd", 32),
		endpoint:      "127.0.0.1:9000",
		keepalive:     25,
		allowedIPs:    []string{"0.0.0.0/0", "10.0.0.0/8"},
	}
	ipc := cfg.ipcRequest()
	for _, want := range []string{
		"private_key=" + strings.Repeat("ab", 32),
		"public_key=" + strings.Repeat("cd", 32),
		"endpoint=127.0.0.1:9000",
		"persistent_keepalive_interval=25",
		"allowed_ip=0.0.0.0/0",
		"allowed_ip=10.0.0.0/8",
	} {
		if !strings.Contains(ipc, want) {
			t.Errorf("ipcRequest не содержит %q:\n%s", want, ipc)
		}
	}
}

func TestB64KeyToHex(t *testing.T) {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(i)
	}
	hexKey, err := b64KeyToHex(base64.StdEncoding.EncodeToString(raw))
	if err != nil {
		t.Fatalf("b64KeyToHex: %v", err)
	}
	if want := hex.EncodeToString(raw); hexKey != want {
		t.Errorf("b64KeyToHex = %q, want %q", hexKey, want)
	}
	if _, err := b64KeyToHex(""); err == nil {
		t.Error("пустой ключ должен давать ошибку")
	}
}

func TestNormalizeInboundMode(t *testing.T) {
	cases := map[string]string{
		"":       inboundModeWG,
		"wg":     inboundModeWG,
		"socks":  inboundModeSocks,
		"SOCKS5": inboundModeSocks,
		"bogus":  inboundModeWG,
	}
	for in, want := range cases {
		if got := normalizeInboundMode(in); got != want {
			t.Errorf("normalizeInboundMode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeSocksListen(t *testing.T) {
	cases := map[string]string{
		"":                defaultSocksListen,
		"127.0.0.1:1080":  "127.0.0.1:1080",
		"127.0.0.1:1081":  "127.0.0.1:1081",
		"без порта":       defaultSocksListen,
		"127.0.0.1":       defaultSocksListen,
		"host:port:extra": defaultSocksListen,
		"0.0.0.0:1080":    "0.0.0.0:1080",
	}
	for in, want := range cases {
		if got := normalizeSocksListen(in); got != want {
			t.Errorf("normalizeSocksListen(%q) = %q, want %q", in, got, want)
		}
	}
}
