package core

import (
	"errors"
	"fmt"
	neturl "net/url"
	"strings"
	"testing"
)

func TestVkOAuthAuthorizeURL(t *testing.T) {
	got := VkOAuthAuthorizeURL("state-42")
	u, err := neturl.Parse(got)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if u.Scheme != "https" || u.Host != "oauth.vk.ru" {
		t.Errorf("unexpected host: %s://%s", u.Scheme, u.Host)
	}
	if u.Path != "/authorize" {
		t.Errorf("unexpected path: %s", u.Path)
	}
	q := u.Query()
	cases := map[string]string{
		"client_id":     vkAccountClientID,
		"response_type": "token",
		"redirect_uri":  vkAccountOAuthRedirect,
		"scope":         "messages",
		"state":         "state-42",
	}
	for key, want := range cases {
		if got := q.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	// Состояние по умолчанию не должно быть пустым.
	if got := VkOAuthAuthorizeURL(""); got == "" {
		t.Error("empty state produced empty URL")
	}
}

func TestExtractVkAccessToken(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		token  string
		userID string
	}{
		{
			name:   "fragment",
			raw:    "https://oauth.vk.ru/blank.html#access_token=vk1.a.abc&expires_in=0&user_id=123",
			token:  "vk1.a.abc",
			userID: "123",
		},
		{
			name:   "query",
			raw:    "https://oauth.vk.ru/blank.html?access_token=tok%2B1&expires_in=86400",
			token:  "tok+1",
			userID: "",
		},
		{name: "no params", raw: "https://oauth.vk.ru/blank.html", token: ""},
		{name: "empty", raw: "", token: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token, params := ExtractVkAccessToken(tc.raw)
			if token != tc.token {
				t.Errorf("token = %q, want %q", token, tc.token)
			}
			if tc.userID != "" && params["user_id"] != tc.userID {
				t.Errorf("user_id = %q, want %q", params["user_id"], tc.userID)
			}
		})
	}
}

