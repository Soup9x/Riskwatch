package server

import (
	"errors"
	"net/http"
	"regexp"

	"github.com/Soup9x/Riskwatch/internal/tvapps"
	"github.com/Soup9x/Riskwatch/internal/updater"
	"github.com/Soup9x/Riskwatch/tv/roku"
)

// tvServer is the address a TV app should call: ?server= (the address the
// person types for their TV, since the browser may use one behind Cloudflare
// Access), else the one this request came in on.
func (s *server) tvServer(w http.ResponseWriter, r *http.Request, raw string) (string, bool) {
	if raw == "" {
		return s.requestBase(r), true
	}
	u, err := tvapps.ServerURL(raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return "", false
	}
	return u, true
}

// handleRokuPackage serves the Roku channel as a sideload zip that already
// knows this server's address.
func (s *server) handleRokuPackage(w http.ResponseWriter, r *http.Request) {
	server, ok := s.tvServer(w, r, r.URL.Query().Get("server"))
	if !ok {
		return
	}
	data, err := tvapps.RokuZip(roku.Files(), server)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="riskwatch-roku.zip"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data) //nolint:gosec // a zip served as an attachment, never HTML

}

type rokuInstallInput struct {
	Host     string `json:"host"`
	Password string `json:"password"`
	Server   string `json:"server"`
}

// handleRokuInstall sideloads the channel onto a Roku in developer mode. It
// makes the server contact a host on the local network, so admins only.
// The developer password is used for this request and never stored or logged.
func (s *server) handleRokuInstall(w http.ResponseWriter, r *http.Request) {
	var in rokuInstallInput
	if !decodeJSON(w, r, &in) {
		return
	}
	server, ok := s.tvServer(w, r, in.Server)
	if !ok {
		return
	}
	data, err := tvapps.RokuZip(roku.Files(), server)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	err = s.roku.Install(r.Context(), in.Host, in.Password, data)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, tvapps.ErrRokuHost):
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
	case errors.Is(err, tvapps.ErrRokuPassword):
		writeError(w, http.StatusUnprocessableEntity, "roku_password", err.Error())
	default:
		writeError(w, http.StatusBadGateway, "roku_install", err.Error())
	}
}

// AndroidRelease is the GitHub release CI publishes the Android TV app to.
const AndroidRelease = "tv-android"

var repoRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// handleAndroidAPK sends a TV's Downloader app to the Android TV app built
// by CI for the repository this server follows. Public on purpose: the
// Downloader can't sign in, and the APK holds nothing about this server.
func (s *server) handleAndroidAPK(w http.ResponseWriter, r *http.Request) {
	repo := updater.DefaultRepo
	if s.updater != nil {
		if got, _ := s.updater.Source(); repoRe.MatchString(got) {
			repo = got
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "https://github.com/"+repo+"/releases/download/"+AndroidRelease+"/riskwatch-tv.apk", http.StatusFound)
}
