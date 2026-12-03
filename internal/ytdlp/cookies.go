package ytdlp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/justpiple/ytdlp-api/internal/config"
	"github.com/justpiple/ytdlp-api/internal/model"
)

const (
	defaultCookieCooldown = 5 * time.Minute
	// MaxCookieFileBytes bounds cookie uploads to prevent oversized payloads.
	MaxCookieFileBytes = 2 << 20
)

var (
	// ErrInvalidCookie indicates malformed Netscape cookie content or an invalid cookie entry name.
	ErrInvalidCookie = errors.New("ytdlp: invalid cookie payload or name")
	// ErrCookieNotFound indicates the requested cookie entry or platform cookie set does not exist.
	ErrCookieNotFound = errors.New("ytdlp: cookie not found")
)

// SupportedCookiePlatforms returns all platforms accepted by the cookie management API.
func SupportedCookiePlatforms() []model.Platform {
	return []model.Platform{
		model.PlatformYouTube,
		model.PlatformTikTok,
		model.PlatformInstagram,
		model.PlatformThreads,
		model.PlatformTwitter,
		model.PlatformSoundCloud,
		model.PlatformFacebook,
		model.PlatformPinterest,
		model.PlatformGeneric,
	}
}

// ParseCookiePlatform parses a platform identifier for cookie operations,
// accepting "default" and "global" as aliases for PlatformGeneric.
func ParseCookiePlatform(raw string) (model.Platform, error) {
	normalized := strings.ToLower(strings.TrimSpace(raw))
	if normalized == "default" || normalized == "global" {
		return model.PlatformGeneric, nil
	}
	p := model.ParsePlatform(normalized)
	if p == model.PlatformUnknown {
		return model.PlatformUnknown, fmt.Errorf("%w: unsupported cookie platform %q", ErrUnsupportedPlatform, raw)
	}
	return p, nil
}

// ResolveCookiesFiles discovers all matching Netscape cookie files for platform
// in deterministic order:
//  1. <CookiesDir>/<platform>.txt
//  2. <CookiesDir>/<platform>_*.txt and <CookiesDir>/<platform>-*.txt (sorted)
//  3. <CookiesDir>/<platform>/*.txt (sorted)
//
// If no platform-specific files exist, it falls back to generic cookies in
// CookiesDir (cookies.txt, cookies_*.txt, cookies-*.txt, generic/*.txt) and
// finally to cfg.CookiesFile.
func ResolveCookiesFiles(cfg config.Config, platform model.Platform) []string {
	paths := []string{}
	seen := map[string]struct{}{}

	if cfg.CookiesDir != "" {
		if platform != model.PlatformUnknown && platform != model.PlatformGeneric {
			paths = collectPlatformCookies(cfg.CookiesDir, platform, paths, seen)
		}
		if len(paths) == 0 {
			paths = collectPlatformCookies(cfg.CookiesDir, model.PlatformGeneric, paths, seen)
		}
	}

	if len(paths) == 0 && cfg.CookiesFile != "" {
		paths = appendValidCookieFile(paths, seen, cfg.CookiesFile)
	}

	return paths
}

func collectPlatformCookies(
	cookiesDir string,
	platform model.Platform,
	paths []string,
	seen map[string]struct{},
) []string {
	if cookiesDir == "" || platform == model.PlatformUnknown {
		return paths
	}

	filePrefix := platform.String()
	subDirName := platform.String()
	if platform == model.PlatformGeneric {
		filePrefix = "cookies"
	}

	exact := filepath.Join(cookiesDir, filePrefix+".txt")
	paths = appendValidCookieFile(paths, seen, exact)

	if entries, err := os.ReadDir(cookiesDir); err == nil {
		var prefixed []string
		for _, entry := range entries {
			name := entry.Name()
			if !isCookieTXTName(name) {
				continue
			}
			lower := strings.ToLower(name)
			if strings.HasPrefix(lower, filePrefix+"_") || strings.HasPrefix(lower, filePrefix+"-") {
				prefixed = append(prefixed, filepath.Join(cookiesDir, name))
			}
		}
		sort.Strings(prefixed)
		for _, candidate := range prefixed {
			paths = appendValidCookieFile(paths, seen, candidate)
		}
	}

	subDir := filepath.Join(cookiesDir, subDirName)
	if entries, err := os.ReadDir(subDir); err == nil {
		var nested []string
		for _, entry := range entries {
			name := entry.Name()
			if !isCookieTXTName(name) {
				continue
			}
			nested = append(nested, filepath.Join(subDir, name))
		}
		sort.Strings(nested)
		for _, candidate := range nested {
			paths = appendValidCookieFile(paths, seen, candidate)
		}
	}

	return paths
}

