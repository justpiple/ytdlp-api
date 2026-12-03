package ytdlp

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/justpiple/ytdlp-api/internal/config"
	"github.com/justpiple/ytdlp-api/internal/model"
)

func TestValidateURL(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "valid https", input: "https://www.youtube.com/watch?v=dQw4w9WgXcQ", wantErr: false},
		{name: "valid http", input: "http://example.com/video", wantErr: false},
		{name: "empty url", input: "   ", wantErr: true},
		{name: "cli flag injection", input: "--exec=rm", wantErr: true},
		{name: "file scheme rejected", input: "file:///etc/passwd", wantErr: true},
		{name: "missing host", input: "https:///path", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			is := assert.New(t)
			got, err := ValidateURL(tt.input)
			if tt.wantErr {
				is.Error(err)
				is.ErrorIs(err, ErrInvalidURL)
				return
			}
			is.NoError(err)
			is.NotEmpty(got)
		})
	}
}

func TestDetectPlatform(t *testing.T) {
	tests := []struct {
		name     string
		url      string
		expected model.Platform
	}{
		{name: "youtube watch", url: "https://www.youtube.com/watch?v=abc", expected: model.PlatformYouTube},
		{name: "youtube short", url: "https://youtu.be/abc", expected: model.PlatformYouTube},
		{name: "youtube music", url: "https://music.youtube.com/watch?v=abc", expected: model.PlatformYouTube},
		{name: "tiktok web", url: "https://www.tiktok.com/@user/video/123", expected: model.PlatformTikTok},
		{name: "tiktok short vt", url: "https://vt.tiktok.com/ZSN123/", expected: model.PlatformTikTok},
		{name: "instagram reel", url: "https://www.instagram.com/reel/C123/", expected: model.PlatformInstagram},
		{name: "threads net", url: "https://www.threads.net/@user/post/123", expected: model.PlatformThreads},
		{name: "threads com", url: "https://www.threads.com/@user/post/123", expected: model.PlatformThreads},
		{name: "x com", url: "https://x.com/user/status/123", expected: model.PlatformTwitter},
		{name: "twitter com", url: "https://twitter.com/user/status/123", expected: model.PlatformTwitter},
		{name: "soundcloud", url: "https://soundcloud.com/artist/track", expected: model.PlatformSoundCloud},
		{name: "facebook watch", url: "https://fb.watch/abc123/", expected: model.PlatformFacebook},
		{name: "facebook web", url: "https://www.facebook.com/reel/123", expected: model.PlatformFacebook},
		{name: "pinterest web", url: "https://www.pinterest.com/pin/123456789/", expected: model.PlatformPinterest},
		{name: "pinterest regional subdomain", url: "https://id.pinterest.com/pin/123456789/", expected: model.PlatformPinterest},
		{name: "pinterest country tld", url: "https://www.pinterest.co.uk/pin/123456789/", expected: model.PlatformPinterest},
		{name: "pinterest short pin.it", url: "https://pin.it/abc123", expected: model.PlatformPinterest},
		{name: "generic site", url: "https://vimeo.com/12345", expected: model.PlatformGeneric},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			is := assert.New(t)
			is.Equal(tt.expected, DetectPlatform(tt.url))
		})
	}
}

