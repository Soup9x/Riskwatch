// Package xtream is a client for upstream Xtream Codes compatible panels
// (player_api.php). It only reads account info, live categories and live
// streams; it never scrapes provider websites.
package xtream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Soup9x/Riskwatch/internal/fetch"
)

// Account identifies an Xtream login.
type Account struct {
	Server   string `json:"server"` // scheme://host[:port][/base], normalised
	Username string `json:"username"`
	Password string `json:"password"`
}

// ErrAuth means the panel rejected the username or password.
var ErrAuth = errors.New("xtream: login rejected by provider (check username and password)")

// NormalizeServer cleans a user-entered server address: it requires
// http(s), drops a trailing slash and any player_api.php/get.php suffix, and
// rejects query strings and embedded credentials.
func NormalizeServer(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New("server is required")
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", errors.New("server must be a URL like http://host:port")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("server must use http or https")
	}
	if u.User != nil {
		return "", errors.New("put the username and password in their own fields, not in the server URL")
	}
	p := strings.TrimRight(u.Path, "/")
	for _, suffix := range []string{"/player_api.php", "/get.php", "/xmltv.php"} {
		p = strings.TrimSuffix(p, suffix)
	}
	u.Path, u.RawQuery, u.Fragment, u.RawPath = p, "", "", ""
	return u.String(), nil
}

// StreamURL returns the upstream URL of a live stream. ext is "ts" or "m3u8".
func StreamURL(a Account, streamID, ext string) string {
	if ext == "" {
		ext = "ts"
	}
	return fmt.Sprintf("%s/live/%s/%s/%s.%s", a.Server,
		url.PathEscape(a.Username), url.PathEscape(a.Password), url.PathEscape(streamID), ext)
}

// UserInfo is the account section of the player_api.php login response.
type UserInfo struct {
	Status         string
	ExpiresAt      *time.Time
	MaxConnections *int
	ActiveCons     *int
}

// Category is a live category.
type Category struct {
	ID   string
	Name string
}

// LiveStream is one entry of get_live_streams.
type LiveStream struct {
	StreamID     string
	Num          string
	Name         string
	Icon         string
	EPGChannelID string
	CategoryID   string
}

// Client talks to one panel.
type Client struct {
	HTTP      *http.Client
	UserAgent string
}

func (c *Client) apiURL(a Account, action string) string {
	q := url.Values{}
	q.Set("username", a.Username)
	q.Set("password", a.Password)
	if action != "" {
		q.Set("action", action)
	}
	return a.Server + "/player_api.php?" + q.Encode()
}

func (c *Client) get(ctx context.Context, a Account, action string) (io.ReadCloser, error) {
	body, err := fetch.Get(ctx, c.HTTP, c.apiURL(a, action), c.UserAgent)
	var se *fetch.StatusError
	if errors.As(err, &se) && (se.Code == http.StatusUnauthorized || se.Code == http.StatusForbidden) {
		return nil, ErrAuth
	}
	return body, err
}

// Login calls player_api.php without an action and returns the account info.
func (c *Client) Login(ctx context.Context, a Account) (UserInfo, error) {
	body, err := c.get(ctx, a, "")
	if err != nil {
		return UserInfo{}, err
	}
	defer func() { _ = body.Close() }()
	var resp struct {
		UserInfo *struct {
			Auth           flex `json:"auth"`
			Status         flex `json:"status"`
			ExpDate        flex `json:"exp_date"`
			MaxConnections flex `json:"max_connections"`
			ActiveCons     flex `json:"active_cons"`
		} `json:"user_info"`
	}
	if err := json.NewDecoder(io.LimitReader(body, 1<<20)).Decode(&resp); err != nil {
		return UserInfo{}, errors.New("xtream: provider did not return valid JSON for the login")
	}
	if resp.UserInfo == nil || resp.UserInfo.Auth.String() == "0" {
		return UserInfo{}, ErrAuth
	}
	ui := resp.UserInfo
	info := UserInfo{Status: ui.Status.String()}
	if n, err := strconv.ParseInt(ui.ExpDate.String(), 10, 64); err == nil && n > 0 {
		t := time.Unix(n, 0).UTC()
		info.ExpiresAt = &t
	}
	if n, err := strconv.Atoi(ui.MaxConnections.String()); err == nil {
		info.MaxConnections = &n
	}
	if n, err := strconv.Atoi(ui.ActiveCons.String()); err == nil {
		info.ActiveCons = &n
	}
	return info, nil
}

