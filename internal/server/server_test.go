package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"gopanel/internal/util"
)

const secret = "JBSWY3DPEHPK3PXP"

func setSecret(t *testing.T) string {
	t.Helper()
	old := util.SecretPath
	t.Cleanup(func() { util.SecretPath = old })
	util.SecretPath = filepath.Join(t.TempDir(), "gopanel")
	if err := os.WriteFile(util.SecretPath, []byte(secret), 0644); err != nil {
		t.Fatal(err)
	}
	return util.SecretPath
}

func send(method, path, body, ip string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = ip + ":1234"
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	Routes().ServeHTTP(rec, r)
	return rec
}

func TestLoginAndLogout(t *testing.T) {
	path := setSecret(t)
	if rec := send("GET", "/api/load", "", "10.0.0.1"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("API without a session: %d", rec.Code)
	}

	code, err := totp.GenerateCode(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	rec := send("POST", "/validate-otp", `{"pin":"`+code+`"}`, "10.0.0.1")
	if rec.Code != http.StatusOK {
		t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	cookie := rec.Result().Cookies()[0]
	if !cookie.HttpOnly {
		t.Error("the session cookie is readable by scripts")
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0600 {
		t.Errorf("the secret has mode %v", info.Mode().Perm())
	}
	session := cookie.Name + "=" + cookie.Value

	if rec := send("GET", "/api/load", "", "10.0.0.1", "Cookie", session); rec.Code != http.StatusOK {
		t.Errorf("API with a session: %d", rec.Code)
	}
	if rec := send("POST", "/logout", "", "10.0.0.1", "Cookie", session); rec.Result().Cookies()[0].MaxAge >= 0 {
		t.Error("logging out keeps the cookie")
	}
	if rec := send("POST", "/logout", "", "10.0.0.1", "Origin", "https://evil.example"); rec.Code != http.StatusForbidden {
		t.Errorf("cross-origin request: %d", rec.Code)
	}
}

func TestLoginIsRateLimited(t *testing.T) {
	setSecret(t)
	for range 5 {
		if rec := send("POST", "/validate-otp", `{"pin":"x"}`, "10.0.0.2"); rec.Code != http.StatusBadRequest {
			t.Fatalf("status %d", rec.Code)
		}
	}
	if rec := send("POST", "/validate-otp", `{"pin":"x"}`, "10.0.0.2"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("sixth attempt: %d", rec.Code)
	}
	if rec := send("POST", "/validate-otp", `{"pin":"x"}`, "10.0.0.3"); rec.Code != http.StatusBadRequest {
		t.Errorf("another client: %d", rec.Code)
	}
}
