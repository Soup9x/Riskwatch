// Package fetch performs outbound HTTP GETs to providers without ever
// leaking the URL (which often embeds credentials) into errors or logs.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

// DefaultUserAgent is sent when a provider has no custom user agent.
const DefaultUserAgent = "Riskwatch/1 (+https://github.com/Soup9x/Riskwatch)"

// NewClient returns an HTTP client suited to provider downloads: bounded
// connect and header waits, but no overall timeout because playlists can be
// large. Callers bound the total time with the context.
func NewClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
			MaxIdleConnsPerHost:   2,
			IdleConnTimeout:       90 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
}

// StatusError reports a non-2xx response.
type StatusError struct{ Code int }

func (e *StatusError) Error() string {
	return fmt.Sprintf("provider answered HTTP %d %s", e.Code, http.StatusText(e.Code))
}

// Get issues a GET and returns the body of a 2xx response. Errors never
// contain the URL.
func Get(ctx context.Context, c *http.Client, rawURL, userAgent string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, errors.New("invalid provider URL")
	}
	if userAgent == "" {
		userAgent = DefaultUserAgent
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "*/*")
	resp, err := c.Do(req)
	if err != nil {
		return nil, Redact(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
		_ = resp.Body.Close()
		return nil, &StatusError{Code: resp.StatusCode}
	}
	return resp.Body, nil
}

// Redact strips URLs from *url.Error chains, keeping the underlying cause.
func Redact(err error) error {
	if err == nil {
		return nil
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		if ue.Timeout() {
			return fmt.Errorf("request to provider timed out: %w", stripURL(ue.Err))
		}
		return fmt.Errorf("request to provider failed: %w", stripURL(ue.Err))
	}
	return err
}

func stripURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return stripURL(ue.Err)
	}
	return err
}
