package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/justpiple/ytdlp-api/internal/config"
	"github.com/justpiple/ytdlp-api/internal/job"
	"github.com/justpiple/ytdlp-api/internal/model"
	"github.com/justpiple/ytdlp-api/internal/service"
	"github.com/justpiple/ytdlp-api/internal/storage"
	"github.com/justpiple/ytdlp-api/internal/ytdlp"
)

func setupCookieTestRouter(t *testing.T, adminToken string) (http.Handler, context.CancelFunc) {
	t.Helper()
	cfg := config.Config{
		GinMode:                "test",
		CookiesDir:             t.TempDir(),
		CookieCooldown:         5 * time.Minute,
		CookieMaxRetries:       2,
		CookieAdminToken:       adminToken,
		TempDir:                t.TempDir(),
		FileTTL:                10 * time.Minute,
		MaxConcurrentDownloads: 2,
		DownloadTimeout:        10 * time.Second,
		InfoTimeout:            5 * time.Second,
		MaxFilesize:            "100M",
		MaxPlaylistItems:       10,
	}
	store, err := storage.NewManager(cfg.TempDir, cfg.FileTTL)
	require.NoError(t, err)
	jobMgr := job.NewManager(cfg.MaxConcurrentDownloads)
	pool := ytdlp.NewCookiePool(ytdlp.WithCookieCooldown(cfg.CookieCooldown))
	rootCtx, cancel := context.WithCancel(t.Context())
	svc := service.NewDownloader(
		rootCtx,
		cfg,
		&handlerMockRunner{},
		&handlerMockGalleryRunner{},
		&handlerMockThreadsRunner{},
		store,
		jobMgr,
		service.WithCookiePool(pool),
	)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewRouter(cfg, svc, logger), cancel
}

func TestCookieHandler_CRUDAndValidation(t *testing.T) {
	t.Parallel()

	router, cancel := setupCookieTestRouter(t, "")
	defer cancel()

	validNetscape := "# Netscape HTTP Cookie File\n.youtube.com\tTRUE\t/\tTRUE\t1800000000\tSID\tTOP_SECRET_COOKIE_VAL\n"

	// 1. Add first YouTube cookie via JSON -> 201 Created.
	body, err := json.Marshal(model.CookieUpsertRequest{
		Platform: "youtube",
		Name:     "acc1",
		Content:  validNetscape,
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/cookies", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusCreated, rec.Code)

	var createResp testAPIResponse[model.CookieEntry]
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &createResp))
	assert.True(t, createResp.Success)
	assert.Equal(t, "youtube", createResp.Data.Platform)
	assert.Equal(t, "acc1", createResp.Data.Name)
	assert.Equal(t, "youtube/acc1.txt", createResp.Data.Filename)
	assert.True(t, createResp.Data.Healthy)

	// 2. Overwrite same cookie slot -> 200 OK.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/cookies", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	// 3. Upload second YouTube cookie via multipart/form-data without name (auto-generated).
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	require.NoError(t, mw.WriteField("platform", "youtube"))
	fw, err := mw.CreateFormFile("file", "cookies.txt")
	require.NoError(t, err)
	_, err = fw.Write([]byte(validNetscape))
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	req = httptest.NewRequest(http.MethodPost, "/api/v1/cookies", &mpBuf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusCreated, rec.Code)

	// 4. Add an Instagram cookie as well.
	igBody, err := json.Marshal(model.CookieUpsertRequest{
		Platform: "instagram",
		Name:     "main",
		Content:  "# Netscape HTTP Cookie File\n.instagram.com\tTRUE\t/\tTRUE\t1800000000\tsessionid\tIG_SECRET\n",
	})
	require.NoError(t, err)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/cookies", bytes.NewReader(igBody))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusCreated, rec.Code)

	// 5. List all cookies -> 3 total, cookie secret values never leaked.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/cookies", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "TOP_SECRET_COOKIE_VAL")
	assert.NotContains(t, rec.Body.String(), "IG_SECRET")

	var listResp testAPIResponse[model.CookieListResponse]
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listResp))
	assert.Equal(t, 3, listResp.Data.Total)
	assert.Equal(t, 3, listResp.Data.Healthy)

	// 6. Filter by platform path -> 2 youtube cookies.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/cookies/youtube", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var ytListResp testAPIResponse[model.CookieListResponse]
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &ytListResp))
	assert.Equal(t, 2, ytListResp.Data.Total)

	// 7. Reject malformed cookie content and unsupported platform.
	badCookieBody, _ := json.Marshal(model.CookieUpsertRequest{
		Platform: "youtube",
		Name:     "bad",
		Content:  "not-a-netscape-cookie",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/cookies", bytes.NewReader(badCookieBody))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "INVALID_COOKIE")

	badPlatBody, _ := json.Marshal(model.CookieUpsertRequest{
		Platform: "unknownsite",
		Name:     "acc1",
		Content:  validNetscape,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/cookies", bytes.NewReader(badPlatBody))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "UNSUPPORTED_PLATFORM")

	// 8. Delete single cookie and then delete remaining platform cookies.
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/cookies/youtube/acc1", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	req = httptest.NewRequest(http.MethodDelete, "/api/v1/cookies/youtube/acc1", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusNotFound, rec.Code)

	req = httptest.NewRequest(http.MethodDelete, "/api/v1/cookies/youtube", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var delResp testAPIResponse[model.CookieDeleteResponse]
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &delResp))
	assert.Equal(t, 1, delResp.Data.Count)
}

func TestCookieHandler_AdminTokenMiddleware(t *testing.T) {
	t.Parallel()

	router, cancel := setupCookieTestRouter(t, "super-admin-token")
	defer cancel()

	// Missing token -> 401.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/cookies", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Contains(t, rec.Body.String(), "UNAUTHORIZED")

	// Wrong token -> 401.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/cookies", nil)
	req.Header.Set("X-Cookie-Token", "wrong")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// Valid X-Cookie-Token -> 200.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/cookies", nil)
	req.Header.Set("X-Cookie-Token", "super-admin-token")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)

	// Valid Authorization: Bearer -> 200.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/cookies", nil)
	req.Header.Set("Authorization", "Bearer super-admin-token")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
}
