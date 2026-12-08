package settings

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"io"
	"testing"
)

func TestBackupFramesAndLegacyCiphertext(t *testing.T) {
	b, _ := testBackups(t)
	aead, err := b.key()
	if err != nil {
		t.Fatal(err)
	}
	raw := make([]byte, backupChunk*2+9)
	if _, err = rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	var encoded, decoded bytes.Buffer
	if err = encryptBackup(t.Context(), &encoded, bytes.NewReader(raw), aead, "one"); err != nil {
		t.Fatal(err)
	}
	if err = decryptBackup(t.Context(), &decoded, bytes.NewReader(encoded.Bytes()), aead, "one"); err != nil || !bytes.Equal(decoded.Bytes(), raw) {
		t.Fatal("chunked round trip", err)
	}
	data := encoded.Bytes()
	end := len(backupMagic) + 4 + int(binary.BigEndian.Uint32(data[len(backupMagic):]))
	for _, invalid := range [][]byte{data[:end], data[:len(data)-1], append(bytes.Clone(data), 0), append(bytes.Clone(data[:len(backupMagic)]), data[end:]...)} {
		if err := decryptBackup(t.Context(), io.Discard, bytes.NewReader(invalid), aead, "one"); err == nil {
			t.Fatal("accepted damaged or incomplete archive")
		}
	}
	if err := decryptBackup(t.Context(), io.Discard, bytes.NewReader(data), aead, "two"); err == nil {
		t.Fatal("accepted substituted archive")
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	old := aead.Seal(nonce, nonce, raw, []byte("one"))
	decoded.Reset()
	if err = decryptBackup(t.Context(), &decoded, bytes.NewReader(old), aead, "one"); err != nil || !bytes.Equal(decoded.Bytes(), raw) {
		t.Fatal("legacy restore", err)
	}
}
