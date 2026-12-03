package storage

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"fmt"
	"os"
	"strconv"
)

func loadEngineKey(path string) ([]byte, error) {
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() != 32 {
			return nil, fmt.Errorf("unsafe engine key file")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		b = make([]byte, 32)
		if _, err = rand.Read(b); err != nil {
			return nil, err
		}
		f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return nil, e
		}
		_, err = f.Write(b)
		if err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
	} else if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if len(b) != 32 || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("engine key must be a private 32-byte regular file")
	}
	return b, nil
}
func (s *Store) engineAEAD() (cipher.AEAD, error) {
	b, e := aes.NewCipher(s.engineKey)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCM(b)
}
func (s *Store) sealEngine(id string, b []byte) (string, error) {
	return s.sealPayload("engine-v1:"+id, b)
}
func (s *Store) openEngine(id, encoded string) ([]byte, error) {
	return s.openPayload("engine-v1:"+id, encoded)
}

func certificateAAD(id string, version int64) string {
	return "cert-v1:" + id + ":v" + strconv.FormatInt(version, 10)
}
func (s *Store) sealCertificate(id string, version int64, raw []byte) (string, error) {
	return s.sealPayload(certificateAAD(id, version), raw)
}
func (s *Store) openCertificate(id string, version int64, encoded string) ([]byte, error) {
	return s.openPayload(certificateAAD(id, version), encoded)
}

func (s *Store) sealPayload(aad string, b []byte) (string, error) {
	a, e := s.engineAEAD()
	if e != nil {
		return "", e
	}
	nonce := make([]byte, a.NonceSize())
	if _, e = rand.Read(nonce); e != nil {
		return "", e
	}
	return base64.RawStdEncoding.EncodeToString(a.Seal(nonce, nonce, b, []byte(aad))), nil
}
func (s *Store) openPayload(aad, encoded string) ([]byte, error) {
	a, e := s.engineAEAD()
	if e != nil {
		return nil, e
	}
	b, e := base64.RawStdEncoding.DecodeString(encoded)
	if e != nil || len(b) < a.NonceSize() {
		return nil, fmt.Errorf("invalid encrypted payload")
	}
	return a.Open(nil, b[:a.NonceSize()], b[a.NonceSize():], []byte(aad))
}

// A database may predate these tables. Check for encrypted rows before
// creating a replacement key, including on the first open after an upgrade.
func checkSecretTables(ctx context.Context, db *sql.DB, tableQuery string) error {
	for _, check := range []struct{ table, query, name string }{
		{"alert_channels", "SELECT EXISTS(SELECT 1 FROM alert_channels WHERE secret_encrypted!='')", "notification"},
		{"shared_user_grants", "SELECT EXISTS(SELECT 1 FROM shared_user_grants WHERE credential_encrypted!='')", "shared grant"},
		{"config_revisions", "SELECT EXISTS(SELECT 1 FROM config_revisions WHERE resource_kind='shared_user' AND desired_json!='')", "shared grant revision"},
		{"certificate_versions", "SELECT EXISTS(SELECT 1 FROM certificate_versions WHERE privkey_encrypted!='')", "certificate"},
	} {
		var exists bool
		if err := db.QueryRowContext(ctx, tableQuery, check.table).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			continue
		}
		var encrypted bool
		if err := db.QueryRowContext(ctx, check.query).Scan(&encrypted); err != nil {
			return err
		}
		if encrypted {
			return fmt.Errorf("%s encryption key missing; restore the matching key before opening this database", check.name)
		}
	}
	return nil
}
