package app

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestPanelImportBoundaries(t *testing.T) {
	repo := os.DirFS("../..")
	for _, root := range []string{"cmd", "internal", "migrations", "protocol"} {
		err := fs.WalkDir(repo, root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			data, err := fs.ReadFile(repo, path)
			if err != nil {
				return err
			}
			positions := token.NewFileSet()
			file, err := parser.ParseFile(positions, path, data, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, spec := range file.Imports {
				dependency, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					return err
				}
				for _, blocked := range []string{
					"github.com/vioira/viorka-agent", "os/exec", "golang.org/x/crypto/ssh",
					"github.com/redis/go-redis", "github.com/go-redis/redis",
					"github.com/nats-io/nats.go", "k8s.io",
				} {
					if importsPackage(dependency, blocked) {
						t.Errorf("%s: Panel production code must not import %q", positions.Position(spec.Pos()), dependency)
					}
				}
				for _, driver := range []string{"database/sql", "modernc.org/sqlite", "github.com/jackc/pgx"} {
					if importsPackage(dependency, driver) && !strings.HasPrefix(path, "internal/storage/") {
						t.Errorf("%s: access %q through internal/storage", positions.Position(spec.Pos()), dependency)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func importsPackage(importPath, prefix string) bool {
	return importPath == prefix || strings.HasPrefix(importPath, prefix+"/")
}