// LiveCategories returns category id -> name.
func (c *Client) LiveCategories(ctx context.Context, a Account) (map[string]string, error) {
	out := map[string]string{}
	err := c.decodeArray(ctx, a, "get_live_categories", func(dec *json.Decoder) error {
		var cat struct {
			ID   flex `json:"category_id"`
			Name flex `json:"category_name"`
		}
		if err := dec.Decode(&cat); err != nil {
			return err
		}
		out[cat.ID.String()] = cat.Name.String()
		return nil
	})
	return out, err
}

// LiveStreams streams every live stream to fn without loading the whole
// response into memory.
func (c *Client) LiveStreams(ctx context.Context, a Account, fn func(LiveStream) error) error {
	return c.decodeArray(ctx, a, "get_live_streams", func(dec *json.Decoder) error {
		var s struct {
			Num          flex `json:"num"`
			Name         flex `json:"name"`
			StreamID     flex `json:"stream_id"`
			Icon         flex `json:"stream_icon"`
			EPGChannelID flex `json:"epg_channel_id"`
			CategoryID   flex `json:"category_id"`
		}
		if err := dec.Decode(&s); err != nil {
			return err
		}
		if s.StreamID.String() == "" {
			return nil
		}
		return fn(LiveStream{
			StreamID:     s.StreamID.String(),
			Num:          s.Num.String(),
			Name:         strings.TrimSpace(s.Name.String()),
			Icon:         s.Icon.String(),
			EPGChannelID: s.EPGChannelID.String(),
			CategoryID:   s.CategoryID.String(),
		})
	})
}

// decodeArray streams a top-level JSON array, calling each for every element.
// Some panels answer with an object (e.g. {"user_info":{"auth":0}}) or an
// empty object instead of an array when nothing is available.
func (c *Client) decodeArray(ctx context.Context, a Account, action string, each func(*json.Decoder) error) error {
	body, err := c.get(ctx, a, action)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	dec := json.NewDecoder(body)
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("xtream %s: invalid JSON", action)
	}
	switch tok {
	case json.Delim('['):
	case json.Delim('{'):
		return fmt.Errorf("xtream %s: expected a list, got an object (login may have been rejected)", action)
	default:
		return fmt.Errorf("xtream %s: unexpected response", action)
	}
	for dec.More() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := each(dec); err != nil {
			var se *json.SyntaxError
			var te *json.UnmarshalTypeError
			if errors.As(err, &se) || errors.As(err, &te) {
				return fmt.Errorf("xtream %s: invalid JSON: %w", action, err)
			}
			return err
		}
	}
	if _, err := dec.Token(); err != nil {
		return fmt.Errorf("xtream %s: truncated response", action)
	}
	return nil
}

// flex accepts a JSON string, number, bool or null and keeps it as text.
// Panels are inconsistent about quoting numbers.
type flex string

func (f *flex) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	switch {
	case len(b) == 0 || string(b) == "null":
		*f = ""
	case b[0] == '"':
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = flex(s)
	case b[0] == '[' || b[0] == '{':
		*f = "" // e.g. category_ids arrays; not needed
	default:
		*f = flex(b)
	}
	return nil
}

func (f flex) String() string { return string(f) }

// GuideURL returns the panel's XMLTV guide URL (xmltv.php). It embeds the
// credentials, so callers must keep it sealed and out of logs.
func GuideURL(a Account) string {
	q := url.Values{}
	q.Set("username", a.Username)
	q.Set("password", a.Password)
	return a.Server + "/xmltv.php?" + q.Encode()
}
