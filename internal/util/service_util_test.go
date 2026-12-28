package util

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeServices replaces systemctl, and returns the list of its restarts.
func fakeServices(t *testing.T) *[]string {
	t.Helper()
	fakeNginx(t)
	oldFiles, oldSystemctl, oldPHP := phpUnitFiles, systemctl, testPHP
	t.Cleanup(func() { phpUnitFiles, systemctl, testPHP = oldFiles, oldSystemctl, oldPHP })

	dir := t.TempDir()
	phpUnitFiles = filepath.Join(dir, "php*-fpm.service")
	write(t, filepath.Join(dir, "php8.2-fpm.service"), "")
	testPHP = func(string) error { return nil }

	restarts := &[]string{}
	systemctl = func(args ...string) (string, error) {
		unit := args[len(args)-1]
		if args[0] == "restart" {
			*restarts = append(*restarts, unit)
			return "", nil
		}
		switch unit {
		case "mariadb.service":
			return "LoadState=not-found\nActiveState=inactive\nActiveEnterTimestamp=\nUnitFileState=\n", nil
		case "cron.service":
			return "LoadState=loaded\nActiveState=failed\nActiveEnterTimestamp=Mon 2026-12-28 10:00:00 UTC\nUnitFileState=disabled\n", nil
		}
		return "LoadState=loaded\nActiveState=active\nActiveEnterTimestamp=Mon 2026-12-28 10:00:00 UTC\nUnitFileState=enabled\n", nil
	}
	return restarts
}

func TestReadServices(t *testing.T) {
	fakeServices(t)
	services, err := readServices()
	if err != nil {
		t.Fatal(err)
	}
	since := "Mon 2026-12-28 10:00:00 UTC"
	want := []Service{
		{"nginx.service", "Nginx", "active", since, true},
		{"php8.2-fpm.service", "PHP 8.2", "active", since, true},
		{"cron.service", "Cron", "failed", "", false},
	}
	if !slices.Equal(services, want) {
		t.Errorf("got %+v", services)
	}
}

func TestRestartService(t *testing.T) {
	restarts := fakeServices(t)
	for _, unit := range []string{"", "ssh.service", "nginx", "--now", "php8.2-fpm.service cron.service"} {
		if err := restartService(unit); !errors.Is(err, errUnknownService) {
			t.Errorf("%q: %v", unit, err)
		}
	}

	testNginx = func() error { return errors.New("bad config") }
	testPHP = func(version string) error { return errors.New("bad config for " + version) }
	if err := restartService("nginx.service"); err == nil {
		t.Error("restarted nginx with a broken config")
	}
	if err := restartService("php8.2-fpm.service"); err == nil || !strings.Contains(err.Error(), "8.2") {
		t.Errorf("restarted PHP with a broken config: %v", err)
	}
	if len(*restarts) != 0 {
		t.Fatalf("restarted %v", *restarts)
	}

	testNginx = func() error { return nil }
	for _, unit := range []string{"nginx.service", "cron.service"} {
		if err := restartService(unit); err != nil {
			t.Error(err)
		}
	}
	if !slices.Equal(*restarts, []string{"nginx.service", "cron.service"}) {
		t.Errorf("restarted %v", *restarts)
	}
}
