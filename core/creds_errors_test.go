package core

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestIsVkFatalCredsError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"звонок завершён", &CallUnavailableError{Code: 951, Message: "Call not found"}, true},
		{"анонимные звонки отключены", &CallUnavailableError{Code: 9005, Message: "Call requires auth: anonymous calls are disabled"}, true},
		{"завёрнутая ошибка звонка", newVKCallsFailure("step5 join", vkCallsFailureCall,
			&CallUnavailableError{Code: 954, Message: "Call not found"}), true},
		{"нужен вход в аккаунт", newVkAuthFatalError(VkAuthErrAccountRequired, "нет входа"), true},
		{"токен протух", fmt.Errorf("creds: %w", newVkAuthFatalError(VkAuthErrTokenInvalid, "5")), true},
		{"VK API error 5", &vkCallsVKAPIError{Code: 5, Message: "User authorization failed"}, true},
		{"VK API error 6", &vkCallsVKAPIError{Code: 6, Message: "Too many requests"}, false},
		{"сетевая ошибка", errors.New("dial tcp: timeout"), false},
		{"нет ошибки", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := isVkFatalCredsError(c.err); got != c.want {
				t.Errorf("isVkFatalCredsError(%v) = %v, want %v", c.err, got, c.want)
			}
		})
	}
}

func TestFatalCredsUserMessage(t *testing.T) {
	anon := &CallUnavailableError{Code: 9005, Message: "Call requires auth: anonymous calls are disabled"}
	msg := fatalCredsUserMessage(anon)
	if !strings.Contains(msg, "Аккаунт ВК") || !strings.Contains(msg, "9005") {
		t.Errorf("сообщение про анонимный режим неинформативно: %q", msg)
	}

	dead := &CallUnavailableError{Code: 951, Message: "Call not found"}
	msg = fatalCredsUserMessage(dead)
	if !strings.Contains(msg, "Звонок недоступен") || !strings.Contains(msg, "951") {
		t.Errorf("сообщение про мёртвый звонок неинформативно: %q", msg)
	}

	msg = fatalCredsUserMessage(newVkAuthFatalError(VkAuthErrAccountRequired, "вход не выполнен"))
	if !strings.Contains(msg, "аккаунт") {
		t.Errorf("сообщение про вход в аккаунт неинформативно: %q", msg)
	}

	msg = fatalCredsUserMessage(errors.New("network timeout"))
	if msg == "" {
		t.Error("обычная ошибка не должна давать пустое сообщение")
	}
}
