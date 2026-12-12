package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	neturl "net/url"
	"regexp"
	"strings"

	fhttp "github.com/bogdanfinn/fhttp"
	tlsclient "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"
	"github.com/google/uuid"
)

// ═══════════════════════════════════════════════════
// VK ACCOUNT AUTH — режим «Через аккаунт ВК»
//
// С декабря 2026 VK отключил анонимные входы в звонки, поэтому TURN-креды
// теперь берутся от имени реального аккаунта пользователя:
//
//	cookies/токен сессии ──► access_token аккаунта
//	  ──► messages.getCallToken ──► OK auth.anonymLogin (session_data v3)
//	  ──► vchat.joinConversationByLink ──► turn_server
//
// Порт qWDTT (go_client/vk_account.go + VkApiJoin.kt) и FOCSQ
// (backend/vk_js_calls.rs). В PWDTT access_token один раз получается в WebView
// (OAuth implicit, как в qWDTT: VkAuthWebViewManager.oauthTokenStartUrl) и
// хранится в ~/.config/pwdtt/vk_token.json; дальше всё делается в Go.
// ═══════════════════════════════════════════════════

const (
	// vkAccountAPIVersion — версия VK API, как в qWDTT VkApiJoin.
	vkAccountAPIVersion = "5.275"
	// vkAccountClientID — веб-клиент VK, для которого доступен web-токен.
	vkAccountClientID = "6287487"
	// vkAccountOAuthBaseURL / Redirect — implicit flow (response_type=token).
	vkAccountOAuthBaseURL  = "https://oauth.vk.ru/authorize"
	vkAccountOAuthRedirect = "https://oauth.vk.ru/blank.html"
	// vkOKApplicationKey — публичный ключ OK Calls SDK.
	vkOKApplicationKey = "CGMMEJLGDIHBABABA"
	// vkOKDefaultAPIBase — дефолтный адрес OK Calls API.
	vkOKDefaultAPIBase = "https://calls.okcdn.ru/fb.do"
	// vkAccountHTTPTimeout — таймаут запросов к VK/OK.
	vkAccountHTTPTimeout = 20
	// vkAccountMaxResponseBytes — защита от гигантских ответов.
	vkAccountMaxResponseBytes = 512 * 1024
)

// Виды фатальных ошибок авторизации: повторять их бессмысленно, нужен вход.
const (
	VkAuthErrAccountRequired = "VK_ACCOUNT_REQUIRED"
	VkAuthErrTokenInvalid    = "VK_TOKEN_INVALID"
)

// ErrVkTokenInvalid — токен аккаунта недействителен (истёк/отозван).
var ErrVkTokenInvalid = errors.New("VK access token is invalid")

// VkAccount — данные аккаунта VK.
type VkAccount struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// VkAuthFatalError — ошибка авторизации, которую нельзя исправить ретраями:
// нужен повторный вход в аккаунт VK.
type VkAuthFatalError struct {
	Kind string
	Err  error
}

func (e *VkAuthFatalError) Error() string {
	if e == nil {
		return "VK auth failed"
	}
	msg := "ошибка авторизации VK"
	switch e.Kind {
	case VkAuthErrAccountRequired:
		msg = "требуется вход в аккаунт ВК"
	case VkAuthErrTokenInvalid:
		msg = "токен аккаунта ВК недействителен"
	}
	if e.Err != nil {
		return msg + ": " + e.Err.Error()
	}
	return msg
}

func (e *VkAuthFatalError) Unwrap() error {
	if e == nil {
		return nil
	}
	if e.Err != nil {
		return e.Err
	}
	return nil
}

func newVkAuthFatalError(kind, format string, args ...any) *VkAuthFatalError {
	return &VkAuthFatalError{Kind: kind, Err: fmt.Errorf(format, args...)}
}

// asVkAuthFatalError достаёт фатальную ошибку авторизации из цепочки.
func asVkAuthFatalError(err error) (*VkAuthFatalError, bool) {
	var fatal *VkAuthFatalError
	if errors.As(err, &fatal) {
		return fatal, true
	}
	return nil, false
}

// IsVkAuthFatalError сообщает, нужно ли прекращать подключение и просить вход.
func IsVkAuthFatalError(err error) bool {
	_, ok := asVkAuthFatalError(err)
	return ok
}

