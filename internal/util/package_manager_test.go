package util

import "testing"

func TestAptErrors(t *testing.T) {
	out := "Reading package lists...\nE: Package 'cron' has no installation candidate\nW: ignored\nE: Second \n"
	if got := aptErrors(out); got != "Package 'cron' has no installation candidate; Second" {
		t.Errorf("got %q", got)
	}
	if got := aptErrors("no errors here"); got != "" {
		t.Errorf("got %q", got)
	}
}
