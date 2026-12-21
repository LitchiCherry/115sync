package engine

import (
	"fmt"
	"testing"
)

func TestDisableDeleteGuardsBypassesMassDeleteGuard(t *testing.T) {
	base := make(map[string]BaselineEntry, 100)
	remote := make(map[string]RemoteEntry, 100)
	for i := 0; i < 100; i++ {
		p := fmt.Sprintf("f%03d.txt", i)
		h := fmt.Sprintf("h%03d", i)
		rid := fmt.Sprintf("r%03d", i)
		base[p] = baseFile(p, 10, 100, h, uint64(i+1), rid)
		remote[p] = remFile(p, 10, 100, h, rid)
	}
	// All 100 files are missing locally, tripping the 50-file / 50% guard.
	opts := defaultTestOpts()
	opts.MassDeleteMinCount = 50
	opts.MassDeleteThreshold = 0.5
	res := ComputeDiff(base, map[string]LocalEntry{}, remote, opts)
	if !res.CircuitOpen {
		t.Fatal("expected mass delete guard to trip while enabled")
	}
	opts.DisableDeleteGuards = true
	res = ComputeDiff(base, map[string]LocalEntry{}, remote, opts)
	if res.CircuitOpen {
		t.Fatalf("expected master switch to disable mass delete guard, got: %s", res.CircuitReason)
	}
}

func TestDisableDeleteGuardsBypassesMirrorGuards(t *testing.T) {
	opts := defaultTestOpts()
	opts.Mode = ModeMirrorUpload
	opts.MirrorPending = true

	t.Run("first_mirror_pending_delete_and_overwrite", func(t *testing.T) {
		base := map[string]BaselineEntry{"old.txt": baseFile("old.txt", 10, 100, "h-old", 1, "r-old")}
		local := map[string]LocalEntry{"new.txt": locFile("new.txt", 10, 100, "h-new", 2)}
		remote := map[string]RemoteEntry{"old.txt": remFile("old.txt", 10, 100, "h-old", "r-old")}
		res := ComputeDiff(base, local, remote, opts)
		if !res.CircuitOpen {
			t.Fatal("expected first mirror sync guard to trip while enabled")
		}
		opts.DisableDeleteGuards = true
		res = ComputeDiff(base, local, remote, opts)
		if res.CircuitOpen {
			t.Fatalf("expected master switch to disable first mirror guard, got: %s", res.CircuitReason)
		}
	})

	t.Run("empty_mirror_source_delete", func(t *testing.T) {
		opts.MirrorPending = false
		opts.DisableDeleteGuards = false
		base := map[string]BaselineEntry{"old.txt": baseFile("old.txt", 10, 100, "h-old", 1, "r-old")}
		remote := map[string]RemoteEntry{"old.txt": remFile("old.txt", 10, 100, "h-old", "r-old")}
		res := ComputeDiff(base, map[string]LocalEntry{}, remote, opts)
		if !res.CircuitOpen {
			t.Fatal("expected empty mirror source guard to trip while enabled")
		}
		opts.DisableDeleteGuards = true
		res = ComputeDiff(base, map[string]LocalEntry{}, remote, opts)
		if res.CircuitOpen {
			t.Fatalf("expected master switch to disable empty mirror source guard, got: %s", res.CircuitReason)
		}
	})
}

func TestDisableDeleteGuardsBypassesMirrorMassDeleteGuard(t *testing.T) {
	for _, mode := range []SyncMode{ModeMirrorUpload, ModeMirrorDownload} {
		t.Run(string(mode), func(t *testing.T) {
			local := map[string]LocalEntry{"keep.txt": locFile("keep.txt", 10, 100, "same", 1)}
			remote := map[string]RemoteEntry{"keep.txt": remFile("keep.txt", 10, 100, "same", "keep")}
			for i := 0; i < 100; i++ {
				p := fmt.Sprintf("archive/f%03d.txt", i)
				if mode == ModeMirrorUpload {
					remote[p] = remFile(p, 10, 100, "old", p)
				} else {
					local[p] = locFile(p, 10, 100, "old", uint64(i+2))
				}
			}
			opts := defaultTestOpts()
			opts.Mode = mode
			opts.MassDeleteMinCount = 50
			opts.MassDeleteThreshold = 0.5
			if got := ComputeDiff(nil, local, remote, opts); !got.CircuitOpen {
				t.Fatal("expected mirror deletion guard with protection enabled")
			}
			opts.DisableDeleteGuards = true
			got := ComputeDiff(nil, local, remote, opts)
			if got.CircuitOpen || got.LocalDeleteCount+got.RemoteDeleteCount != 100 {
				t.Fatalf("disabled guard must preserve planned counts and avoid a circuit: %+v", got)
			}
		})
	}
}