// VkOAuthAuthorizeURL собирает URL implicit-flow OAuth для входа в аккаунт.
// Формат повторяет qWDTT (VkCallHashGenerator.buildAuthorizeUrl /
// VkAuthWebViewManager.oauthTokenStartUrl): client_id=6287487, scope=messages,
// redirect на blank.html, токен приходит во фрагменте.
func VkOAuthAuthorizeURL(state string) string {
	state = strings.TrimSpace(state)
	if state == "" {
		state = "pwdtt"
	}
	q := neturl.Values{}
	q.Set("client_id", vkAccountClientID)
	q.Set("display", "page")
	q.Set("redirect_uri", vkAccountOAuthRedirect)
	q.Set("response_type", "token")
	q.Set("scope", "messages")
	q.Set("state", state)
	q.Set("revoke", "1")
	q.Set("v", "5.199")
	return vkAccountOAuthBaseURL + "?" + q.Encode()
}

// ExtractVkAccessToken достаёт access_token из URL, на который VK редиректит
// после успешного входа (фрагмент `#access_token=...&expires_in=...`).
// Экспортируется для backend и тестов.
func ExtractVkAccessToken(rawURL string) (token string, params map[string]string) {
	params = map[string]string{}
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return "", params
	}
	part := rawURL
	if i := strings.Index(part, "#"); i >= 0 {
		part = part[i+1:]
	} else if i := strings.Index(part, "?"); i >= 0 {
		part = part[i+1:]
	} else {
		return "", params
	}
	for _, pair := range strings.Split(part, "&") {
		if pair == "" {
			continue
		}
		k, v, ok := strings.Cut(pair, "=")
		if !ok {
			continue
		}
		decoded, err := neturl.QueryUnescape(v)
		if err != nil {
			decoded = v
		}
		params[k] = decoded
	}
	return strings.TrimSpace(params["access_token"]), params
}

// ValidateVkAccessToken проверяет токен аккаунта запросом users.get и
// возвращает имя/ID пользователя. Используется после входа в WebView.
func ValidateVkAccessToken(ctx context.Context, accessToken string) (*VkAccount, error) {
	accessToken = strings.TrimSpace(accessToken)
	if accessToken == "" {
		return nil, ErrVkTokenInvalid
	}
	client, err := newVkAccountClient()
	if err != nil {
		return nil, fmt.Errorf("создание HTTP-клиента: %w", err)
	}
	form := neturl.Values{}
	form.Set("access_token", accessToken)
	form.Set("v", vkAccountAPIVersion)
	resp, err := vkAccountPostForm(ctx, client, "https://api.vk.ru/method/users.get", form, vkCallsProfile)
	if err != nil {
		return nil, fmt.Errorf("users.get: %w", err)
	}
	if apiErr := vkCallsAPIError(resp); apiErr != nil {
		if isVkTokenAPIError(apiErr) {
			return nil, fmt.Errorf("%w: %v", ErrVkTokenInvalid, apiErr)
		}
		return nil, fmt.Errorf("users.get: %w", apiErr)
	}
	arr, ok := resp["response"].([]interface{})
	if !ok || len(arr) == 0 {
		return nil, fmt.Errorf("users.get: пустой ответ")
	}
	user, ok := arr[0].(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("users.get: неожиданный формат ответа")
	}
	id := int64(0)
	if raw, ok := user["id"].(float64); ok {
		id = int64(raw)
	}
	name := strings.TrimSpace(strings.TrimSpace(stringValue(user["first_name"])) + " " + strings.TrimSpace(stringValue(user["last_name"])))
	if id <= 0 {
		return nil, fmt.Errorf("users.get: нет id пользователя")
	}
	return &VkAccount{ID: id, Name: name}, nil
}

