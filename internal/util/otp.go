package util

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	"github.com/skip2/go-qrcode"
)

// SecretPath holds the admin's OTP secret. It exists once setup is complete.
var SecretPath = "/etc/gopanel"

// enrolment is the key shown during setup, before a code has confirmed it.
var enrolment struct {
	sync.Mutex
	key *otp.Key
}

// EnrolmentQRCode returns the QR code to scan during setup. The key stays the
// same across calls so that reloading the page doesn't invalidate a scan.
func EnrolmentQRCode() ([]byte, error) {
	enrolment.Lock()
	defer enrolment.Unlock()

	if enrolment.key == nil {
		host, err := os.Hostname()
		if err != nil {
			host = "server"
		}
		key, err := totp.Generate(totp.GenerateOpts{Issuer: "GoPanel", AccountName: "admin@" + host})
		if err != nil {
			return nil, err
		}
		enrolment.key = key
	}
	return qrcode.Encode(enrolment.key.URL(), qrcode.Medium, 256)
}

// ValidateOTP checks a code against the stored secret. During setup it checks
// the enrolment key instead, and stores that key when the code is right.
func ValidateOTP(code string) (bool, error) {
	enrolment.Lock()
	defer enrolment.Unlock()

	data, err := os.ReadFile(SecretPath)
	if err == nil {
		secret := strings.TrimSpace(string(data))
		if secret == "" {
			return false, fmt.Errorf("%s is empty", SecretPath)
		}
		// Earlier versions left the secret readable by every local user.
		if err := os.Chmod(SecretPath, 0600); err != nil {
			return false, err
		}
		return totp.Validate(code, secret), nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}

	if enrolment.key == nil || !totp.Validate(code, enrolment.key.Secret()) {
		return false, nil
	}
	if err := os.WriteFile(SecretPath, []byte(enrolment.key.Secret()), 0600); err != nil {
		return false, err
	}
	enrolment.key = nil
	return true, nil
}
