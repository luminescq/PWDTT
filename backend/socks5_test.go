package backend

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// startTestSocks5 запускает сервер на случайном порту с подменяемым dialer.
func startTestSocks5(t *testing.T, dial socksDialFunc) (net.Listener, context.CancelFunc) {
	t.Helper()
	return startTestSocks5Auth(t, dial, socksAuth{})
}

// startTestSocks5Auth — то же, но с настройками авторизации.
func startTestSocks5Auth(t *testing.T, dial socksDialFunc, auth socksAuth) (net.Listener, context.CancelFunc) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = serveSocks5(ctx, ln, dial, auth, nil) }()
	return ln, cancel
}

// echoDialer имитирует туннель: возвращает «удалённую» сторону net.Pipe,
// которая эхом возвращает всё принятое.
func echoDialer(gotAddr chan<- string) socksDialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if gotAddr != nil {
			select {
			case gotAddr <- addr:
			default:
			}
		}
		client, remote := net.Pipe()
		go func() {
			defer remote.Close()
			buf := make([]byte, 1024)
			for {
				n, err := remote.Read(buf)
				if err != nil {
					return
				}
				if _, err := remote.Write(buf[:n]); err != nil {
					return
				}
			}
		}()
		return client, nil
	}
}

func socksHandshakeDone(t *testing.T, conn net.Conn) {
	t.Helper()
	if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		t.Fatalf("handshake write: %v", err)
	}
	resp := make([]byte, 2)
	if _, err := io.ReadFull(conn, resp); err != nil {
		t.Fatalf("handshake read: %v", err)
	}
	if resp[0] != 0x05 || resp[1] != 0x00 {
		t.Fatalf("handshake response = %v, want [5 0]", resp)
	}
}

func socksRequest(t *testing.T, conn net.Conn, atyp byte, host string, port uint16) []byte {
	t.Helper()
	req := []byte{0x05, 0x01, 0x00, atyp}
	switch atyp {
	case socksAtypIPv4:
		ip := net.ParseIP(host).To4()
		if ip == nil {
			t.Fatalf("bad ipv4 %q", host)
		}
		req = append(req, ip...)
	case socksAtypDomain:
		req = append(req, byte(len(host)))
		req = append(req, []byte(host)...)
	case socksAtypIPv6:
		ip := net.ParseIP(host).To16()
		if ip == nil {
			t.Fatalf("bad ipv6 %q", host)
		}
		req = append(req, ip...)
	}
	var p [2]byte
	binary.BigEndian.PutUint16(p[:], port)
	req = append(req, p[:]...)
	if _, err := conn.Write(req); err != nil {
		t.Fatalf("request write: %v", err)
	}
	reply := make([]byte, 10)
	if _, err := io.ReadFull(conn, reply); err != nil {
		t.Fatalf("reply read: %v", err)
	}
	return reply
}

// socksAuthDone проходит handshake с логином/паролем (RFC 1929).
func socksAuthDone(t *testing.T, conn net.Conn, user, pass string) bool {
	t.Helper()
	if _, err := conn.Write([]byte{0x05, 0x01, 0x02}); err != nil {
		t.Fatalf("auth greeting write: %v", err)
	}
	resp := make([]byte, 2)
	if _, err := io.ReadFull(conn, resp); err != nil {
		t.Fatalf("auth greeting read: %v", err)
	}
	if resp[0] != 0x05 || resp[1] != 0x02 {
		t.Fatalf("auth method response = %v, want [5 2]", resp)
	}
	req := []byte{0x01, byte(len(user))}
	req = append(req, []byte(user)...)
	req = append(req, byte(len(pass)))
	req = append(req, []byte(pass)...)
	if _, err := conn.Write(req); err != nil {
		t.Fatalf("auth write: %v", err)
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(conn, reply); err != nil {
		t.Fatalf("auth reply read: %v", err)
	}
	return reply[1] == 0x00
}

func TestSocks5_AuthSuccess(t *testing.T) {
	ln, cancel := startTestSocks5Auth(t, echoDialer(nil), socksAuth{User: "user", Pass: "secret"})
	defer cancel()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial socks: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	if !socksAuthDone(t, conn, "user", "secret") {
		t.Fatal("авторизация с верными данными должна пройти")
	}
	reply := socksRequest(t, conn, socksAtypDomain, "example.com", 443)
	if reply[1] != socksRepSuccess {
		t.Fatalf("connect reply = %d, want 0", reply[1])
	}
}

func TestSocks5_AuthWrongPassword(t *testing.T) {
	ln, cancel := startTestSocks5Auth(t, echoDialer(nil), socksAuth{User: "user", Pass: "secret"})
	defer cancel()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial socks: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	if socksAuthDone(t, conn, "user", "wrong") {
		t.Fatal("авторизация с неверным паролем не должна проходить")
	}
}

func TestSocks5_AuthRequiredButClientNoAuth(t *testing.T) {
	ln, cancel := startTestSocks5Auth(t, echoDialer(nil), socksAuth{User: "user", Pass: "secret"})
	defer cancel()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial socks: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	// Клиент предлагает только «без авторизации», а сервер требует логин/пароль.
	if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		t.Fatalf("write: %v", err)
	}
	resp := make([]byte, 2)
	if _, err := io.ReadFull(conn, resp); err != nil {
		t.Fatalf("read: %v", err)
	}
	if resp[1] != 0xFF {
		t.Errorf("method response = %d, want 0xFF", resp[1])
	}
}

