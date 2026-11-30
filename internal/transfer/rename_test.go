package transfer

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
)

// TestRenameIfFreeKeepsOneWinner renames many files onto one free name at
// once through the fallback, as same-name uploads may on file systems
// without a no-replace rename. Only one may take it.
func TestRenameIfFreeKeepsOneWinner(t *testing.T) {
	for range 20 {
		dir := t.TempDir()
		to := filepath.Join(dir, "same.txt")
		const n = 32
		var wg sync.WaitGroup
		var mu sync.Mutex
		won := 0
		for i := range n {
			from := filepath.Join(dir, strconv.Itoa(i))
			if err := os.WriteFile(from, []byte(strconv.Itoa(i)), 0o600); err != nil {
				t.Fatal(err)
			}
			wg.Go(func() {
				err := renameIfFree(from, to)
				if err != nil && !errors.Is(err, fs.ErrExist) {
					t.Error(err)
				}
				if err == nil {
					mu.Lock()
					won++
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		if won != 1 {
			t.Fatalf("%d renames took the same name, want 1", won)
		}
	}
}
