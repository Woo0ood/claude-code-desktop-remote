package admin

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"ccdr/internal/auth"
)

func writePasswordStatus(w http.ResponseWriter, passwords *auth.PairPasswords) {
	enabled, at := passwords.Status()
	var updatedAt *int64
	if !at.IsZero() {
		stamp := at.UnixMilli()
		updatedAt = &stamp
	}
	writeJSON(w, struct {
		OK        bool   `json:"ok"`
		Enabled   bool   `json:"enabled"`
		UpdatedAt *int64 `json:"updatedAt"`
	}{true, enabled, updatedAt})
}

func changePassword(w http.ResponseWriter, r *http.Request, passwords *auth.PairPasswords) {
	var input struct {
		Password *string `json:"password"`
		Enabled  *bool   `json:"enabled"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF {
		adminError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	var err error
	switch {
	case input.Password != nil && input.Enabled == nil:
		err = passwords.Set(*input.Password)
	case input.Password == nil && input.Enabled != nil && !*input.Enabled:
		err = passwords.Disable()
	default:
		adminError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	if errors.Is(err, auth.ErrInvalidPairPassword) {
		adminError(w, http.StatusBadRequest, "INVALID_PAIR_PASSWORD")
		return
	}
	if err != nil {
		log.Printf("update pairing password: %v", err)
		adminError(w, http.StatusInternalServerError, "PAIR_PASSWORD_UPDATE_FAILED")
		return
	}
	writePasswordStatus(w, passwords)
}