func TestValidatedVkOKAPIBase(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", vkOKDefaultAPIBase},
		{"calls.okcdn.ru", "https://calls.okcdn.ru", "https://calls.okcdn.ru/fb.do"},
		{"calls.okcdn.ru fb.do", "https://calls.okcdn.ru/fb.do", "https://calls.okcdn.ru/fb.do"},
		{"api.ok.ru", "https://api.ok.ru/fb.do", "https://api.ok.ru/fb.do"},
		{"http scheme", "http://calls.okcdn.ru/fb.do", vkOKDefaultAPIBase},
		{"foreign host", "https://evil.example/fb.do", vkOKDefaultAPIBase},
		{"foreign suffix", "https://okcdn.ru.evil.example/fb.do", vkOKDefaultAPIBase},
		{"unexpected path", "https://calls.okcdn.ru/other", vkOKDefaultAPIBase},
		{"explicit port", "https://calls.okcdn.ru:8443/fb.do", vkOKDefaultAPIBase},
		{"userinfo", "https://user@calls.okcdn.ru/fb.do", vkOKDefaultAPIBase},
		{"query", "https://calls.okcdn.ru/fb.do?next=https://evil.example", vkOKDefaultAPIBase},
		{"fragment", "https://calls.okcdn.ru/fb.do#frag", vkOKDefaultAPIBase},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := validatedVkOKAPIBase(tc.raw); got != tc.want {
				t.Errorf("validatedVkOKAPIBase(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestVkAccountDeviceID(t *testing.T) {
	a := vkAccountDeviceID("device-1", "hash-a")
	b := vkAccountDeviceID("device-1", "hash-a")
	if a != b {
		t.Errorf("device_id должен быть стабильным: %q != %q", a, b)
	}
	if c := vkAccountDeviceID("device-1", "hash-b"); c == a {
		t.Error("device_id должен зависеть от ссылки на звонок")
	}
	if d := vkAccountDeviceID("device-2", "hash-a"); d == a {
		t.Error("device_id должен зависеть от устройства")
	}
	if e := vkAccountDeviceID("", "hash-a"); e == "" {
		t.Error("device_id не должен быть пустым")
	}
}

func TestParseVkAccountTurnCredentials(t *testing.T) {
	t.Run("urls array", func(t *testing.T) {
		resp := map[string]interface{}{
			"turn_server": map[string]interface{}{
				"username":   "user",
				"credential": "pass",
				"urls": []interface{}{
					"turn:193.0.0.1:3478?transport=udp",
					"turns:193.0.0.2:5349?transport=tcp",
				},
			},
		}
		user, pass, addrs, err := parseVkAccountTurnCredentials(resp)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if user != "user" || pass != "pass" {
			t.Errorf("creds = %q/%q", user, pass)
		}
		want := []string{"193.0.0.1:3478", "193.0.0.2:5349"}
		if len(addrs) != len(want) {
			t.Fatalf("addrs = %v, want %v", addrs, want)
		}
		for i := range want {
			if addrs[i] != want[i] {
				t.Errorf("addrs[%d] = %q, want %q", i, addrs[i], want[i])
			}
		}
	})

	t.Run("string urls and password field", func(t *testing.T) {
		resp := map[string]interface{}{
			"turn_server": map[string]interface{}{
				"username": "user",
				"password": "pass",
				"urls":     "turn:193.0.0.3:3478",
			},
		}
		_, pass, addrs, err := parseVkAccountTurnCredentials(resp)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if pass != "pass" {
			t.Errorf("pass = %q", pass)
		}
		if len(addrs) != 1 || addrs[0] != "193.0.0.3:3478" {
			t.Errorf("addrs = %v", addrs)
		}
	})

	t.Run("url fallback", func(t *testing.T) {
		resp := map[string]interface{}{
			"turn_server": map[string]interface{}{
				"username":   "user",
				"credential": "pass",
				"url":        "turn:193.0.0.4:3478",
			},
		}
		_, _, addrs, err := parseVkAccountTurnCredentials(resp)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(addrs) != 1 || addrs[0] != "193.0.0.4:3478" {
			t.Errorf("addrs = %v", addrs)
		}
	})

	t.Run("missing fields", func(t *testing.T) {
		for name, resp := range map[string]map[string]interface{}{
			"no turn_server": {},
			"no username":    {"turn_server": map[string]interface{}{"credential": "pass", "urls": []interface{}{"turn:a:1"}}},
			"no credential":  {"turn_server": map[string]interface{}{"username": "u", "urls": []interface{}{"turn:a:1"}}},
			"no urls":        {"turn_server": map[string]interface{}{"username": "u", "credential": "p"}},
			"empty urls":     {"turn_server": map[string]interface{}{"username": "u", "credential": "p", "urls": []interface{}{}}},
		} {
			if _, _, _, err := parseVkAccountTurnCredentials(resp); err == nil {
				t.Errorf("%s: expected error", name)
			}
		}
	})
}

func TestIsVkTokenAPIError(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{&vkCallsVKAPIError{Code: 5, Message: "User authorization failed"}, true},
		{&vkCallsVKAPIError{Code: 4}, true},
		{&vkCallsVKAPIError{Code: 27}, true},
		{&vkCallsVKAPIError{Code: 28}, true},
		{&vkCallsVKAPIError{Code: 6}, false},
		{&vkCallsVKAPIError{Code: 14}, false},
		{errors.New("network"), false},
		{nil, false},
	}
	for _, tc := range cases {
		if got := isVkTokenAPIError(tc.err); got != tc.want {
			t.Errorf("isVkTokenAPIError(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

func TestVkAuthFatalErrorDetection(t *testing.T) {
	fatal := newVkAuthFatalError(VkAuthErrAccountRequired, "нет входа")
	if !IsVkAuthFatalError(fatal) {
		t.Error("fatal error must be detected")
	}
	wrapped := fmt.Errorf("creds: %w", fatal)
	if !IsVkAuthFatalError(wrapped) {
		t.Error("wrapped fatal error must be detected")
	}
	if IsVkAuthFatalError(errors.New("temporary")) {
		t.Error("plain error must not be fatal")
	}
	got, ok := asVkAuthFatalError(wrapped)
	if !ok || got.Kind != VkAuthErrAccountRequired {
		t.Errorf("unexpected fatal kind: %v", got)
	}
}

func TestVkAccountOKError(t *testing.T) {
	cases := []struct {
		name     string
		resp     map[string]interface{}
		wantErr  bool
		wantCall bool
	}{
		{"no error", map[string]interface{}{"turn_server": map[string]interface{}{}}, false, false},
		{"zero code", map[string]interface{}{"error_code": float64(0)}, false, false},
		{"call ended", map[string]interface{}{"error_code": float64(951), "error_msg": "Call not found"}, true, true},
		{"legacy call code", map[string]interface{}{"error_code": float64(9008)}, true, true},
		{"other", map[string]interface{}{"error_code": float64(1), "error_msg": "oops"}, true, false},
		{"nested error", map[string]interface{}{"error": map[string]interface{}{"error_code": float64(7), "error_msg": "denied"}}, true, false},
		{"nested call ended", map[string]interface{}{"error": map[string]interface{}{"error_code": float64(954), "error_msg": "Call not found"}}, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := vkAccountOKError(tc.resp)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			_, isCall := asCallUnavailableError(err)
			if isCall != tc.wantCall {
				t.Errorf("call unavailable = %v, want %v", isCall, tc.wantCall)
			}
		})
	}
}

func TestNormalizeVKAuthMode(t *testing.T) {
	cases := map[string]string{
		"":          "account",
		"Account":   "account",
		"vkcalls":   "vkcalls",
		" VKCALLS ": "vkcalls",
		"legacy":    "legacy",
		"unknown":   "account",
	}
	for in, want := range cases {
		if got := normalizeVKAuthMode(in); got != want {
			t.Errorf("normalizeVKAuthMode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestScrubVkSecrets(t *testing.T) {
	token := "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF"
	input := "auth_token=" + token + "&session_key=" + token
	got := scrubVkSecrets(input)
	if strings.Contains(got, token) {
		t.Errorf("токен не вычищен: %s", got)
	}
	if !strings.Contains(got, "<…>") {
		t.Errorf("ожидалась замена секрета: %s", got)
	}
	// Короткие технические строки не трогаем.
	if short := scrubVkSecrets("error_code=951"); short != "error_code=951" {
		t.Errorf("короткая строка изменена: %q", short)
	}
}
