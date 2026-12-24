package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/autoget-project/autoget/organizer/internal/model"
)

func TestStartupCheckMissingEnv(t *testing.T) {
	t.Parallel()

	// TPDB_API_TOKEN is optional: it is never checked by StartupCheck, so the
	// missing-env cases below run with it unset by default.
	cfg := &Config{}
	require.Error(t, StartupCheck(cfg), "empty config must fail startup check")

	cfg.DownloadCompletedDir = t.TempDir()
	require.Error(t, StartupCheck(cfg), "missing TARGET_DIR must fail startup check")
}

func TestLoadConfigDefaults(t *testing.T) {
	// Not parallel: mutates the process environment via t.Setenv.
	t.Setenv("DOWNLOAD_COMPLETED_DIR", "/downloads")
	t.Setenv("TARGET_DIR", "/target")
	t.Setenv("TMDB_API_KEY", "tmdb-key")
	t.Setenv("METATUBE_API_URL", "http://metatube:8080")
	t.Setenv("METATUBE_API_KEY", "metatube-key")
	t.Setenv("TPDB_API_TOKEN", "tpdb-key")

	cfg, err := LoadConfig()
	require.NoError(t, err)

	assert.Equal(t, "/downloads", cfg.DownloadCompletedDir)
	assert.Equal(t, "tmdb-key", cfg.TMDBAPIKey)
	assert.Equal(t, "http://metatube:8080", cfg.MetaTubeAPIURL)
	assert.Equal(t, "metatube-key", cfg.MetaTubeAPIKey)
	assert.Equal(t, "tpdb-key", cfg.TPDBAPIToken)

	// TMDB_RESPONSE_LANGUAGE unset must default to Simplified Chinese.
	assert.Equal(t, "zh-CN", cfg.TMDBLanguage)

	// Upload defaults
	assert.Equal(t, filepath.Join("/downloads", ".uploads"), cfg.UploadTempDir)
	assert.Equal(t, 72, cfg.UploadExpireHours)
	assert.Equal(t, uint64(1024*1024*1024), cfg.UploadReserveBytes)

	// Telemetry defaults
	assert.Equal(t, "none", cfg.Telemetry.Exporter)
	assert.Equal(t, ".local/traces.jsonl", cfg.Telemetry.FilePath)
	assert.Equal(t, 1.0, cfg.Telemetry.SampleRatio)
}

func TestLoadConfigSecretFiles(t *testing.T) {
	// Not parallel: mutates the process environment via t.Setenv.
	writeSecret := func(t *testing.T, name, content string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		return path
	}

	secrets := []struct {
		envVar string
		get    func(*Config) string
	}{
		{"TMDB_API_KEY", func(c *Config) string { return c.TMDBAPIKey }},
		{"METATUBE_API_KEY", func(c *Config) string { return c.MetaTubeAPIKey }},
		{"XAI_API_KEY", func(c *Config) string { return c.XaiAPIKey }},
		{"GEMINI_API_KEY", func(c *Config) string { return c.GeminiAPIKey }},
		{"TPDB_API_TOKEN", func(c *Config) string { return c.TPDBAPIToken }},
	}

	t.Run("loads and trims all secret files", func(t *testing.T) {
		for _, s := range secrets {
			t.Setenv(s.envVar, "")
			path := writeSecret(t, s.envVar, "  secret-"+s.envVar+"\r\n")
			t.Setenv(s.envVar+"_FILE", "  "+path+"  ")
		}

		cfg, err := LoadConfig()
		require.NoError(t, err)
		for _, s := range secrets {
			assert.Equal(t, "secret-"+s.envVar, s.get(cfg), s.envVar)
		}
	})

	t.Run("direct env takes precedence over *_FILE", func(t *testing.T) {
		for _, s := range secrets {
			t.Setenv(s.envVar, "direct-"+s.envVar)
			t.Setenv(s.envVar+"_FILE", filepath.Join(t.TempDir(), "nonexistent"))
		}

		cfg, err := LoadConfig()
		require.NoError(t, err)
		for _, s := range secrets {
			assert.Equal(t, "direct-"+s.envVar, s.get(cfg), s.envVar)
		}
	})

	for _, s := range secrets {
		t.Run("missing file returns error for "+s.envVar, func(t *testing.T) {
			for _, other := range secrets {
				t.Setenv(other.envVar, "")
				t.Setenv(other.envVar+"_FILE", "")
			}
			missing := filepath.Join(t.TempDir(), "missing")
			t.Setenv(s.envVar+"_FILE", missing)

			_, err := LoadConfig()
			require.Error(t, err)
			assert.ErrorContains(t, err, s.envVar+"_FILE")
		})

		t.Run("empty file returns error for "+s.envVar, func(t *testing.T) {
			for _, other := range secrets {
				t.Setenv(other.envVar, "")
				t.Setenv(other.envVar+"_FILE", "")
			}
			empty := writeSecret(t, "empty", "  \n\t  ")
			t.Setenv(s.envVar+"_FILE", empty)

			_, err := LoadConfig()
			require.Error(t, err)
			assert.ErrorContains(t, err, s.envVar+"_FILE")
			assert.ErrorContains(t, err, "empty")
		})
	}
}

