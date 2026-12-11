package backend

// Установка sudoers-правила из самого приложения (Linux).
//
// Бинарник распространяется без внешних файлов, поэтому скрипт установки
// вшит в него через go:embed (см. main_linux.go: SetSudoersScript).
// Если при подключении в TUN-режиме `sudo -n` просит пароль, UI предлагает
// один раз установить правило: скрипт запускается через `pkexec`
// (системный диалог polkit), дальше подключение работает без пароля.

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/user"
	"runtime"
	"strings"
)

// sudoersScript — вшитый текст assets/install-sudoers.sh.
var sudoersScript []byte

// SetSudoersScript передаёт в backend вшитый скрипт установки sudoers-правила.
// Вызывается из main_linux.go сразу после старта.
func SetSudoersScript(script []byte) {
	sudoersScript = script
}

// CheckSudoersRule проверяет, что sudo не требует пароль для команд PWDTT.
func (a *App) CheckSudoersRule() bool {
	if runtime.GOOS != "linux" {
		return true
	}
	return sudoersRuleActive()
}

// InstallSudoersRule устанавливает sudoers-правило через pkexec
// (появится системный диалог polkit для ввода пароля администратора).
func (a *App) InstallSudoersRule() error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("установка прав через pkexec поддерживается только на Linux")
	}
	if len(sudoersScript) == 0 {
		return fmt.Errorf("встроенный скрипт установки прав недоступен")
	}

	username := currentUsername()
	if username == "" || username == "root" {
		return fmt.Errorf("не удалось определить пользователя — запустите установку вручную")
	}

	pkexecPath, err := exec.LookPath("pkexec")
	if err != nil {
		return fmt.Errorf("pkexec не найден (установите polkit) — установите правило вручную: sudo bash assets/install-sudoers.sh")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		return fmt.Errorf("bash не найден — установите правило вручную: sudo bash assets/install-sudoers.sh")
	}

	// Скрипт читается со stdin (bash -s), а имя пользователя передаётся первым
	// аргументом: pkexec не передаёт SUDO_USER, а logname без tty не работает.
	cmd := exec.Command(pkexecPath, bashPath, "-s", username)
	cmd.Stdin = bytes.NewReader(sudoersScript)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if text == "" {
			text = err.Error()
		}
		log.Printf("[SUDOERS] установка не удалась: %s", text)
		return fmt.Errorf("не удалось установить правило: %s", truncateText(text, 400))
	}

	if !sudoersRuleActive() {
		return fmt.Errorf("правило записано, но sudo всё ещё требует пароль: %s", truncateText(text, 400))
	}
	log.Printf("[SUDOERS] правило установлено для пользователя %s", username)
	return nil
}

// sudoersRuleActive проверяет, что разрешённая команда выполняется без пароля.
// Подходят и старое широкое правило (/usr/bin/ip), и новое узкое (pwdtt-wg).
func sudoersRuleActive() bool {
	tests := [][]string{
		{"ip", "link", "show", "lo"},
		{"ip", "link", "show", wgIface},
	}
	for _, args := range tests {
		cmd := exec.Command("sudo", append([]string{"-n"}, args...)...)
		out, _ := cmd.CombinedOutput()
		// Интерфейса может не быть (ошибка ip) — важно, что sudo не спросил
		// пароль и не отказал в правах.
		if isSudoersDenied(string(out)) {
			continue
		}
		return true
	}
	return false
}

// isSudoersMissingError распознаёт ошибку «нужно установить sudoers-правило»
// в уже отформатированном сообщении лога.
func isSudoersMissingError(msg string) bool {
	low := strings.ToLower(msg)
	if !strings.Contains(low, "sudo") {
		return false
	}
	return isSudoersDenied(low)
}

// isSudoersDenied ищет признаки того, что sudo запросил пароль или отказал.
func isSudoersDenied(text string) bool {
	low := strings.ToLower(text)
	for _, marker := range []string{
		"пароль", "password", "a terminal is required", "no tty", "terminal is required",
		"is not allowed", "not in the sudoers", "may not run", "sudo: a password",
	} {
		if strings.Contains(low, marker) {
			return true
		}
	}
	return false
}

// currentUsername возвращает логин пользователя, запустившего приложение.
func currentUsername() string {
	for _, key := range []string{"USER", "LOGNAME", "SUDO_USER"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" && v != "root" {
			return v
		}
	}
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return ""
}

func truncateText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
