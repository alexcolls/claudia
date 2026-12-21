package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/alexcolls/claudia/internal/store"
)

const (
	cookieName  = "claudia_session"
	sessionLife = 30 * 24 * time.Hour

	maxLoginFails = 5
	loginLockout  = time.Minute
)

// SetPassword changes the login password. With an empty one it keeps what's there, or on
// first start makes up a password and logs it once.
func (s *Server) SetPassword(password string) error {
	existing := s.store.Setting(store.SettingPasswordHash)
	if password == "" {
		if existing != "" {
			return nil
		}
		password = store.RandomToken()[:24]
		log.Printf("No CLAUDIA_PASSWORD set. Generated password, shown once: %s", password)
	}
	if existing != "" && bcrypt.CompareHashAndPassword([]byte(existing), []byte(password)) == nil {
		return nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("password: %w", err)
	}
	return s.store.SetSetting(store.SettingPasswordHash, string(hash))
}

// signSession returns the cookie value for a session ending at exp.
func (s *Server) signSession(exp int64) (string, error) {
	key, err := hex.DecodeString(s.store.Setting(store.SettingSessionKey))
	if err != nil || len(key) == 0 {
		return "", fmt.Errorf("the session key can't be read")
	}
	mac := hmac.New(sha256.New, key)
	fmt.Fprint(mac, exp)
	return fmt.Sprintf("%d.%s", exp, hex.EncodeToString(mac.Sum(nil))), nil
}

func (s *Server) loggedIn(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	expires, _, _ := strings.Cut(c.Value, ".")
	exp, err := strconv.ParseInt(expires, 10, 64)
	if err != nil || exp < time.Now().Unix() {
		return false
	}
	want, err := s.signSession(exp)
	return err == nil && hmac.Equal([]byte(c.Value), []byte(want))
}

func (s *Server) requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.loggedIn(r) {
			writeError(w, http.StatusUnauthorized, "Please log in")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if s.loginBlocked() {
		writeError(w, http.StatusTooManyRequests, "Too many attempts. Try again in a minute.")
		return
	}
	ok := bcrypt.CompareHashAndPassword([]byte(s.store.Setting(store.SettingPasswordHash)), []byte(body.Password)) == nil
	s.countLogin(ok)
	if !ok {
		writeError(w, http.StatusUnauthorized, "Wrong password")
		return
	}
	exp := time.Now().Add(sessionLife)
	value, err := s.signSession(exp.Unix())
	if err != nil {
		serverError(w, err)
		return
	}
	setSessionCookie(w, r, &http.Cookie{Value: value, Expires: exp})
	writeOK(w)
}

// loginBlocked says whether logins are locked after too many failures.
//
// ponytail: a global lockout, since behind a proxy every client shares an IP.
// Someone hammering the login can lock you out for a minute at a time.
func (s *Server) loginBlocked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Before(s.loginLocked)
}

func (s *Server) countLogin(ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ok {
		s.loginFails = 0
		return
	}
	s.loginFails++
	if s.loginFails >= maxLoginFails {
		s.loginFails = 0
		s.loginLocked = time.Now().Add(loginLockout)
	}
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	setSessionCookie(w, r, &http.Cookie{MaxAge: -1})
	writeOK(w)
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, c *http.Cookie) {
	c.Name, c.Path, c.HttpOnly = cookieName, "/", true
	// A spoofed header only makes the cookie stricter.
	c.Secure = r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
	// Lax rather than Strict: Strict drops the cookie on links from notifications.
	c.SameSite = http.SameSiteLaxMode
	http.SetCookie(w, c)
}
