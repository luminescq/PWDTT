package backend

import (
	"strings"
	"testing"
)

func TestIsSudoersMissingError(t *testing.T) {
	cases := []struct {
		msg  string
		want bool
	}{
		{"[WG] Ошибка: ip link add [ip link add pwdtt-wg type wireguard]: exit status 1 — sudo: требуется указать пароль", true},
		{"[WG] Ошибка: ... sudo: a terminal is required to read the password", true},
		{"[WG] Ошибка: ... sudo: no tty present and no askpass program specified", true},
		{"[WG] Ошибка: ... sudo: unkn is not in the sudoers file", true},
		{"[WG] Ошибка: ... sudo: a password is required", true},
		{"FATAL_AUTH: неверный пароль подключения", false}, // пароль есть, но это не sudo
		{"[WG] Ошибка: ip link add: operation not permitted", false},
		{"[CORE] timeout waiting for config", false},
		// Слово sudo есть, но это не отказ в правах.
		{"[WG] Ошибка: sudo ip link add: exit status 1 — device busy", false},
	}
	for _, c := range cases {
		if got := isSudoersMissingError(c.msg); got != c.want {
			t.Errorf("isSudoersMissingError(%q) = %v, want %v", c.msg, got, c.want)
		}
	}
}

func TestIsSudoersDenied(t *testing.T) {
	cases := []struct {
		text string
		want bool
	}{
		{"sudo: требуется указать пароль", true},
		{"sudo: a password is required", true},
		{"sudo: a terminal is required to read the password", true},
		{"unkn is not in the sudoers file. This incident will be reported.", true},
		{"sudo: no tty present and no askpass program specified", true},
		{"Device \"pwdtt-wg\" does not exist.", false},
		{"", false},
	}
	for _, c := range cases {
		if got := isSudoersDenied(c.text); got != c.want {
			t.Errorf("isSudoersDenied(%q) = %v, want %v", c.text, got, c.want)
		}
	}
}

func TestSudoersScriptEmbedded(t *testing.T) {
	old := sudoersScript
	defer func() { sudoersScript = old }()

	SetSudoersScript([]byte("#!/bin/bash\n"))
	if len(sudoersScript) == 0 {
		t.Fatal("SetSudoersScript не сохранил скрипт")
	}
	if !strings.HasPrefix(string(sudoersScript), "#!/bin/bash") {
		t.Errorf("скрипт повреждён: %q", sudoersScript)
	}
}

func TestCurrentUsername(t *testing.T) {
	if got := currentUsername(); got == "" {
		t.Error("currentUsername() вернул пустое имя")
	}
}
