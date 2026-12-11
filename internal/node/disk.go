package node

import (
	"io/fs"
	"os"
	"path/filepath"

	"convertarr/internal/protocol"
)

// MeasureScratchStorage returns free/total bytes on the filesystem backing scratchDir
// and the total size of active files currently inside scratchDir.
func MeasureScratchStorage(scratchDir string) *protocol.NodeStorage {
	if scratchDir == "" {
		return nil
	}
	_ = os.MkdirAll(scratchDir, 0o755)
	free, total, err := diskFreeTotal(scratchDir)
	if err != nil {
		return nil
	}

	var used int64
	_ = filepath.WalkDir(scratchDir, func(_ string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d == nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			used += info.Size()
		}
		return nil
	})

	return &protocol.NodeStorage{
		FreeBytes:        free,
		TotalBytes:       total,
		ScratchUsedBytes: used,
	}
}
