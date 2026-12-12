package backend

// Управление inbound-режимом: обычный WireGuard-интерфейс (нужен root) или
// только локальный SOCKS5-прокси поверх userspace WireGuard (root не нужен).

import (
	"context"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"

	"golang.zx2c4.com/wireguard/device"
)

const (
	inboundModeWG    = "wg"
	inboundModeSocks = "socks"

	defaultSocksListen = "127.0.0.1:1080"
)

// normalizeInboundMode приводит режим к wg/socks (пустое значение/мусор = wg).
func normalizeInboundMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case inboundModeSocks, "socks5":
		return inboundModeSocks
	default:
		return inboundModeWG
	}
}

// normalizeSocksListen проверяет адрес SOCKS5-прокси.
func normalizeSocksListen(addr string) string {
	addr = strings.TrimSpace(addr)
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" || port == "" {
		return defaultSocksListen
	}
	return addr
}

// socksInbound — запущенный userspace WireGuard + SOCKS5-сервер.
type socksInbound struct {
	dev        *device.Device
	listenAddr string
	cancel     context.CancelFunc
	ln         net.Listener
	done       chan struct{}
	closeOnce  sync.Once
}

// startSocksInbound поднимает userspace WireGuard по конфигу и SOCKS5-прокси.
func startSocksInbound(parent context.Context, conf, listenAddr string, auth socksAuth, logf wgLogFunc) (*socksInbound, error) {
	if logf == nil {
		logf = func(msg string) { log.Printf("[SOCKS] %s", msg) }
	}
	listenAddr = normalizeSocksListen(listenAddr)
	if err := auth.validate(); err != nil {
		return nil, err
	}

	dev, tnet, err := startUserspaceWireGuard(conf, logf)
	if err != nil {
		return nil, err
	}

	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		dev.Close()
		return nil, fmt.Errorf("listen %s: %w", listenAddr, err)
	}

	ctx, cancel := context.WithCancel(parent)
	inbound := &socksInbound{
		dev:        dev,
		listenAddr: listenAddr,
		cancel:     cancel,
		ln:         ln,
		done:       make(chan struct{}),
	}

	dial := netstackDialFunc(tnet)
	go func() {
		defer close(inbound.done)
		if serveErr := serveSocks5(ctx, ln, dial, auth, logf); serveErr != nil && ctx.Err() == nil {
			logf(fmt.Sprintf("SOCKS5 остановлен: %v", serveErr))
		}
	}()

	if auth.enabled() {
		logf(fmt.Sprintf("SOCKS5 готов: socks5://%s (с авторизацией, без TUN)", listenAddr))
	} else {
		logf(fmt.Sprintf("SOCKS5 готов: socks5://%s (без TUN)", listenAddr))
	}
	return inbound, nil
}

// Close останавливает SOCKS5-сервер и userspace WireGuard. Идемпотентно.
func (s *socksInbound) Close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		s.cancel()
		_ = s.ln.Close()
		<-s.done
		s.dev.Close()
	})
}

// getInboundMode — безопасное чтение режима инбаунда из Bridge.
func (b *Bridge) getInboundMode() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.inboundMode == "" {
		return inboundModeWG
	}
	return b.inboundMode
}

// getSocksListen возвращает адрес SOCKS5 из текущей сессии.
func (b *Bridge) getSocksListen() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return normalizeSocksListen(b.socksListen)
}

// logWg пишет строку в лог/UI и в файл сессии с заданным префиксом.
func (b *Bridge) logWg(prefix, msg string) {
	line := prefix + " " + msg
	b.onEvent("log", "INFO", line)
	b.mu.Lock()
	if b.logFile != nil {
		b.logFile.Write("INFO", line)
	}
	b.mu.Unlock()
}

// getSocksAuth возвращает настройки авторизации SOCKS5 текущей сессии.
func (b *Bridge) getSocksAuth() socksAuth {
	b.mu.Lock()
	defer b.mu.Unlock()
	return socksAuth{User: b.socksUser, Pass: b.socksPass}
}

// startSocksInbound поднимает SOCKS5-инбаунд по полученному WG-конфигу.
// При ошибке закрывает сессию: без инбаунда туннель бессмысленен.
func (b *Bridge) startSocksInbound(conf string) {
	inbound, err := startSocksInbound(b.ctx, conf, b.getSocksListen(), b.getSocksAuth(), func(msg string) {
		b.logWg("[SOCKS]", msg)
	})
	if err != nil {
		b.onEvent("error", fmt.Sprintf("[SOCKS] Ошибка: %v", err))
		b.mu.Lock()
		c := b.core
		b.mu.Unlock()
		if c != nil {
			c.Stop()
		}
		return
	}
	b.mu.Lock()
	b.socks = inbound
	b.mu.Unlock()

	b.onEvent("log", "INFO", fmt.Sprintf("[SOCKS] Прокси готов: socks5://%s", inbound.listenAddr))
	b.onEvent("state_changed", "connected")
}

// stopSocksInbound останавливает SOCKS5-инбаунд (если запущен).
func (b *Bridge) stopSocksInbound() {
	b.mu.Lock()
	inbound := b.socks
	b.socks = nil
	b.mu.Unlock()
	if inbound != nil {
		inbound.Close()
		b.onEvent("log", "INFO", "[SOCKS] Прокси остановлен")
	}
}
