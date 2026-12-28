package util

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

func packageInstalled(name string) bool {
	out, err := exec.Command("dpkg-query", "-W", "-f=${db:Status-Status}", name).Output()
	return err == nil && strings.TrimSpace(string(out)) == "installed"
}

func installPackage(name string) error {
	cmd := exec.Command("apt-get", "install", "-y", name)
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("installing %s: %w\n%s", name, err, out)
	}
	return nil
}
