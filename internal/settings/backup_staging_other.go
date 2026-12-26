//go:build !unix

package settings

// Only remove abandoned files on platforms where we can verify ownership.
func cleanBackupStaging(string) error { return nil }