func TestBuildDownloadArgs(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	igCookie := filepath.Join(tmpDir, "instagram.txt")
	require.NoError(t, os.WriteFile(igCookie, []byte("# Netscape HTTP Cookie File\n"), 0o600))

	cfg := config.Config{
		FFmpegPath:       "ffmpeg",
		ProxyURL:         "http://env-proxy:8080",
		CookiesDir:       tmpDir,
		MaxFilesize:      "100M",
		MaxPlaylistItems: 10,
	}

	t.Run("h264 compatible video with env proxy and platform cookies", func(t *testing.T) {
		is := assert.New(t)
		args := BuildDownloadArgs(cfg, DownloadOptions{
			Target:         "https://www.instagram.com/reel/123/",
			Platform:       model.PlatformInstagram,
			MediaType:      "video",
			Quality:        "720p",
			H264Compatible: true,
			OutputDir:      "/tmp/out",
		})

		is.Contains(args, "--proxy")
		is.Contains(args, "http://env-proxy:8080")
		is.Contains(args, "--cookies")
		is.Contains(args, igCookie)
		is.Contains(args, "vcodec:h264,res,fps,acodec:m4a")
		is.Contains(args, "--concurrent-fragments")
		is.Contains(args, "4")
		is.Contains(args, "mp4")
		is.Contains(args, "100M")
	})

	t.Run("audio extraction with env proxy", func(t *testing.T) {
		is := assert.New(t)
		args := BuildDownloadArgs(cfg, DownloadOptions{
			Target:         "https://www.youtube.com/watch?v=123",
			Platform:       model.PlatformYouTube,
			MediaType:      "audio",
			AudioFormat:    "mp3",
			EmbedThumbnail: true,
			OutputDir:      "/tmp/out",
		})

		is.Contains(args, "http://env-proxy:8080")
		is.Contains(args, "--audio-format")
		is.Contains(args, "mp3")
		is.Contains(args, "--embed-thumbnail")
	})

	t.Run("auto mode uses adaptive format selector with audio fallback", func(t *testing.T) {
		is := assert.New(t)
		args := BuildDownloadArgs(cfg, DownloadOptions{
			Target:         "https://www.instagram.com/p/abc/",
			Platform:       model.PlatformInstagram,
			MediaType:      "auto",
			Quality:        "720p",
			H264Compatible: true,
			OutputDir:      "/tmp/out",
		})

		is.Contains(args, "bestvideo[height<=720][vcodec^=avc1]+bestaudio[acodec^=mp4a]/bestvideo[height<=720][vcodec^=avc1]+bestaudio/best[height<=720][vcodec^=avc1]/bestvideo[height<=720]+bestaudio/best[height<=720]/best/bestaudio/best")
		is.Contains(args, "--merge-output-format")
	})

	t.Run("pot provider and custom extractor args applied for youtube", func(t *testing.T) {
		is := assert.New(t)
		potCfg := cfg
		potCfg.POTProviderURL = "http://bgutil-provider:4416"
		potCfg.YTDLPExtractorArgs = "youtube:player_client=default,-tv"
		potCfg.YTDLPForceIPv4 = true

		args := BuildDownloadArgs(potCfg, DownloadOptions{
			Target:    "https://www.youtube.com/watch?v=123",
			Platform:  model.PlatformYouTube,
			MediaType: "audio",
			OutputDir: "/tmp/out",
		})

		is.Contains(args, "youtubepot-bgutilhttp:base_url=http://bgutil-provider:4416")
		is.Contains(args, "youtube:player_client=default,-tv")
		is.Contains(args, "--force-ipv4")
	})

	t.Run("pot provider omitted for non-youtube platforms", func(t *testing.T) {
		is := assert.New(t)
		potCfg := cfg
		potCfg.POTProviderURL = "http://bgutil-provider:4416"

		args := BuildDownloadArgs(potCfg, DownloadOptions{
			Target:    "https://www.instagram.com/reel/123/",
			Platform:  model.PlatformInstagram,
			MediaType: "video",
			OutputDir: "/tmp/out",
		})

		is.NotContains(args, "youtubepot-bgutilhttp:base_url=http://bgutil-provider:4416")
	})
}

func TestResolveFFmpegLocation(t *testing.T) {
	binDir := t.TempDir()
	fakeFFmpeg := filepath.Join(binDir, "custom-ffmpeg")
	require.NoError(t, os.WriteFile(fakeFFmpeg, []byte("#!/bin/sh\nexit 0\n"), 0o755))

	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	tests := []struct {
		name       string
		ffmpegPath string
		wantLoc    string
		wantFlag   bool
	}{
		{
			name:       "bare binary name resolved from PATH",
			ffmpegPath: "custom-ffmpeg",
			wantLoc:    fakeFFmpeg,
			wantFlag:   true,
		},
		{
			name:       "explicit filesystem path preserved",
			ffmpegPath: "/usr/local/bin/ffmpeg",
			wantLoc:    "/usr/local/bin/ffmpeg",
			wantFlag:   true,
		},
		{
			name:       "unresolved bare binary name omits flag",
			ffmpegPath: "definitely-missing-ffmpeg-binary",
			wantFlag:   false,
		},
		{
			name:       "empty path omits flag",
			ffmpegPath: "",
			wantFlag:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			is := assert.New(t)
			cfg := config.Config{
				FFmpegPath:       tt.ffmpegPath,
				MaxPlaylistItems: 10,
			}
			args := BuildDownloadArgs(cfg, DownloadOptions{
				Target:    "https://www.youtube.com/watch?v=123",
				Platform:  model.PlatformYouTube,
				MediaType: "audio",
				OutputDir: "/tmp/out",
			})

			if !tt.wantFlag {
				is.NotContains(args, "--ffmpeg-location")
				return
			}

			is.Contains(args, "--ffmpeg-location")
			is.Contains(args, tt.wantLoc)
		})
	}
}

