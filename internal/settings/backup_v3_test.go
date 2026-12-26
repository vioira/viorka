package settings

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

func TestBackupV3Frames(t *testing.T) {
	b, _ := testBackups(t)
	key, err := b.key()
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	raw := make([]byte, 2*backupChunk+9)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	size := int64(len(raw))
	var encoded, decoded bytes.Buffer
	if err := encryptBackupV3(ctx, &encoded, bytes.NewReader(raw), key, "one", size); err != nil {
		t.Fatal(err)
	}
	data := encoded.Bytes()
	if err := decryptBackupV3(ctx, &decoded, bytes.NewReader(data), key, "one"); err != nil || !bytes.Equal(decoded.Bytes(), raw) {
		t.Fatal("round trip", err)
	}
	const start = len(backupMagicV3) + 8
	next := func(offset int) int {
		return offset + 4 + int(binary.BigEndian.Uint32(data[offset:]))
	}
	second := next(start)
	third := next(second)
	end := next(third)
	badHeader := bytes.Clone(data)
	badHeader[start-1] ^= 1
	badSize := bytes.Clone(data)
	binary.BigEndian.PutUint64(badSize[len(backupMagicV3):], maxSnapshotV3+1)
	badLength := bytes.Clone(data)
	binary.BigEndian.PutUint32(badLength[start:], maxFrame+1)
	badTag := bytes.Clone(data)
	badTag[len(data)-1] ^= 1
	swapped := bytes.Join([][]byte{data[:start], data[second:third], data[start:second], data[third:]}, nil)
	for i, invalid := range [][]byte{
		badHeader, badSize, badLength, badTag, swapped, data[:end], data[:len(data)-1],
		append(bytes.Clone(data), 0), append(bytes.Clone(data[:start]), data[second:]...),
		append(bytes.Clone(data[:second]), data[start:]...),
	} {
		if err := decryptBackupV3(ctx, io.Discard, bytes.NewReader(invalid), key, "one"); err == nil {
			t.Errorf("accepted malformed archive %d", i)
		}
	}
	if err := decryptBackupV3(ctx, io.Discard, bytes.NewReader(data), key, "two"); err == nil {
		t.Fatal("accepted a different backup ID")
	}
	for _, declared := range []int64{0, -1, size - 1, size + 1, maxSnapshotV3 + 1} {
		if err := encryptBackupV3(ctx, io.Discard, bytes.NewReader(raw), key, "one", declared); err == nil {
			t.Fatalf("accepted invalid length %d", declared)
		}
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if err := encryptBackupV3(stopped, io.Discard, bytes.NewReader(raw), key, "one", size); !errors.Is(err, context.Canceled) {
		t.Fatal("write cancellation", err)
	}
	if err := decryptBackupV3(stopped, io.Discard, bytes.NewReader(data), key, "one"); !errors.Is(err, context.Canceled) {
		t.Fatal("read cancellation", err)
	}
}

type zeroSourceV3 struct{}

func (zeroSourceV3) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestBackupV3SegmentBoundary(t *testing.T) {
	b, _ := testBackups(t)
	key, err := b.key()
	if err != nil {
		t.Fatal(err)
	}
	src := io.MultiReader(io.LimitReader(zeroSourceV3{}, backupSegmentV3), bytes.NewReader([]byte{1}))
	before, after := sha256.New(), sha256.New()
	var archive bytes.Buffer
	if err := encryptBackupV3(t.Context(), &archive, io.TeeReader(src, before), key, "one", backupSegmentV3+1); err != nil {
		t.Fatal(err)
	}
	if err := decryptBackupV3(t.Context(), after, &archive, key, "one"); err != nil || !bytes.Equal(before.Sum(nil), after.Sum(nil)) {
		t.Fatal("segment boundary", err)
	}
}

func TestBackupV3RejectsGzipOverflow(t *testing.T) {
	b, _ := testBackups(t)
	key, err := b.key()
	if err != nil {
		t.Fatal(err)
	}
	// Authenticate a frame whose gzip member expands past the declared byte.
	var member bytes.Buffer
	z := gzip.NewWriter(&member)
	if _, err := z.Write([]byte("ab")); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, key.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	frame := key.Seal(nonce, nonce, member.Bytes(), frameAADV3("one", 1, 0, 1))
	archive := binary.BigEndian.AppendUint64([]byte(backupMagicV3), 1)
	archive = binary.BigEndian.AppendUint32(archive, uint32(len(frame)))
	archive = append(archive, frame...)
	var dst bytes.Buffer
	if err := decryptBackupV3(t.Context(), &dst, bytes.NewReader(archive), key, "one"); err == nil || dst.Len() != 0 {
		t.Fatal("published oversized gzip member")
	}
}
