package ai

import (
	"errors"
	"net/url"
	"strings"

	"lumina-imagehost/internal/config"
)

// Settings are stored server-side. Use Public when returning them to a client.
type Settings struct {
	Enabled bool   `json:"enabled"`
	APIBase string `json:"api_base"`
	APIKey  string `json:"api_key"`
	Model   string `json:"model"`
}

type SettingsUpdate struct {
	Enabled     *bool   `json:"enabled"`
	APIBase     *string `json:"api_base"`
	APIKey      *string `json:"api_key"`
	Model       *string `json:"model"`
	ClearAPIKey bool    `json:"clear_api_key"`
}

type PublicSettings struct {
	Enabled   bool   `json:"enabled"`
	APIBase   string `json:"api_base"`
	Model     string `json:"model"`
	APIKeySet bool   `json:"api_key_set"`
}

func DefaultSettings(cfg *config.Config) Settings {
	return Settings{Enabled: cfg.AIAPIKey != "", APIBase: cfg.AIAPIBase, APIKey: cfg.AIAPIKey, Model: cfg.AIModel}
}

func (s Settings) Public() PublicSettings {
	return PublicSettings{Enabled: s.Enabled, APIBase: s.APIBase, Model: s.Model, APIKeySet: s.APIKey != ""}
}

// Apply preserves a stored/environment key when the password field is blank.
func (s Settings) Apply(update SettingsUpdate) (Settings, error) {
	if update.Enabled != nil {
		s.Enabled = *update.Enabled
	}
	if update.APIBase != nil {
		s.APIBase = strings.TrimRight(strings.TrimSpace(*update.APIBase), "/")
	}
	if update.Model != nil {
		s.Model = strings.TrimSpace(*update.Model)
	}
	if update.ClearAPIKey {
		s.APIKey = ""
	} else if update.APIKey != nil && strings.TrimSpace(*update.APIKey) != "" {
		s.APIKey = strings.TrimSpace(*update.APIKey)
	}
	u, err := url.Parse(s.APIBase)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(s.APIBase) > 2048 {
		return Settings{}, errors.New("接口地址需为有效的 HTTP/HTTPS 地址，不能包含账号、查询参数或片段")
	}
	if s.Model == "" || len(s.Model) > 256 {
		return Settings{}, errors.New("请输入模型名称（最多 256 字符）")
	}
	if len(s.APIKey) > 4096 || strings.ContainsAny(s.APIKey, "\r\n") {
		return Settings{}, errors.New("密钥格式不正确")
	}
	return s, nil
}