func TestBuildSearchArgs(t *testing.T) {
	t.Parallel()
	cfg := config.Config{FFmpegPath: "ffmpeg"}

	tests := []struct {
		name     string
		platform model.Platform
		query    string
		limit    int
		wantArg  string
		wantErr  bool
	}{
		{
			name:     "youtube search",
			platform: model.PlatformYouTube,
			query:    "dewa 19 kangen",
			limit:    5,
			wantArg:  "ytsearch5:dewa 19 kangen",
		},
		{
			name:     "soundcloud search",
			platform: model.PlatformSoundCloud,
			query:    "lofi chill",
			limit:    3,
			wantArg:  "scsearch3:lofi chill",
		},
		{
			name:     "unsupported platform search",
			platform: model.PlatformTikTok,
			query:    "dance",
			limit:    5,
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			is := assert.New(t)
			req := require.New(t)
			args, err := BuildSearchArgs(cfg, tt.platform, tt.query, tt.limit, "")
			if tt.wantErr {
				req.Error(err)
				is.ErrorIs(err, ErrUnsupportedPlatform)
				return
			}
			req.NoError(err)
			is.Contains(args, tt.wantArg)
		})
	}
}

func TestParseProgressLine(t *testing.T) {
	tests := []struct {
		name       string
		line       string
		wantOK     bool
		wantStatus string
		wantPct    float64
	}{
		{
			name:       "download progress line",
			line:       "YTDLP_PROGRESS| 45.2%|5242880|11534336| 2.45MiB/s|00:03",
			wantOK:     true,
			wantStatus: "downloading",
			wantPct:    45.2,
		},
		{
			name:       "ffmpeg extract audio line",
			line:       "[ExtractAudio] Destination: /tmp/01_abc.mp3",
			wantOK:     true,
			wantStatus: "postprocessing",
			wantPct:    99,
		},
		{
			name:   "unrelated log line",
			line:   "[youtube] Extracting URL: https://youtube.com/...",
			wantOK: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			is := assert.New(t)
			ev, ok := ParseProgressLine(tt.line)
			is.Equal(tt.wantOK, ok)
			if tt.wantOK {
				is.Equal(tt.wantStatus, ev.Status)
				is.InDelta(tt.wantPct, ev.ProgressPercent, 0.01)
			}
		})
	}
}

func TestPrepareTempCookiesFile(t *testing.T) {
	t.Parallel()

	t.Run("no cookies configured returns noop", func(t *testing.T) {
		t.Parallel()
		cfg := config.Config{TempDir: t.TempDir()}
		runCfg, cleanup, err := PrepareTempCookiesFile(cfg, model.PlatformYouTube)
		require.NoError(t, err)
		defer cleanup()

		assert.Empty(t, ResolveCookiesFile(runCfg, model.PlatformYouTube))
	})

	t.Run("copies read-only cookie file to writable temp file and cleans up", func(t *testing.T) {
		t.Parallel()
		cookiesDir := t.TempDir()
		tempDir := t.TempDir()
		srcPath := filepath.Join(cookiesDir, "youtube.txt")
		original := "# Netscape HTTP Cookie File\n.youtube.com\tTRUE\t/\tTRUE\t0\tSID\tabc\n"
		require.NoError(t, os.WriteFile(srcPath, []byte(original), 0o444))

		cfg := config.Config{
			CookiesDir: cookiesDir,
			TempDir:    tempDir,
		}
		runCfg, cleanup, err := PrepareTempCookiesFile(cfg, model.PlatformYouTube)
		require.NoError(t, err)

		copyPath := ResolveCookiesFile(runCfg, model.PlatformYouTube)
		require.NotEmpty(t, copyPath)
		assert.NotEqual(t, srcPath, copyPath)
		assert.True(t, strings.HasPrefix(copyPath, tempDir))

		// Simulate yt-dlp writing cookies back on exit.
		require.NoError(t, os.WriteFile(copyPath, []byte("updated"), 0o600))

		srcData, err := os.ReadFile(srcPath)
		require.NoError(t, err)
		assert.Equal(t, original, string(srcData))

		cleanup()
		_, statErr := os.Stat(copyPath)
		assert.True(t, os.IsNotExist(statErr))
	})

	t.Run("unreadable cookie file returns ErrCookiesUnreadable", func(t *testing.T) {
		t.Parallel()

		cookiesDir := t.TempDir()
		srcPath := filepath.Join(cookiesDir, "youtube.txt")
		require.NoError(t, os.WriteFile(srcPath, []byte("secret"), 0o600))

		cfg := config.Config{
			CookiesDir: cookiesDir,
			TempDir:    t.TempDir(),
		}
		_, cleanup, err := prepareTempCookiesFile(cfg, model.PlatformYouTube, func(path string) (*os.File, error) {
			return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrPermission}
		})
		defer cleanup()
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrCookiesUnreadable)
		assert.ErrorIs(t, err, os.ErrPermission)
		assert.NotErrorIs(t, err, ErrUpstreamBlocked)
	})
}