// getVKCredsViaAccountPath получает TURN-креды от имени аккаунта VK.
func getVKCredsViaAccountPath(ctx context.Context, link string, streamID int) (string, string, []string, error) {
	accessToken := getVkAccessToken()
	if accessToken == "" {
		return "", "", nil, newVkAuthFatalError(VkAuthErrAccountRequired, "вход в аккаунт VK не выполнен")
	}

	client, err := newVkAccountClient()
	if err != nil {
		return "", "", nil, newVKCallsFailure("setup", vkCallsFailureSetup, fmt.Errorf("создание HTTP-клиента: %w", err))
	}

	log.Printf("[STREAM %d] [VK Account] Вход по токену аккаунта (TLS=Chrome_146)", streamID)

	// ── Шаг 1: messages.getCallToken — токен звонков по токену аккаунта ──
	const stepGetCallToken = "step1 messages.getCallToken"
	form := neturl.Values{}
	form.Set("env", "production")
	form.Set("access_token", accessToken)
	form.Set("v", vkAccountAPIVersion)
	form.Set("client_id", vkAccountClientID)
	resp, err := vkAccountPostForm(ctx, client, "https://api.vk.ru/method/messages.getCallToken", form, vkCallsProfile)
	if err != nil {
		return "", "", nil, newVKCallsFailure(stepGetCallToken, vkCallsFailureNetwork, err)
	}
	if apiErr := vkCallsAPIError(resp); apiErr != nil {
		if isVkTokenAPIError(apiErr) {
			log.Printf("[STREAM %d] [VK Account] Токен аккаунта VK недействителен: %v", streamID, apiErr)
			return "", "", nil, newVkAuthFatalError(VkAuthErrTokenInvalid, "%v", apiErr)
		}
		return "", "", nil, newVKCallsFailure(stepGetCallToken, vkCallsAPIErrorKind(apiErr), apiErr)
	}
	callToken, ok := vkJSONString(resp, "response", "token")
	if !ok || callToken == "" {
		return "", "", nil, newVKCallsFailure(stepGetCallToken, vkCallsFailureParse, fmt.Errorf("нет response.token (resp: %s)", scrubVkSecrets(truncateVKCallsResp(resp))))
	}
	apiBase := vkOKDefaultAPIBase
	if raw, ok := vkJSONString(resp, "response", "api_base_url"); ok && raw != "" {
		apiBase = validatedVkOKAPIBase(raw)
	}
	log.Printf("[STREAM %d] [VK Account] Шаг 1 OK, calls API: %s", streamID, apiBase)

	// ── Шаг 2: OK auth.anonymLogin с auth_token (session_data v3) ──
	deviceID := vkAccountDeviceID(getActiveDeviceID(), link)
	sessionData, err := json.Marshal(map[string]interface{}{
		"auth_token":     callToken,
		"version":        3,
		"device_id":      deviceID,
		"client_version": "1.0.1",
	})
	if err != nil {
		return "", "", nil, newVKCallsFailure("step2 auth.anonymLogin", vkCallsFailureSetup, fmt.Errorf("session_data: %w", err))
	}
	const stepOKSession = "step2 auth.anonymLogin"
	form = neturl.Values{}
	form.Set("session_data", string(sessionData))
	form.Set("device_id", deviceID)
	form.Set("verification_supported", "true")
	form.Set("verification_supported_v", "1")
	form.Set("client", "test")
	form.Set("gen_token", "true")
	form.Set("method", "auth.anonymLogin")
	form.Set("format", "JSON")
	form.Set("application_key", vkOKApplicationKey)
	resp, err = vkAccountPostForm(ctx, client, apiBase, form, vkCallsProfile)
	if err != nil {
		return "", "", nil, newVKCallsFailure(stepOKSession, vkCallsFailureNetwork, err)
	}
	if okErr := vkAccountOKError(resp); okErr != nil {
		return "", "", nil, newVKCallsFailure(stepOKSession, vkCallsFailureOKCDN, fmt.Errorf("%w (resp: %s)", okErr, scrubVkSecrets(truncateVKCallsResp(resp))))
	}
	sessionKey, ok := vkJSONString(resp, "session_key")
	if !ok || sessionKey == "" {
		return "", "", nil, newVKCallsFailure(stepOKSession, vkCallsFailureParse, fmt.Errorf("нет session_key (resp: %s)", scrubVkSecrets(truncateVKCallsResp(resp))))
	}
	log.Printf("[STREAM %d] [VK Account] Шаг 2 OK, OK session_key (%d симв.)", streamID, len(sessionKey))

	// ── Шаг 3: vchat.joinConversationByLink — TURN-креды для ссылки ──
	const stepJoin = "step3 vchat.joinConversationByLink"
	form = neturl.Values{}
	form.Set("joinLink", link)
	form.Set("isVideo", "false")
	form.Set("protocolVersion", "5")
	form.Set("capabilities", "2F7F")
	form.Set("method", "vchat.joinConversationByLink")
	form.Set("format", "JSON")
	form.Set("application_key", vkOKApplicationKey)
	form.Set("session_key", sessionKey)
	resp, err = vkAccountPostForm(ctx, client, apiBase, form, vkCallsProfile)
	if err != nil {
		return "", "", nil, newVKCallsFailure(stepJoin, vkCallsFailureNetwork, err)
	}
	if okErr := vkAccountOKError(resp); okErr != nil {
		if callErr, ok := asCallUnavailableError(okErr); ok {
			log.Printf("[STREAM %d] [VK Account] Звонок недоступен: %v", streamID, callErr)
			return "", "", nil, callErr
		}
		return "", "", nil, newVKCallsFailure(stepJoin, vkCallsFailureOKCDN, fmt.Errorf("%w (resp: %s)", okErr, scrubVkSecrets(truncateVKCallsResp(resp))))
	}
	user, pass, addrs, err := parseVkAccountTurnCredentials(resp)
	if err != nil {
		return "", "", nil, newVKCallsFailure(stepJoin, vkCallsFailureParse, err)
	}
	log.Printf("[STREAM %d] [VK Account] Шаг 3 OK, TURN-адресов: %d", streamID, len(addrs))
	return user, pass, addrs, nil
}

