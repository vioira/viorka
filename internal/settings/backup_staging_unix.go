//go:build unix

package settings

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
)

var (
	captureDir  = regexp.MustCompile(`^\.capture-[0-9]{1,10}$`)
	backupTemp  = regexp.MustCompile(`^(?:\.(?:pending|record)-[0-9]{1,10}|validate-[a-f0-9]{64}\.sqlite(?:-journal|-wal|-shm)?)$`)
	captureTemp = regexp.MustCompile(`^(?:\.pending-[0-9]{1,10}|(?:verify|[0-9]{8}T[0-9]{6}Z-[a-f0-9]{64})\.sqlite(?:-journal|-wal|-shm)?)$`)
)

// New restores keep even the partial decryption in a private directory next
// to the database, on the same filesystem as the final atomic rename. Also
// recognize the old single-file staging names, never unscoped files in the
// database parent or any before-restore copies.
func cleanBackupStaging(path string) error {
	prefix := regexp.QuoteMeta(filepath.Base(path) + ".restoring-")
	return errors.Join(
		cleanStagingDir(path+".backups", backupTemp, captureDir),
		cleanStagingDir(filepath.Dir(path),
			regexp.MustCompile("^"+prefix+`[a-f0-9]{64}(?:-journal|-wal|-shm)?$`),
			regexp.MustCompile("^"+prefix+`[0-9]{1,10}$`)),
	)
}

// Never recursively remove an unchecked directory. Leave unknown entries,
// links and non-private or foreign-owned files untouched.
func cleanStagingDir(dir string, files, dirs *regexp.Regexp) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return cleanStagingEntries(root, files, dirs)
}

func cleanStagingEntries(root *os.Root, files, dirs *regexp.Regexp) error {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	var failures []error
	for _, entry := range entries {
		name := entry.Name()
		isDir := dirs != nil && dirs.MatchString(name)
		if !isDir && !files.MatchString(name) {
			continue
		}
		info, err := root.Lstat(name)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || int(stat.Uid) != os.Geteuid() || info.Mode().Perm()&0077 != 0 {
			continue
		}
		if isDir {
			if !info.IsDir() {
				continue
			}
			child, err := root.OpenRoot(name)
			if err != nil {
				failures = append(failures, err)
				continue
			}
			opened, err := child.Stat(".")
			if err == nil && os.SameFile(opened, info) {
				err = cleanStagingEntries(child, captureTemp, nil)
			} else if err == nil {
				err = errors.New("backup staging directory changed during cleanup")
			}
			child.Close()
			if err != nil {
				failures = append(failures, err)
				continue
			}
		} else if !info.Mode().IsRegular() {
			continue
		}
		if err := root.Remove(name); err != nil && !errors.Is(err, syscall.ENOTEMPTY) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
