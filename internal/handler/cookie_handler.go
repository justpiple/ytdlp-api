package handler

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/justpiple/ytdlp-api/internal/model"
	"github.com/justpiple/ytdlp-api/internal/service"
	"github.com/justpiple/ytdlp-api/internal/ytdlp"
)

// CookieHandler manages persistent Netscape cookie files across all supported platforms.
type CookieHandler struct {
	service *service.Downloader
	logger  *slog.Logger
}

// NewCookieHandler creates a CookieHandler.
func NewCookieHandler(svc *service.Downloader, logger *slog.Logger) *CookieHandler {
	return &CookieHandler{
		service: svc,
		logger:  logger,
	}
}

// ListCookies godoc
// @Summary      List stored cookies
// @Description  Lists stored Netscape cookie entries and their pool health/cooldown status across all platforms (or filtered by platform). Cookie file contents are never returned.
// @Tags         cookies
// @Produce      json
// @Param        platform  query     string  false  "Filter by platform"  Enums(youtube, tiktok, instagram, threads, twitter, soundcloud, facebook, pinterest, generic)
// @Param        X-Cookie-Token  header  string  false  "Admin token (required only when COOKIE_ADMIN_TOKEN is set)"
// @Success      200       {object}  model.APIResponse{data=model.CookieListResponse}
// @Failure      400       {object}  model.ErrorResponse
// @Failure      401       {object}  model.ErrorResponse
// @Router       /cookies [get]
func (h *CookieHandler) ListCookies(c *gin.Context) {
	platform := strings.TrimSpace(c.Param("platform"))
	if platform == "" {
		platform = strings.TrimSpace(c.Query("platform"))
	}

	res, err := h.service.ListCookies(platform)
	if err != nil {
		handleServiceError(c, h.logger, err)
		return
	}

	writeSuccess(c, http.StatusOK, res)
}

// ListPlatformCookies godoc
// @Summary      List stored cookies for a platform
// @Description  Lists stored Netscape cookie entries and pool health status for a single platform. Cookie file contents are never returned.
// @Tags         cookies
// @Produce      json
// @Param        platform        path    string  true   "Target platform"  Enums(youtube, tiktok, instagram, threads, twitter, soundcloud, facebook, pinterest, generic)
// @Param        X-Cookie-Token  header  string  false  "Admin token (required only when COOKIE_ADMIN_TOKEN is set)"
// @Success      200       {object}  model.APIResponse{data=model.CookieListResponse}
// @Failure      400       {object}  model.ErrorResponse
// @Failure      401       {object}  model.ErrorResponse
// @Router       /cookies/{platform} [get]
func (h *CookieHandler) ListPlatformCookies(c *gin.Context) {
	h.ListCookies(c)
}

// UpsertCookie godoc
// @Summary      Add or update a platform cookie
// @Description  Stores a Netscape HTTP cookie file for any supported platform (including multiple rotating YouTube cookies). Accepts either JSON body or multipart/form-data file upload.
// @Tags         cookies
// @Accept       json
// @Accept       mpfd
// @Produce      json
// @Param        request         body      model.CookieUpsertRequest  false  "JSON cookie payload (when Content-Type is application/json)"
// @Param        platform        formData  string                     false  "Target platform (for multipart/form-data)"  Enums(youtube, tiktok, instagram, threads, twitter, soundcloud, facebook, pinterest, generic)
// @Param        name            formData  string                     false  "Optional cookie slot name, e.g. acc1 (auto-generated if omitted)"
// @Param        file            formData  file                       false  "Netscape cookies.txt file (for multipart/form-data)"
// @Param        content         formData  string                     false  "Raw Netscape cookie text (alternative to file in multipart/form-data)"
// @Param        X-Cookie-Token  header    string                     false  "Admin token (required only when COOKIE_ADMIN_TOKEN is set)"
// @Success      200             {object}  model.APIResponse{data=model.CookieEntry}
// @Success      201             {object}  model.APIResponse{data=model.CookieEntry}
// @Failure      400             {object}  model.ErrorResponse
// @Failure      401             {object}  model.ErrorResponse
// @Failure      500             {object}  model.ErrorResponse
// @Router       /cookies [post]
func (h *CookieHandler) UpsertCookie(c *gin.Context) {
	req, err := parseCookieUpsertPayload(c)
	if err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		return
	}

	entry, created, err := h.service.SaveCookie(req.Platform, req.Name, req.Content)
	if err != nil {
		handleServiceError(c, h.logger, err)
		return
	}

	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeSuccess(c, status, entry)
}