func TestExecRunnerUsesWritableCookieCopy(t *testing.T) {
	t.Parallel()

	binDir := t.TempDir()
	cookiesDir := t.TempDir()
	tempDir := t.TempDir()

	srcCookie := filepath.Join(cookiesDir, "youtube.txt")
	originalCookie := "# Netscape HTTP Cookie File\n"
	require.NoError(t, os.WriteFile(srcCookie, []byte(originalCookie), 0o444))

	fakeYTDLP := filepath.Join(binDir, "yt-dlp")
	script := `#!/bin/sh
set -eu
cookie_file=""
out_dir=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --cookies)
      cookie_file="$2"
      shift 2
      ;;
    -o)
      out_dir="$(dirname "$2")"
      shift 2
      ;;
    *)
      shift
      ;;
  esac
done
if [ -z "$cookie_file" ] || [ "$cookie_file" = "` + srcCookie + `" ]; then
  echo "expected writable temp cookie copy, got: $cookie_file" >&2
  exit 1
fi
printf '\n# modified by yt-dlp\n' >> "$cookie_file"
if [ -n "$out_dir" ]; then
  printf 'audio-bytes' > "$out_dir/01_abc.mp3"
  printf '{"id":"abc","title":"Song","ext":"mp3"}\n'
else
  printf '{"id":"abc","title":"Song","entries":[{"id":"abc","title":"Song"}]}\n'
fi
`
	require.NoError(t, os.WriteFile(fakeYTDLP, []byte(script), 0o755))

	runner := NewExecRunner(config.Config{
		YTDLPPath:        fakeYTDLP,
		CookiesDir:       cookiesDir,
		TempDir:          tempDir,
		MaxPlaylistItems: 5,
	})

	meta, err := runner.GetInfo(t.Context(), "https://www.youtube.com/watch?v=abc", model.PlatformYouTube, false)
	require.NoError(t, err)
	assert.Equal(t, "abc", meta.ID)

	results, err := runner.Search(t.Context(), model.PlatformYouTube, "song", 1, "")
	require.NoError(t, err)
	require.Len(t, results, 1)

	outDir := t.TempDir()
	_, files, err := runner.Download(t.Context(), DownloadOptions{
		Target:    "https://www.youtube.com/watch?v=abc",
		Platform:  model.PlatformYouTube,
		MediaType: "audio",
		OutputDir: outDir,
	}, nil)
	require.NoError(t, err)
	require.Len(t, files, 1)

	srcAfter, err := os.ReadFile(srcCookie)
	require.NoError(t, err)
	assert.Equal(t, originalCookie, string(srcAfter))

	entries, err := os.ReadDir(tempDir)
	require.NoError(t, err)
	assert.Empty(t, entries, "temp cookie copies must be removed after each invocation")
}

