package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// resStatNet is the byte count of all network interfaces except the loopback, from /proc/net/dev. Inside a
// container this is the container's own network namespace.
type resStatNet struct {
	RxBytes    uint64
	TxBytes    uint64
	Interfaces int
}

// parseResStatNetDev reads the text of /proc/net/dev. The two header lines have no colon and are skipped. A
// line that names an interface but is too short or not numeric is an error.
func parseResStatNetDev(data string) (resStatNet, error) {
	var out resStatNet
	for _, line := range strings.Split(data, "\n") {
		at := strings.LastIndex(line, ":")
		if at < 0 {
			continue
		}
		name := strings.TrimSpace(line[:at])
		if name == "" || name == "lo" {
			continue
		}
		fields := strings.Fields(line[at+1:])
		if len(fields) < 9 {
			return resStatNet{}, fmt.Errorf("interface %q: %d fields, want at least 9", name, len(fields))
		}
		rx, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return resStatNet{}, fmt.Errorf("interface %q received bytes: %w", name, err)
		}
		tx, err := strconv.ParseUint(fields[8], 10, 64)
		if err != nil {
			return resStatNet{}, fmt.Errorf("interface %q sent bytes: %w", name, err)
		}
		out.RxBytes += rx
		out.TxBytes += tx
		out.Interfaces++
	}
	return out, nil
}

func readResStatNet(procRoot string) (resStatNet, error) {
	data, err := os.ReadFile(filepath.Join(procRoot, "net", "dev"))
	if err != nil {
		return resStatNet{}, err
	}
	return parseResStatNetDev(string(data))
}
