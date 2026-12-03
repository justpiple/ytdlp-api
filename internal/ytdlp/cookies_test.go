package ytdlp

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/justpiple/ytdlp-api/internal/config"
	"github.com/justpiple/ytdlp-api/internal/model"
)

func TestResolveCookiesFiles(t *testing.T) {
	t.Parallel()

	t.Run("discovers exact, prefixed, and subdirectory cookies in deterministic order", func(t *testing.T) {
		t.Parallel()
		cookiesDir := t.TempDir()
		ytSubDir := filepath.Join(cookiesDir, "youtube")
		require.NoError(t, os.MkdirAll(ytSubDir, 0o750))

		writeFile := func(rel string) string {
			p := filepath.Join(cookiesDir, rel)
			require.NoError(t, os.WriteFile(p, []byte("# Netscape HTTP Cookie File\n"), 0o600))
			return p
		}

		exact := writeFile("youtube.txt")
		dash := writeFile("youtube-alt.txt")
		under := writeFile("youtube_1.txt")
		subA := writeFile(filepath.Join("youtube", "acc1.txt"))
		subB := writeFile(filepath.Join("youtube", "acc2.txt"))

		// Should be ignored: hidden files, non-txt files, other platform files, and directories.
		writeFile(".youtube_hidden.txt")
		writeFile("youtube_notes.md")
		writeFile("instagram.txt")
		writeFile(filepath.Join("youtube", ".hidden.txt"))
		writeFile(filepath.Join("youtube", "readme.md"))
		require.NoError(t, os.MkdirAll(filepath.Join(ytSubDir, "nested.txt"), 0o750))

		fallback := filepath.Join(t.TempDir(), "global.txt")
		require.NoError(t, os.WriteFile(fallback, []byte("global"), 0o600))

		got := ResolveCookiesFiles(config.Config{
			CookiesDir:  cookiesDir,
			CookiesFile: fallback,
		}, model.PlatformYouTube)

		want := []string{exact, dash, under, subA, subB}
		assert.Equal(t, want, got)
	})

	t.Run("falls back to COOKIES_FILE when no platform files exist", func(t *testing.T) {
		t.Parallel()
		cookiesDir := t.TempDir()
		fallback := filepath.Join(t.TempDir(), "global.txt")
		require.NoError(t, os.WriteFile(fallback, []byte("global"), 0o600))

		got := ResolveCookiesFiles(config.Config{
			CookiesDir:  cookiesDir,
			CookiesFile: fallback,
		}, model.PlatformYouTube)

		assert.Equal(t, []string{fallback}, got)
	})

	t.Run("unknown and generic platforms skip platform dir and use COOKIES_FILE", func(t *testing.T) {
		t.Parallel()
		cookiesDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(cookiesDir, "youtube.txt"), []byte("yt"), 0o600))
		fallback := filepath.Join(t.TempDir(), "global.txt")
		require.NoError(t, os.WriteFile(fallback, []byte("global"), 0o600))

		cfg := config.Config{
			CookiesDir:  cookiesDir,
			CookiesFile: fallback,
		}

		assert.Equal(t, []string{fallback}, ResolveCookiesFiles(cfg, model.PlatformGeneric))
		assert.Equal(t, []string{fallback}, ResolveCookiesFiles(cfg, model.PlatformUnknown))
	})

	t.Run("returns empty slice when no cookie files exist", func(t *testing.T) {
		t.Parallel()
		got := ResolveCookiesFiles(config.Config{
			CookiesDir:  t.TempDir(),
			CookiesFile: filepath.Join(t.TempDir(), "missing.txt"),
		}, model.PlatformYouTube)
		assert.Empty(t, got)
		assert.NotNil(t, got)
	})
}

func TestResolveCookiesFile(t *testing.T) {
	t.Parallel()

	cookiesDir := t.TempDir()
	subDir := filepath.Join(cookiesDir, "youtube")
	require.NoError(t, os.MkdirAll(subDir, 0o750))
	acc1 := filepath.Join(subDir, "acc1.txt")
	acc2 := filepath.Join(subDir, "acc2.txt")
	require.NoError(t, os.WriteFile(acc1, []byte("1"), 0o600))
	require.NoError(t, os.WriteFile(acc2, []byte("2"), 0o600))

	cfg := config.Config{CookiesDir: cookiesDir}
	assert.Equal(t, acc1, ResolveCookiesFile(cfg, model.PlatformYouTube))
	assert.Empty(t, ResolveCookiesFile(cfg, model.PlatformTikTok))
}