// ResolveCookiesFile finds the primary Netscape cookies file for platform,
// falling back to generic cookies or cfg.CookiesFile if no platform file exists.
func ResolveCookiesFile(cfg config.Config, platform model.Platform) string {
	files := ResolveCookiesFiles(cfg, platform)
	if len(files) == 0 {
		return ""
	}
	return files[0]
}

// PrepareTempCookiesFile copies the primary resolved cookies file into a private
// writable temporary file so CLI tools work safely with read-only mounts and
// concurrent requests.
func PrepareTempCookiesFile(cfg config.Config, platform model.Platform) (config.Config, func(), error) {
	return PrepareTempCookiesFileFromPath(cfg, ResolveCookiesFile(cfg, platform))
}

// PrepareTempCookiesFileFromPath copies srcPath into a private writable temporary
// file and returns a cloned Config pointing CookiesFile to that copy.
func PrepareTempCookiesFileFromPath(cfg config.Config, srcPath string) (config.Config, func(), error) {
	return prepareTempCookiesFileFromPath(cfg, srcPath, os.Open)
}

func prepareTempCookiesFile(
	cfg config.Config,
	platform model.Platform,
	openFile func(string) (*os.File, error),
) (config.Config, func(), error) {
	return prepareTempCookiesFileFromPath(cfg, ResolveCookiesFile(cfg, platform), openFile)
}

func prepareTempCookiesFileFromPath(
	cfg config.Config,
	srcPath string,
	openFile func(string) (*os.File, error),
) (config.Config, func(), error) {
	noop := func() {}
	if strings.TrimSpace(srcPath) == "" {
		return cfg, noop, nil
	}

	src, err := openFile(srcPath)
	if err != nil {
		return config.Config{}, noop, fmt.Errorf(
			"%w: %q (ensure the service user has read access, e.g. chmod 644): %w",
			ErrCookiesUnreadable,
			srcPath,
			err,
		)
	}
	defer func() { _ = src.Close() }()

	tempDir := strings.TrimSpace(cfg.TempDir)
	if tempDir == "" {
		tempDir = os.TempDir()
	} else if mkErr := os.MkdirAll(tempDir, 0o750); mkErr != nil {
		tempDir = os.TempDir()
	}

	dst, err := os.CreateTemp(tempDir, "cookies-*.txt")
	if err != nil {
		return config.Config{}, noop, fmt.Errorf("creating temp cookies file: %w", err)
	}
	dstPath := dst.Name()
	cleanup := func() { _ = os.Remove(dstPath) }

	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		cleanup()
		return config.Config{}, noop, fmt.Errorf("copying cookies file %q: %w", srcPath, err)
	}
	if err := dst.Close(); err != nil {
		cleanup()
		return config.Config{}, noop, fmt.Errorf("closing temp cookies file: %w", err)
	}

	runCfg := cfg
	runCfg.CookiesDir = ""
	runCfg.CookiesFile = dstPath
	return runCfg, cleanup, nil
}

func isCookieTXTName(name string) bool {
	if name == "" || strings.HasPrefix(name, ".") {
		return false
	}
	return strings.EqualFold(filepath.Ext(name), ".txt")
}

func appendValidCookieFile(paths []string, seen map[string]struct{}, candidate string) []string {
	clean := filepath.Clean(candidate)
	if _, exists := seen[clean]; exists {
		return paths
	}
	info, err := os.Stat(clean)
	if err != nil || info.IsDir() {
		return paths
	}
	seen[clean] = struct{}{}
	return append(paths, clean)
}