func TestResolveProvider(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		model     string
		xaiKey    string
		geminiKey string
		expected  string
		wantErr   bool
	}{
		{
			name:    "neither key provided",
			model:   "grok-beta",
			wantErr: true,
		},
		{
			name:     "xai prefix with key",
			model:    "xai:grok-2",
			xaiKey:   "xai-123",
			expected: "grok",
		},
		{
			name:      "xai prefix without key",
			model:     "xai:grok-2",
			geminiKey: "gemini-123",
			wantErr:   true,
		},
		{
			name:      "gemini prefix with key",
			model:     "gemini:gemini-1.5-flash",
			geminiKey: "gemini-123",
			expected:  "gemini",
		},
		{
			name:    "gemini prefix without key",
			model:   "gemini:gemini-1.5-flash",
			xaiKey:  "xai-123",
			wantErr: true,
		},
		{
			name:      "both keys present and xai prefix",
			model:     "xai:grok-beta",
			xaiKey:    "xai-123",
			geminiKey: "gemini-123",
			expected:  "grok",
		},
		{
			name:      "both keys present and gemini prefix",
			model:     "gemini:gemini-1.5-pro",
			xaiKey:    "xai-123",
			geminiKey: "gemini-123",
			expected:  "gemini",
		},
		{
			name:      "explicit prefix beats substring keyword",
			model:     "gemini:grok-4",
			xaiKey:    "xai-123",
			geminiKey: "gemini-123",
			expected:  "gemini",
		},
		{
			name:      "both keys present without prefix or keyword",
			model:     "custom-model",
			xaiKey:    "xai-123",
			geminiKey: "gemini-123",
			wantErr:   true,
		},
		{
			name:     "single xai key fallback",
			model:    "custom-model",
			xaiKey:   "xai-123",
			expected: "grok",
		},
		{
			name:      "single gemini key fallback",
			model:     "custom-model",
			geminiKey: "gemini-123",
			expected:  "gemini",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := ResolveProvider(tt.model, tt.xaiKey, tt.geminiKey)
			if tt.wantErr {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestStartupCheckDirectories(t *testing.T) {
	t.Parallel()

	tempDir := t.TempDir()
	targetDir := filepath.Join(tempDir, "target")
	downloadDir := filepath.Join(tempDir, "download")
	require.NoError(t, os.MkdirAll(downloadDir, 0o755))

	cfg := &Config{
		DownloadCompletedDir: downloadDir,
		TargetDir:            targetDir,
		JavActorFile:         filepath.Join(tempDir, "actor.json"),
		FlareSolverrURL:      "http://localhost:8191",
		TMDBAPIKey:           "tmdb-key",
		MetaTubeAPIURL:       "http://localhost:9000",
		Model:                "xai:grok-2",
		XaiAPIKey:            "valid-key",
		UploadTempDir:        filepath.Join(downloadDir, ".uploads"),
	}

	// targetDir does not exist yet.
	require.Error(t, StartupCheck(cfg))

	// targetDir exists but the required subdirectories are missing.
	require.NoError(t, os.MkdirAll(targetDir, 0o755))
	require.Error(t, StartupCheck(cfg))

	// All required subdirectories present (including anim_movie and
	// anim_tv_series): startup check must now succeed.
	for _, sub := range model.AllTargetDirs {
		require.NoError(t, os.MkdirAll(filepath.Join(targetDir, string(sub)), 0o755))
	}
	require.NoError(t, StartupCheck(cfg))
	assert.Equal(t, "grok", cfg.Provider)
	assert.DirExists(t, cfg.UploadTempDir)
}

func TestCheckSameDevice(t *testing.T) {
	t.Parallel()

	tempDir := t.TempDir()
	dir1 := filepath.Join(tempDir, "a")
	dir2 := filepath.Join(tempDir, "b")
	require.NoError(t, os.MkdirAll(dir1, 0o755))
	require.NoError(t, os.MkdirAll(dir2, 0o755))

	// Two subdirectories in the same TempDir share the same device.
	require.NoError(t, CheckSameDevice(dir1, dir2))
}
