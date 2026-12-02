package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad(t *testing.T) {
	tests := []struct {
		name      string
		env       map[string]string
		wantPort  string
		wantProxy string
		wantTTL   time.Duration
		wantConc  int
		wantErr   bool
	}{
		{
			name:      "default values",
			env:       map[string]string{},
			wantPort:  "8080",
			wantProxy: "",
			wantTTL:   15 * time.Minute,
			wantConc:  4,
		},
		{
			name: "custom env values",
			env: map[string]string{
				"PORT":                     "9090",
				"PROXY_URL":                "http://user:pass@proxy.local:3128",
				"POT_PROVIDER_URL":         "http://bgutil-provider:4416/",
				"YTDLP_EXTRACTOR_ARGS":     "youtube:player_client=default,-tv",
				"YTDLP_FORCE_IPV4":         "true",
				"FILE_TTL":                 "30m",
				"MAX_CONCURRENT_DOWNLOADS": "8",
				"CONCURRENT_FRAGMENTS":     "6",
				"FFMPEG_PRESET":            "superfast",
				"BASE_URL":                 "http://ytdlp.internal:9090/",
			},
			wantPort:  "9090",
			wantProxy: "http://user:pass@proxy.local:3128",
			wantTTL:   30 * time.Minute,
			wantConc:  8,
		},
		{
			name: "invalid pot provider url",
			env: map[string]string{
				"POT_PROVIDER_URL": "bgutil-provider:4416",
			},
			wantErr: true,
		},
		{
			name: "invalid force ipv4 flag",
			env: map[string]string{
				"YTDLP_FORCE_IPV4": "not-a-bool",
			},
			wantErr: true,
		},
		{
			name: "invalid duration",
			env: map[string]string{
				"FILE_TTL": "not-a-duration",
			},
			wantErr: true,
		},
		{
			name: "non-positive concurrency",
			env: map[string]string{
				"MAX_CONCURRENT_DOWNLOADS": "0",
			},
			wantErr: true,
		},
		{
			name: "invalid ffmpeg preset",
			env: map[string]string{
				"FFMPEG_PRESET": "invalid-preset",
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, key := range []string{"PORT", "PROXY_URL", "POT_PROVIDER_URL", "YTDLP_EXTRACTOR_ARGS", "YTDLP_FORCE_IPV4", "FILE_TTL", "MAX_CONCURRENT_DOWNLOADS", "CONCURRENT_FRAGMENTS", "FFMPEG_PRESET", "BASE_URL"} {
				t.Setenv(key, "")
			}
			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			cfg, err := Load()
			is := assert.New(t)
			req := require.New(t)

			if tt.wantErr {
				req.Error(err)
				return
			}

			req.NoError(err)
			is.Equal(tt.wantPort, cfg.Port)
			is.Equal(tt.wantProxy, cfg.ProxyURL)
			is.Equal(tt.wantTTL, cfg.FileTTL)
			is.Equal(tt.wantConc, cfg.MaxConcurrentDownloads)
			is.NotEmpty(cfg.GalleryDLPath)
			if tt.env["CONCURRENT_FRAGMENTS"] != "" {
				is.Equal(6, cfg.ConcurrentFragments)
			} else {
				is.Equal(4, cfg.ConcurrentFragments)
			}
			if tt.env["FFMPEG_PRESET"] != "" {
				is.Equal("superfast", cfg.FFmpegPreset)
			} else {
				is.Equal("veryfast", cfg.FFmpegPreset)
			}
			if tt.env["BASE_URL"] != "" {
				is.Equal("http://ytdlp.internal:9090", cfg.BaseURL)
			}
			if tt.env["POT_PROVIDER_URL"] != "" {
				is.Equal("http://bgutil-provider:4416", cfg.POTProviderURL)
			}
			if tt.env["YTDLP_EXTRACTOR_ARGS"] != "" {
				is.Equal("youtube:player_client=default,-tv", cfg.YTDLPExtractorArgs)
			}
			if tt.env["YTDLP_FORCE_IPV4"] != "" {
				is.True(cfg.YTDLPForceIPv4)
			} else {
				is.False(cfg.YTDLPForceIPv4)
			}
		})
	}
}