// ValidateCookieName validates a cookie entry name (stripping an optional .txt suffix)
// or generates a random identifier when raw is empty.
func ValidateCookieName(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		var b [4]byte
		if _, err := rand.Read(b[:]); err != nil {
			return "", fmt.Errorf("generating cookie name: %w", err)
		}
		return "acc_" + hex.EncodeToString(b[:]), nil
	}

	if len(trimmed) > 4 && strings.EqualFold(filepath.Ext(trimmed), ".txt") {
		trimmed = trimmed[:len(trimmed)-4]
	}

	if len(trimmed) == 0 || len(trimmed) > 64 {
		return "", fmt.Errorf("%w: name must be 1-64 characters", ErrInvalidCookie)
	}
	for i := range len(trimmed) {
		ch := trimmed[i]
		isAlphaNum := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')
		isSep := ch == '_' || ch == '-'
		if (i == 0 && !isAlphaNum) || (!isAlphaNum && !isSep) {
			return "", fmt.Errorf("%w: name must start with alphanumeric and contain only [a-zA-Z0-9_-]", ErrInvalidCookie)
		}
	}
	return trimmed, nil
}

// ValidateNetscapeCookies validates that raw contains at least one Netscape HTTP cookie
// line and normalizes line endings, UTF-8 BOM, and whitespace-separated exports into
// canonical 7-field tab-separated Netscape format.
func ValidateNetscapeCookies(raw string) (string, error) {
	cleaned := strings.TrimPrefix(raw, "\uFEFF")
	if len(cleaned) == 0 {
		return "", fmt.Errorf("%w: cookie content is empty", ErrInvalidCookie)
	}
	if len(cleaned) > MaxCookieFileBytes {
		return "", fmt.Errorf("%w: cookie content exceeds %d bytes", ErrInvalidCookie, MaxCookieFileBytes)
	}

	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")
	cleaned = strings.ReplaceAll(cleaned, "\r", "\n")

	lines := strings.Split(cleaned, "\n")
	outLines := make([]string, 0, len(lines))
	validLines := 0

	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			outLines = append(outLines, "")
			continue
		}

		leftTrimmed := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(leftTrimmed, "#") && !strings.HasPrefix(leftTrimmed, "#HttpOnly_") {
			outLines = append(outLines, strings.TrimRight(leftTrimmed, " \t"))
			continue
		}

		normalizedLine, err := normalizeNetscapeCookieLine(leftTrimmed)
		if err != nil {
			return "", err
		}
		outLines = append(outLines, normalizedLine)
		validLines++
	}

	if validLines == 0 {
		return "", fmt.Errorf("%w: no Netscape cookie entries found", ErrInvalidCookie)
	}

	result := strings.Join(outLines, "\n")
	if !strings.HasSuffix(result, "\n") {
		result += "\n"
	}
	return result, nil
}

func normalizeNetscapeCookieLine(line string) (string, error) {
	var fields []string
	if strings.Contains(line, "\t") {
		fields = strings.Split(line, "\t")
		if len(fields) > 7 {
			fields = append(fields[:6], strings.Join(fields[6:], "\t"))
		} else if len(fields) == 6 {
			fields = append(fields, "")
		}
	} else {
		parts := strings.Fields(line)
		switch {
		case len(parts) == 6:
			fields = append(parts, "")
		case len(parts) >= 7:
			fields = append(parts[:6], strings.Join(parts[6:], " "))
		default:
			fields = parts
		}
	}

	if len(fields) != 7 {
		return "", fmt.Errorf("%w: cookie lines must have 7 tab-separated Netscape fields", ErrInvalidCookie)
	}

	domainRaw := strings.TrimSpace(fields[0])
	domain := strings.TrimPrefix(domainRaw, "#HttpOnly_")
	if domain == "" || strings.ContainsAny(domain, " \t") {
		return "", fmt.Errorf("%w: invalid cookie domain %q", ErrInvalidCookie, fields[0])
	}
	if !isNetscapeBool(fields[1]) || !isNetscapeBool(fields[3]) {
		return "", fmt.Errorf("%w: invalid boolean flag in Netscape cookie line", ErrInvalidCookie)
	}

	cookiePath := strings.TrimSpace(fields[2])
	cookieName := strings.TrimSpace(fields[5])
	if cookiePath == "" || cookieName == "" {
		return "", fmt.Errorf("%w: cookie path and name must be non-empty", ErrInvalidCookie)
	}

	expStr, err := normalizeNetscapeExpiration(fields[4])
	if err != nil {
		return "", fmt.Errorf("%w: invalid expiration timestamp %q", ErrInvalidCookie, fields[4])
	}

	return strings.Join([]string{
		domainRaw,
		strings.ToUpper(strings.TrimSpace(fields[1])),
		cookiePath,
		strings.ToUpper(strings.TrimSpace(fields[3])),
		expStr,
		cookieName,
		fields[6],
	}, "\t"), nil
}

