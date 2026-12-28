package util

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var phpUnitPattern = regexp.MustCompile(`^php([0-9]+\.[0-9]+)-fpm\.service$`)

// phpUnitFiles matches the unit of each installed PHP version.
var phpUnitFiles = "/lib/systemd/system/php*-fpm.service"

// Variables so that tests don't touch the services of the machine they run on.
var (
	systemctl = func(args ...string) (string, error) {
		out, err := exec.Command("systemctl", args...).CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
		}
		return string(out), nil
	}
	testPHP = func(version string) error { return run("php-fpm"+version, "-t") }
)

type Service struct {
	Unit  string `json:"unit"`
	Name  string `json:"name"`
	State string `json:"state"` // systemd's ActiveState: active, inactive, failed...
	Since string `json:"since"`
	// Enabled reports whether the service starts with the server.
	Enabled bool `json:"enabled"`
}

// stackServices returns the services the panel may restart. Not all of them
// have to be installed.
func stackServices() []Service {
	services := []Service{{Unit: "nginx.service", Name: "Nginx"}}
	files, _ := filepath.Glob(phpUnitFiles)
	for _, file := range files {
		unit := filepath.Base(file)
		if m := phpUnitPattern.FindStringSubmatch(unit); m != nil {
			services = append(services, Service{Unit: unit, Name: "PHP " + m[1]})
		}
	}
	return append(services,
		Service{Unit: "mariadb.service", Name: "MariaDB"},
		Service{Unit: "cron.service", Name: "Cron"})
}

// readServices returns the installed services with their current state.
func readServices() ([]Service, error) {
	installed := []Service{}
	for _, service := range stackServices() {
		out, err := systemctl("show", "--property=LoadState,ActiveState,ActiveEnterTimestamp,UnitFileState", service.Unit)
		if err != nil {
			return nil, err
		}
		properties := map[string]string{}
		for _, line := range strings.Split(out, "\n") {
			key, value, _ := strings.Cut(line, "=")
			properties[key] = value
		}
		if properties["LoadState"] != "loaded" {
			continue
		}
		service.State = properties["ActiveState"]
		service.Enabled = properties["UnitFileState"] == "enabled"
		if service.State == "active" {
			service.Since = properties["ActiveEnterTimestamp"]
		}
		installed = append(installed, service)
	}
	return installed, nil
}

var errUnknownService = errors.New("unknown service")

// restartService restarts a service, or starts it if it is stopped. Nginx and
// PHP are left running when their config is broken, as they would not come back.
func restartService(unit string) error {
	if !slices.ContainsFunc(stackServices(), func(s Service) bool { return s.Unit == unit }) {
		return errUnknownService
	}
	if unit == "nginx.service" {
		nginxMu.Lock()
		defer nginxMu.Unlock()
		if err := testNginx(); err != nil {
			return fmt.Errorf("not restarted, because the nginx config has an error: %w", err)
		}
	}
	if m := phpUnitPattern.FindStringSubmatch(unit); m != nil {
		if err := testPHP(m[1]); err != nil {
			return fmt.Errorf("not restarted, because the PHP config has an error: %w", err)
		}
	}
	_, err := systemctl("restart", unit)
	return err
}

func ListServices(w http.ResponseWriter, r *http.Request) {
	services, err := readServices()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, services)
}

func RestartService(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}
	var request struct {
		Unit string `json:"unit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, "Error parsing JSON", http.StatusBadRequest)
		return
	}
	err := restartService(request.Unit)
	if errors.Is(err, errUnknownService) {
		http.Error(w, "Unknown service", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	w.Write([]byte("Service restarted"))
}
