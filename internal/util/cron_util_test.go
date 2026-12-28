package util

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func fakeCron(t *testing.T) {
	t.Helper()
	old := cronFile
	t.Cleanup(func() { cronFile = old })
	cronFile = filepath.Join(t.TempDir(), "gopanel")
}

func TestValidateSchedule(t *testing.T) {
	for _, s := range []string{
		"* * * * *", "*/5 * * * *", "0 3 * * 1-5", "0,30 9-17/2 1 jan sun", "59 23 31 12 7", "@daily", "@reboot",
	} {
		if err := validateSchedule(s); err != nil {
			t.Error(err)
		}
	}
	for _, s := range []string{
		"", "* * * *", "* * * * * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "* * * 13 *", "* * * * 8",
		"*/0 * * * *", "5/2 * * * *", "5-1 * * * *", "1, * * * *", "-1 * * * *", "+1 * * * *", "a * * * *",
		"* * * jan-mar *", "@often", "@daily root",
	} {
		if validateSchedule(s) == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestCronRoundTrip(t *testing.T) {
	fakeCron(t)
	if jobs, err := readCron(); err != nil || len(jobs) != 0 {
		t.Fatalf("without a file: %v, %v", jobs, err)
	}
	stored, err := saveCron([]CronJob{
		{"*/5  * * * *", "root", " echo  'a  b' > /dev/null ", true},
		{"@daily", "root", `date +%F; date +\%H`, false},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []CronJob{
		{"*/5 * * * *", "root", "echo  'a  b' > /dev/null", true},
		{"@daily", "root", `date +\%F; date +\%H`, false},
	}
	if !slices.Equal(stored, want) {
		t.Errorf("stored %+v", stored)
	}
	if jobs, err := readCron(); err != nil || !slices.Equal(jobs, want) {
		t.Errorf("read %+v, %v", jobs, err)
	}

	content := read(t, cronFile)
	if !strings.Contains(content, "\n*/5 * * * * root echo") || !strings.Contains(content, "\n#disabled @daily root date") {
		t.Errorf("unexpected file:\n%s", content)
	}
	if info, _ := os.Stat(cronFile); info.Mode().Perm() != 0644 {
		t.Errorf("mode %v", info.Mode())
	}
	if entries, _ := os.ReadDir(filepath.Dir(cronFile)); len(entries) != 1 {
		t.Errorf("left temporary files behind: %v", entries)
	}
}

func TestCronRejectsBadJobs(t *testing.T) {
	fakeCron(t)
	for _, job := range []CronJob{
		{"@daily", "root", "", true},
		{"@daily", "root", "true\n* * * * * root false", true},
		{"@daily", "root true #", "true", true},
		{"@daily", "no-such-user-here", "true", true},
		{"@daily\n@hourly", "root", "true", true},
		{"@daily", "root", strings.Repeat("x", 901), true},
	} {
		if _, err := saveCron([]CronJob{job}); err == nil {
			t.Errorf("accepted %+v", job)
		}
	}
	if FileExists(cronFile) {
		t.Error("a rejected job was written")
	}
}

func TestCronKeepsHandWrittenLines(t *testing.T) {
	for _, content := range []string{"* * * * * root true\n", cronHeader + "MAILTO=me\n", cronHeader + "# a note\n"} {
		fakeCron(t)
		write(t, cronFile, content)
		if _, err := saveCron([]CronJob{}); err == nil {
			t.Errorf("overwrote %q", content)
		}
		if read(t, cronFile) != content {
			t.Errorf("changed %q", content)
		}
	}
}
