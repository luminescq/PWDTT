package core

// Классификация ошибок получения TURN-кредов: какие имеет смысл повторять,
// а какие нет. Раньше группа воркеров бесконечно ретраила любую ошибку раз
// в 5 секунд — в том числе «VK отключил анонимные звонки» (error_code=9005)
// и «звонок завершён/ссылка недействительна» (951/954). Такие ошибки не
// исправятся повтором: нужно сразу останавливаться и говорить пользователю,
// что делать.

import (
	"errors"
	"fmt"
	"strings"
)

// isVkFatalCredsError сообщает, что ошибку кредов бессмысленно ретраить.
func isVkFatalCredsError(err error) bool {
	if err == nil {
		return false
	}
	if IsVkAuthFatalError(err) {
		return true
	}
	var callErr *CallUnavailableError
	if errors.As(err, &callErr) {
		return true // звонок недоступен: завершён, удалён, ссылка неверна, аноним отключён
	}
	var apiErr *vkCallsVKAPIError
	if errors.As(err, &apiErr) {
		switch apiErr.Code {
		case 4, 5, 27, 28: // авторизация/токен — нужен повторный вход
			return true
		}
	}
	return false
}

// fatalCredsUserMessage — понятное пользователю сообщение для UI/тоста.
func fatalCredsUserMessage(err error) string {
	if err == nil {
		return "Не удалось получить TURN-креды VK"
	}

	var callErr *CallUnavailableError
	if errors.As(err, &callErr) {
		msg := strings.ToLower(callErr.Message)
		if callErr.Code == 9005 || strings.Contains(msg, "anonymous calls are disabled") {
			return "VK отключил анонимные звонки (error_code=9005). " +
				"Включите режим «Аккаунт ВК» в настройках и войдите в аккаунт."
		}
		if callErr.Message != "" {
			return fmt.Sprintf("Звонок недоступен: %s (error_code=%d). "+
				"Проверьте, что ссылка на звонок актуальна — возможно, звонок завершён в VK.", callErr.Message, callErr.Code)
		}
		return fmt.Sprintf("Звонок недоступен (error_code=%d). "+
			"Проверьте, что ссылка на звонок актуальна — возможно, звонок завершён в VK.", callErr.Code)
	}

	if fatal, ok := asVkAuthFatalError(err); ok {
		return fatal.Error()
	}

	var apiErr *vkCallsVKAPIError
	if errors.As(err, &apiErr) {
		if apiErr.Message != "" {
			return fmt.Sprintf("VK отклонил авторизацию (error_code=%d): %s", apiErr.Code, apiErr.Message)
		}
		return fmt.Sprintf("VK отклонил авторизацию (error_code=%d)", apiErr.Code)
	}

	return err.Error()
}