func TestClassifyError(t *testing.T) {
	t.Parallel()

	baseErr := errors.New("exit status 1")
	tests := []struct {
		name       string
		stderr     string
		wantErr    error
		notWantErr error
	}{
		{
			name:       "permission denied on cookies path is not upstream blocked",
			stderr:     "Traceback (most recent call last):\nPermissionError: [Errno 13] Permission denied: '/app/cookies/youtube.txt'",
			notWantErr: ErrUpstreamBlocked,
		},
		{
			name:       "read-only filesystem on cookies path is not upstream blocked",
			stderr:     "OSError: [Errno 30] Read-only file system: '/app/cookies/youtube.txt'",
			notWantErr: ErrUpstreamBlocked,
		},
		{
			name:    "bot check requesting cookies maps to upstream blocked",
			stderr:  "ERROR: [youtube] abc: Sign in to confirm you're not a bot. Use --cookies-from-browser or --cookies for the authentication.",
			wantErr: ErrUpstreamBlocked,
		},
		{
			name:    "video unavailable maps to media not found",
			stderr:  "ERROR: [youtube] abc: Video unavailable",
			wantErr: ErrMediaNotFound,
		},
		{
			name:    "max filesize maps to media too large",
			stderr:  "ERROR: File is larger than max-filesize (104857600 bytes)",
			wantErr: ErrMediaTooLarge,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := classifyError(tt.stderr, baseErr)
			require.Error(t, err)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
			}
			if tt.notWantErr != nil {
				assert.NotErrorIs(t, err, tt.notWantErr)
			}
		})
	}
}