func normalizeNetscapeExpiration(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "0", nil
	}
	if v, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		return strconv.FormatInt(v, 10), nil
	}
	f, err := strconv.ParseFloat(trimmed, 64)
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(int64(f), 10), nil
}

func isNetscapeBool(v string) bool {
	upper := strings.ToUpper(strings.TrimSpace(v))
	return upper == "TRUE" || upper == "FALSE"
}

// SaveCookie validates and atomically writes a Netscape cookie file under
// <CookiesDir>/<platform>/<name>.txt and resets any active cooldown on that path.
func SaveCookie(
	cfg config.Config,
	pool *CookiePool,
	platform model.Platform,
	rawName string,
	rawContent string,
) (model.CookieEntry, bool, error) {
	if platform == model.PlatformUnknown {
		return model.CookieEntry{}, false, fmt.Errorf("%w: invalid platform", ErrUnsupportedPlatform)
	}
	cookiesDir := strings.TrimSpace(cfg.CookiesDir)
	if cookiesDir == "" {
		return model.CookieEntry{}, false, errors.New("cookies directory is not configured")
	}

	name, err := ValidateCookieName(rawName)
	if err != nil {
		return model.CookieEntry{}, false, err
	}
	content, err := ValidateNetscapeCookies(rawContent)
	if err != nil {
		return model.CookieEntry{}, false, err
	}

	if err := os.MkdirAll(cookiesDir, 0o750); err != nil {
		return model.CookieEntry{}, false, fmt.Errorf("creating cookies directory: %w", err)
	}

	root, err := os.OpenRoot(cookiesDir)
	if err != nil {
		return model.CookieEntry{}, false, fmt.Errorf("opening cookies root: %w", err)
	}
	defer func() { _ = root.Close() }()

	platDir := platform.String()
	if err := root.MkdirAll(platDir, 0o750); err != nil {
		return model.CookieEntry{}, false, fmt.Errorf("creating platform cookies dir: %w", err)
	}

	relPath := filepath.ToSlash(filepath.Join(platDir, name+".txt"))
	_, statErr := root.Stat(relPath)
	created := errors.Is(statErr, os.ErrNotExist)

	var randSuffix [6]byte
	_, _ = rand.Read(randSuffix[:])
	tmpRel := filepath.ToSlash(filepath.Join(platDir, ".tmp-"+hex.EncodeToString(randSuffix[:])))

	f, err := root.OpenFile(tmpRel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return model.CookieEntry{}, false, fmt.Errorf("creating temp cookie file: %w", err)
	}
	if _, writeErr := io.WriteString(f, content); writeErr != nil {
		_ = f.Close()
		_ = root.Remove(tmpRel)
		return model.CookieEntry{}, false, fmt.Errorf("writing cookie file: %w", writeErr)
	}
	if closeErr := f.Close(); closeErr != nil {
		_ = root.Remove(tmpRel)
		return model.CookieEntry{}, false, fmt.Errorf("closing cookie file: %w", closeErr)
	}
	if err := root.Rename(tmpRel, relPath); err != nil {
		_ = root.Remove(tmpRel)
		return model.CookieEntry{}, false, fmt.Errorf("activating cookie file: %w", err)
	}

	info, err := root.Stat(relPath)
	if err != nil {
		return model.CookieEntry{}, false, fmt.Errorf("stat saved cookie file: %w", err)
	}

	fullPath := filepath.Clean(filepath.Join(cookiesDir, relPath))
	pool.MarkHealthy(fullPath)

	return model.CookieEntry{
		Platform:  platform.String(),
		Name:      name,
		Filename:  relPath,
		Source:    "managed",
		SizeBytes: info.Size(),
		UpdatedAt: info.ModTime().UTC(),
		Healthy:   true,
	}, created, nil
}