// parseVkAccountTurnCredentials разбирает turn_server из ответа OK CDN.
func parseVkAccountTurnCredentials(resp map[string]interface{}) (string, string, []string, error) {
	turnRaw, ok := resp["turn_server"].(map[string]interface{})
	if !ok {
		return "", "", nil, fmt.Errorf("нет turn_server (resp: %s)", scrubVkSecrets(truncateVKCallsResp(resp)))
	}
	user, _ := turnRaw["username"].(string)
	pass, _ := turnRaw["credential"].(string)
	if pass == "" {
		pass, _ = turnRaw["password"].(string)
	}
	if user == "" {
		return "", "", nil, fmt.Errorf("нет turn_server.username")
	}
	if pass == "" {
		return "", "", nil, fmt.Errorf("нет turn_server.credential")
	}

	var rawURLs []string
	switch urls := turnRaw["urls"].(type) {
	case []interface{}:
		for _, u := range urls {
			if s, ok := u.(string); ok && strings.TrimSpace(s) != "" {
				rawURLs = append(rawURLs, s)
			}
		}
	case string:
		if strings.TrimSpace(urls) != "" {
			rawURLs = append(rawURLs, urls)
		}
	}
	if single, ok := turnRaw["url"].(string); ok && strings.TrimSpace(single) != "" {
		rawURLs = append(rawURLs, single)
	}

	addrs := make([]string, 0, len(rawURLs))
	for _, raw := range rawURLs {
		clean := strings.Split(strings.TrimSpace(raw), "?")[0]
		addr := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(clean, "turn:"), "turns:"), "TURN:")
		addr = strings.TrimPrefix(addr, "TURNS:")
		if addr == "" {
			continue
		}
		addrs = append(addrs, addr)
	}
	if len(addrs) == 0 {
		return "", "", nil, fmt.Errorf("пустой список TURN-адресов")
	}
	return user, pass, addrs, nil
}

// isVkTokenAPIError определяет ошибки «токен протух/отозван/невалиден».
func isVkTokenAPIError(err error) bool {
	var vkErr *vkCallsVKAPIError
	if errors.As(err, &vkErr) {
		switch vkErr.Code {
		case 4, 5, 27, 28:
			return true
		}
	}
	return false
}

// vkAccountOKError разбирает плоский ответ OK CDN и маппит фатальные ошибки
// звонка (951/954/9000-9999) в CallUnavailableError.
func vkAccountOKError(resp map[string]interface{}) error {
	code := vkErrorCode(resp["error_code"])
	msg, _ := resp["error_msg"].(string)
	if code == 0 {
		// OK иногда отдаёт ошибку вложенным объектом, как VK API.
		if errObj, hasErr := resp["error"].(map[string]interface{}); hasErr {
			code = vkErrorCode(errObj["error_code"])
			msg, _ = errObj["error_msg"].(string)
			if msg == "" {
				msg, _ = errObj["message"].(string)
			}
		}
	}
	if code == 0 {
		return nil
	}
	if isFatalVKCallCode(code) {
		return &CallUnavailableError{Code: code, Message: msg}
	}
	return &vkCallsOKAPIError{Code: code, Message: msg}
}

func isFatalVKCallCode(code int) bool {
	return code == 951 || code == 954 || (code >= 9000 && code <= 9999)
}

// vkAccountDeviceID — постоянный device_id на пару «устройство + звонок»
// (аналог qWDTT VkApiJoin.deviceId): при обновлении кредов VK видит то же
// устройство, а не новое каждые 10 минут.
func vkAccountDeviceID(deviceID, link string) string {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		deviceID = "unknown"
	}
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("pwdtt:"+deviceID+":"+link)).String()
}

