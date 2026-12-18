package fnos

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Only live block filesystems directly mounted by fnOS. Never grant /vol00 itself.
func externalRoots() []string {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	var roots []string
	for _, line := range strings.Split(string(data), "\n") {
		left, right, ok := strings.Cut(line, " - ")
		fields, fs := strings.Fields(left), strings.Fields(right)
		if !ok || len(fields) < 6 || len(fs) < 2 || !strings.HasPrefix(fs[1], "/dev/") ||
			!strings.HasPrefix(fields[4], "/vol00/") {
			continue
		}
		p, err := strconv.Unquote("\"" + strings.ReplaceAll(fields[4], "\"", "\\\"") + "\"")
		if err != nil || filepath.Dir(p) != "/vol00" || filepath.Clean(p) != p {
			continue
		}
		if real, err := filepath.EvalSymlinks(p); err != nil || real != p {
			continue
		}
		dev, err := os.Stat(fs[1])
		if err == nil && dev.Mode()&(os.ModeDevice|os.ModeCharDevice) == os.ModeDevice {
			roots = append(roots, p)
		}
	}
	return roots
}
