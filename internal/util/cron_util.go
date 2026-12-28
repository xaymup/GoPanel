package util

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// cronFile holds the panel's jobs. Other crontabs are never touched. The name
// can't contain a dot, or cron would ignore it.
var cronFile = "/etc/cron.d/gopanel"

var cronMu sync.Mutex

const (
	cronHeader = managedMarker + ": edit jobs in the panel, changes here are overwritten.\n" +
		"SHELL=/bin/sh\n" +
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin\n"
	cronDisabled = "#disabled "

	// Cron refuses commands of 1000 characters and more.
	maxCronCommand = 900
)

type CronJob struct {
	Schedule string `json:"schedule"`
	User     string `json:"user"`
	Command  string `json:"command"`
	Enabled  bool   `json:"enabled"`
}

var (
	cronShortcuts = []string{"@reboot", "@yearly", "@annually", "@monthly", "@weekly", "@daily", "@midnight", "@hourly"}

	cronFields = []struct {
		name     string
		min, max int
		words    []string
	}{
		{"minute", 0, 59, nil},
		{"hour", 0, 23, nil},
		{"day of month", 1, 31, nil},
		{"month", 1, 12, []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}},
		{"day of week", 0, 7, []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}},
	}

	cronNumber      = regexp.MustCompile(`^[0-9]{1,2}$`)
	userNamePattern = regexp.MustCompile(`^[a-z_][a-z0-9_-]*$`)
)

// validateSchedule is strict, because one bad line makes cron ignore the file.
func validateSchedule(schedule string) error {
	if strings.HasPrefix(schedule, "@") {
		if !slices.Contains(cronShortcuts, schedule) {
			return fmt.Errorf("%q is not a known schedule", schedule)
		}
		return nil
	}
	fields := strings.Fields(schedule)
	if len(fields) != len(cronFields) {
		return fmt.Errorf("the schedule %q must have 5 fields: minute, hour, day of month, month and day of week", schedule)
	}
	for i, field := range fields {
		spec := cronFields[i]
		if slices.Contains(spec.words, strings.ToLower(field)) {
			continue
		}
		for _, part := range strings.Split(field, ",") {
			if !validCronPart(part, spec.min, spec.max) {
				return fmt.Errorf("%q is not a valid %s", field, spec.name)
			}
		}
	}
	return nil
}

// validCronPart accepts *, 5 and 1-5, and a step after * or a range: */10.
func validCronPart(part string, lowest, highest int) bool {
	number := func(s string) (int, bool) {
		n, err := strconv.Atoi(s)
		return n, err == nil && cronNumber.MatchString(s)
	}
	span, step, hasStep := strings.Cut(part, "/")
	if hasStep {
		if n, ok := number(step); !ok || n < 1 || n > highest {
			return false
		}
	}
	if span == "*" {
		return true
	}
	first, last, isRange := strings.Cut(span, "-")
	from, ok := number(first)
	if !ok || from < lowest || from > highest {
		return false
	}
	if !isRange {
		return !hasStep
	}
	to, ok := number(last)
	return ok && to >= from && to <= highest
}

// normalize validates a job and returns it the way it will be stored.
func (j CronJob) normalize() (CronJob, error) {
	j.Schedule = strings.Join(strings.Fields(j.Schedule), " ")
	if err := validateSchedule(j.Schedule); err != nil {
		return j, err
	}
	if !userNamePattern.MatchString(j.User) {
		return j, fmt.Errorf("%q is not a valid user name", j.User)
	}
	if _, err := user.Lookup(j.User); err != nil {
		return j, fmt.Errorf("there is no user named %q", j.User)
	}
	if strings.ContainsFunc(j.Command, unicode.IsControl) {
		return j, errors.New("the command must be a single line, without tabs")
	}
	j.Command = escapePercent(strings.TrimSpace(j.Command))
	if j.Command == "" {
		return j, errors.New("enter a command")
	}
	if len(j.Command) > maxCronCommand {
		return j, fmt.Errorf("the command is longer than %d characters; put it in a script", maxCronCommand)
	}
	return j, nil
}

// escapePercent escapes each % that isn't already. Cron would otherwise turn it
// into a newline, breaking commands such as date +%F.
func escapePercent(command string) string {
	var out strings.Builder
	var previous rune
	for _, c := range command {
		if c == '%' && previous != '\\' {
			out.WriteByte('\\')
		}
		out.WriteRune(c)
		previous = c
	}
	return out.String()
}

func renderCron(jobs []CronJob) string {
	var out strings.Builder
	out.WriteString(cronHeader)
	for _, j := range jobs {
		if !j.Enabled {
			out.WriteString(cronDisabled)
		}
		fmt.Fprintf(&out, "%s %s %s\n", j.Schedule, j.User, j.Command)
	}
	return out.String()
}

// parseCron reads what renderCron wrote. Anything else is an error, so that
// saving can't silently drop a line someone added by hand.
func parseCron(content string) ([]CronJob, error) {
	jobs := []CronJob{}
	body, found := strings.CutPrefix(content, cronHeader)
	if !found {
		return nil, fmt.Errorf("%s was changed outside GoPanel; move those changes to another file in /etc/cron.d", cronFile)
	}
	for _, line := range strings.Split(body, "\n") {
		if line == "" {
			continue
		}
		rest, disabled := strings.CutPrefix(line, cronDisabled)
		fields := 5
		if strings.HasPrefix(rest, "@") {
			fields = 1
		}
		parts := strings.SplitN(rest, " ", fields+2)
		if len(parts) != fields+2 || validateSchedule(strings.Join(parts[:fields], " ")) != nil {
			return nil, fmt.Errorf("%s contains a line GoPanel didn't write: %q", cronFile, line)
		}
		jobs = append(jobs, CronJob{
			Schedule: strings.Join(parts[:fields], " "),
			User:     parts[fields],
			Command:  parts[fields+1],
			Enabled:  !disabled,
		})
	}
	return jobs, nil
}

func readCron() ([]CronJob, error) {
	data, err := os.ReadFile(cronFile)
	if errors.Is(err, fs.ErrNotExist) {
		return []CronJob{}, nil
	}
	if err != nil {
		return nil, err
	}
	return parseCron(string(data))
}

// saveCron replaces the panel's jobs and returns them as stored.
func saveCron(jobs []CronJob) ([]CronJob, error) {
	stored := make([]CronJob, 0, len(jobs))
	for _, job := range jobs {
		job, err := job.normalize()
		if err != nil {
			return nil, err
		}
		stored = append(stored, job)
	}

	cronMu.Lock()
	defer cronMu.Unlock()
	if _, err := readCron(); err != nil {
		return nil, err
	}

	// Written aside and moved into place, so cron never reads half a file. Cron
	// ignores the temporary one because of the dot in its name.
	tmp, err := os.CreateTemp(filepath.Dir(cronFile), ".gopanel-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name()) // fails harmlessly after the rename
	_, err = tmp.WriteString(renderCron(stored))
	if err == nil {
		err = tmp.Chmod(0644)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	return stored, os.Rename(tmp.Name(), cronFile)
}

func ListCronJobs(w http.ResponseWriter, r *http.Request) {
	cronMu.Lock()
	jobs, err := readCron()
	cronMu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, jobs)
}

// WriteCronJobs replaces the whole list of jobs.
func WriteCronJobs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}
	var jobs []CronJob
	if err := json.NewDecoder(r.Body).Decode(&jobs); err != nil || jobs == nil {
		http.Error(w, "Expected a list of cron jobs", http.StatusBadRequest)
		return
	}
	stored, err := saveCron(jobs)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	writeJSON(w, stored)
}
