package backend_test

import (
	"os"
	"path/filepath"
	"testing"

	"pwdtt/backend"
)

// newTestApp создаёт App с временной конфигурацией (без Wails runtime).
func newTestApp(t *testing.T) *backend.App {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("AppData", filepath.Join(dir, "AppData", "Roaming"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
	return backend.NewApp()
}

func TestVkAuthMode_DefaultIsAccount(t *testing.T) {
	app := newTestApp(t)
	if got := app.GetVkAuthMode(); got != "account" {
		t.Errorf("GetVkAuthMode() = %q, want account", got)
	}
	status := app.GetVkAccountStatus()
	if status.Authorized {
		t.Error("новый пользователь не должен быть авторизован")
	}
	if status.Mode != "account" {
		t.Errorf("status.Mode = %q, want account", status.Mode)
	}
}

func TestVkAuthMode_SetAndGet(t *testing.T) {
	app := newTestApp(t)
	for _, mode := range []string{"account", "vkcalls", "legacy"} {
		if err := app.SetVkAuthMode(mode); err != nil {
			t.Fatalf("SetVkAuthMode(%q): %v", mode, err)
		}
		if got := app.GetVkAuthMode(); got != mode {
			t.Errorf("GetVkAuthMode() = %q, want %q", got, mode)
		}
	}
	// Неизвестный режим нормализуется в account.
	if err := app.SetVkAuthMode("bogus"); err != nil {
		t.Fatalf("SetVkAuthMode(bogus): %v", err)
	}
	if got := app.GetVkAuthMode(); got != "account" {
		t.Errorf("GetVkAuthMode() = %q, want account", got)
	}
}

func TestVkAccountStatus_AfterTokenSaved(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("AppData", filepath.Join(dir, "AppData", "Roaming"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
	// Store и App должны смотреть в один и тот же конфиг-каталог.
	store := backend.NewStore()
	if err := store.SaveVkToken(backend.VkToken{AccessToken: "tok", UserID: 7, Name: "Тест"}); err != nil {
		t.Fatalf("SaveVkToken: %v", err)
	}
	app := backend.NewApp()
	status := app.GetVkAccountStatus()
	if !status.Authorized {
		t.Error("статус должен быть authorized после сохранения токена")
	}
	if status.UserID != 7 || status.Name != "Тест" {
		t.Errorf("status = %+v", status)
	}

	if err := app.LogoutVkAccount(); err != nil {
		t.Fatalf("LogoutVkAccount: %v", err)
	}
	if app.GetVkAccountStatus().Authorized {
		t.Error("после выхода статус не должен быть authorized")
	}
}

func TestConsumeVkAuthNotice_EmptyByDefault(t *testing.T) {
	app := newTestApp(t)
	if notice := app.ConsumeVkAuthNotice(); notice != "" {
		t.Errorf("ConsumeVkAuthNotice() = %q, want empty", notice)
	}
}

func TestStartVkAccountLogin_RequiresWailsContext(t *testing.T) {
	app := newTestApp(t)
	// Без Startup нет ctx — метод должен вернуть ошибку, а не паниковать.
	if err := app.StartVkAccountLogin(); err == nil {
		t.Error("ожидалась ошибка без запущенного Wails")
	}
}

func TestCancelVkAccountLogin_Noop(t *testing.T) {
	app := newTestApp(t)
	app.CancelVkAccountLogin() // не должен паниковать
	app.CancelVkAccountLogin()
}

func TestVkTokenFileNotInSettings(t *testing.T) {
	app := newTestApp(t)
	if err := app.SetVkAuthMode("account"); err != nil {
		t.Fatal(err)
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	// Токен не должен появляться в config.json раньше входа.
	if _, err := os.Stat(filepath.Join(dir, "pwdtt", "vk_token.json")); err == nil {
		t.Error("vk_token.json не должен существовать до входа")
	}
}
