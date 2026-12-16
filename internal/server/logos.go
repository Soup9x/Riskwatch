package server

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/Soup9x/Riskwatch/internal/auth"
	"github.com/Soup9x/Riskwatch/internal/logos"
	"github.com/Soup9x/Riskwatch/internal/outputs"
)

// handleLogo serves a channel, guide or team image fetched by the server,
// so clients never load images from a provider's host themselves. Viewers
// (and output tokens of viewers) may only reach public addresses; admins,
// who configure providers anyway, may also reach their local network.
func (s *server) handleLogo(w http.ResponseWriter, r *http.Request) {
	var u auth.User
	if p, ok := principalFrom(r.Context()); ok {
		u = p.User
	} else {
		u = outputUser(r.Context())
	}
	raw := r.URL.Query().Get("url")
	if !logos.Valid(raw) {
		writeError(w, http.StatusBadRequest, "invalid_url", "url must be an absolute http(s) URL")
		return
	}
	img, err := s.logos.Get(r.Context(), raw, !u.IsAdmin())
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, logos.ErrBlocked) {
			status = http.StatusForbidden
		}
		w.Header().Set("Cache-Control", "private, max-age=300")
		writeError(w, status, "logo_unavailable", err.Error())
		return
	}
	h := w.Header()
	h.Set("Content-Type", img.Type)
	h.Set("ETag", img.ETag)
	h.Set("Cache-Control", "private, max-age=86400")
	// An SVG opened on its own must not run scripts on Riskwatch's origin.
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	if match := r.Header.Get("If-None-Match"); match != "" && strings.Contains(match, img.ETag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(img.Data)
}

// logoURL turns an image URL into Riskwatch's copy under base (an output
// base such as <public>/o/<token>). Anything that isn't an http(s) URL is
// dropped, so clients never reach another host for an image.
func logoURL(base, raw string) string {
	if !logos.Valid(raw) {
		return ""
	}
	return base + "/logo?url=" + url.QueryEscape(raw)
}

// proxiedLogos returns chans with their logos served from base.
func proxiedLogos(chans []outputs.Channel, base string) []outputs.Channel {
	out := make([]outputs.Channel, len(chans))
	for i, c := range chans {
		c.Logo = logoURL(base, c.Logo)
		out[i] = c
	}
	return out
}
