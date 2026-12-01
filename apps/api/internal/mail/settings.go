package mail

import (
	"errors"
	"net"
	netmail "net/mail"
	"strings"

	"lumina-imagehost/internal/config"
)

type Settings struct {
	Enabled    bool   `json:"enabled"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	Encryption string `json:"encryption"`
	Username   string `json:"username"`
	Password   string `json:"password"`
	From       string `json:"from"`
}

type SettingsUpdate struct {
	Enabled       *bool   `json:"enabled"`
	Host          *string `json:"host"`
	Port          *int    `json:"port"`
	Encryption    *string `json:"encryption"`
	Username      *string `json:"username"`
	Password      *string `json:"password"`
	From          *string `json:"from"`
	ClearPassword bool    `json:"clear_password"`
}

type PublicSettings struct {
	Enabled     bool   `json:"enabled"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Encryption  string `json:"encryption"`
	Username    string `json:"username"`
	From        string `json:"from"`
	PasswordSet bool   `json:"password_set"`
}

func DefaultSettings(cfg *config.Config) Settings {
	return Settings{
		Enabled: strings.TrimSpace(cfg.SMTPHost) != "", Host: cfg.SMTPHost,
		Port: cfg.SMTPPort, Encryption: "auto", Username: cfg.SMTPUser,
		Password: cfg.SMTPPass, From: cfg.SMTPFrom,
	}
}

func (s Settings) Public() PublicSettings {
	return PublicSettings{Enabled: s.Enabled, Host: s.Host, Port: s.Port,
		Encryption: s.Encryption, Username: s.Username, From: s.From, PasswordSet: s.Password != ""}
}

func (s Settings) Sender() string {
	if s.From != "" {
		return s.From
	}
	return s.Username
}

// ValidateAddress accepts a single mailbox, not display names or header input.
func ValidateAddress(address string) error {
	parsed, err := netmail.ParseAddress(address)
	if err != nil || parsed.Address != address || !strings.Contains(address, "@") || strings.ContainsAny(address, "\r\n") || len(address) > 254 {
		return errors.New("请输入有效的单个邮箱地址")
	}
	return nil
}

func (s Settings) Apply(u SettingsUpdate) (Settings, error) {
	if u.Enabled != nil {
		s.Enabled = *u.Enabled
	}
	if u.Host != nil {
		s.Host = strings.TrimSpace(*u.Host)
	}
	if u.Port != nil {
		s.Port = *u.Port
	}
	if u.Encryption != nil {
		s.Encryption = strings.TrimSpace(*u.Encryption)
	}
	if u.Username != nil {
		s.Username = strings.TrimSpace(*u.Username)
	}
	if u.From != nil {
		s.From = strings.TrimSpace(*u.From)
	}
	if u.ClearPassword {
		s.Password = ""
	} else if u.Password != nil && *u.Password != "" {
		s.Password = *u.Password
	}
	if s.Port < 1 || s.Port > 65535 {
		return Settings{}, errors.New("SMTP 端口应在 1–65535 之间")
	}
	switch s.Encryption {
	case "auto", "tls", "starttls", "none":
	default:
		return Settings{}, errors.New("不支持的 SMTP 加密方式")
	}
	if len(s.Host) > 253 || strings.ContainsAny(s.Host, "/\\@?# \t\r\n") || (strings.Contains(s.Host, ":") && net.ParseIP(s.Host) == nil) {
		return Settings{}, errors.New("SMTP 服务器只需填写主机名或 IP，不要包含协议、端口或路径")
	}
	if len(s.Username) > 320 || len(s.Password) > 4096 || strings.ContainsAny(s.Username+s.Password, "\x00\r\n") {
		return Settings{}, errors.New("SMTP 账号或密码格式不正确")
	}
	if s.From != "" {
		if err := ValidateAddress(s.From); err != nil {
			return Settings{}, errors.New("发件人邮箱格式不正确")
		}
	}
	if s.Enabled {
		if s.Host == "" {
			return Settings{}, errors.New("请填写 SMTP 服务器")
		}
		if err := ValidateAddress(s.Sender()); err != nil {
			return Settings{}, errors.New("请填写有效的发件人邮箱；留空时使用 SMTP 账号邮箱")
		}
		if s.Encryption == "none" && s.Username != "" {
			return Settings{}, errors.New("使用账号认证时请选择 TLS 或 STARTTLS，不能通过未加密连接发送密码")
		}
	}
	return s, nil
}
