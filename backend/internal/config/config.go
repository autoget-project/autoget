package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/goccy/go-yaml"

	dlconfig "github.com/autoget-project/autoget/backend/downloaders/config"
	"github.com/autoget-project/autoget/backend/indexers/mteam"
	"github.com/autoget-project/autoget/backend/indexers/nyaa"
	"github.com/autoget-project/autoget/backend/internal/auth"
	"github.com/autoget-project/autoget/backend/internal/notify/telegram"
)

// DefaultDeletedRetentionDays is used when deleted_retention_days is unset.
const DefaultDeletedRetentionDays = 30

type Config struct {
	Port             string `yaml:"port"`
	ProxyURL         string `yaml:"proxy_url"`
	PgDSN            string `yaml:"pg_dsn"`
	OrganizerService string `yaml:"organizer_service"`

	// DeletedRetentionDays is how long rows marked deleted are kept before they
	// are purged. 0 means DefaultDeletedRetentionDays; a negative value disables purging.
	DeletedRetentionDays int `yaml:"deleted_retention_days"`

	Telegram *telegram.Config `yaml:"telegram"`

	Auth *auth.Config `yaml:"auth"`

	MTeam   *mteam.Config `yaml:"mteam"`
	Nyaa    *nyaa.Config  `yaml:"nyaa"`
	Sukebei *nyaa.Config  `yaml:"sukebei"`

	Downloaders map[string]*dlconfig.DownloaderConfig `yaml:"downloaders"`
}

func ReadConfig(path string) (*Config, error) {
	config := &Config{}

	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(b, config); err != nil {
		return nil, err
	}
	if err := config.applyEnvOverrides(); err != nil {
		return nil, err
	}

	if config.Port == "" {
		config.Port = "8080"
	}
	if config.DeletedRetentionDays == 0 {
		config.DeletedRetentionDays = DefaultDeletedRetentionDays
	}

	if config.Nyaa != nil {
		config.Nyaa.SetProxyURL(config.ProxyURL)
	}
	if config.Sukebei != nil {
		config.Sukebei.SetProxyURL(config.ProxyURL)
	}

	if err := config.validate(); err != nil {
		return nil, err
	}

	return config, nil
}

// resolveSecretEnv reads a secret from env var name, falling back to name+"_FILE".
// The direct env var takes precedence over *_FILE. If the direct env var is
// empty and *_FILE is set (after trimming), the file content is read and
// trimmed; unreadable or empty files return an error.
func resolveSecretEnv(name string) (string, error) {
	if v := os.Getenv(name); v != "" {
		return v, nil
	}
	fileEnv := name + "_FILE"
	path := strings.TrimSpace(os.Getenv(fileEnv))
	if path == "" {
		return "", nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("failed to read %s (%s): %w", fileEnv, path, err)
	}
	val := strings.TrimSpace(string(data))
	if val == "" {
		return "", fmt.Errorf("%s (%s) is empty", fileEnv, path)
	}
	return val, nil
}

func (c *Config) applyEnvOverrides() error {
	pgDSN, err := resolveSecretEnv("PG_DSN")
	if err != nil {
		return err
	}
	if pgDSN != "" {
		c.PgDSN = pgDSN
	}

	if c.Auth != nil && !c.Auth.Disabled {
		clientSecret, err := resolveSecretEnv("AUTH_CLIENT_SECRET")
		if err != nil {
			return err
		}
		if clientSecret != "" {
			c.Auth.ClientSecret = clientSecret
		}
	}

	telegramToken, err := resolveSecretEnv("TELEGRAM_TOKEN")
	if err != nil {
		return err
	}
	if telegramToken != "" {
		if c.Telegram == nil {
			c.Telegram = &telegram.Config{}
		}
		c.Telegram.Token = telegramToken
	}

	if c.MTeam != nil {
		mteamAPIKey, err := resolveSecretEnv("MTEAM_API_KEY")
		if err != nil {
			return err
		}
		if mteamAPIKey != "" {
			c.MTeam.APIKey = mteamAPIKey
		}
	}

	return nil
}

func (c *Config) validate() error {
	if c.Auth != nil {
		if err := c.Auth.Validate(); err != nil {
			return err
		}
	}
	if c.PgDSN == "" {
		return fmt.Errorf("postgres DSN is required")
	}

	if c.OrganizerService == "" {
		return fmt.Errorf("organizer_service is required")
	}

	if c.Telegram == nil {
		return fmt.Errorf("telegram config is required")
	}

	if c.Telegram.Token == "" {
		return fmt.Errorf("telegram token is required")
	}
	if c.Telegram.ChatID == "" {
		return fmt.Errorf("telegram chat ID is required")
	}

	if c.MTeam != nil {
		if c.MTeam.APIKey == "" {
			return fmt.Errorf("m-team API key is required")
		}
		if c.MTeam.Downloader == "" {
			return fmt.Errorf("m-team downloader is required")
		}

		if _, ok := c.Downloaders[c.MTeam.Downloader]; !ok {
			return fmt.Errorf("unknown m-team downloader: %s", c.MTeam.Downloader)
		}
	}

	if c.Nyaa != nil {
		if c.Nyaa.Downloader == "" {
			return fmt.Errorf("nyaa downloader is required")
		}

		if _, ok := c.Downloaders[c.Nyaa.Downloader]; !ok {
			return fmt.Errorf("unknown nyaa downloader: %s", c.Nyaa.Downloader)
		}
	}

	if c.Sukebei != nil {
		if c.Sukebei.Downloader == "" {
			return fmt.Errorf("sukebei downloader is required")
		}

		if _, ok := c.Downloaders[c.Sukebei.Downloader]; !ok {
			return fmt.Errorf("unknown sukebei downloader: %s", c.Sukebei.Downloader)
		}
	}

	for name, downloader := range c.Downloaders {
		if err := downloader.Validate(); err != nil {
			return fmt.Errorf("invalid downloader config for %s: %v", name, err)
		}
	}

	// Fail closed: an omitted auth section must not silently expose the API.
	if c.Auth == nil {
		return fmt.Errorf("auth section is required: configure OIDC login, or set `auth: {disabled: true}` to explicitly run without authentication")
	}
	return nil
}