func TestSocksAuthValidate(t *testing.T) {
	cases := []struct {
		auth    socksAuth
		wantErr bool
	}{
		{socksAuth{}, false},
		{socksAuth{User: "u", Pass: "p"}, false},
		{socksAuth{User: "u"}, true},
		{socksAuth{Pass: "p"}, true},
		{socksAuth{User: strings.Repeat("u", 256), Pass: "p"}, true},
	}
	for _, c := range cases {
		err := c.auth.validate()
		if (err != nil) != c.wantErr {
			t.Errorf("validate(%+v) = %v, wantErr %v", c.auth, err, c.wantErr)
		}
	}
}

func TestSocks5_DomainConnectAndRelay(t *testing.T) {
	dialed := make(chan string, 1)
	ln, cancel := startTestSocks5(t, echoDialer(dialed))
	defer cancel()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial socks: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	socksHandshakeDone(t, conn)
	reply := socksRequest(t, conn, socksAtypDomain, "example.com", 443)
	if reply[1] != socksRepSuccess {
		t.Fatalf("connect reply = %d, want 0", reply[1])
	}

	select {
	case addr := <-dialed:
		if addr != "example.com:443" {
			t.Errorf("dial addr = %q, want example.com:443", addr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("dialer не был вызван")
	}

	if _, err := conn.Write([]byte("hello")); err != nil {
		t.Fatalf("write: %v", err)
	}
	got := make([]byte, 5)
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatalf("read echo: %v", err)
	}
	if string(got) != "hello" {
		t.Errorf("echo = %q, want hello", got)
	}
}

func TestSocks5_IPv4Connect(t *testing.T) {
	ln, cancel := startTestSocks5(t, echoDialer(nil))
	defer cancel()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial socks: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	socksHandshakeDone(t, conn)
	reply := socksRequest(t, conn, socksAtypIPv4, "1.2.3.4", 80)
	if reply[1] != socksRepSuccess {
		t.Fatalf("connect reply = %d, want 0", reply[1])
	}
}

func TestSocks5_RejectsIPv6Target(t *testing.T) {
	ln, cancel := startTestSocks5(t, echoDialer(nil))
	defer cancel()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial socks: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	socksHandshakeDone(t, conn)
	reply := socksRequest(t, conn, socksAtypIPv6, "2001:db8::1", 443)
	if reply[1] != socksRepAtypBad {
		t.Errorf("connect reply = %d, want %d (IPv6 не поддерживается)", reply[1], socksRepAtypBad)
	}
}

func TestSocks5_RejectsNoAuthMethod(t *testing.T) {
	ln, cancel := startTestSocks5(t, echoDialer(nil))
	defer cancel()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial socks: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	// Клиент предлагает только парольную авторизацию — сервер её не умеет.
	if _, err := conn.Write([]byte{0x05, 0x01, 0x02}); err != nil {
		t.Fatalf("write: %v", err)
	}
	resp := make([]byte, 2)
	if _, err := io.ReadFull(conn, resp); err != nil {
		t.Fatalf("read: %v", err)
	}
	if resp[1] != 0xFF {
		t.Errorf("method response = %d, want 0xFF", resp[1])
	}
}

func TestSocks5_RejectsNonConnectCommand(t *testing.T) {
	ln, cancel := startTestSocks5(t, echoDialer(nil))
	defer cancel()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial socks: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	socksHandshakeDone(t, conn)
	// BIND (cmd=2) не поддерживаем.
	if _, err := conn.Write([]byte{0x05, 0x02, 0x00, 0x01, 1, 2, 3, 4, 0, 80}); err != nil {
		t.Fatalf("write: %v", err)
	}
	reply := make([]byte, 10)
	if _, err := io.ReadFull(conn, reply); err != nil {
		t.Fatalf("read: %v", err)
	}
	if reply[1] != socksRepCmdBad {
		t.Errorf("reply = %d, want %d", reply[1], socksRepCmdBad)
	}
}

func TestSocks5_DialErrorMapsToReply(t *testing.T) {
	ln, cancel := startTestSocks5(t, func(context.Context, string, string) (net.Conn, error) {
		return nil, &net.OpError{Op: "dial", Err: errRefused}
	})
	defer cancel()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial socks: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	socksHandshakeDone(t, conn)
	reply := socksRequest(t, conn, socksAtypDomain, "example.com", 443)
	if reply[1] != socksRepRefused {
		t.Errorf("reply = %d, want %d (connection refused)", reply[1], socksRepRefused)
	}
}

// errRefused — ошибка «connection refused» без зависимости от syscall-пакетов.
var errRefused = refusedError{}

type refusedError struct{}

func (refusedError) Error() string   { return "connect: connection refused" }
func (refusedError) Timeout() bool   { return false }
func (refusedError) Temporary() bool { return false }

func TestIsBenignSocksError(t *testing.T) {
	if !isBenignSocksError(nil) {
		t.Error("nil должен считаться безобидным")
	}
	if !isBenignSocksError(errString("IPv6 skipped")) {
		t.Error("IPv6 должен фильтроваться")
	}
	if isBenignSocksError(errString("connection refused")) {
		t.Error("connection refused должен логироваться")
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestSocks5_ListenAndClose(t *testing.T) {
	ln, cancel := startTestSocks5(t, echoDialer(nil))
	addr := ln.Addr().String()
	if !strings.Contains(addr, "127.0.0.1:") {
		t.Errorf("unexpected listen addr %s", addr)
	}
	cancel()
	// После отмены контекста listener закрывается: dial должен упасть.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err != nil {
			return
		}
		conn.Close()
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("listener не закрылся после отмены контекста")
}