func TestPrepareTempCookiesFileFromPath(t *testing.T) {
	t.Parallel()

	t.Run("empty source path returns noop", func(t *testing.T) {
		t.Parallel()
		cfg := config.Config{TempDir: t.TempDir()}
		runCfg, cleanup, err := PrepareTempCookiesFileFromPath(cfg, "")
		require.NoError(t, err)
		defer cleanup()
		assert.Equal(t, cfg, runCfg)
	})

	t.Run("copies explicit path into temp file and cleans up", func(t *testing.T) {
		t.Parallel()
		srcDir := t.TempDir()
		tempDir := t.TempDir()
		srcPath := filepath.Join(srcDir, "acc2.txt")
		require.NoError(t, os.WriteFile(srcPath, []byte("cookie-data"), 0o444))

		runCfg, cleanup, err := PrepareTempCookiesFileFromPath(config.Config{
			CookiesDir: srcDir,
			TempDir:    tempDir,
		}, srcPath)
		require.NoError(t, err)
		assert.Empty(t, runCfg.CookiesDir)
		assert.NotEqual(t, srcPath, runCfg.CookiesFile)

		got, err := os.ReadFile(runCfg.CookiesFile)
		require.NoError(t, err)
		assert.Equal(t, "cookie-data", string(got))

		cleanup()
		_, statErr := os.Stat(runCfg.CookiesFile)
		assert.True(t, os.IsNotExist(statErr))
	})
}

func TestCookiePool_Next(t *testing.T) {
	t.Parallel()

	t.Run("rotates round-robin across candidates per platform", func(t *testing.T) {
		t.Parallel()
		pool := NewCookiePool()
		ytCandidates := []string{"yt1.txt", "yt2.txt", "yt3.txt"}
		igCandidates := []string{"ig1.txt", "ig2.txt"}

		var gotYT []string
		for range 5 {
			p, ok := pool.Next(model.PlatformYouTube, ytCandidates, nil)
			require.True(t, ok)
			gotYT = append(gotYT, p)
		}
		assert.Equal(t, []string{"yt1.txt", "yt2.txt", "yt3.txt", "yt1.txt", "yt2.txt"}, gotYT)

		pIG, ok := pool.Next(model.PlatformInstagram, igCandidates, nil)
		require.True(t, ok)
		assert.Equal(t, "ig1.txt", pIG)
	})

	t.Run("skips cooled-down cookies until cooldown expires", func(t *testing.T) {
		t.Parallel()
		now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
		pool := NewCookiePool(
			WithCookieCooldown(5*time.Minute),
			WithCookieClock(func() time.Time { return now }),
		)
		candidates := []string{"yt1.txt", "yt2.txt", "yt3.txt"}

		pool.MarkFailed("yt1.txt")

		var got []string
		for range 4 {
			p, ok := pool.Next(model.PlatformYouTube, candidates, nil)
			require.True(t, ok)
			got = append(got, p)
		}
		assert.Equal(t, []string{"yt2.txt", "yt3.txt", "yt2.txt", "yt3.txt"}, got)

		// Advance clock past cooldown expiry; yt1.txt should return to rotation,
		// but stay unhealthy until it is actually used and marked healthy.
		now = now.Add(5*time.Minute + time.Second)
		assert.Equal(t, 2, pool.HealthyCount(candidates))
		assert.False(t, pool.IsHealthy("yt1.txt"))

		seen := map[string]bool{}
		for range 3 {
			p, ok := pool.Next(model.PlatformYouTube, candidates, nil)
			require.True(t, ok)
			seen[p] = true
		}
		assert.True(t, seen["yt1.txt"])
		assert.True(t, seen["yt2.txt"])
		assert.True(t, seen["yt3.txt"])

		// Once yt1.txt succeeds and MarkHealthy is called, health is restored.
		pool.MarkHealthy("yt1.txt")
		assert.True(t, pool.IsHealthy("yt1.txt"))
		assert.Equal(t, 3, pool.HealthyCount(candidates))
	})

	t.Run("falls back to earliest-expiring cookie on initial attempt when all are in cooldown", func(t *testing.T) {
		t.Parallel()
		now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
		pool := NewCookiePool(
			WithCookieCooldown(5*time.Minute),
			WithCookieClock(func() time.Time { return now }),
		)
		candidates := []string{"yt1.txt", "yt2.txt", "yt3.txt"}

		pool.MarkFailed("yt2.txt") // expires at +5m (earliest)
		now = now.Add(1 * time.Minute)
		pool.MarkFailed("yt1.txt") // expires at +6m
		now = now.Add(1 * time.Minute)
		pool.MarkFailed("yt3.txt") // expires at +7m

		tried := map[string]struct{}{}
		first, ok := pool.Next(model.PlatformYouTube, candidates, tried)
		require.True(t, ok)
		assert.Equal(t, "yt2.txt", first)

		// On retry (tried non-empty), do not hammer remaining cooled-down cookies.
		tried[first] = struct{}{}
		second, ok := pool.Next(model.PlatformYouTube, candidates, tried)
		assert.False(t, ok)
		assert.Empty(t, second)
	})

	t.Run("concurrent Next and Mark calls are race-free", func(t *testing.T) {
		t.Parallel()
		pool := NewCookiePool(WithCookieCooldown(10 * time.Millisecond))
		candidates := []string{"c1.txt", "c2.txt", "c3.txt", "c4.txt"}

		var wg sync.WaitGroup
		for i := range 20 {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				for j := range 25 {
					p, ok := pool.Next(model.PlatformYouTube, candidates, nil)
					if ok {
						if (id+j)%7 == 0 {
							pool.MarkFailed(p)
						} else {
							pool.MarkHealthy(p)
						}
					}
					_ = pool.HealthyCount(candidates)
				}
			}(i)
		}
		wg.Wait()
	})
}

