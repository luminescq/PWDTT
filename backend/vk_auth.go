package backend

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	wails "github.com/wailsapp/wails/v2/pkg/runtime"

	core "wg-turn-client"
)

// ═══════════════════════════════════════════════════
// VK ACCOUNT LOGIN — вход в аккаунт ВК через WebView
//
// С декабря 2026 VK отключил анонимные входы в звонки, поэтому клиенту нужен
// access_token реального аккаунта. В Wails v2 второго окна нет, поэтому
// единственное окно приложения временно уводится на OAuth-страницу VK
// (implicit flow, как в qWDTT: VkAuthWebViewManager.oauthTokenStartUrl):
//
//	[окно PWDTT] → oauth.vk.ru/authorize → id.vk.ru (логин) →
//	oauth.vk.ru/blank.html#access_token=… → http://127.0.0.1:<port>/callback
//
// Токен из URL забирает встроенный loopback-сервер, валидирует его через
// VK API (users.get) и сохраняет в ~/.config/pwdtt/vk_token.json (0600).
// После этого окно возвращается в приложение (WindowReloadApp).
//
// В отличие от Android (куки remixsid), на десктопе хранится именно
// access_token — как в FOCSQ (frontend/lib/service/vk/token.dart): это
// единственный способ без нативных API чтения cookie-хранилища WebView.
// ═══════════════════════════════════════════════════

const (
	vkCallbackPath = "/vk-callback/"
	// vkLoginTimeout — сколько пользователь может провозиться со входом.
	vkLoginTimeout = 5 * time.Minute
	// vkLoginPollInterval — как часто проверяем URL WebView на редирект.
	vkLoginPollInterval = 400 * time.Millisecond
	// vkTokenValidateTimeout — таймаут users.get после редиректа.
	vkTokenValidateTimeout = 25 * time.Second
	// vkWindowTitle / приложение.
	vkAppWindowTitle   = "PWDTT"
	vkLoginWindowTitle = "PWDTT — вход в аккаунт VK"
)

// vkLoginSession — состояние одного входа в аккаунт.
type vkLoginSession struct {
	nonce       string
	callbackURL string
	cancel      context.CancelFunc
	server      *http.Server
	done        bool
}

// ═══════════════════════════════════════════════════
// WAILS BINDINGS
// ═══════════════════════════════════════════════════

// GetVkAccountStatus возвращает состояние входа в аккаунт ВК для UI.
func (a *App) GetVkAccountStatus() VkAccountStatus {
	mode := normalizeVkAuthModeSetting(a.store.LoadSettings().VkAuthMode)
	tok := a.store.LoadVkToken()
	return VkAccountStatus{
		Authorized: tok.AccessToken != "",
		UserID:     tok.UserID,
		Name:       tok.Name,
		Mode:       mode,
	}
}

// GetVkAuthMode возвращает выбранный режим VK-авторизации.
func (a *App) GetVkAuthMode() string {
	return normalizeVkAuthModeSetting(a.store.LoadSettings().VkAuthMode)
}

// SetVkAuthMode сохраняет режим VK-авторизации (account/vkcalls/legacy).
func (a *App) SetVkAuthMode(mode string) error {
	normalized := normalizeVkAuthModeSetting(mode)
	settings := a.store.LoadSettings()
	settings.VkAuthMode = normalized
	if err := a.store.SaveSettings(settings); err != nil {
		return err
	}
	log.Printf("[VK Auth] Режим авторизации: %s", normalized)
	return nil
}

