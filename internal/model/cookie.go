package model

import "time"

// CookieEntry describes a stored cookie file and its pool health status.
// Cookie contents are never returned by the API.
type CookieEntry struct {
	Platform      string     `json:"platform" example:"youtube"`
	Name          string     `json:"name" example:"acc1"`
	Filename      string     `json:"filename" example:"youtube/acc1.txt"`
	Source        string     `json:"source" enums:"managed,legacy,global" example:"managed"`
	SizeBytes     int64      `json:"size_bytes" example:"2048"`
	UpdatedAt     time.Time  `json:"updated_at" example:"2026-12-03T12:00:00Z"`
	Healthy       bool       `json:"healthy" example:"true"`
	CooldownUntil *time.Time `json:"cooldown_until,omitempty" example:"2026-12-03T12:05:00Z"`
}

// CookieListResponse lists configured cookies and summary health counts.
type CookieListResponse struct {
	CookiesDir string        `json:"cookies_dir" example:"/app/cookies"`
	Total      int           `json:"total" example:"2"`
	Healthy    int           `json:"healthy" example:"2"`
	Cookies    []CookieEntry `json:"cookies"`
}

// CookieUpsertRequest represents a JSON payload to add or replace a Netscape cookie file.
type CookieUpsertRequest struct {
	Platform string `json:"platform" binding:"required" enums:"youtube,tiktok,instagram,threads,twitter,soundcloud,facebook,pinterest,generic" example:"youtube"`
	Name     string `json:"name,omitempty" example:"acc1"`
	Content  string `json:"content" binding:"required"`
}

// CookieDeleteResponse confirms deletion of one or more cookie entries.
type CookieDeleteResponse struct {
	Platform string   `json:"platform" example:"youtube"`
	Deleted  []string `json:"deleted" example:"youtube/acc1.txt"`
	Count    int      `json:"count" example:"1"`
}
