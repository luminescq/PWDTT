package backend

// ConnectParams — параметры подключения из frontend.
type ConnectParams struct {
	PeerAddr    string   `json:"peerAddr"`              // адрес:порт сервера
	Password    string   `json:"password"`              // пароль подключения
	Hashes      []string `json:"hashes"`                // хеши VK
	DeviceID    string   `json:"deviceId,omitempty"`    // ID устройства
	Workers     int      `json:"workers,omitempty"`     // воркеры (кратно 9)
	CaptchaMode string   `json:"captchaMode,omitempty"` // auto/rjs/wv
	ObfsMode    string   `json:"obfsMode,omitempty"`    // audio/video
	Fingerprint string   `json:"fingerprint,omitempty"` // chrome/android/ios/safari/firefox
	TurnTCP     bool     `json:"turnTcp,omitempty"`     // использовать TCP транспорт
	VkAuthMode  string   `json:"vkAuthMode,omitempty"`  // account/vkcalls/legacy
	// AccountWorkersPerHash — потоков на одну ссылку в режиме аккаунта VK
	// (1..10; 0 = значение по умолчанию 8). У VK квота 10 relay на ссылку.
	AccountWorkersPerHash int `json:"accountWorkersPerHash,omitempty"`
	// InboundMode — что поднимать локально: "wg" (системный WireGuard, root)
	// или "socks" (локальный SOCKS5 + userspace WireGuard, без root).
	InboundMode string `json:"inboundMode,omitempty"`
	// SocksListen — адрес локального SOCKS5 (по умолчанию 127.0.0.1:1080).
	SocksListen string `json:"socksListen,omitempty"`
	// SocksUser/SocksPass — необязательная авторизация SOCKS5 (RFC 1929).
	SocksUser string `json:"socksUser,omitempty"`
	SocksPass string `json:"socksPass,omitempty"`
}

// ProfileData — данные сервера, хранятся в ~/.config/pwdtt/servers/<name>.json.
type ProfileData struct {
	PeerAddr string   `json:"peer"`              // адрес:порт VPS сервера
	Password string   `json:"password"`          // пароль подключения
	Hashes   []string `json:"hashes"`            // хеши VK-звонков
	Workers  int      `json:"workers,omitempty"` // воркеры (кратно 9)
	Listen   string   `json:"listen"`            // локальный адрес (по умолчанию 127.0.0.1:9000)
	TurnHost string   `json:"turn"`              // переопределение IP TURN
	TurnPort string   `json:"port"`              // переопределение порта TURN
	DeviceID string   `json:"device_id"`         // уникальный ID устройства
	TurnTCP  bool     `json:"turn_tcp"`          // использовать TCP транспорт
	// AccountWorkersPerHash — потоков на одну ссылку в режиме аккаунта ВК
	// (1..10; 0 = значение по умолчанию 8).
	AccountWorkersPerHash int `json:"account_workers_per_hash,omitempty"`
}

// AppSettings — настройки приложения, хранятся в ~/.config/pwdtt/config.json.
type AppSettings struct {
	AutoStart    bool   `json:"autoStart"`    // автозапуск при старте системы
	ObfsMode     string `json:"obfsMode"`     // audio/video
	ObfsAccepted bool   `json:"obfsAccepted"` // пользователь принял предупреждение об обфускации
	TurnTCP      bool   `json:"turnTcp"`      // использовать TCP транспорт
	VkAuthMode   string `json:"vkAuthMode"`   // account/vkcalls/legacy
	InboundMode  string `json:"inboundMode"`  // wg/socks
	SocksListen  string `json:"socksListen"`  // адрес локального SOCKS5
}

// VkToken — сохранённый access_token аккаунта ВК (~/.config/pwdtt/vk_token.json).
type VkToken struct {
	AccessToken string `json:"access_token"`
	UserID      int64  `json:"user_id,omitempty"`
	Name        string `json:"name,omitempty"`
	SavedAt     int64  `json:"saved_at,omitempty"`
}

// VkAccountStatus — состояние входа в аккаунт ВК (для UI).
type VkAccountStatus struct {
	Authorized bool   `json:"authorized"`
	UserID     int64  `json:"userId,omitempty"`
	Name       string `json:"name,omitempty"`
	Mode       string `json:"mode"` // account/vkcalls/legacy
}
