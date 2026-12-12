package backend

// Минимальный SOCKS5-сервер (CONNECT) для режима «только SOCKS5-инбаунд».
// Своя реализация вместо сторонней библиотеки, чтобы не тянуть зависимость
// ради ~200 строк: нужен только CONNECT без авторизации (слушаем loopback).

import (
	"context"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	socksVersion     = 0x05
	socksCmdConnect  = 0x01
	socksAtypIPv4    = 0x01
	socksAtypDomain  = 0x03
	socksAtypIPv6    = 0x04
	socksRepSuccess  = 0x00
	socksRepGeneral  = 0x01
	socksRepHostUnr  = 0x04
	socksRepRefused  = 0x05
	socksRepCmdBad   = 0x07
	socksRepAtypBad  = 0x08
	socksHandshakeTO = 20 * time.Second
	socksDialTimeout = 30 * time.Second
)

// socksDialFunc — dial через userspace WireGuard/netstack.
type socksDialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// socksAuth — необязательная авторизация SOCKS5 (RFC 1929: логин + пароль).
// Пустые логин и пароль означают «без авторизации».
type socksAuth struct {
	User string
	Pass string
}

func (a socksAuth) enabled() bool { return a.User != "" || a.Pass != "" }

// validate проверяет, что авторизация задана корректно.
func (a socksAuth) validate() error {
	if !a.enabled() {
		return nil
	}
	if a.User == "" || a.Pass == "" {
		return fmt.Errorf("для авторизации SOCKS5 нужно указать и логин, и пароль")
	}
	if len(a.User) > 255 || len(a.Pass) > 255 {
		return fmt.Errorf("логин и пароль SOCKS5 не должны быть длиннее 255 байт")
	}
	return nil
}

// serveSocks5 принимает соединения на уже открытом listener и обслуживает их
// до отмены ctx (listener и активные соединения закрываются при отмене).
func serveSocks5(ctx context.Context, ln net.Listener, dial socksDialFunc, auth socksAuth, logf func(string)) error {
	if logf == nil {
		logf = func(string) {}
	}
	var wg sync.WaitGroup
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				break
			}
			return err
		}
		wg.Add(1)
		go func(c net.Conn) {
			defer wg.Done()
			handleSocks5Conn(ctx, c, dial, auth, logf)
		}(conn)
	}
	wg.Wait()
	return nil
}

// handleSocks5Conn обслуживает одно SOCKS5-соединение (только CONNECT).
func handleSocks5Conn(ctx context.Context, client net.Conn, dial socksDialFunc, auth socksAuth, logf func(string)) {
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { _ = client.Close() })
	defer stop()

	_ = client.SetDeadline(time.Now().Add(socksHandshakeTO))
	if !socksHandshake(client, auth) {
		return
	}

	host, port, rep := socksReadRequest(client)
	if rep != socksRepSuccess {
		if rep != socksRepAtypBad {
			logf(fmt.Sprintf("запрос отклонён (код %d)", rep))
		}
		_ = socksWriteReply(client, rep)
		return
	}

	dialCtx, cancel := context.WithTimeout(ctx, socksDialTimeout)
	target, err := dial(dialCtx, "tcp", net.JoinHostPort(host, port))
	cancel()
	if err != nil {
		_ = socksWriteReply(client, socksReplyCode(err))
		if !isBenignSocksError(err) {
			logf(fmt.Sprintf("%s:%s: %v", host, port, err))
		}
		return
	}
	defer target.Close()
	_ = client.SetDeadline(time.Time{})
	if err := socksWriteReply(client, socksRepSuccess); err != nil {
		return
	}

	relaySocks(client, target)
}

// socksHandshake читает приветствие SOCKS5 и подтверждает метод:
// «без авторизации» (0x00) либо «логин/пароль» (0x02), если он задан.
func socksHandshake(client net.Conn, auth socksAuth) bool {
	var head [2]byte
	if _, err := io.ReadFull(client, head[:]); err != nil || head[0] != socksVersion {
		return false
	}
	n := int(head[1])
	if n == 0 {
		return false
	}
	methods := make([]byte, n)
	if _, err := io.ReadFull(client, methods); err != nil {
		return false
	}

	want := byte(0x00)
	if auth.enabled() {
		want = 0x02
	}
	supported := false
	for _, m := range methods {
		if m == want {
			supported = true
			break
		}
	}
	if !supported {
		_, _ = client.Write([]byte{socksVersion, 0xFF})
		return false
	}
	if _, err := client.Write([]byte{socksVersion, want}); err != nil {
		return false
	}
	if !auth.enabled() {
		return true
	}
	return socksAuthRFC1929(client, auth)
}

