// The process table the process-scope gate walks: parents, environment values and
// names, read from /proc where it exists and from ps elsewhere.

package execverb

import (
	"bytes"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

type procTable interface {
	parent(pid int) (int, bool)
	envValue(pid int, name string) (string, bool)
	comm(pid int) string
}

type hostProcs struct{}

func (hostProcs) parent(pid int) (int, bool) {
	if raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil {
		// The name field may hold spaces and parentheses, so read after the last ')'.
		i := bytes.LastIndexByte(raw, ')')
		if i < 0 {
			return 0, false
		}
		fields := strings.Fields(string(raw[i+1:]))
		if len(fields) < 2 {
			return 0, false
		}
		ppid, err := strconv.Atoi(fields[1])
		return ppid, err == nil
	}
	out, err := exec.Command("ps", "-o", "ppid=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0, false
	}
	ppid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	return ppid, err == nil
}

// envValue is readable only on /proc hosts and only for the caller's own
// processes. A miss ends the seat's climb, which narrows the seat, never widens it.
func (hostProcs) envValue(pid int, name string) (string, bool) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
	if err != nil {
		return "", false
	}
	for _, kv := range bytes.Split(raw, []byte{0}) {
		if k, v, ok := strings.Cut(string(kv), "="); ok && k == name {
			return v, true
		}
	}
	return "", false
}

// comm is the short process name only. A command line can carry a secret, and a
// refusal prints.
func (hostProcs) comm(pid int) string {
	if raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/comm"); err == nil {
		return strings.TrimSpace(string(raw))
	}
	out, err := exec.Command("ps", "-o", "comm=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(out))
}
