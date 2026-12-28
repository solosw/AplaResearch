package pluginworker

import (
	"os/exec"
	"strconv"
	"strings"
)

func RSSBytes(pid int) uint64 {
	if pid <= 0 {
		return 0
	}
	raw, err := exec.Command("/bin/ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0
	}
	kb, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return 0
	}
	return kb * 1024
}
