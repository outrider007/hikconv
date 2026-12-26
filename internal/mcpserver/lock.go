package mcpserver

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

const lockRetry = 500 * time.Millisecond

func encoderLockPath() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "hikconv", "encoder.lock")
}

// waitEncoder počká, až na tomto počítači nebude kódovat jiný proces, a zabere si místo.
// Zámek drží systém, takže po ukončení procesu zmizí sám. Když ho nejde vytvořit, nečeká
// se: dvě kódování najednou jsou jen pomalá, nic nepokazí.
func waitEncoder(ctx context.Context, path string, waiting func(bool)) (release func()) {
	if path == "" || os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return func() {}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return func() {}
	}
	defer waiting(false)
	for {
		if taken, err := lockFile(f); err != nil || !taken {
			return func() { f.Close() }
		}
		waiting(true)
		select {
		case <-ctx.Done():
			return func() { f.Close() }
		case <-time.After(lockRetry):
		}
	}
}