// validatedVkOKAPIBase проверяет api_base_url из ответа VK: хост должен
// принадлежать OK Calls, иначе используется дефолтный адрес.
func validatedVkOKAPIBase(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return vkOKDefaultAPIBase
	}
	u, err := neturl.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Fragment != "" || u.RawQuery != "" {
		log.Printf("[VK Account] Небезопасный api_base_url %q, использую %s", raw, vkOKDefaultAPIBase)
		return vkOKDefaultAPIBase
	}
	host := strings.ToLower(u.Hostname())
	allowed := host == "okcdn.ru" || strings.HasSuffix(host, ".okcdn.ru") || host == "api.ok.ru" || strings.HasSuffix(host, ".ok.ru")
	if !allowed {
		log.Printf("[VK Account] Неизвестный host api_base_url %q, использую %s", host, vkOKDefaultAPIBase)
		return vkOKDefaultAPIBase
	}
	switch u.Path {
	case "", "/", "/fb.do":
	default:
		log.Printf("[VK Account] Неизвестный path api_base_url %q, использую %s", u.Path, vkOKDefaultAPIBase)
		return vkOKDefaultAPIBase
	}
	return "https://" + u.Host + "/fb.do"
}

// newVkAccountClient создаёт TLS-клиент с браузерным отпечатком Chrome.
func newVkAccountClient() (tlsclient.HttpClient, error) {
	return tlsclient.NewHttpClient(tlsclient.NewNoopLogger(),
		tlsclient.WithTimeoutSeconds(vkAccountHTTPTimeout),
		tlsclient.WithClientProfile(profiles.Chrome_146),
		tlsclient.WithCookieJar(tlsclient.NewCookieJar()),
	)
}

// vkAccountPostForm выполняет POST application/x-www-form-urlencoded с
// браузерными заголовками и возвращает разобранный JSON-ответ.
func vkAccountPostForm(ctx context.Context, client tlsclient.HttpClient, endpoint string, form neturl.Values, profile Profile) (map[string]interface{}, error) {
	req, err := fhttp.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("создание запроса: %w", err)
	}
	req.Header.Set("User-Agent", profile.UserAgent)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "ru-RU,ru;q=0.9,en-US;q=0.8,en;q=0.7")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://vk.ru")
	req.Header.Set("Referer", "https://vk.ru/")
	if strings.Contains(endpoint, "api.vk.ru") {
		req.Header.Set("Sec-Fetch-Site", "same-site")
	} else {
		req.Header.Set("Sec-Fetch-Site", "cross-site")
	}
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("Sec-Fetch-Dest", "empty")
	if profile.SecChUa != "" {
		req.Header.Set("sec-ch-ua", profile.SecChUa)
		req.Header.Set("sec-ch-ua-mobile", profile.SecChUaMobile)
		req.Header.Set("sec-ch-ua-platform", profile.SecChUaPlatform)
	}

	httpResp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := httpResp.Body.Close(); closeErr != nil {
			log.Printf("close response body: %s", closeErr)
		}
	}()

	body, err := io.ReadAll(io.LimitReader(httpResp.Body, vkAccountMaxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("чтение ответа: %w", err)
	}
	if len(body) > vkAccountMaxResponseBytes {
		return nil, fmt.Errorf("слишком большой ответ (%d байт)", len(body))
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("разбор JSON: %w (body: %s)", err, scrubVkSecrets(truncateVKCallsLog(string(body), 200)))
	}
	return resp, nil
}

// vkLongSecretRe вырезает длинные токеноподобные строки из ответов: OK CDN
// иногда возвращает присланный session_data в тексте ошибки, и токен аккаунта
// не должен попасть в лог (логи уходят в диагностические отчёты).
var vkLongSecretRe = regexp.MustCompile(`[A-Za-z0-9_$\-]{32,}`)

// scrubVkSecrets вырезает токены/сессии из строк, которые попадают в лог.
func scrubVkSecrets(s string) string {
	return vkLongSecretRe.ReplaceAllString(s, "<…>")
}

// vkJSONString достаёт строковое поле по пути ключей.
func vkJSONString(resp map[string]interface{}, keys ...string) (string, bool) {
	var cur interface{} = resp
	for _, k := range keys {
		m, ok := cur.(map[string]interface{})
		if !ok {
			return "", false
		}
		cur = m[k]
	}
	s, ok := cur.(string)
	return s, ok
}

// stringValue безопасно приводит interface{} к строке.
func stringValue(v interface{}) string {
	s, _ := v.(string)
	return s
}