// ListCookies enumerates stored cookies (without exposing secrets) and reports
// per-cookie health/cooldown status from pool.
func ListCookies(
	cfg config.Config,
	pool *CookiePool,
	filterPlatform *model.Platform,
) (model.CookieListResponse, error) {
	platforms := SupportedCookiePlatforms()
	if filterPlatform != nil {
		if *filterPlatform == model.PlatformUnknown {
			return model.CookieListResponse{}, fmt.Errorf("%w: unknown platform", ErrUnsupportedPlatform)
		}
		platforms = []model.Platform{*filterPlatform}
	}

	entries := []model.CookieEntry{}
	healthyCount := 0
	seen := map[string]struct{}{}

	for _, p := range platforms {
		files := collectPlatformCookies(cfg.CookiesDir, p, []string{}, map[string]struct{}{})
		for _, fullPath := range files {
			if _, ok := seen[fullPath]; ok {
				continue
			}
			seen[fullPath] = struct{}{}

			entry, ok := buildCookieEntry(cfg.CookiesDir, p, fullPath, "managed", pool)
			if !ok {
				continue
			}
			if entry.Healthy {
				healthyCount++
			}
			entries = append(entries, entry)
		}
	}

	includeGlobal := filterPlatform == nil || *filterPlatform == model.PlatformGeneric
	if includeGlobal && cfg.CookiesFile != "" {
		cleanGlobal := filepath.Clean(cfg.CookiesFile)
		if _, ok := seen[cleanGlobal]; !ok {
			if entry, exists := buildCookieEntry(cfg.CookiesDir, model.PlatformGeneric, cleanGlobal, "global", pool); exists {
				if entry.Healthy {
					healthyCount++
				}
				entries = append(entries, entry)
			}
		}
	}

	return model.CookieListResponse{
		CookiesDir: cfg.CookiesDir,
		Total:      len(entries),
		Healthy:    healthyCount,
		Cookies:    entries,
	}, nil
}

func buildCookieEntry(
	cookiesDir string,
	platform model.Platform,
	fullPath string,
	defaultSource string,
	pool *CookiePool,
) (model.CookieEntry, bool) {
	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		return model.CookieEntry{}, false
	}

	label := FormatCookieLabel(cookiesDir, fullPath)
	source := defaultSource
	name := strings.TrimSuffix(filepath.Base(fullPath), filepath.Ext(fullPath))

	if source != "global" {
		managedPrefix := platform.String() + "/"
		if strings.HasPrefix(label, managedPrefix) {
			source = "managed"
			name = strings.TrimPrefix(label, managedPrefix)
			name = strings.TrimSuffix(name, filepath.Ext(name))
		} else {
			source = "legacy"
		}
	}

	healthy := pool.IsHealthy(fullPath)
	var cooldownPtr *time.Time
	if until, cooled := pool.CooldownUntil(fullPath); cooled {
		u := until.UTC()
		cooldownPtr = &u
	}

	return model.CookieEntry{
		Platform:      platform.String(),
		Name:          name,
		Filename:      label,
		Source:        source,
		SizeBytes:     info.Size(),
		UpdatedAt:     info.ModTime().UTC(),
		Healthy:       healthy,
		CooldownUntil: cooldownPtr,
	}, true
}

