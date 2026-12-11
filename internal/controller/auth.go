package controller

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const sessionCookieName = "convertarr_session"

type AuthManager struct {
	apiKey       string
	uiPassword   string
	cookieSecret []byte
}

func NewAuthManager(apiKey, uiPassword string) *AuthManager {
	sum := sha256.Sum256([]byte("convertarr-session:" + apiKey + ":" + uiPassword))
	return &AuthManager{
		apiKey:       apiKey,
		uiPassword:   uiPassword,
		cookieSecret: sum[:],
	}
}

func (a *AuthManager) UIAuthEnabled() bool {
	return a.uiPassword != ""
}

func (a *AuthManager) IsNodeAuthorized(r *http.Request) bool {
	if token := bearerToken(r.Header.Get("Authorization")); token != "" {
		return subtle.ConstantTimeCompare([]byte(token), []byte(a.apiKey)) == 1
	}
	if q := r.URL.Query().Get("api_key"); q != "" {
		return subtle.ConstantTimeCompare([]byte(q), []byte(a.apiKey)) == 1
	}
	return false
}

func (a *AuthManager) IsUIAuthorized(r *http.Request) bool {
	if a.IsNodeAuthorized(r) {
		return true
	}
	if !a.UIAuthEnabled() {
		return true
	}
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return false
	}
	return a.verifySessionToken(c.Value)
}

func (a *AuthManager) RequireNodeAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.IsNodeAuthorized(r) {
			writeJSONError(w, http.StatusUnauthorized, "invalid or missing node API key")
			return
		}
		next(w, r)
	}
}

func (a *AuthManager) RequireUIAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.IsUIAuthorized(r) {
			writeJSONError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		next(w, r)
	}
}

func (a *AuthManager) HandleAuthStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{
		"auth_enabled":  a.UIAuthEnabled(),
		"authenticated": a.IsUIAuthorized(r),
	})
}

func (a *AuthManager) HandleLogin(w http.ResponseWriter, r *http.Request) {
	if !a.UIAuthEnabled() {
		writeJSON(w, http.StatusOK, map[string]bool{"authenticated": true})
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if subtle.ConstantTimeCompare([]byte(req.Password), []byte(a.uiPassword)) != 1 {
		writeJSONError(w, http.StatusUnauthorized, "invalid password")
		return
	}
	exp := time.Now().Add(7 * 24 * time.Hour)
	token := a.signSessionToken(exp)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		Expires:  exp,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": true})
}

func (a *AuthManager) HandleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": false})
}

func (a *AuthManager) signSessionToken(exp time.Time) string {
	payload := strconv.FormatInt(exp.Unix(), 10)
	mac := hmac.New(sha256.New, a.cookieSecret)
	mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return fmt.Sprintf("%s.%s", payload, sig)
}

func (a *AuthManager) verifySessionToken(token string) bool {
	payload, sigHex, ok := strings.Cut(token, ".")
	if !ok {
		return false
	}
	expUnix, err := strconv.ParseInt(payload, 10, 64)
	if err != nil || time.Now().Unix() > expUnix {
		return false
	}
	mac := hmac.New(sha256.New, a.cookieSecret)
	mac.Write([]byte(payload))
	expected := mac.Sum(nil)
	got, err := hex.DecodeString(sigHex)
	if err != nil {
		return false
	}
	return hmac.Equal(expected, got)
}

func bearerToken(authHeader string) string {
	const prefix = "Bearer "
	if len(authHeader) > len(prefix) && strings.EqualFold(authHeader[:len(prefix)], prefix) {
		return strings.TrimSpace(authHeader[len(prefix):])
	}
	return ""
}