func TestExecRunnerCookieRotationAndFailover(t *testing.T) {
	t.Parallel()

	t.Run("rotates across multiple youtube cookies and fails over on upstream block", func(t *testing.T) {
		t.Parallel()

		binDir := t.TempDir()
		cookiesDir := t.TempDir()
		tempDir := t.TempDir()
		ytCookiesDir := filepath.Join(cookiesDir, "youtube")
		require.NoError(t, os.MkdirAll(ytCookiesDir, 0o750))

		require.NoError(t, os.WriteFile(filepath.Join(ytCookiesDir, "acc1.txt"), []byte("COOKIE_ID=acc1\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(ytCookiesDir, "acc2.txt"), []byte("COOKIE_ID=acc2\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(ytCookiesDir, "acc3.txt"), []byte("COOKIE_ID=acc3\n"), 0o600))

		usedLog := filepath.Join(t.TempDir(), "used_cookies.log")
		fakeYTDLP := filepath.Join(binDir, "yt-dlp")
		script := `#!/bin/sh
set -eu
cookie_file=""
out_dir=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --cookies)
      cookie_file="$2"
      shift 2
      ;;
    -o)
      out_dir="$(dirname "$2")"
      shift 2
      ;;
    *)
      shift
      ;;
  esac
done
cookie_id=$(grep -m1 '^COOKIE_ID=' "$cookie_file" | cut -d= -f2)
printf '%s\n' "$cookie_id" >> "` + usedLog + `"
if [ "$cookie_id" = "acc1" ]; then
  if [ -n "$out_dir" ]; then
    printf 'partial' > "$out_dir/01_abc.mp3.part"
  fi
  echo "ERROR: [youtube] abc: Sign in to confirm you're not a bot. Use --cookies for authentication." >&2
  exit 1
fi
if [ -n "$out_dir" ]; then
  printf 'audio-bytes' > "$out_dir/01_abc.mp3"
  printf '{"id":"abc","title":"Song","ext":"mp3"}\n'
else
  printf '{"id":"abc","title":"Song","entries":[{"id":"abc","title":"Song"}]}\n'
fi
`
		require.NoError(t, os.WriteFile(fakeYTDLP, []byte(script), 0o755))

		runner := NewExecRunner(config.Config{
			YTDLPPath:        fakeYTDLP,
			CookiesDir:       cookiesDir,
			TempDir:          tempDir,
			CookieCooldown:   5 * time.Minute,
			CookieMaxRetries: 2,
			MaxPlaylistItems: 5,
		})

		// Call 1 (GetInfo): starts at acc1 -> blocked -> fails over to acc2 and succeeds.
		meta, err := runner.GetInfo(t.Context(), "https://www.youtube.com/watch?v=abc", model.PlatformYouTube, false)
		require.NoError(t, err)
		assert.Equal(t, "abc", meta.ID)

		// Call 2 (Search): acc1 is in cooldown, cursor is at acc3 -> uses acc3.
		results, err := runner.Search(t.Context(), model.PlatformYouTube, "song", 1, "")
		require.NoError(t, err)
		require.Len(t, results, 1)

		// Call 3 (Download): acc1 is still in cooldown -> skips acc1 and uses acc2.
		outDir := t.TempDir()
		_, files, err := runner.Download(t.Context(), DownloadOptions{
			Target:    "https://www.youtube.com/watch?v=abc",
			Platform:  model.PlatformYouTube,
			MediaType: "audio",
			OutputDir: outDir,
		}, nil)
		require.NoError(t, err)
		require.Len(t, files, 1)

		logBytes, err := os.ReadFile(usedLog)
		require.NoError(t, err)
		used := strings.Fields(string(logBytes))
		assert.Equal(t, []string{"acc1", "acc2", "acc3", "acc2"}, used)
	})

	t.Run("does not retry on non-cookie errors like video unavailable", func(t *testing.T) {
		t.Parallel()

		binDir := t.TempDir()
		cookiesDir := t.TempDir()
		ytCookiesDir := filepath.Join(cookiesDir, "youtube")
		require.NoError(t, os.MkdirAll(ytCookiesDir, 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(ytCookiesDir, "acc1.txt"), []byte("COOKIE_ID=acc1\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(ytCookiesDir, "acc2.txt"), []byte("COOKIE_ID=acc2\n"), 0o600))

		usedLog := filepath.Join(t.TempDir(), "used_cookies.log")
		fakeYTDLP := filepath.Join(binDir, "yt-dlp")
		script := `#!/bin/sh
set -eu
cookie_file=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --cookies)
      cookie_file="$2"
      shift 2
      ;;
    *)
      shift
      ;;
  esac
done
cookie_id=$(grep -m1 '^COOKIE_ID=' "$cookie_file" | cut -d= -f2)
printf '%s\n' "$cookie_id" >> "` + usedLog + `"
echo "ERROR: [youtube] abc: Video unavailable" >&2
exit 1
`
		require.NoError(t, os.WriteFile(fakeYTDLP, []byte(script), 0o755))

		runner := NewExecRunner(config.Config{
			YTDLPPath:        fakeYTDLP,
			CookiesDir:       cookiesDir,
			TempDir:          t.TempDir(),
			CookieCooldown:   5 * time.Minute,
			CookieMaxRetries: 2,
		})

		_, err := runner.GetInfo(t.Context(), "https://www.youtube.com/watch?v=abc", model.PlatformYouTube, false)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrMediaNotFound)

		logBytes, err := os.ReadFile(usedLog)
		require.NoError(t, err)
		used := strings.Fields(string(logBytes))
		assert.Equal(t, []string{"acc1"}, used)
		assert.Equal(t, 2, runner.cookiePool.HealthyCount(ResolveCookiesFiles(runner.cfg, model.PlatformYouTube)))
	})

	t.Run("caps retry attempts by CookieMaxRetries when all cookies fail", func(t *testing.T) {
		t.Parallel()

		binDir := t.TempDir()
		cookiesDir := t.TempDir()
		ytCookiesDir := filepath.Join(cookiesDir, "youtube")
		require.NoError(t, os.MkdirAll(ytCookiesDir, 0o750))
		for _, name := range []string{"acc1.txt", "acc2.txt", "acc3.txt", "acc4.txt"} {
			require.NoError(t, os.WriteFile(filepath.Join(ytCookiesDir, name), []byte("COOKIE_ID="+name+"\n"), 0o600))
		}

		usedLog := filepath.Join(t.TempDir(), "used_cookies.log")
		fakeYTDLP := filepath.Join(binDir, "yt-dlp")
		script := `#!/bin/sh
set -eu
cookie_file=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --cookies)
      cookie_file="$2"
      shift 2
      ;;
    *)
      shift
      ;;
  esac
done
cookie_id=$(grep -m1 '^COOKIE_ID=' "$cookie_file" | cut -d= -f2)
printf '%s\n' "$cookie_id" >> "` + usedLog + `"
echo "ERROR: [youtube] abc: HTTP Error 429: Too Many Requests" >&2
exit 1
`
		require.NoError(t, os.WriteFile(fakeYTDLP, []byte(script), 0o755))

		runner := NewExecRunner(config.Config{
			YTDLPPath:        fakeYTDLP,
			CookiesDir:       cookiesDir,
			TempDir:          t.TempDir(),
			CookieCooldown:   5 * time.Minute,
			CookieMaxRetries: 1, // 1 initial attempt + 1 retry = 2 attempts max
		})

		_, err := runner.GetInfo(t.Context(), "https://www.youtube.com/watch?v=abc", model.PlatformYouTube, false)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrUpstreamBlocked)

		logBytes, err := os.ReadFile(usedLog)
		require.NoError(t, err)
		used := strings.Fields(string(logBytes))
		assert.Equal(t, []string{"acc1.txt", "acc2.txt"}, used)
	})
}