// DeleteCookie deletes a single cookie entry for platform inside CookiesDir and
// clears any cooldown state for that file.
func DeleteCookie(
	cfg config.Config,
	pool *CookiePool,
	platform model.Platform,
	rawName string,
) (model.CookieDeleteResponse, error) {
	if platform == model.PlatformUnknown {
		return model.CookieDeleteResponse{}, fmt.Errorf("%w: invalid platform", ErrUnsupportedPlatform)
	}
	cookiesDir := strings.TrimSpace(cfg.CookiesDir)
	if cookiesDir == "" {
		return model.CookieDeleteResponse{}, ErrCookieNotFound
	}

	name, err := ValidateCookieName(rawName)
	if err != nil {
		return model.CookieDeleteResponse{}, err
	}

	root, err := os.OpenRoot(cookiesDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return model.CookieDeleteResponse{}, ErrCookieNotFound
		}
		return model.CookieDeleteResponse{}, fmt.Errorf("opening cookies root: %w", err)
	}
	defer func() { _ = root.Close() }()

	candidates := []string{
		filepath.ToSlash(filepath.Join(platform.String(), name+".txt")),
	}
	// Allow deleting legacy root-level cookie files by name (e.g. "default" -> "<platform>.txt" or "youtube_1").
	filePrefix := platform.String()
	if platform == model.PlatformGeneric {
		filePrefix = "cookies"
	}
	if name == "default" || name == filePrefix {
		candidates = append(candidates, filePrefix+".txt")
	}
	if strings.HasPrefix(strings.ToLower(name), filePrefix+"_") || strings.HasPrefix(strings.ToLower(name), filePrefix+"-") {
		candidates = append(candidates, name+".txt")
	}

	for _, rel := range candidates {
		info, statErr := root.Stat(rel)
		if statErr != nil || info.IsDir() {
			continue
		}
		if rmErr := root.Remove(rel); rmErr != nil {
			return model.CookieDeleteResponse{}, fmt.Errorf("removing cookie %q: %w", rel, rmErr)
		}
		fullPath := filepath.Clean(filepath.Join(cookiesDir, rel))
		pool.MarkHealthy(fullPath)
		return model.CookieDeleteResponse{
			Platform: platform.String(),
			Deleted:  []string{rel},
			Count:    1,
		}, nil
	}

	return model.CookieDeleteResponse{}, ErrCookieNotFound
}

// DeletePlatformCookies removes all cookie files belonging to platform inside CookiesDir.
func DeletePlatformCookies(
	cfg config.Config,
	pool *CookiePool,
	platform model.Platform,
) (model.CookieDeleteResponse, error) {
	if platform == model.PlatformUnknown {
		return model.CookieDeleteResponse{}, fmt.Errorf("%w: invalid platform", ErrUnsupportedPlatform)
	}
	cookiesDir := strings.TrimSpace(cfg.CookiesDir)
	if cookiesDir == "" {
		return model.CookieDeleteResponse{}, ErrCookieNotFound
	}

	files := collectPlatformCookies(cookiesDir, platform, []string{}, map[string]struct{}{})
	if len(files) == 0 {
		return model.CookieDeleteResponse{}, ErrCookieNotFound
	}

	root, err := os.OpenRoot(cookiesDir)
	if err != nil {
		return model.CookieDeleteResponse{}, fmt.Errorf("opening cookies root: %w", err)
	}
	defer func() { _ = root.Close() }()

	deleted := make([]string, 0, len(files))
	for _, fullPath := range files {
		rel := FormatCookieLabel(cookiesDir, fullPath)
		if rmErr := root.Remove(rel); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return model.CookieDeleteResponse{}, fmt.Errorf("removing cookie %q: %w", rel, rmErr)
		}
		pool.MarkHealthy(fullPath)
		deleted = append(deleted, rel)
	}

	return model.CookieDeleteResponse{
		Platform: platform.String(),
		Deleted:  deleted,
		Count:    len(deleted),
	}, nil
}

// CookiePoolOption configures a CookiePool.
type CookiePoolOption func(*CookiePool)

// WithCookieCooldown sets how long a failing cookie file is skipped before being retried.
// A zero duration disables cooldown tracking while preserving round-robin rotation.
func WithCookieCooldown(d time.Duration) CookiePoolOption {
	return func(p *CookiePool) {
		if d >= 0 {
			p.cooldown = d
		}
	}
}

// WithCookieClock overrides the clock used for cooldown expiration (intended for tests).
func WithCookieClock(fn func() time.Time) CookiePoolOption {
	return func(p *CookiePool) {
		if fn != nil {
			p.nowFn = fn
		}
	}
}

// CookiePool coordinates thread-safe round-robin cookie selection and temporary
// cooldowns across concurrent requests.
type CookiePool struct {
	mu        sync.Mutex
	cooldown  time.Duration
	nowFn     func() time.Time
	cursors   map[model.Platform]int
	cooldowns map[string]time.Time
	unhealthy map[string]struct{}
}