func TestCookiePool_MarkFailedAndHealthy(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	pool := NewCookiePool(
		WithCookieCooldown(5*time.Minute),
		WithCookieClock(func() time.Time { return now }),
	)
	candidates := []string{"yt1.txt", "yt2.txt"}

	assert.Equal(t, 2, pool.HealthyCount(candidates))
	pool.MarkFailed("yt1.txt")
	assert.Equal(t, 1, pool.HealthyCount(candidates))
	assert.False(t, pool.IsHealthy("yt1.txt"))

	// Even after cooldown expires, health stays false until MarkHealthy.
	now = now.Add(5*time.Minute + time.Second)
	_, cooled := pool.CooldownUntil("yt1.txt")
	assert.False(t, cooled)
	assert.False(t, pool.IsHealthy("yt1.txt"))
	assert.Equal(t, 1, pool.HealthyCount(candidates))

	pool.MarkHealthy("yt1.txt")
	assert.True(t, pool.IsHealthy("yt1.txt"))
	assert.Equal(t, 2, pool.HealthyCount(candidates))

	// Zero cooldown disables cooldown tracking.
	noCooldown := NewCookiePool(WithCookieCooldown(0))
	noCooldown.MarkFailed("yt1.txt")
	assert.Equal(t, 2, noCooldown.HealthyCount(candidates))
}

func TestFormatCookieLabel(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "youtube/acc1.txt", FormatCookieLabel("/app/cookies", "/app/cookies/youtube/acc1.txt"))
	assert.Equal(t, "youtube.txt", FormatCookieLabel("/app/cookies", "/app/cookies/youtube.txt"))
	assert.Equal(t, "custom.txt", FormatCookieLabel("/app/cookies", "/etc/secrets/custom.txt"))
	assert.Equal(t, "", FormatCookieLabel("/app/cookies", ""))
}

func TestParseCookiePlatform(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    model.Platform
		wantErr bool
	}{
		{name: "youtube", input: "youtube", want: model.PlatformYouTube},
		{name: "uppercase trimmed alias", input: " YT ", want: model.PlatformYouTube},
		{name: "instagram", input: "instagram", want: model.PlatformInstagram},
		{name: "default alias maps to generic", input: "default", want: model.PlatformGeneric},
		{name: "global alias maps to generic", input: "global", want: model.PlatformGeneric},
		{name: "unsupported", input: "myspace", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			is := assert.New(t)
			got, err := ParseCookiePlatform(tt.input)
			if tt.wantErr {
				is.Error(err)
				is.ErrorIs(err, ErrUnsupportedPlatform)
				return
			}
			is.NoError(err)
			is.Equal(tt.want, got)
		})
	}
}

func TestValidateCookieName(t *testing.T) {
	t.Parallel()

	t.Run("generates random name when empty", func(t *testing.T) {
		t.Parallel()
		name, err := ValidateCookieName("  ")
		require.NoError(t, err)
		assert.True(t, strings.HasPrefix(name, "acc_"))
	})

	t.Run("strips optional .txt suffix", func(t *testing.T) {
		t.Parallel()
		name, err := ValidateCookieName("acc1.txt")
		require.NoError(t, err)
		assert.Equal(t, "acc1", name)
	})

	invalid := []string{"../evil", "a/b", ".hidden", "_leading", "has space", strings.Repeat("a", 65)}
	for _, raw := range invalid {
		t.Run("rejects "+raw, func(t *testing.T) {
			t.Parallel()
			_, err := ValidateCookieName(raw)
			assert.ErrorIs(t, err, ErrInvalidCookie)
		})
	}
}