// StartVkAccountLogin уводит окно приложения на страницу входа VK.
// Метод возвращается сразу: результат придёт событием vk_auth_state после
// возврата окна в приложение (или через ConsumeVkAuthNotice).
func (a *App) StartVkAccountLogin() error {
	if a.ctx == nil {
		return fmt.Errorf("приложение ещё не готово")
	}
	if a.bridge != nil && a.bridge.IsRunning() {
		return fmt.Errorf("сначала отключите туннель")
	}

	a.vkLoginMu.Lock()
	if a.vkLogin != nil {
		a.vkLoginMu.Unlock()
		return fmt.Errorf("вход в аккаунт VK уже выполняется")
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		a.vkLoginMu.Unlock()
		return fmt.Errorf("не удалось запустить локальный сервер: %w", err)
	}

	nonce, err := randomVkNonce()
	if err != nil {
		listener.Close()
		a.vkLoginMu.Unlock()
		return fmt.Errorf("не удалось создать nonce: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), vkLoginTimeout)
	sess := &vkLoginSession{
		nonce:       nonce,
		callbackURL: fmt.Sprintf("http://%s%s%s", listener.Addr().String(), vkCallbackPath, nonce),
		cancel:      cancel,
	}
	sess.server = &http.Server{
		Handler:           http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { a.handleVkCallback(sess, w, r) }),
		ReadHeaderTimeout: 10 * time.Second,
	}
	a.vkLogin = sess
	a.vkLoginMu.Unlock()

	log.Printf("[VK Auth] Вход в аккаунт VK: открываю страницу авторизации")
	go func() {
		if serveErr := sess.server.Serve(listener); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			log.Printf("[VK Auth] callback-сервер: %v", serveErr)
		}
	}()
	go a.pollVkLoginWindow(ctx, sess)
	go func() {
		<-ctx.Done()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			a.finishVkLogin(sess, "Время входа в аккаунт VK истекло — попробуйте ещё раз", nil)
		}
	}()

	a.setVkWindowTitle(vkLoginWindowTitle)
	a.execVkWindowJS(fmt.Sprintf("window.location.href = %s;", jsStringLiteral(core.VkOAuthAuthorizeURL(nonce))))
	return nil
}

// CancelVkAccountLogin отменяет текущий вход (если он идёт).
func (a *App) CancelVkAccountLogin() {
	a.vkLoginMu.Lock()
	sess := a.vkLogin
	a.vkLoginMu.Unlock()
	if sess == nil {
		return
	}
	a.finishVkLogin(sess, "Вход в аккаунт VK отменён", nil)
}

// LogoutVkAccount удаляет сохранённый access_token аккаунта.
func (a *App) LogoutVkAccount() error {
	if err := a.store.DeleteVkToken(); err != nil {
		return fmt.Errorf("не удалось удалить токен: %w", err)
	}
	log.Printf("[VK Auth] Вход в аккаунт VK удалён")
	a.emitVkAuthState()
	return nil
}

// ConsumeVkAuthNotice возвращает и очищает последнее сообщение о входе
// (ошибка/отмена/успех). Нужно, чтобы UI показал его после перезагрузки окна.
func (a *App) ConsumeVkAuthNotice() string {
	a.vkLoginMu.Lock()
	notice := a.vkNotice
	a.vkNotice = ""
	a.vkLoginMu.Unlock()
	return notice
}

// ═══════════════════════════════════════════════════
// INTERNAL — login flow
// ═══════════════════════════════════════════════════

// pollVkLoginWindow периодически проверяет URL WebView: после успешного
// логина VK редиректит на blank.html#access_token=..., и мы перенаправляем
// окно на локальный callback-сервер, который заберёт токен.
func (a *App) pollVkLoginWindow(ctx context.Context, sess *vkLoginSession) {
	ticker := time.NewTicker(vkLoginPollInterval)
	defer ticker.Stop()
	script := vkLoginPollJS(sess.callbackURL)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.vkLoginMu.Lock()
			done := sess.done || a.vkLogin != sess
			a.vkLoginMu.Unlock()
			if done {
				return
			}
			a.execVkWindowJS(script)
		}
	}
}

