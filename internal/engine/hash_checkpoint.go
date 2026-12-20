package engine

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
)

const maxHashCheckpointBytes = 32 << 20

type hashCheckpointEntry struct {
	Device, Inode      uint64
	Size, Mtime, Ctime int64
	Algorithm         provider.HashAlgo
	Digest            string
}

type hashCheckpoint struct {
	BootID  string
	Entries []hashCheckpointEntry
}

// Device and inode numbers can be reassigned after a reboot. Only reuse the
// checkpoint across service restarts within the same Linux boot.
func hashCheckpointBootID(path string) string {
	if path == "" {
		return ""
	}
	id, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(id))
}

func (c *LocalHashCache) loadCheckpoint(path, bootID string) error {
	if bootID == "" {
		return nil
	}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	var checkpoint hashCheckpoint
	d := json.NewDecoder(io.LimitReader(f, maxHashCheckpointBytes))
	if err := d.Decode(&checkpoint); err != nil {
		return err
	}
	if err := d.Decode(new(json.RawMessage)); err != io.EOF {
		return errors.New("unexpected data after local hash checkpoint")
	}
	if checkpoint.BootID != bootID {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, entry := range checkpoint.Entries {
		h := newContentHasher(entry.Algorithm)
		_, digestErr := hex.DecodeString(entry.Digest)
		if digestErr != nil || entry.Inode == 0 || entry.Ctime <= 0 || entry.Size < 0 || h == nil || len(entry.Digest) != h.Size()*2 {
			continue
		}
		key := localHashKey{dev: entry.Device, ino: entry.Inode, size: entry.Size,
			mtimeNs: entry.Mtime, ctimeNs: entry.Ctime, algo: entry.Algorithm}
		c.storeLocked(key, entry.Digest)
	}
	return nil
}

func (c *LocalHashCache) saveCheckpoint(path, bootID string) error {
	if bootID == "" {
		return nil
	}
	c.mu.Lock()
	checkpoint := hashCheckpoint{BootID: bootID, Entries: make([]hashCheckpointEntry, 0, len(c.entries))}
	for key, digest := range c.entries {
		if key.ctimeNs > 0 {
			checkpoint.Entries = append(checkpoint.Entries, hashCheckpointEntry{
				Device: key.dev, Inode: key.ino, Size: key.size,
				Mtime: key.mtimeNs, Ctime: key.ctimeNs, Algorithm: key.algo, Digest: digest,
			})
		}
	}
	c.mu.Unlock()

	tmp, err := os.CreateTemp(filepath.Dir(path), ".local-hashes-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	encodeErr := json.NewEncoder(tmp).Encode(checkpoint)
	if encodeErr == nil {
		encodeErr = tmp.Sync()
	}
	if err := errors.Join(encodeErr, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