// socksAuthRFC1929 проверяет логин/пароль (RFC 1929).
func socksAuthRFC1929(client net.Conn, auth socksAuth) bool {
	var head [2]byte
	if _, err := io.ReadFull(client, head[:]); err != nil || head[0] != 0x01 {
		return false
	}
	user := make([]byte, int(head[1]))
	if _, err := io.ReadFull(client, user); err != nil {
		return false
	}
	var plen [1]byte
	if _, err := io.ReadFull(client, plen[:]); err != nil {
		return false
	}
	pass := make([]byte, int(plen[0]))
	if _, err := io.ReadFull(client, pass); err != nil {
		return false
	}
	ok := subtle.ConstantTimeCompare(user, []byte(auth.User)) == 1 &&
		subtle.ConstantTimeCompare(pass, []byte(auth.Pass)) == 1
	if ok {
		_, err := client.Write([]byte{0x01, 0x00})
		return err == nil
	}
	_, _ = client.Write([]byte{0x01, 0x01})
	return false
}

// socksReadRequest разбирает запрос CONNECT. Возвращает host/port или код ответа.
func socksReadRequest(client net.Conn) (host, port string, rep byte) {
	var head [4]byte
	if _, err := io.ReadFull(client, head[:]); err != nil {
		return "", "", socksRepGeneral
	}
	if head[0] != socksVersion {
		return "", "", socksRepGeneral
	}
	if head[1] != socksCmdConnect {
		return "", "", socksRepCmdBad
	}
	switch head[3] {
	case socksAtypIPv4:
		var buf [4]byte
		if _, err := io.ReadFull(client, buf[:]); err != nil {
			return "", "", socksRepGeneral
		}
		host = net.IP(buf[:]).String()
	case socksAtypDomain:
		var l [1]byte
		if _, err := io.ReadFull(client, l[:]); err != nil || l[0] == 0 {
			return "", "", socksRepGeneral
		}
		buf := make([]byte, int(l[0]))
		if _, err := io.ReadFull(client, buf); err != nil {
			return "", "", socksRepGeneral
		}
		host = string(buf)
	case socksAtypIPv6:
		var buf [16]byte
		if _, err := io.ReadFull(client, buf[:]); err != nil {
			return "", "", socksRepGeneral
		}
		// В туннеле PWDTT нет IPv6-маршрутов: сразу отказываем, клиент
		// попробует IPv4-адрес. Не логируем — это нормальный «шум».
		return "", "", socksRepAtypBad
	default:
		return "", "", socksRepAtypBad
	}
	var p [2]byte
	if _, err := io.ReadFull(client, p[:]); err != nil {
		return "", "", socksRepGeneral
	}
	return host, strconv.Itoa(int(binary.BigEndian.Uint16(p[:]))), socksRepSuccess
}

// socksWriteReply отправляет ответ SOCKS5 с BND.ADDR = 0.0.0.0:0.
func socksWriteReply(client net.Conn, rep byte) error {
	_, err := client.Write([]byte{socksVersion, rep, 0x00, socksAtypIPv4, 0, 0, 0, 0, 0, 0})
	return err
}

// socksReplyCode маппит ошибку dial в код ответа SOCKS5.
func socksReplyCode(err error) byte {
	if err == nil {
		return socksRepSuccess
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "refused"):
		return socksRepRefused
	case strings.Contains(msg, "no such host"), strings.Contains(msg, "dns"), strings.Contains(msg, "no ipv4"):
		return socksRepHostUnr
	case strings.Contains(msg, "timeout"), strings.Contains(msg, "deadline"):
		return 0x06 // TTL expired — ближайший по смыслу таймаут
	default:
		return socksRepGeneral
	}
}

// isBenignSocksError отфильтровывает ожидаемый «шум» (IPv6, отменённые
// соединения), чтобы не забивать журнал.
func isBenignSocksError(err error) bool {
	if err == nil {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "ipv6") ||
		strings.Contains(msg, "context canceled") ||
		strings.Contains(msg, "use of closed network connection") ||
		strings.Contains(msg, "eof")
}

// relaySocks перекачивает данные между клиентом и целью в обе стороны.
func relaySocks(client, target net.Conn) {
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(target, client)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(client, target)
		done <- struct{}{}
	}()
	<-done
	// Закрываем обе стороны, чтобы вторая копия не висела на чтении.
	_ = client.Close()
	_ = target.Close()
	<-done
}