// handleVkCallback принимает редирект от VK: token/error/cancel.
func (a *App) handleVkCallback(sess *vkLoginSession, w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path != vkCallbackPath+sess.nonce {
		http.NotFound(w, r)
		return
	}

	a.vkLoginMu.Lock()
	done := sess.done
	a.vkLoginMu.Unlock()
	if done {
		writeVkLoginPage(w, true, "Вход уже обработан — возвращайтесь в приложение.")
		return
	}

	q := r.URL.Query()
	message := ""
	var account *core.VkAccount
	accessToken := strings.TrimSpace(q.Get("access_token"))

	switch {
	case q.Get("cancel") != "":
		message = "Вход в аккаунт VK отменён."
	case q.Get("error") != "":
		desc := strings.TrimSpace(q.Get("error_description"))
		if desc == "" {
			desc = strings.TrimSpace(q.Get("error_msg"))
		}
		message = fmt.Sprintf("VK не выполнил вход: %s %s", q.Get("error"), desc)
		message = strings.TrimSpace(message)
	case accessToken == "":
		message = "VK не вернул access_token. Попробуйте войти ещё раз."
	default:
		ctx, cancel := context.WithTimeout(context.Background(), vkTokenValidateTimeout)
		acc, err := core.ValidateVkAccessToken(ctx, accessToken)
		cancel()
		if err != nil {
			log.Printf("[VK Auth] VK не подтвердил токен: %v", err)
			if errors.Is(err, core.ErrVkTokenInvalid) {
				message = "VK отклонил токен (возможно, вход устарел). Войдите заново."
			} else {
				message = "Не удалось проверить вход в аккаунт VK: " + err.Error()
			}
			break
		}
		saveErr := a.store.SaveVkToken(VkToken{
			AccessToken: accessToken,
			UserID:      acc.ID,
			Name:        acc.Name,
			SavedAt:     time.Now().Unix(),
		})
		if saveErr != nil {
			log.Printf("[VK Auth] Не удалось сохранить токен: %v", saveErr)
			message = "Не удалось сохранить вход в аккаунт VK: " + saveErr.Error()
			break
		}
		account = acc
		message = fmt.Sprintf("Вы вошли как %s.", acc.Name)
	}

	writeVkLoginPage(w, account != nil, message)
	go func() {
		time.Sleep(400 * time.Millisecond)
		a.finishVkLogin(sess, noticeMessage(account != nil, message), account)
	}()
}

// finishVkLogin закрывает login-сессию и возвращает окно в приложение.
func (a *App) finishVkLogin(sess *vkLoginSession, notice string, account *core.VkAccount) {
	a.vkLoginMu.Lock()
	if sess.done {
		a.vkLoginMu.Unlock()
		return
	}
	sess.done = true
	if a.vkLogin == sess {
		a.vkLogin = nil
	}
	if notice != "" {
		a.vkNotice = notice
	}
	a.vkLoginMu.Unlock()

	sess.cancel()
	if sess.server != nil {
		_ = sess.server.Close()
	}

	switch {
	case account != nil:
		log.Printf("[VK Auth] Вход выполнен: %s (id %d)", account.Name, account.ID)
	case notice != "":
		log.Printf("[VK Auth] %s", notice)
	}

	a.setVkWindowTitle(vkAppWindowTitle)
	a.emitVkAuthState()

	if a.ctx != nil {
		go func() {
			// Даём WebView показать страницу результата.
			time.Sleep(700 * time.Millisecond)
			wails.WindowReloadApp(a.ctx)
		}()
	}
}

// cancelVkLogin останавливает login при закрытии приложения (без перезагрузки).
func (a *App) cancelVkLogin() {
	a.vkLoginMu.Lock()
	sess := a.vkLogin
	a.vkLogin = nil
	if sess != nil {
		sess.done = true
	}
	a.vkLoginMu.Unlock()
	if sess != nil {
		sess.cancel()
		if sess.server != nil {
			_ = sess.server.Close()
		}
	}
}

// emitVkAuthState отправляет событие vk_auth_state с текущим статусом.
func (a *App) emitVkAuthState() {
	if a.ctx == nil {
		return
	}
	a.onBridgeEvent("vk_auth_state", a.GetVkAccountStatus())
}

func (a *App) setVkWindowTitle(title string) {
	if a.ctx == nil {
		return
	}
	wails.WindowSetTitle(a.ctx, title)
}

func (a *App) execVkWindowJS(js string) {
	if a.ctx == nil || js == "" {
		return
	}
	wails.WindowExecJS(a.ctx, js)
}

// ═══════════════════════════════════════════════════
// HELPERS
// ═══════════════════════════════════════════════════

// normalizeVkAuthModeSetting приводит режим к account/vkcalls/legacy.
func normalizeVkAuthModeSetting(mode string) string {
	mode = strings.ToLower(strings.TrimSpace(mode))
	switch mode {
	case "account", "vkcalls", "legacy":
		return mode
	default:
		return "account"
	}
}

