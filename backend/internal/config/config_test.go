package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	dlconfig "github.com/autoget-project/autoget/backend/downloaders/config"
	"github.com/autoget-project/autoget/backend/indexers/mteam"
	"github.com/autoget-project/autoget/backend/indexers/nyaa"
	"github.com/autoget-project/autoget/backend/internal/auth"
	"github.com/autoget-project/autoget/backend/internal/notify/telegram"
)

func TestReadConfig(t *testing.T) {
	// Test case 1: Config with Sukebei
	t.Run("Config with Sukebei", func(t *testing.T) {
		configContent := `
port: "8080"
proxy_url: "http://localhost:8888"
pg_dsn: dsn
organizer_service: "http://organizer:8080"
auth:
  disabled: true
telegram:
  token: "telegram_token"
  chat_id: "telegram_chat_id"
mteam:
  base_url: "http://mteam.example.com"
  api_key: "mteam_key"
  downloader: "transmission"
nyaa:
  base_url: "http://nyaa.example.com"
  use_proxy: true
  downloader: "transmission"
sukebei:
  base_url: "http://sukebei.example.com"
  downloader: "transmission"
downloaders:
  transmission:
    transmission:
      url: "http://localhost:9091"
      torrents_dir: "/tmp/torrents"
      download_dir: "/tmp/downloads"
      finished_dir: "/tmp/finished"
`
		tmpFile, err := os.CreateTemp("", "config_with_sukebei_*.yaml")
		assert.NoError(t, err)
		defer func() { _ = os.Remove(tmpFile.Name()) }()
		_, err = tmpFile.WriteString(configContent)
		assert.NoError(t, err)
		_ = tmpFile.Close()

		cfg, err := ReadConfig(tmpFile.Name())
		assert.NoError(t, err)
		assert.NotNil(t, cfg)

		assert.Equal(t, "8080", cfg.Port)
		assert.Equal(t, "http://localhost:8888", cfg.ProxyURL)
		assert.Equal(t, "http://organizer:8080", cfg.OrganizerService)
		assert.NotNil(t, cfg.Telegram)
		assert.Equal(t, "telegram_token", cfg.Telegram.Token)
		assert.Equal(t, "telegram_chat_id", cfg.Telegram.ChatID)
		assert.NotNil(t, cfg.MTeam)
		assert.Equal(t, "http://mteam.example.com", cfg.MTeam.BaseURL)
		assert.Equal(t, "mteam_key", cfg.MTeam.APIKey)
		assert.Equal(t, "transmission", cfg.MTeam.Downloader)
		assert.NotNil(t, cfg.Nyaa)
		assert.Equal(t, "http://nyaa.example.com", cfg.Nyaa.BaseURL)
		assert.True(t, cfg.Nyaa.UseProxy)
		assert.Equal(t, "transmission", cfg.Nyaa.Downloader)
		assert.NotNil(t, cfg.Sukebei)
		assert.Equal(t, "http://sukebei.example.com", cfg.Sukebei.BaseURL)
		assert.Equal(t, "transmission", cfg.Sukebei.Downloader)
		assert.NotNil(t, cfg.Downloaders["transmission"])
		assert.Equal(t, "http://localhost:9091", cfg.Downloaders["transmission"].Transmission.URL)
		assert.Equal(t, "/tmp/torrents", cfg.Downloaders["transmission"].Transmission.TorrentsDir)
		assert.Equal(t, "/tmp/downloads", cfg.Downloaders["transmission"].Transmission.DownloadDir)
	})

	// Test case 2: Config without Sukebei
	t.Run("Config without Sukebei", func(t *testing.T) {
		configContent := `
port: "8081"
proxy_url: "http://localhost:9999"
pg_dsn: dsn
organizer_service: "http://organizer:8081"
auth:
  disabled: true
telegram:
  token: "telegram_token_2"
  chat_id: "telegram_chat_id_2"
mteam:
  base_url: "http://mteam.example.org"
  api_key: "mteam_key_2"
  downloader: "transmission"
nyaa:
  base_url: "http://nyaa.example.org"
  downloader: "transmission"
downloaders:
  transmission:
    transmission:
      url: "http://localhost:9091"
      torrents_dir: "/tmp/torrents"
      download_dir: "/tmp/downloads"
      finished_dir: "/tmp/finished"
`
		tmpFile, err := os.CreateTemp("", "config_without_sukebei_*.yaml")
		assert.NoError(t, err)
		defer func() { _ = os.Remove(tmpFile.Name()) }()
		_, err = tmpFile.WriteString(configContent)
		assert.NoError(t, err)
		_ = tmpFile.Close()

		cfg, err := ReadConfig(tmpFile.Name())
		assert.NoError(t, err)
		assert.NotNil(t, cfg)

		assert.Equal(t, "8081", cfg.Port)
		assert.Equal(t, "http://localhost:9999", cfg.ProxyURL)
		assert.Equal(t, "http://organizer:8081", cfg.OrganizerService)
		assert.NotNil(t, cfg.Telegram)
		assert.Equal(t, "telegram_token_2", cfg.Telegram.Token)
		assert.Equal(t, "telegram_chat_id_2", cfg.Telegram.ChatID)
		assert.NotNil(t, cfg.MTeam)
		assert.Equal(t, "http://mteam.example.org", cfg.MTeam.BaseURL)
		assert.Equal(t, "mteam_key_2", cfg.MTeam.APIKey)
		assert.Equal(t, "transmission", cfg.MTeam.Downloader)
		assert.NotNil(t, cfg.Nyaa)
		assert.Equal(t, "http://nyaa.example.org", cfg.Nyaa.BaseURL)
		assert.Equal(t, "transmission", cfg.Nyaa.Downloader)
		assert.Nil(t, cfg.Sukebei) // Sukebei should be nil
		assert.NotNil(t, cfg.Downloaders["transmission"])
		assert.Equal(t, "http://localhost:9091", cfg.Downloaders["transmission"].Transmission.URL)
		assert.Equal(t, "/tmp/torrents", cfg.Downloaders["transmission"].Transmission.TorrentsDir)
		assert.Equal(t, "/tmp/downloads", cfg.Downloaders["transmission"].Transmission.DownloadDir)
	})
}

