package backend

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	core "wg-turn-client"
)

// Bridge — мост между App.go и ядром.
type Bridge struct {
	ctx            context.Context
	store          *Store
	onEvent        func(name string, args ...any)
	mu             sync.Mutex
	core           *core.Core
	running        bool
	logFile        *LogFile // полный лог сессии
	sessionCounter uint64
	// session — маркер текущей сессии; stale forwardEvents не должен трогать новую.
	// done закрывается, когда сессия полностью завершилась (Connect ждёт его,
	// чтобы быстрое переподключение не упиралось в «already running»).
	session *bridgeSession

	// inbound: "wg" (системный интерфейс, нужен root) или "socks"
	// (userspace WireGuard + локальный SOCKS5, без root).
	inboundMode string
	socksListen string
	socksUser   string
	socksPass   string
	socks       *socksInbound
	// sudoersOffered — предложение установить права уже показано в этой сессии
	sudoersOffered bool
}

// bridgeSession — поколение подключения. done закрывается ровно один раз,
// когда forwardEvents завершился и состояние Bridge очищено.
type bridgeSession struct {
	id   uint64
	done chan struct{}
	once sync.Once
}

func (s *bridgeSession) finish() {
	if s == nil {
		return
	}
	s.once.Do(func() { close(s.done) })
}

func NewBridge(ctx context.Context, store *Store, onEvent func(string, ...any)) *Bridge {
	return &Bridge{ctx: ctx, store: store, onEvent: onEvent}
}

// Connect подключается к серверу.
func (b *Bridge) Connect(params ConnectParams) error {
	// Быстрое переподключение (в т.ч. после смены режимов маскировки/TURN):
	// сначала дожидаемся полного завершения предыдущей сессии, а не отказываем
	// с «already running» — иначе ядро ещё гасит воркеры, а новый Connect
	// уже пришёл.
	if err := b.waitPreviousSession(); err != nil {
		return err
	}

	b.mu.Lock()
	if b.running {
		b.mu.Unlock()
		log.Printf("[BRIDGE] Connect rejected: already running")
		return fmt.Errorf("подключение уже выполняется — подождите секунду")
	}
	// Сразу помечаем как running чтобы заблокировать параллельные вызовы
	b.running = true
	b.sessionCounter++
	sess := &bridgeSession{id: b.sessionCounter, done: make(chan struct{})}
	b.session = sess
	b.mu.Unlock()

	// resetRunning сбрасывает флаг при любой ошибке до запуска forwardEvents
	resetRunning := func() {
		b.mu.Lock()
		b.running = false
		if b.session == sess {
			b.session = nil
		}
		b.mu.Unlock()
		sess.finish()
	}

	hashes := params.Hashes
	if len(hashes) == 0 {
		resetRunning()
		return fmt.Errorf("нет хешей VK")
	}

	// VK-авторизация: режим берём из параметров подключения или из настроек.
	// В режиме account без сохранённого токена подключаться бессмысленно:
	// анонимные входы VK отключил, поэтому сразу просим пользователя войти.
	settings := b.store.LoadSettings()
	vkAuthMode := normalizeVkAuthModeSetting(params.VkAuthMode)
	if strings.TrimSpace(params.VkAuthMode) == "" {
		vkAuthMode = normalizeVkAuthModeSetting(settings.VkAuthMode)
	}
	vkAccessToken := ""
	if vkAuthMode == "account" {
		token := b.store.LoadVkToken()
		if token.AccessToken == "" {
			resetRunning()
			log.Printf("[BRIDGE] Connect rejected: нет токена аккаунта VK")
			return fmt.Errorf("требуется вход в аккаунт VK — нажмите «Войти» в настройках")
		}
		vkAccessToken = token.AccessToken
	}

	inboundMode := normalizeInboundMode(params.InboundMode)
	socksListen := normalizeSocksListen(params.SocksListen)
	if strings.TrimSpace(params.InboundMode) == "" && settings.InboundMode != "" {
		inboundMode = normalizeInboundMode(settings.InboundMode)
	}
	if strings.TrimSpace(params.SocksListen) == "" && settings.SocksListen != "" {
		socksListen = normalizeSocksListen(settings.SocksListen)
	}

	workers := params.Workers
	if workers <= 0 {
		workers = 24
	}

	deviceID := params.DeviceID
	if deviceID == "" {
		deviceID = "unknown"
	}

	cfg := core.Config{
		PeerAddr:      params.PeerAddr,
		Password:      params.Password,
		Hashes:        hashes,
		DeviceID:      deviceID,
		Workers:       workers,
		CaptchaMode:   params.CaptchaMode,
		ObfsMode:      params.ObfsMode,
		Fingerprint:   params.Fingerprint,
		TurnTCP:       params.TurnTCP,
		VkAuthMode:    vkAuthMode,
		VkAccessToken: vkAccessToken,

		AccountWorkersPerHash: params.AccountWorkersPerHash,
	}

	c := core.New(cfg)

	b.mu.Lock()
	b.core = c
	b.logFile = b.store.OpenLogFile()
	b.inboundMode = inboundMode
	b.socksListen = socksListen
	b.socksUser = params.SocksUser
	b.socksPass = params.SocksPass
	b.sudoersOffered = false
	b.mu.Unlock()

	events, err := c.Start()
	if err != nil {
		log.Printf("[BRIDGE] core start failed: %v", err)
		c.Stop() // на всякий случай гасим контекст ядра
		b.mu.Lock()
		b.core = nil
		if b.logFile != nil {
			b.logFile.Close()
			b.logFile = nil
		}
		b.running = false
		b.mu.Unlock()
		return fmt.Errorf("core start: %w", err)
	}

	go b.forwardEvents(events, sess)
	return nil
}

