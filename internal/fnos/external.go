package fnos

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var userMount = regexp.MustCompile(`^/vol[1-9][0-9]*/[0-9]+/.+`)

// Only live block filesystems directly mounted by fnOS. Never grant /vol00 itself.
func externalRoots() []string {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	var roots, candidates []string
	originals := make([]os.FileInfo, 0)
	for _, line := range strings.Split(string(data), "\n") {
		left, right, ok := strings.Cut(line, " - ")
		fields, fs := strings.Fields(left), strings.Fields(right)
		if !ok || len(fields) < 6 || len(fs) < 2 || !strings.HasPrefix(fs[1], "/dev/") ||
			(!strings.HasPrefix(fields[4], "/vol00/") && !userMount.MatchString(fields[4])) {
			continue
		}
		p, err := strconv.Unquote("\"" + strings.ReplaceAll(fields[4], "\"", "\\\"") + "\"")
		if err != nil || (filepath.Dir(p) != "/vol00" && !userMount.MatchString(p)) || filepath.Clean(p) != p {
			continue
		}
		if real, err := filepath.EvalSymlinks(p); err != nil || real != p {
			continue
		}
		dev, err := os.Stat(fs[1])
		if err == nil && dev.Mode()&(os.ModeDevice|os.ModeCharDevice) == os.ModeDevice {
			if filepath.Dir(p) != "/vol00" {
				candidates = append(candidates, p)
				continue
			}
			if info, err := os.Stat(p); err == nil && info.IsDir() {
				roots = append(roots, p)
				originals = append(originals, info)
			}
		}
	}
	// Bind mounts can precede the original in mountinfo. Compare the
	// visible directory identity, never infer a mapping from its name.
	for _, p := range candidates {
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		for _, original := range originals {
			if os.SameFile(info, original) {
				roots = append(roots, p)
				break
			}
		}
	}
	return roots
}