func TestConfig_validate(t *testing.T) {
	tests := []struct {
		name    string
		config  *Config
		wantErr string
	}{
		{
			name: "Valid config",
			config: &Config{
				Auth:             &auth.Config{Disabled: true},
				PgDSN:            "dsn",
				OrganizerService: "http://organizer.svc",
				Telegram: &telegram.Config{
					Token:  "test_token",
					ChatID: "test_chat_id",
				},
				MTeam: &mteam.Config{
					APIKey:     "test_key",
					Downloader: "test_downloader",
				},
				Nyaa: &nyaa.Config{
					Downloader: "test_downloader",
				},
				Sukebei: &nyaa.Config{
					Downloader: "test_downloader",
				},
				Downloaders: map[string]*dlconfig.DownloaderConfig{
					"test_downloader": {
						Transmission: &dlconfig.TransmissionConfig{
							URL:         "http://localhost:9091",
							TorrentsDir: "/tmp/torrents",
							DownloadDir: "/tmp/downloads",
							FinishedDir: "/tmp/finished",
						},
					},
				},
			},
			wantErr: "",
		},
		{
			name: "Missing auth section is rejected",
			config: &Config{
				PgDSN:            "dsn",
				OrganizerService: "http://organizer.svc",
				Telegram:         &telegram.Config{Token: "t", ChatID: "c"},
			},
			wantErr: "auth section is required",
		},
		{
			name: "Disabled auth needs no other auth fields",
			config: &Config{
				Auth:             &auth.Config{Disabled: true},
				PgDSN:            "dsn",
				OrganizerService: "http://organizer.svc",
				Telegram:         &telegram.Config{Token: "t", ChatID: "c"},
			},
		},
		{
			name: "Enabled auth still validated",
			config: &Config{
				Auth:             &auth.Config{Issuer: "https://x"},
				PgDSN:            "dsn",
				OrganizerService: "http://organizer.svc",
				Telegram:         &telegram.Config{Token: "t", ChatID: "c"},
			},
			wantErr: "client_id is required",
		},
		{
			name: "Missing organizer_service",
			config: &Config{
				PgDSN: "dsn",
				Telegram: &telegram.Config{
					Token:  "test_token",
					ChatID: "test_chat_id",
				},
			},
			wantErr: "organizer_service is required",
		},
		{
			name: "Missing Telegram config",
			config: &Config{
				PgDSN:            "dsn",
				OrganizerService: "http://organizer.svc",
				MTeam: &mteam.Config{
					APIKey:     "test_key",
					Downloader: "test_downloader",
				},
				Downloaders: map[string]*dlconfig.DownloaderConfig{
					"test_downloader": {
						Transmission: &dlconfig.TransmissionConfig{
							URL:         "http://localhost:9091",
							TorrentsDir: "/tmp/torrents",
							DownloadDir: "/tmp/downloads",
						},
					},
				},
			},
			wantErr: "telegram config is required",
		},
		{
			name: "Telegram missing token",
			config: &Config{
				PgDSN:            "dsn",
				OrganizerService: "http://organizer.svc",
				Telegram: &telegram.Config{
					ChatID: "test_chat_id",
				},
				MTeam: &mteam.Config{
					APIKey:     "test_key",
					Downloader: "test_downloader",
				},
				Downloaders: map[string]*dlconfig.DownloaderConfig{
					"test_downloader": {
						Transmission: &dlconfig.TransmissionConfig{
							URL:         "http://localhost:9091",
							TorrentsDir: "/tmp/torrents",
							DownloadDir: "/tmp/downloads",
						},
					},
				},
			},
			wantErr: "telegram token is required",
		},
		{
			name: "Telegram missing chat ID",
			config: &Config{
				PgDSN:            "dsn",
				OrganizerService: "http://organizer.svc",
				Telegram: &telegram.Config{
					Token: "test_token",
				},
				MTeam: &mteam.Config{
					APIKey:     "test_key",
					Downloader: "test_downloader",
				},
				Downloaders: map[string]*dlconfig.DownloaderConfig{
					"test_downloader": {
						Transmission: &dlconfig.TransmissionConfig{
							URL:         "http://localhost:9091",
							TorrentsDir: "/tmp/torrents",
							DownloadDir: "/tmp/downloads",
						},
					},
				},
			},
			wantErr: "telegram chat ID is required",
		},
		{
			name: "MTeam missing API key",
			config: &Config{
				PgDSN:            "dsn",
				OrganizerService: "http://organizer.svc",
				Telegram: &telegram.Config{
					Token:  "test_token",
					ChatID: "test_chat_id",
				},
				MTeam: &mteam.Config{
					Downloader: "test_downloader",
				},
				Downloaders: map[string]*dlconfig.DownloaderConfig{
					"test_downloader": {
						Transmission: &dlconfig.TransmissionConfig{
							URL:         "http://localhost:9091",
							TorrentsDir: "/tmp/torrents",
							DownloadDir: "/tmp/downloads",
						},
					},
				},
			},
			wantErr: "m-team API key is required",
		},
		{
			name: "MTeam missing downloader",
			config: &Config{
				PgDSN:            "dsn",
				OrganizerService: "http://organizer.svc",
				Telegram: &telegram.Config{
					Token:  "test_token",
					ChatID: "test_chat_id",
				},
				MTeam: &mteam.Config{
					APIKey: "test_key",
				},
				Downloaders: map[string]*dlconfig.DownloaderConfig{
					"test_downloader": {
						Transmission: &dlconfig.TransmissionConfig{
							URL:         "http://localhost:9091",
							TorrentsDir: "/tmp/torrents",
							DownloadDir: "/tmp/downloads",
						},
					},
				},
			},
			wantErr: "m-team downloader is required",
		},
		{
			name: "MTeam unknown downloader",
			config: &Config{
				PgDSN:            "dsn",
				OrganizerService: "http://organizer.svc",
				Telegram: &telegram.Config{
					Token:  "test_token",
					ChatID: "test_chat_id",
				},
				MTeam: &mteam.Config{
					APIKey:     "test_key",
					Downloader: "unknown_downloader",
				},
				Downloaders: map[string]*dlconfig.DownloaderConfig{
					"test_downloader": {
						Transmission: &dlconfig.TransmissionConfig{
							URL:         "http://localhost:9091",
							TorrentsDir: "/tmp/torrents",
							DownloadDir: "/tmp/downloads",
						},
					},
				},
			},
			wantErr: "unknown m-team downloader: unknown_downloader",
		},
		{
			name: "Nyaa missing downloader",
			config: &Config{
				PgDSN:            "dsn",
				OrganizerService: "http://organizer.svc",
				Telegram: &telegram.Config{
					Token:  "test_token",
					ChatID: "test_chat_id",
				},
				Nyaa: &nyaa.Config{},
				Downloaders: map[string]*dlconfig.DownloaderConfig{
					"test_downloader": {
						Transmission: &dlconfig.TransmissionConfig{
							URL:         "http://localhost:9091",
							TorrentsDir: "/tmp/torrents",
							DownloadDir: "/tmp/downloads",
						},
					},
				},
			},
			wantErr: "nyaa downloader is required",
		},
		{
			name: "Nyaa unknown downloader",
			config: &Config{
				PgDSN:            "dsn",
				OrganizerService: "http://organizer.svc",
				Telegram: &telegram.Config{
					Token:  "test_token",
					ChatID: "test_chat_id",
				},
				Nyaa: &nyaa.Config{
					Downloader: "unknown_downloader",
				},
				Downloaders: map[string]*dlconfig.DownloaderConfig{
					"test_downloader": {
						Transmission: &dlconfig.TransmissionConfig{
							URL:         "http://localhost:9091",
							TorrentsDir: "/tmp/torrents",
							DownloadDir: "/tmp/downloads",
						},
					},
				},
			},
			wantErr: "unknown nyaa downloader: unknown_downloader",
		},
		{
			name: "Sukebei missing downloader",
			config: &Config{
				PgDSN:            "dsn",
				OrganizerService: "http://organizer.svc",
				Telegram: &telegram.Config{
					Token:  "test_token",
					ChatID: "test_chat_id",
				},
				Sukebei: &nyaa.Config{},
				Downloaders: map[string]*dlconfig.DownloaderConfig{
					"test_downloader": {
						Transmission: &dlconfig.TransmissionConfig{
							URL:         "http://localhost:9091",
							TorrentsDir: "/tmp/torrents",
							DownloadDir: "/tmp/downloads",
						},
					},
				},
			},
			wantErr: "sukebei downloader is required",
		},
		{
			name: "Sukebei unknown downloader",
			config: &Config{
				PgDSN:            "dsn",
				OrganizerService: "http://organizer.svc",
				Telegram: &telegram.Config{
					Token:  "test_token",
					ChatID: "test_chat_id",
				},
				Sukebei: &nyaa.Config{
					Downloader: "unknown_downloader",
				},
				Downloaders: map[string]*dlconfig.DownloaderConfig{
					"test_downloader": {
						Transmission: &dlconfig.TransmissionConfig{
							URL:         "http://localhost:9091",
							TorrentsDir: "/tmp/torrents",
							DownloadDir: "/tmp/downloads",
						},
					},
				},
			},
			wantErr: "unknown sukebei downloader: unknown_downloader",
		},
		{
			name: "Invalid downloader config (missing transmission config)",
			config: &Config{
				PgDSN:            "dsn",
				OrganizerService: "http://organizer.svc",
				Telegram: &telegram.Config{
					Token:  "test_token",
					ChatID: "test_chat_id",
				},
				Downloaders: map[string]*dlconfig.DownloaderConfig{
					"invalid_downloader": {}, // Missing Transmission config
				},
			},
			wantErr: "invalid downloader config for invalid_downloader: transmission config is required",
		},
		{
			name: "Invalid downloader config (invalid transmission URL)",
			config: &Config{
				PgDSN:            "dsn",
				OrganizerService: "http://organizer.svc",
				Telegram: &telegram.Config{
					Token:  "test_token",
					ChatID: "test_chat_id",
				},
				Downloaders: map[string]*dlconfig.DownloaderConfig{
					"invalid_downloader": {
						Transmission: &dlconfig.TransmissionConfig{
							URL:         "", // Invalid URL
							TorrentsDir: "/tmp/torrents",
							DownloadDir: "/tmp/downloads",
						},
					},
				},
			},
			wantErr: "invalid downloader config for invalid_downloader: transmission RPC URL is required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.config.validate()
			if tt.wantErr != "" {
				assert.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestReadConfig_DeletedRetentionDays(t *testing.T) {
	base := `
pg_dsn: dsn
organizer_service: "http://organizer:8080"
auth:
  disabled: true
telegram:
  token: t
  chat_id: c
`
	for name, tc := range map[string]struct {
		extra string
		want  int
	}{
		"default":  {"", DefaultDeletedRetentionDays},
		"explicit": {"deleted_retention_days: 7\n", 7},
		"negative": {"deleted_retention_days: -1\n", -1},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			assert.NoError(t, os.WriteFile(path, []byte(base+tc.extra), 0o600))
			cfg, err := ReadConfig(path)
			assert.NoError(t, err)
			assert.Equal(t, tc.want, cfg.DeletedRetentionDays)
		})
	}
}

func TestReadConfig_SecretEnvOverrides(t *testing.T) {
	// Not parallel: mutates the process environment via t.Setenv.
	writeSecret := func(t *testing.T, name, content string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		return path
	}

	baseYAML := `
organizer_service: "http://organizer:8080"
auth:
  issuer: "https://issuer.example.com"
  client_id: "autoget"
  redirect_base_url: "https://autoget.example.com"
telegram:
  chat_id: "123456"
mteam:
  base_url: "http://mteam.example.com"
  downloader: "transmission"
downloaders:
  transmission:
    transmission:
      url: "http://localhost:9091"
      torrents_dir: "/tmp/torrents"
      download_dir: "/tmp/downloads"
      finished_dir: "/tmp/finished"
`

	writeConfig := func(t *testing.T, content string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "config.yaml")
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		return path
	}

	secrets := []struct {
		envVar string
		get    func(*Config) string
	}{
		{"PG_DSN", func(c *Config) string { return c.PgDSN }},
		{"AUTH_CLIENT_SECRET", func(c *Config) string { return c.Auth.ClientSecret }},
		{"TELEGRAM_TOKEN", func(c *Config) string { return c.Telegram.Token }},
		{"MTEAM_API_KEY", func(c *Config) string { return c.MTeam.APIKey }},
	}

	clearSecretEnvs := func(t *testing.T) {
		t.Helper()
		for _, s := range secrets {
			t.Setenv(s.envVar, "")
			t.Setenv(s.envVar+"_FILE", "")
		}
	}

	t.Run("loads and trims all secret files", func(t *testing.T) {
		clearSecretEnvs(t)
		for _, s := range secrets {
			path := writeSecret(t, s.envVar, "  secret-"+s.envVar+"\r\n")
			t.Setenv(s.envVar+"_FILE", "  "+path+"  ")
		}

		cfg, err := ReadConfig(writeConfig(t, baseYAML))
		require.NoError(t, err)
		for _, s := range secrets {
			assert.Equal(t, "secret-"+s.envVar, s.get(cfg), s.envVar)
		}
	})

	t.Run("direct env takes precedence over *_FILE", func(t *testing.T) {
		clearSecretEnvs(t)
		for _, s := range secrets {
			t.Setenv(s.envVar, "direct-"+s.envVar)
			t.Setenv(s.envVar+"_FILE", filepath.Join(t.TempDir(), "nonexistent"))
		}

		cfg, err := ReadConfig(writeConfig(t, baseYAML))
		require.NoError(t, err)
		for _, s := range secrets {
			assert.Equal(t, "direct-"+s.envVar, s.get(cfg), s.envVar)
		}
	})

	t.Run("allocates telegram config when omitted in yaml", func(t *testing.T) {
		clearSecretEnvs(t)
		cfgPath := writeConfig(t, `
pg_dsn: "dsn"
organizer_service: "http://organizer:8080"
auth:
  disabled: true
`)
		tokenPath := writeSecret(t, "TELEGRAM_TOKEN", "  tg-token-from-file\n")
		t.Setenv("TELEGRAM_TOKEN_FILE", tokenPath)

		// Validation still fails because chat_id is missing, but applyEnvOverrides
		// must succeed and not panic on nil c.Telegram.
		cfg := &Config{
			PgDSN:            "dsn",
			OrganizerService: "http://organizer:8080",
			Auth:             &auth.Config{Disabled: true},
		}
		require.NoError(t, cfg.applyEnvOverrides())
		require.NotNil(t, cfg.Telegram)
		assert.Equal(t, "tg-token-from-file", cfg.Telegram.Token)

		_, err := ReadConfig(cfgPath)
		require.Error(t, err)
		assert.ErrorContains(t, err, "telegram chat ID is required")
	})

	t.Run("skips AUTH_CLIENT_SECRET when auth is disabled and MTEAM_API_KEY when mteam is nil", func(t *testing.T) {
		clearSecretEnvs(t)
		t.Setenv("AUTH_CLIENT_SECRET_FILE", filepath.Join(t.TempDir(), "missing-auth"))
		t.Setenv("MTEAM_API_KEY_FILE", filepath.Join(t.TempDir(), "missing-mteam"))

		cfgPath := writeConfig(t, `
pg_dsn: "dsn"
organizer_service: "http://organizer:8080"
auth:
  disabled: true
telegram:
  token: "tg-token"
  chat_id: "123456"
`)
		cfg, err := ReadConfig(cfgPath)
		require.NoError(t, err)
		assert.True(t, cfg.Auth.Disabled)
		assert.Nil(t, cfg.MTeam)
	})

	for _, s := range secrets {
		t.Run("missing file returns error for "+s.envVar, func(t *testing.T) {
			clearSecretEnvs(t)
			missing := filepath.Join(t.TempDir(), "missing")
			t.Setenv(s.envVar+"_FILE", missing)

			_, err := ReadConfig(writeConfig(t, baseYAML))
			require.Error(t, err)
			assert.ErrorContains(t, err, s.envVar+"_FILE")
		})

		t.Run("empty file returns error for "+s.envVar, func(t *testing.T) {
			clearSecretEnvs(t)
			empty := writeSecret(t, "empty", "  \n\t  ")
			t.Setenv(s.envVar+"_FILE", empty)

			_, err := ReadConfig(writeConfig(t, baseYAML))
			require.Error(t, err)
			assert.ErrorContains(t, err, s.envVar+"_FILE")
			assert.ErrorContains(t, err, "empty")
		})
	}
}