// waitPreviousSession останавливает текущую сессию (если есть) и ждёт её
// завершения. Возвращает ошибку только если сессия не завершилась за отведённое
// время (например, зависла в системном вызове).
func (b *Bridge) waitPreviousSession() error {
	const waitLimit = 15 * time.Second
	deadline := time.Now().Add(waitLimit)
	notified := false
	for {
		b.mu.Lock()
		running := b.running
		sess := b.session
		c := b.core
		b.mu.Unlock()

		if !running || sess == nil {
			return nil
		}
		if !notified {
			notified = true
			b.onEvent("log", "INFO", "[BRIDGE] Дожидаюсь завершения предыдущего подключения…")
			log.Printf("[BRIDGE] Ждём завершения предыдущей сессии #%d", sess.id)
		}
		if c != nil {
			c.Stop()
		}
		select {
		case <-sess.done:
			// сессия завершилась — проверим состояние ещё раз
		case <-time.After(200 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("предыдущее подключение не завершилось — подождите пару секунд и попробуйте снова")
		}
	}
}

func (b *Bridge) Disconnect() {
	b.mu.Lock()
	c := b.core
	b.mu.Unlock()

	if b.getInboundMode() == inboundModeSocks {
		b.stopSocksInbound()
	} else {
		// Tear down WireGuard interface immediately — don't wait for core shutdown
		wg.Teardown()
		log.Printf("[BRIDGE] WG интерфейс снят по запросу пользователя")
	}

	if c != nil {
		c.Stop()
	}
}

func (b *Bridge) IsRunning() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.running
}

func (b *Bridge) SendCaptchaResult(token string) {
	b.mu.Lock()
	c := b.core
	b.mu.Unlock()
	if c != nil {
		c.SolveCaptcha(token)
	}
}

// forwardEvents читает канал событий ядра и пробрасывает в Wails.
// sessID — поколение сессии, на которую запущен этот горутин: если к моменту
// его завершения уже начата новая сессия (быстрый Disconnect → Connect),
// устаревший горутин не имеет права трогать состояние Bridge.
func (b *Bridge) forwardEvents(events <-chan core.Event, sess *bridgeSession) {
	defer sess.finish()
	for ev := range events {
		b.mu.Lock()
		stale := b.session != sess
		b.mu.Unlock()
		if stale {
			continue // только осушаем канал, без побочных эффектов
		}

		switch ev.Type {
		case core.EventState:
			b.onEvent("state_changed", ev.Status)

		case core.EventLog:
			// Пишем ВСЁ в файл (включая отфильтрованное для UI)
			b.mu.Lock()
			if b.logFile != nil {
				b.logFile.Write(ev.Level, ev.Message)
			}
			b.mu.Unlock()
			// В UI — только отфильтрованное
			if ev.Level != "SKIP" {
				b.onEvent("log", ev.Level, ev.Message)
			}

		case core.EventStats:
			b.onEvent("stats", map[string]any{
				"active":     ev.Active,
				"bytes_up":   ev.BytesUp,
				"bytes_down": ev.BytesDown,
			})

		case core.EventError:
			b.onEvent("error", ev.Message)

		case core.EventEvent:
			switch ev.Name {
			case "wg_config":
				if b.getInboundMode() == inboundModeSocks {
					b.onEvent("log", "INFO", "[SOCKS] Конфиг получен, поднимаю userspace WireGuard (без root)...")
					b.startSocksInbound(ev.Data)
					break
				}
				b.onEvent("log", "INFO", "[WG] Применение конфига...")
				wgLogf := func(msg string) { b.logWg("[WG]", msg) }
				if err := wg.Apply(ev.Data, ev.TurnIPs, wgLogf); err != nil {
					errMsg := fmt.Sprintf("[WG] Ошибка: %v", err)
					b.onEvent("error", errMsg)
					// Нет sudoers-правила → предлагаем установить его через pkexec.
					// Сессию закрываем, чтобы после установки можно было подключиться заново.
					if isSudoersMissingError(errMsg) && b.markSudoersOffered() {
						log.Printf("[BRIDGE] sudoers-правило не установлено — предлагаю установку через pkexec")
						b.onEvent("sudoers_required")
						b.mu.Lock()
						c := b.core
						b.mu.Unlock()
						if c != nil {
							c.Stop()
						}
					}
				} else {
					b.onEvent("log", "INFO", "[WG] Конфиг применён, туннель активен")
					b.onEvent("state_changed", "connected")
				}
			case "captcha_required":
				b.onEvent("captcha_required", ev.Data)
			case "ready":
				b.onEvent("log", "INFO", "[ЯДРО] Туннель готов к работе")
			default:
				b.onEvent("event", ev.Name)
			}
		}
	}

	b.stopSocksInbound()

	b.mu.Lock()
	current := b.session == sess
	if current {
		b.running = false
		b.core = nil
		b.session = nil
		if b.logFile != nil {
			b.logFile.Close()
			b.logFile = nil
		}
	}
	curSessionID := uint64(0)
	if b.session != nil {
		curSessionID = b.session.id
	}
	b.mu.Unlock()

	if !current {
		log.Printf("[BRIDGE] Завершение устаревшей сессии проигнорировано (актуальна #%d)", curSessionID)
		return
	}

	b.onEvent("state_changed", "disconnected")
	log.Printf("[BRIDGE] Ядро завершилось")
}

// markSudoersOffered атомарно помечает, что предложение установки прав уже
// показано (чтобы не открывать модалку повторно в этой же сессии).
func (b *Bridge) markSudoersOffered() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sudoersOffered {
		return false
	}
	b.sudoersOffered = true
	return true
}