func TestValidateNetscapeCookies(t *testing.T) {
	t.Parallel()

	t.Run("accepts standard and HttpOnly Netscape lines", func(t *testing.T) {
		t.Parallel()
		raw := "\uFEFF# Netscape HTTP Cookie File\r\n" +
			".youtube.com\tTRUE\t/\tTRUE\t1800000000\tSID\tsecret-value\r\n" +
			"#HttpOnly_.youtube.com\tTRUE\t/\tTRUE\t1800000000.512\tHSID\thsid-val\r\n" +
			".youtube.com\tTRUE\t/\tTRUE\t0\tPREF\t\r\n" +
			".youtube.com\tTRUE\t/\tFALSE\t1800000000\tCONSENT\r\n" +
			".youtube.com TRUE / TRUE 1800000000 SAPISID space-val\r\n"
		got, err := ValidateNetscapeCookies(raw)
		require.NoError(t, err)
		assert.NotContains(t, got, "\r")
		assert.NotContains(t, got, "\uFEFF")
		assert.Contains(t, got, "#HttpOnly_.youtube.com\tTRUE\t/\tTRUE\t1800000000\tHSID\thsid-val\n")
		assert.Contains(t, got, ".youtube.com\tTRUE\t/\tTRUE\t0\tPREF\t\n")
		assert.Contains(t, got, ".youtube.com\tTRUE\t/\tFALSE\t1800000000\tCONSENT\t\n")
		assert.Contains(t, got, ".youtube.com\tTRUE\t/\tTRUE\t1800000000\tSAPISID\tspace-val\n")
		assert.True(t, strings.HasSuffix(got, "\n"))
	})

	t.Run("rejects empty or non-Netscape payloads", func(t *testing.T) {
		t.Parallel()
		for _, bad := range []string{"", "# comment only\n", `{"not":"netscape"}`, "bad\tfields"} {
			_, err := ValidateNetscapeCookies(bad)
			assert.ErrorIs(t, err, ErrInvalidCookie)
		}
	})
}

func TestSaveListAndDeleteCookies(t *testing.T) {
	t.Parallel()

	cookiesDir := t.TempDir()
	cfg := config.Config{
		CookiesDir:     cookiesDir,
		CookieCooldown: 5 * time.Minute,
	}
	pool := NewCookiePool(WithCookieCooldown(cfg.CookieCooldown))
	validCookie := "# Netscape HTTP Cookie File\n.youtube.com\tTRUE\t/\tTRUE\t1800000000\tSID\tsuper-secret-token\n"

	// Create managed cookie for YouTube.
	entry, created, err := SaveCookie(cfg, pool, model.PlatformYouTube, "acc1", validCookie)
	require.NoError(t, err)
	assert.True(t, created)
	assert.Equal(t, "youtube", entry.Platform)
	assert.Equal(t, "acc1", entry.Name)
	assert.Equal(t, "youtube/acc1.txt", entry.Filename)
	assert.Equal(t, "managed", entry.Source)
	assert.True(t, entry.Healthy)

	// Mark failed -> ListCookies reports cooldown, then SaveCookie overwrite clears cooldown.
	savedPath := filepath.Join(cookiesDir, "youtube", "acc1.txt")
	pool.MarkFailed(savedPath)

	listed, err := ListCookies(cfg, pool, nil)
	require.NoError(t, err)
	require.Equal(t, 1, listed.Total)
	assert.Equal(t, 0, listed.Healthy)
	assert.False(t, listed.Cookies[0].Healthy)
	assert.NotNil(t, listed.Cookies[0].CooldownUntil)

	updated, created, err := SaveCookie(cfg, pool, model.PlatformYouTube, "acc1", validCookie)
	require.NoError(t, err)
	assert.False(t, created)
	assert.True(t, updated.Healthy)

	// Generic fallback cookie applies to platforms without dedicated cookies.
	_, created, err = SaveCookie(cfg, pool, model.PlatformGeneric, "shared", validCookie)
	require.NoError(t, err)
	assert.True(t, created)
	assert.Equal(t, []string{filepath.Join(cookiesDir, "generic", "shared.txt")}, ResolveCookiesFiles(cfg, model.PlatformTikTok))

	// Delete single cookie and verify 404 on second attempt.
	delRes, err := DeleteCookie(cfg, pool, model.PlatformYouTube, "acc1")
	require.NoError(t, err)
	assert.Equal(t, 1, delRes.Count)
	_, err = DeleteCookie(cfg, pool, model.PlatformYouTube, "acc1")
	assert.ErrorIs(t, err, ErrCookieNotFound)

	// Delete entire platform set.
	delPlat, err := DeletePlatformCookies(cfg, pool, model.PlatformGeneric)
	require.NoError(t, err)
	assert.Equal(t, 1, delPlat.Count)
}
