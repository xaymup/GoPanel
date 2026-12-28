package util

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
)

func packageInstalled(name string) bool {
	out, err := exec.Command("dpkg-query", "-W", "-f=${db:Status-Status}", name).Output()
	return err == nil && strings.TrimSpace(string(out)) == "installed"
}

func installPackage(name string) error {
	if err := aptGet("install", "-y", name); err != nil {
		return fmt.Errorf("installing %s: %w", name, err)
	}
	return nil
}

// updatePackageLists downloads the lists of available packages. New servers
// often have none, or outdated ones.
func updatePackageLists() error {
	return aptGet("update")
}

func aptGet(args ...string) error {
	// Wait for other package managers, such as the automatic updates that new
	// servers run after their first boot.
	cmd := exec.Command("apt-get", append([]string{"-o", "DPkg::Lock::Timeout=300"}, args...)...)
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	log.Printf("apt-get %s failed: %v\n%s", strings.Join(args, " "), err, out)
	if reason := aptErrors(string(out)); reason != "" {
		return errors.New(reason)
	}
	return err
}

// aptErrors picks the error messages out of apt-get's output.
func aptErrors(out string) string {
	var messages []string
	for _, line := range strings.Split(out, "\n") {
		if message, ok := strings.CutPrefix(line, "E: "); ok {
			messages = append(messages, strings.TrimSpace(message))
		}
	}
	return strings.Join(messages, "; ")
}
