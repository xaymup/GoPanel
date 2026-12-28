package handler

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/securecookie"
	"github.com/gorilla/sessions"

	"gopanel/internal/util"
)

const (
	sessionName   = "session"
	sessionMaxAge = 3600 // seconds

	maxOTPFailures = 5
	otpLockout     = time.Minute
)

// The key is new on every start, so restarting the panel signs everyone out.
var store = newStore()

func newStore() *sessions.CookieStore {
	s := sessions.NewCookieStore(securecookie.GenerateRandomKey(32))
	s.Options = &sessions.Options{
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
	s.MaxAge(sessionMaxAge)
	return s
}

// Authenticated reports whether the request carries a valid session.
func Authenticated(r *http.Request) bool {
	session, _ := store.Get(r, sessionName)
	auth, _ := session.Values["authenticated"].(bool)
	return auth
}

type PinRequest struct {
	PIN string `json:"pin"`
}

func StatusHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(util.StackStatus())
}

func StackInstallationHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}
	// Open during first-time setup only.
	if (util.CheckStack() || util.FileExists(util.SecretPath)) && !Authenticated(r) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	var requestData struct {
		Packages []string `json:"packages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&requestData); err != nil {
		http.Error(w, "Error parsing JSON", http.StatusBadRequest)
		return
	}
	if err := util.CheckAndInstallSoftware(requestData.Packages); err != nil {
		log.Println("Installation failed:", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	fmt.Fprintf(w, "Installed: %v", requestData.Packages)
}

func Generate2FAHandler(w http.ResponseWriter, r *http.Request) {
	if util.FileExists(util.SecretPath) {
		http.Error(w, "OTP already exists", http.StatusUnauthorized)
		return
	}
	qrCode, err := util.EnrolmentQRCode()
	if err != nil {
		log.Println("Generating the QR code failed:", err)
		http.Error(w, "Error generating QR code", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(qrCode)
}

func ValidateOTPHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}

	client, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		client = r.RemoteAddr
	}
	if !otpAttempts.begin(client, time.Now()) {
		http.Error(w, "Too many attempts, try again in a minute", http.StatusTooManyRequests)
		return
	}

	var pinReq PinRequest
	if err := json.NewDecoder(r.Body).Decode(&pinReq); err != nil {
		http.Error(w, "Error parsing JSON request", http.StatusBadRequest)
		return
	}

	valid, err := util.ValidateOTP(pinReq.PIN)
	if err != nil {
		log.Println("Validating the OTP failed:", err)
		http.Error(w, "Error validating OTP", http.StatusInternalServerError)
		return
	}
	if !valid {
		log.Println("Authentication failure", r.RemoteAddr)
		http.Error(w, "Invalid OTP", http.StatusBadRequest)
		return
	}
	otpAttempts.reset(client)

	session, _ := store.Get(r, sessionName)
	session.Values["authenticated"] = true
	session.Options.Secure = r.TLS != nil
	if err := session.Save(r, w); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	log.Println("Successful login", r.RemoteAddr)
	w.Write([]byte("OTP is valid!"))
}

func LogoutHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}
	session, _ := store.Get(r, sessionName)
	session.Options.MaxAge = -1
	if err := session.Save(r, w); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// attemptLimiter allows maxOTPFailures tries per client, then makes that
// client wait out otpLockout. Without it a six-digit code can be brute-forced.
type attemptLimiter struct {
	mu      sync.Mutex
	clients map[string]attempts
}

type attempts struct {
	count int
	last  time.Time
}

var otpAttempts = &attemptLimiter{clients: map[string]attempts{}}

// begin counts an attempt and reports whether it may go ahead.
func (l *attemptLimiter) begin(client string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for c, a := range l.clients {
		if now.Sub(a.last) >= otpLockout {
			delete(l.clients, c)
		}
	}
	a := l.clients[client]
	if a.count >= maxOTPFailures {
		return false
	}
	l.clients[client] = attempts{count: a.count + 1, last: now}
	return true
}

func (l *attemptLimiter) reset(client string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.clients, client)
}