// NewCookiePool creates a CookiePool with optional cooldown and clock settings.
func NewCookiePool(opts ...CookiePoolOption) *CookiePool {
	p := &CookiePool{
		cooldown:  defaultCookieCooldown,
		nowFn:     time.Now,
		cursors:   map[model.Platform]int{},
		cooldowns: map[string]time.Time{},
		unhealthy: map[string]struct{}{},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	return p
}

// Next selects the next cookie path for platform from candidates, skipping paths
// in tried and paths currently in cooldown. If tried is empty and every candidate
// is in cooldown, Next falls back to the candidate whose cooldown expires soonest.
func (p *CookiePool) Next(platform model.Platform, candidates []string, tried map[string]struct{}) (string, bool) {
	if len(candidates) == 0 {
		return "", false
	}
	if p == nil {
		for _, cand := range candidates {
			if _, ok := tried[cand]; !ok {
				return cand, true
			}
		}
		return "", false
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.cursors == nil {
		p.cursors = map[model.Platform]int{}
	}
	if p.cooldowns == nil {
		p.cooldowns = map[string]time.Time{}
	}

	now := p.now()
	n := len(candidates)
	start := p.cursors[platform] % n

	bestCooledIdx := -1
	var earliestExpiry time.Time

	for i := range n {
		idx := (start + i) % n
		cand := candidates[idx]
		if _, alreadyTried := tried[cand]; alreadyTried {
			continue
		}

		if until, cooled := p.cooldowns[cand]; cooled {
			if until.After(now) {
				if bestCooledIdx == -1 || until.Before(earliestExpiry) {
					bestCooledIdx = idx
					earliestExpiry = until
				}
				continue
			}
			delete(p.cooldowns, cand)
		}

		p.cursors[platform] = (idx + 1) % n
		return cand, true
	}

	// Only fall back to a cooled-down cookie on the initial attempt so retries do not
	// hammer known rate-limited or bot-flagged accounts after a healthy attempt failed.
	if len(tried) == 0 && bestCooledIdx >= 0 {
		p.cursors[platform] = (bestCooledIdx + 1) % n
		return candidates[bestCooledIdx], true
	}

	return "", false
}

// MarkFailed marks path unhealthy and puts it into cooldown for the configured duration.
// Health is only restored by an explicit MarkHealthy call after a successful request.
func (p *CookiePool) MarkFailed(path string) {
	if p == nil || path == "" || p.cooldown <= 0 {
		return
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.cooldowns == nil {
		p.cooldowns = map[string]time.Time{}
	}
	if p.unhealthy == nil {
		p.unhealthy = map[string]struct{}{}
	}
	p.unhealthy[path] = struct{}{}
	p.cooldowns[path] = p.now().Add(p.cooldown)
}

// MarkHealthy clears any active cooldown and unhealthy state for path.
func (p *CookiePool) MarkHealthy(path string) {
	if p == nil || path == "" {
		return
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	delete(p.cooldowns, path)
	delete(p.unhealthy, path)
}

// IsHealthy reports whether path is currently considered healthy.
// A cookie marked failed stays unhealthy even after its cooldown expires until
// MarkHealthy is called following a successful use (or replacement).
func (p *CookiePool) IsHealthy(path string) bool {
	if p == nil || path == "" {
		return true
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if _, bad := p.unhealthy[path]; bad {
		return false
	}
	if until, cooled := p.cooldowns[path]; cooled {
		if until.After(p.now()) {
			return false
		}
		delete(p.cooldowns, path)
	}
	return true
}

// CooldownUntil reports whether path is currently in cooldown and when it expires.
func (p *CookiePool) CooldownUntil(path string) (time.Time, bool) {
	if p == nil || path == "" {
		return time.Time{}, false
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	until, ok := p.cooldowns[path]
	if !ok {
		return time.Time{}, false
	}
	if !until.After(p.now()) {
		delete(p.cooldowns, path)
		return time.Time{}, false
	}
	return until, true
}

// HealthyCount reports how many paths in candidates are currently healthy.
func (p *CookiePool) HealthyCount(candidates []string) int {
	if len(candidates) == 0 {
		return 0
	}
	if p == nil {
		return len(candidates)
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	now := p.now()
	healthy := 0
	for _, cand := range candidates {
		if _, bad := p.unhealthy[cand]; bad {
			continue
		}
		if until, cooled := p.cooldowns[cand]; cooled && until.After(now) {
			continue
		}
		healthy++
	}
	return healthy
}

func (p *CookiePool) now() time.Time {
	if p.nowFn != nil {
		return p.nowFn()
	}
	return time.Now()
}

// ExecuteWithCookieRotation runs fn using rotated cookies from pool for platform,
// retrying with other cookies on ErrUpstreamBlocked or ErrCookiesUnreadable up to
// cfg.CookieMaxRetries times.
func ExecuteWithCookieRotation[T any](
	ctx context.Context,
	cfg config.Config,
	pool *CookiePool,
	platform model.Platform,
	operation string,
	beforeRetry func(),
	fn func(runCfg config.Config, cookiePath string) (T, error),
) (T, error) {
	var zero T
	candidates := ResolveCookiesFiles(cfg, platform)
	if len(candidates) == 0 {
		logCookieExecutionConfig(ctx, cfg, platform, operation, "", 1, 0)
		return fn(cfg, "")
	}

	maxAttempts := 1 + max(cfg.CookieMaxRetries, 0)
	tried := make(map[string]struct{}, min(len(candidates), maxAttempts))
	var lastErr error

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if attempt > 1 && ctx.Err() != nil {
			return zero, lastErr
		}

		cookiePath, ok := pool.Next(platform, candidates, tried)
		if !ok {
			break
		}
		tried[cookiePath] = struct{}{}

		if attempt > 1 && beforeRetry != nil {
			beforeRetry()
		}

		cookieLabel := FormatCookieLabel(cfg.CookiesDir, cookiePath)
		runCfg, cleanupCookies, prepErr := PrepareTempCookiesFileFromPath(cfg, cookiePath)
		if prepErr != nil {
			lastErr = prepErr
			pool.MarkFailed(cookiePath)
			slog.WarnContext(
				ctx,
				"cookie file unreadable, rotating",
				"operation", operation,
				"platform", platform.String(),
				"cookie_source", cookieLabel,
				"attempt", attempt,
				"healthy_cookies", pool.HealthyCount(candidates),
				"total_cookies", len(candidates),
			)
			continue
		}

		logCookieExecutionConfig(ctx, runCfg, platform, operation, cookieLabel, attempt, len(candidates))
		res, err := fn(runCfg, cookiePath)
		cleanupCookies()
		if err == nil {
			pool.MarkHealthy(cookiePath)
			return res, nil
		}

		lastErr = err
		if !ShouldRotateCookieError(ctx, err) {
			return zero, err
		}

		pool.MarkFailed(cookiePath)
		slog.WarnContext(
			ctx,
			"upstream blocked with active cookie, rotating",
			"operation", operation,
			"platform", platform.String(),
			"cookie_source", cookieLabel,
			"attempt", attempt,
			"healthy_cookies", pool.HealthyCount(candidates),
			"total_cookies", len(candidates),
		)
	}

	return zero, lastErr
}

// ShouldRotateCookieError reports whether err warrants marking the active cookie in
// cooldown and retrying with another cookie.
func ShouldRotateCookieError(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	return errors.Is(err, ErrUpstreamBlocked) || errors.Is(err, ErrCookiesUnreadable)
}

// ClearDirContents removes all entries inside dir without removing dir itself.
func ClearDirContents(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
	}
}

func logCookieExecutionConfig(
	ctx context.Context,
	runCfg config.Config,
	platform model.Platform,
	operation string,
	cookieSource string,
	attempt int,
	cookiePoolSize int,
) {
	slog.DebugContext(
		ctx,
		"prepared execution cookie config",
		"operation", operation,
		"platform", platform.String(),
		"cookies_applied", ResolveCookiesFile(runCfg, platform) != "",
		"cookie_source", cookieSource,
		"attempt", attempt,
		"cookie_pool_size", cookiePoolSize,
		"pot_provider_applied", usesYouTubeExtractor(platform) && runCfg.POTProviderURL != "",
		"custom_extractor_args_applied", runCfg.YTDLPExtractorArgs != "",
	)
}

// FormatCookieLabel returns a non-sensitive display path relative to cookiesDir when possible.
func FormatCookieLabel(cookiesDir, cookiePath string) string {
	if cookiePath == "" {
		return ""
	}
	if cookiesDir != "" {
		if rel, err := filepath.Rel(filepath.Clean(cookiesDir), filepath.Clean(cookiePath)); err == nil &&
			rel != "." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != ".." {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.Base(cookiePath)
}
