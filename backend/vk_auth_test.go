package backend

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newVkTestApp(t *testing.T) *App {
	t.Helper()
	return &App{store: NewTestStore(t)}
}

func TestNormalizeVkAuthModeSetting(t *testing.T) {
	cases := map[string]string{
		"":         "account",
		" account": "account",
		"VKCALLS":  "vkcalls",
		"legacy":   "legacy",
		"bogus":    "account",
	}
	for in, want := range cases {
		if got := normalizeVkAuthModeSetting(in); got != want {
			t.Errorf("normalizeVkAuthModeSetting(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestJsStringLiteral(t *testing.T) {
	cases := map[string]string{
		"https://oauth.vk.ru/authorize?a=1": `"https://oauth.vk.ru/authorize?a=1"`,
		`he said "hi"`:                      `"he said \"hi\""`,
		"line\nbreak":                       `"line\nbreak"`,
	}
	for in, want := range cases {
		if got := jsStringLiteral(in); got != want {
			t.Errorf("jsStringLiteral(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestVkLoginPollJS_ContainsEscapedCallback(t *testing.T) {
	callback := `http://127.0.0.1:1234/vk-callback/abc"`
	js := vkLoginPollJS(callback)

	if !strings.Contains(js, jsStringLiteral(callback)) {
		t.Errorf("callback URL должен быть JS-литералом в скрипте: %s", js)
	}
	if !strings.Contains(js, "access_token=") {
		t.Error("скрипт должен искать access_token")
	}
	if !strings.Contains(js, "?cancel=1") {
		t.Error("скрипт должен содержать кнопку отмены")
	}
	if strings.Contains(js, "\n") {
		t.Error("скрипт должен быть однострочным")
	}
}

func TestWriteVkLoginPage_EscapesMessage(t *testing.T) {
	rec := httptest.NewRecorder()
	writeVkLoginPage(rec, false, `<script>alert("x")</script>`)

	body := rec.Body.String()
	if strings.Contains(body, "<script>alert") {
		t.Error("HTML результата должен экранировать сообщение")
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Errorf("ожидалось экранирование сообщения, body: %s", body)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q", ct)
	}
}

// vkLoginSessionActive читает состояние login-сессии под мьютексом.
func vkLoginSessionActive(app *App) bool {
	app.vkLoginMu.Lock()
	defer app.vkLoginMu.Unlock()
	return app.vkLogin != nil
}

func newVkTestSession(nonce string) *vkLoginSession {
	_, cancel := context.WithCancel(context.Background())
	return &vkLoginSession{nonce: nonce, cancel: cancel}
}

func TestHandleVkCallback_WrongPath(t *testing.T) {
	app := newVkTestApp(t)
	sess := newVkTestSession("right")
	defer sess.cancel()

	rec := httptest.NewRecorder()
	app.handleVkCallback(sess, rec, httptest.NewRequest(http.MethodGet, "/vk-callback/wrong?access_token=x", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestHandleVkCallback_WrongMethod(t *testing.T) {
	app := newVkTestApp(t)
	sess := newVkTestSession("n1")
	defer sess.cancel()

	rec := httptest.NewRecorder()
	app.handleVkCallback(sess, rec, httptest.NewRequest(http.MethodPost, "/vk-callback/n1", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", rec.Code)
	}
}

func TestHandleVkCallback_Cancel(t *testing.T) {
	app := newVkTestApp(t)
	app.store.SaveSettings(AppSettings{VkAuthMode: "account"})
	sess := newVkTestSession("n2")
	app.vkLogin = sess

	rec := httptest.NewRecorder()
	app.handleVkCallback(sess, rec, httptest.NewRequest(http.MethodGet, "/vk-callback/n2?cancel=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && vkLoginSessionActive(app) {
		time.Sleep(20 * time.Millisecond)
	}
	if vkLoginSessionActive(app) {
		t.Error("login-сессия должна завершиться после отмены")
	}
	notice := app.ConsumeVkAuthNotice()
	if !strings.Contains(notice, "отменён") {
		t.Errorf("notice = %q, want сообщение об отмене", notice)
	}
	if app.GetVkAccountStatus().Authorized {
		t.Error("отмена не должна авторизовывать аккаунт")
	}
}

func TestHandleVkCallback_Error(t *testing.T) {
	app := newVkTestApp(t)
	sess := newVkTestSession("n3")
	app.vkLogin = sess

	rec := httptest.NewRecorder()
	app.handleVkCallback(sess, rec, httptest.NewRequest(
		http.MethodGet, "/vk-callback/n3?error=access_denied&error_description=User+denied", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && vkLoginSessionActive(app) {
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(rec.Body.String(), "access_denied") {
		t.Errorf("страница результата должна показать ошибку: %s", rec.Body.String())
	}
	notice := app.ConsumeVkAuthNotice()
	if !strings.Contains(notice, "access_denied") {
		t.Errorf("notice = %q, want ошибку VK", notice)
	}
}

func TestHandleVkCallback_NoToken(t *testing.T) {
	app := newVkTestApp(t)
	sess := newVkTestSession("n4")
	app.vkLogin = sess
	defer sess.cancel()

	rec := httptest.NewRecorder()
	app.handleVkCallback(sess, rec, httptest.NewRequest(http.MethodGet, "/vk-callback/n4", nil))
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && vkLoginSessionActive(app) {
		time.Sleep(20 * time.Millisecond)
	}
	if notice := app.ConsumeVkAuthNotice(); !strings.Contains(notice, "access_token") {
		t.Errorf("notice = %q, want сообщение об отсутствии токена", notice)
	}
}

func TestFinishVkLogin_Idempotent(t *testing.T) {
	app := newVkTestApp(t)
	sess := newVkTestSession("n5")
	app.vkLogin = sess

	app.finishVkLogin(sess, "первое", nil)
	app.finishVkLogin(sess, "второе", nil) // не должно перезаписать notice
	if notice := app.ConsumeVkAuthNotice(); notice != "первое" {
		t.Errorf("notice = %q, want первое", notice)
	}
}

func TestCancelVkLogin(t *testing.T) {
	app := newVkTestApp(t)
	sess := newVkTestSession("n6")
	app.vkLogin = sess
	app.cancelVkLogin()
	if vkLoginSessionActive(app) {
		t.Error("cancelVkLogin должен обнулить login-сессию")
	}
	app.cancelVkLogin() // повторно — без паники
}
