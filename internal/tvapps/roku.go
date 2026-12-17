// Package tvapps packages the Riskwatch TV apps the server hands out: the
// Roku channel as a sideload zip, and installing it on a Roku in developer
// mode.
package tvapps

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // HTTP digest auth (RFC 2617) is MD5; the Roku dev installer only speaks it.
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// RokuZip zips the channel's files and adds config.json naming the server,
// so the channel skips asking for the address.
func RokuZip(files fs.FS, server string) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	err := fs.WalkDir(files, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(files, path)
		if err != nil {
			return err
		}
		method := zip.Deflate
		if strings.HasSuffix(path, ".png") {
			method = zip.Store
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: path, Method: method})
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	})
	if err != nil {
		return nil, err
	}
	cfg, _ := json.Marshal(map[string]string{"server": server})
	w, err := zw.Create("config.json")
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(cfg); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ServerURL checks an address a TV should use: http(s), a host, no
// credentials, query or fragment. It returns it without a trailing slash.
func ServerURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("the server address must look like http://192.168.1.20:9191 or https://riskwatch.example.com")
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/"), nil
}

// rokuHost is an IP address or a plain host name, nothing else.
var rokuHost = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.\-]{0,252}$`)

// Install errors.
var (
	ErrRokuHost     = errors.New("enter the Roku's IP address, e.g. 192.168.1.50 (Settings → Network → About)")
	ErrRokuPassword = errors.New("the Roku refused the developer password (the one you set when you turned on developer mode)")
	ErrRokuDevMode  = errors.New("couldn't reach the Roku's developer installer: is developer mode on, and is the address right?")
)

// RokuInstaller uploads a package to a Roku's developer installer
// (http://<roku>/plugin_install, digest auth as user rokudev).
type RokuInstaller struct {
	HTTP *http.Client
	port string // tests: the installer always listens on 80
}

// Install sideloads pkg, replacing the developer channel already there.
func (in RokuInstaller) Install(ctx context.Context, host, password string, pkg []byte) error {
	host = strings.TrimSpace(host)
	if ip := net.ParseIP(host); ip == nil && !rokuHost.MatchString(host) {
		return ErrRokuHost
	}
	client := in.HTTP
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
	}
	// No redirects: the installer never sends any, and following one could
	// carry the upload elsewhere.
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	port := in.port
	if port == "" {
		port = "80"
	}
	target := "http://" + net.JoinHostPort(host, port) + "/plugin_install"

	body, ctype, err := installForm(pkg)
	if err != nil {
		return err
	}
	// send posts the form and reads the answer (the installer's page is small).
	send := func(authz string) (int, string, []byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
		if err != nil {
			return 0, "", nil, err
		}
		req.Header.Set("Content-Type", ctype)
		if authz != "" {
			req.Header.Set("Authorization", authz)
		}
		resp, err := c.Do(req)
		if err != nil {
			return 0, "", nil, err
		}
		defer drain(resp)
		page, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return resp.StatusCode, resp.Header.Get("WWW-Authenticate"), page, err
	}
	status, challenge, page, err := send("")
	if err != nil {
		return ErrRokuDevMode
	}
	if status == http.StatusUnauthorized {
		authz, err := digestAuth(challenge, "rokudev", password, http.MethodPost, "/plugin_install")
		if err != nil {
			return ErrRokuDevMode
		}
		if status, _, page, err = send(authz); err != nil {
			return ErrRokuDevMode
		}
	}
	switch {
	case status == http.StatusUnauthorized:
		return ErrRokuPassword
	case status != http.StatusOK:
		return fmt.Errorf("the Roku's installer answered %d", status)
	}
	text := string(page)
	if strings.Contains(text, "Install Success") || strings.Contains(text, "Identical to previous version") {
		return nil
	}
	if m := installMsg.FindStringSubmatch(text); m != nil {
		return fmt.Errorf("the Roku said: %s", strings.TrimSpace(m[1]))
	}
	return errors.New("the Roku didn't confirm the install")
}

// installMsg finds the installer's message ("Install Failure: ...").
var installMsg = regexp.MustCompile(`(Install Failure[^"'<\n]{0,200})`)

func drain(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
}

func installForm(pkg []byte) ([]byte, string, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("mysubmit", "Install"); err != nil {
		return nil, "", err
	}
	fw, err := mw.CreateFormFile("archive", "riskwatch-roku.zip")
	if err != nil {
		return nil, "", err
	}
	if _, err := fw.Write(pkg); err != nil {
		return nil, "", err
	}
	if err := mw.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), mw.FormDataContentType(), nil
}

var digestParam = regexp.MustCompile(`(\w+)=(?:"([^"]*)"|([^,\s]+))`)

// digestAuth answers an RFC 2617 Digest challenge (MD5, qop auth or none).
func digestAuth(challenge, user, password, method, uri string) (string, error) {
	scheme, rest, _ := strings.Cut(strings.TrimSpace(challenge), " ")
	if !strings.EqualFold(scheme, "Digest") {
		return "", errors.New("not a digest challenge")
	}
	p := map[string]string{}
	for _, m := range digestParam.FindAllStringSubmatch(rest, -1) {
		v := m[2]
		if v == "" {
			v = m[3]
		}
		p[strings.ToLower(m[1])] = v
	}
	if alg := p["algorithm"]; alg != "" && !strings.EqualFold(alg, "MD5") {
		return "", errors.New("unsupported digest algorithm")
	}
	h := func(s string) string { sum := md5.Sum([]byte(s)); return hex.EncodeToString(sum[:]) } //nolint:gosec // see import
	ha1 := h(user + ":" + p["realm"] + ":" + password)
	ha2 := h(method + ":" + uri)
	out := fmt.Sprintf(`Digest username="%s", realm="%s", nonce="%s", uri="%s"`, user, p["realm"], p["nonce"], uri)
	if qops := p["qop"]; qops != "" {
		qop := ""
		for q := range strings.SplitSeq(qops, ",") {
			if strings.TrimSpace(q) == "auth" {
				qop = "auth"
			}
		}
		if qop == "" {
			return "", errors.New("unsupported digest qop")
		}
		raw := make([]byte, 8)
		_, _ = rand.Read(raw)
		cnonce, nc := hex.EncodeToString(raw), "00000001"
		resp := h(ha1 + ":" + p["nonce"] + ":" + nc + ":" + cnonce + ":" + qop + ":" + ha2)
		out += fmt.Sprintf(`, qop=%s, nc=%s, cnonce="%s", response="%s"`, qop, nc, cnonce, resp)
	} else {
		out += fmt.Sprintf(`, response="%s"`, h(ha1+":"+p["nonce"]+":"+ha2))
	}
	if op := p["opaque"]; op != "" {
		out += fmt.Sprintf(`, opaque="%s"`, op)
	}
	return out + `, algorithm=MD5`, nil
}
