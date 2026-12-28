package util

import (
	"fmt"
	"log"
	"slices"
	"sync"
	"sync/atomic"
)

var stackPackages = []string{"nginx", "php-fpm", "mariadb-server", "cron"}

var (
	stackReady atomic.Bool
	installMu  sync.Mutex
)

func init() {
	StackStatus()
}

// StackStatus reports which stack packages are installed, and refreshes what
// CheckStack returns.
func StackStatus() map[string]bool {
	status := make(map[string]bool, len(stackPackages))
	ready := true
	for _, pkg := range stackPackages {
		status[pkg] = packageInstalled(pkg)
		ready = ready && status[pkg]
	}
	stackReady.Store(ready)
	return status
}

// CheckStack reports whether the whole stack was installed at the last check.
func CheckStack() bool {
	return stackReady.Load()
}

// CheckAndInstallSoftware installs the given stack packages where missing.
func CheckAndInstallSoftware(packages []string) error {
	for _, pkg := range packages {
		if !slices.Contains(stackPackages, pkg) {
			return fmt.Errorf("%q is not part of the stack", pkg)
		}
	}

	installMu.Lock()
	defer installMu.Unlock()
	defer StackStatus()
	if !slices.ContainsFunc(packages, func(pkg string) bool { return !packageInstalled(pkg) }) {
		return nil
	}
	// Not fatal: one unreachable repository doesn't have to matter.
	if err := updatePackageLists(); err != nil {
		log.Println("Updating the package lists failed:", err)
	}
	for _, pkg := range packages {
		if packageInstalled(pkg) {
			continue
		}
		log.Println("Installing", pkg)
		if err := installPackage(pkg); err != nil {
			return err
		}
	}
	return nil
}
