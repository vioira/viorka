// Package sqlitefixture creates isolated databases for repository and HTTP tests.
package sqlitefixture

import (
	"context"
	"crypto/rand"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

// NewOpener migrates one empty database per package, then opens a private copy
// at each fixture's fresh path. Closing the template checkpoints its WAL.
// Only database bytes are shared: the empty clone gets its own random engine key
// before Open, so it does not need to look for encrypted rows without a key.
func NewOpener[T io.Closer](open func(context.Context, string) (T, error)) func(*testing.T, context.Context, string) (T, error) {
	var once sync.Once
	var database []byte
	var initErr error
	return func(t *testing.T, ctx context.Context, path string) (T, error) {
		t.Helper()
		once.Do(func() {
			start := time.Now()
			template := filepath.Join(t.TempDir(), "template.db")
			store, err := open(ctx, template)
			if err != nil {
				initErr = err
				return
			}
			if initErr = store.Close(); initErr == nil {
				database, initErr = os.ReadFile(template)
				t.Attr("fixture.sqlite.template_ns", strconv.FormatInt(time.Since(start).Nanoseconds(), 10))
			}
		})
		var zero T
		if initErr != nil {
			return zero, initErr
		}
		start := time.Now()
		if err := os.WriteFile(path, database, 0600); err != nil {
			return zero, err
		}
		var key [32]byte
		if _, err := rand.Read(key[:]); err != nil {
			return zero, err
		}
		if err := os.WriteFile(path+".engine-key", key[:], 0600); err != nil {
			return zero, err
		}
		t.Attr("fixture.sqlite.clone_ns", strconv.FormatInt(time.Since(start).Nanoseconds(), 10))
		start = time.Now()
		store, err := open(ctx, path)
		t.Attr("fixture.sqlite.open_ns", strconv.FormatInt(time.Since(start).Nanoseconds(), 10))
		return store, err
	}
}