// DeletePlatformCookies godoc
// @Summary      Delete all cookies for a platform
// @Description  Removes all stored cookie files for the specified platform and clears their pool cooldown state.
// @Tags         cookies
// @Produce      json
// @Param        platform        path    string  true   "Target platform"  Enums(youtube, tiktok, instagram, threads, twitter, soundcloud, facebook, pinterest, generic)
// @Param        X-Cookie-Token  header  string  false  "Admin token (required only when COOKIE_ADMIN_TOKEN is set)"
// @Success      200             {object}  model.APIResponse{data=model.CookieDeleteResponse}
// @Failure      400             {object}  model.ErrorResponse
// @Failure      401             {object}  model.ErrorResponse
// @Failure      404             {object}  model.ErrorResponse
// @Router       /cookies/{platform} [delete]
func (h *CookieHandler) DeletePlatformCookies(c *gin.Context) {
	res, err := h.service.DeletePlatformCookies(c.Param("platform"))
	if err != nil {
		handleServiceError(c, h.logger, err)
		return
	}

	writeSuccess(c, http.StatusOK, res)
}

// DeleteCookie godoc
// @Summary      Delete a specific cookie entry
// @Description  Removes a single cookie entry by platform and name and clears its pool cooldown state.
// @Tags         cookies
// @Produce      json
// @Param        platform        path    string  true   "Target platform"  Enums(youtube, tiktok, instagram, threads, twitter, soundcloud, facebook, pinterest, generic)
// @Param        name            path    string  true   "Cookie entry name (e.g. acc1)"
// @Param        X-Cookie-Token  header  string  false  "Admin token (required only when COOKIE_ADMIN_TOKEN is set)"
// @Success      200             {object}  model.APIResponse{data=model.CookieDeleteResponse}
// @Failure      400             {object}  model.ErrorResponse
// @Failure      401             {object}  model.ErrorResponse
// @Failure      404             {object}  model.ErrorResponse
// @Router       /cookies/{platform}/{name} [delete]
func (h *CookieHandler) DeleteCookie(c *gin.Context) {
	res, err := h.service.DeleteCookie(c.Param("platform"), c.Param("name"))
	if err != nil {
		handleServiceError(c, h.logger, err)
		return
	}

	writeSuccess(c, http.StatusOK, res)
}

func parseCookieUpsertPayload(c *gin.Context) (model.CookieUpsertRequest, error) {
	contentType := strings.ToLower(c.ContentType())
	if strings.HasPrefix(contentType, "multipart/form-data") || strings.HasPrefix(contentType, "application/x-www-form-urlencoded") {
		platform := strings.TrimSpace(c.PostForm("platform"))
		if platform == "" {
			return model.CookieUpsertRequest{}, fmt.Errorf("platform is required")
		}
		name := strings.TrimSpace(c.PostForm("name"))
		content := c.PostForm("content")

		if fileHeader, err := c.FormFile("file"); err == nil && fileHeader != nil {
			f, openErr := fileHeader.Open()
			if openErr != nil {
				return model.CookieUpsertRequest{}, fmt.Errorf("opening uploaded file: %w", openErr)
			}
			defer func() { _ = f.Close() }()

			rawBytes, readErr := io.ReadAll(io.LimitReader(f, ytdlp.MaxCookieFileBytes+1))
			if readErr != nil {
				return model.CookieUpsertRequest{}, fmt.Errorf("reading uploaded file: %w", readErr)
			}
			if len(rawBytes) > ytdlp.MaxCookieFileBytes {
				return model.CookieUpsertRequest{}, fmt.Errorf("uploaded cookie file exceeds %d bytes", ytdlp.MaxCookieFileBytes)
			}
			content = string(rawBytes)
		}

		if strings.TrimSpace(content) == "" {
			return model.CookieUpsertRequest{}, fmt.Errorf("cookie file or content is required")
		}
		return model.CookieUpsertRequest{
			Platform: platform,
			Name:     name,
			Content:  content,
		}, nil
	}

	var req model.CookieUpsertRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		return model.CookieUpsertRequest{}, err
	}
	return req, nil
}
