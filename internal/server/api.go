package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/Soup9x/Riskwatch/internal/auth"
	"github.com/Soup9x/Riskwatch/internal/auto"
	"github.com/Soup9x/Riskwatch/internal/channels"
	"github.com/Soup9x/Riskwatch/internal/epg"
	"github.com/Soup9x/Riskwatch/internal/notify"
	"github.com/Soup9x/Riskwatch/internal/providers"
	"github.com/Soup9x/Riskwatch/internal/redzone"
	"github.com/Soup9x/Riskwatch/internal/secrets"
	"github.com/Soup9x/Riskwatch/internal/slate"
	"github.com/Soup9x/Riskwatch/internal/sports"
	"github.com/Soup9x/Riskwatch/internal/verify"
)

// maxJSONBody bounds JSON request bodies.
const maxJSONBody = 1 << 20

// decodeJSON reads a JSON body into v, rejecting unknown fields so typos in
// field names fail loudly instead of being ignored.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body is not valid JSON: "+err.Error())
		return false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must be a single JSON object")
		return false
	}
	return true
}

// pathID parses the {id} URL parameter.
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "invalid_id", "id must be a positive integer")
		return 0, false
	}
	return id, true
}

func queryInt(r *http.Request, key string) int {
	n, _ := strconv.Atoi(r.URL.Query().Get(key))
	return n
}

func queryInt64(r *http.Request, key string) int64 {
	n, _ := strconv.ParseInt(r.URL.Query().Get(key), 10, 64)
	return n
}

func queryBool(r *http.Request, key string) bool {
	b, _ := strconv.ParseBool(r.URL.Query().Get(key))
	return b
}

// writeDomainError maps package errors to HTTP responses.
func (s *server) writeDomainError(w http.ResponseWriter, r *http.Request, err error) {
	var (
		pv *providers.ValidationError
		cv *channels.ValidationError
		ev *epg.ValidationError
		av *auth.ValidationError
		nv *notify.ValidationError
		de *notify.DeliveryError
		sv *sports.ValidationError
		xv *auto.ValidationError
		rv *redzone.ValidationError
	)
	switch {
	case errors.As(err, &pv):
		writeError(w, http.StatusBadRequest, "invalid", pv.Msg)
	case errors.As(err, &cv):
		writeError(w, http.StatusBadRequest, "invalid", cv.Msg)
	case errors.As(err, &ev):
		writeError(w, http.StatusBadRequest, "invalid", ev.Msg)
	case errors.As(err, &av):
		writeError(w, http.StatusBadRequest, "invalid", av.Msg)
	case errors.As(err, &sv):
		writeError(w, http.StatusBadRequest, "invalid", sv.Msg)
	case errors.As(err, &xv):
		writeError(w, http.StatusBadRequest, "invalid", xv.Msg)
	case errors.As(err, &rv):
		writeError(w, http.StatusBadRequest, "invalid", rv.Msg)
	case errors.Is(err, providers.ErrStreamNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, slate.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, redzone.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, verify.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, verify.ErrNotChecked):
		writeError(w, http.StatusConflict, "not_checkable", err.Error())
	case errors.Is(err, verify.ErrRunning):
		writeError(w, http.StatusConflict, "check_running", err.Error())
	case errors.Is(err, auto.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, sports.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, sports.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, sports.ErrAlreadyRefreshing):
		writeError(w, http.StatusConflict, "refresh_running", err.Error())
	case errors.As(err, &nv):
		writeError(w, http.StatusBadRequest, "invalid", nv.Msg)
	case errors.As(err, &de):
		writeError(w, http.StatusBadGateway, "delivery_failed", de.Msg)
	case errors.Is(err, auth.ErrNotFound), errors.Is(err, notify.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, auth.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, auth.ErrWrongPassword):
		writeError(w, http.StatusBadRequest, "wrong_password", err.Error())
	case errors.Is(err, auth.ErrInvalidCode):
		writeError(w, http.StatusBadRequest, "invalid_code", err.Error())
	case errors.Is(err, auth.ErrNoSetup), errors.Is(err, auth.ErrTwoFactorOn), errors.Is(err, auth.ErrTwoFactorOff):
		writeError(w, http.StatusConflict, "two_factor_state", err.Error())
	case errors.Is(err, auth.ErrNoSecretKey):
		writeError(w, http.StatusConflict, "secret_key_missing", err.Error())
	case errors.Is(err, auth.ErrChallengeGone):
		writeError(w, http.StatusUnauthorized, "challenge_expired", err.Error())
	case errors.Is(err, auth.ErrUnauthorized):
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in to continue")
	case errors.Is(err, providers.ErrNotFound), errors.Is(err, channels.ErrNotFound), errors.Is(err, epg.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, channels.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, providers.ErrAlreadyRefreshing), errors.Is(err, epg.ErrAlreadyRefreshing):
		writeError(w, http.StatusConflict, "refresh_running", err.Error())
	case errors.Is(err, secrets.ErrNoKey):
		writeError(w, http.StatusConflict, "secret_key_missing", err.Error())
	case errors.Is(err, secrets.ErrDecrypt):
		writeError(w, http.StatusConflict, "secret_key_mismatch", err.Error())
	default:
		s.log.Error("api error", "method", r.Method, "path", r.URL.Path, "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

// page is the envelope for paginated lists.
type page[T any] struct {
	Items []T `json:"items"`
	Total int `json:"total"`
}

func notConfigured(w http.ResponseWriter, what string) {
	writeError(w, http.StatusServiceUnavailable, "unavailable", fmt.Sprintf("%s is not configured", what))
}