// noticeMessage превращает человекочитаемый текст страницы в notice для UI.
func noticeMessage(success bool, message string) string {
	message = strings.TrimSpace(message)
	if success {
		return message
	}
	if message == "" {
		return "Не удалось войти в аккаунт VK"
	}
	return message
}

// randomVkNonce создаёт случайный идентификатор login-сессии для callback URL.
func randomVkNonce() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// jsStringLiteral экранирует строку как JS-литерал.
func jsStringLiteral(s string) string {
	data, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(data)
}

// vkLoginPollJS — скрипт, который выполняется в текущей странице WebView.
// Он ловит редирект VK с access_token/error и уводит окно на callback.
func vkLoginPollJS(callbackURL string) string {
	cb := jsStringLiteral(callbackURL)
	return `(function(){try{` +
		`var h=String(window.location.href||'');` +
		`var host=String(location.hostname||'');` +
		`var isVk=/(^|\.)vk\.(ru|com)$/i.test(host);` +
		`if(isVk&&!document.getElementById('pwdtt-vk-cancel')){` +
		`var b=document.createElement('button');b.id='pwdtt-vk-cancel';b.type='button';b.textContent='Отмена';` +
		`b.style.cssText='position:fixed;top:10px;right:10px;z-index:2147483647;padding:8px 14px;border-radius:999px;` +
		`border:1px solid rgba(255,255,255,.35);background:rgba(0,0,0,.75);color:#fff;font:600 13px system-ui,sans-serif;` +
		`cursor:pointer;box-shadow:0 2px 10px rgba(0,0,0,.35)';` +
		`b.addEventListener('click',function(){location.href=` + cb + `+'?cancel=1';});` +
		`(document.body||document.documentElement).appendChild(b);}` +
		`var i=h.indexOf('access_token='),e=h.indexOf('error=');` +
		`if(i<0&&e<0)return;` +
		`var frag=h.indexOf('#')>=0?h.slice(h.indexOf('#')+1):(h.indexOf('?')>=0?h.slice(h.indexOf('?')+1):'');` +
		`if(frag.indexOf('access_token=')<0&&frag.indexOf('error=')<0)return;` +
		`location.href=` + cb + `+'?'+frag;` +
		`}catch(_){}})();`
}

// writeVkLoginPage отдаёт простую страницу результата входа в аккаунт.
func writeVkLoginPage(w http.ResponseWriter, success bool, message string) {
	title := "Вход в аккаунт VK выполнен"
	icon := "✓"
	if !success {
		title = "Войти в аккаунт VK не удалось"
		icon = "!"
	}
	if strings.TrimSpace(message) == "" {
		message = "Возвращаемся в PWDTT…"
	}
	page := `<!doctype html><html lang="ru"><head><meta charset="utf-8"><title>PWDTT</title>` +
		`<style>html,body{height:100%;margin:0;background:#0f0f12;color:#f4f4f5;` +
		`font-family:system-ui,-apple-system,'Segoe UI',sans-serif;display:flex;align-items:center;justify-content:center}` +
		`div{max-width:460px;padding:32px;text-align:center}` +
		`.ic{width:56px;height:56px;border-radius:50%;display:flex;align-items:center;justify-content:center;` +
		`margin:0 auto 16px;font-size:28px;font-weight:700;` +
		`background:` + map[bool]string{true: "#14532d", false: "#4c1d1d"}[success] + `;color:` +
		map[bool]string{true: "#22c55e", false: "#ef4444"}[success] + `}` +
		`h1{font-size:20px;margin:0 0 12px}p{font-size:14px;line-height:1.5;color:#a1a1aa;margin:0}` +
		`</style></head><body><div><div class="ic">` + icon + `</div><h1>` + html.EscapeString(title) + `</h1>` +
		`<p>` + html.EscapeString(message) + `</p><p style="margin-top:16px">Возвращаемся в PWDTT…</p>` +
		`<p style="margin-top:10px;font-size:12px;color:#71717a">Если окно не вернулось в приложение, ` +
		`закройте и откройте PWDTT — вход уже сохранён.</p>` +
		`</div></body></html>`
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(page))
}
