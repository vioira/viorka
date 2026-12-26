package settings

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"io"

	"github.com/vioira/viorka/internal/auth"
)

const (
	backupMagicV3   = "VIORKA-BACKUP\x03"
	backupSegmentV3 = 64 << 20
	maxSnapshotV3   = 1 << 30
	maxArchiveV3    = int64(len(backupMagicV3)) + 8 + (maxSnapshotV3/backupChunk+1)*(4+maxFrame)
)

// V3: magic | uint64 plaintext size | repeated (uint32 length | nonce | sealed).
// All integers are big endian. A single SQLite image has fixed logical segments.
// The exact length determines every frame boundary, including the empty end frame.
func frameAADV3(id string, size, index, want int64) []byte {
	const perSegment = backupSegmentV3 / backupChunk
	aad := binary.BigEndian.AppendUint64([]byte(backupMagicV3+id), uint64(size))
	aad = binary.BigEndian.AppendUint32(aad, uint32(index/perSegment))
	aad = binary.BigEndian.AppendUint32(aad, uint32(index%perSegment))
	return binary.BigEndian.AppendUint32(aad, uint32(want))
}

func writeV3(dst io.Writer, p []byte) error {
	n, err := dst.Write(p)
	if err == nil && n != len(p) {
		return io.ErrShortWrite
	}
	return err
}

func requireEOFV3(src io.Reader) error {
	var extra [1]byte
	_, err := io.ReadFull(src, extra[:])
	if err == io.EOF {
		return nil
	}
	if err != nil {
		return err
	}
	return auth.ErrInvalid
}

func encryptBackupV3(ctx context.Context, dst io.Writer, src io.Reader, aead cipher.AEAD, id string, size int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if size < 1 || size > maxSnapshotV3 {
		return auth.ErrInvalid
	}
	header := binary.BigEndian.AppendUint64([]byte(backupMagicV3), uint64(size))
	if err := writeV3(dst, header); err != nil {
		return err
	}
	raw := make([]byte, backupChunk)
	frame := make([]byte, 4+maxFrame)
	nonce := frame[4 : 4+aead.NonceSize()]
	var compressed bytes.Buffer
	z := gzip.NewWriter(&compressed)
	for index, left := int64(0), size; ; index++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		want := min(left, backupChunk)
		compressed.Reset()
		if want == 0 {
			if err := requireEOFV3(src); err != nil {
				return err
			}
		} else {
			if _, err := io.ReadFull(src, raw[:want]); err != nil {
				return err
			}
			z.Reset(&compressed)
			if _, err := z.Write(raw[:want]); err != nil {
				return err
			}
			if err := z.Close(); err != nil {
				return err
			}
		}
		if len(nonce)+compressed.Len()+aead.Overhead() > maxFrame {
			return auth.ErrInvalid
		}
		if _, err := rand.Read(nonce); err != nil {
			return err
		}
		out := aead.Seal(frame[:4+len(nonce)], nonce, compressed.Bytes(), frameAADV3(id, size, index, want))
		binary.BigEndian.PutUint32(out[:4], uint32(len(out)-4))
		if err := writeV3(dst, out); err != nil {
			return err
		}
		if want == 0 {
			return ctx.Err()
		}
		left -= want
	}
}

// The caller must discard the entire private output on any error. No frame is
// published to dst before authenticating it and checking its gzip member and CRC.
func decryptBackupV3(ctx context.Context, dst io.Writer, source io.Reader, aead cipher.AEAD, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	src := io.LimitReader(source, maxArchiveV3+1)
	var header [len(backupMagicV3) + 8]byte
	if _, err := io.ReadFull(src, header[:]); err != nil || string(header[:len(backupMagicV3)]) != backupMagicV3 {
		return auth.ErrInvalid
	}
	size := int64(binary.BigEndian.Uint64(header[len(backupMagicV3):]))
	if size < 1 || size > maxSnapshotV3 {
		return auth.ErrInvalid
	}
	frame := make([]byte, maxFrame)
	raw := bytes.NewBuffer(make([]byte, 0, backupChunk+1024))
	var z gzip.Reader
	n := aead.NonceSize()
	for index, left := int64(0), size; ; index++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		want := min(left, backupChunk)
		var length uint32
		if err := binary.Read(src, binary.BigEndian, &length); err != nil || length > maxFrame || int(length) < n+aead.Overhead() {
			return auth.ErrInvalid
		}
		if _, err := io.ReadFull(src, frame[:length]); err != nil {
			return auth.ErrInvalid
		}
		data, err := aead.Open(frame[n:n], frame[:n], frame[n:length], frameAADV3(id, size, index, want))
		if err != nil {
			return auth.ErrInvalid
		}
		if want == 0 {
			if len(data) != 0 || requireEOFV3(src) != nil {
				return auth.ErrInvalid
			}
			return ctx.Err()
		}
		member := bytes.NewReader(data)
		if err := z.Reset(member); err != nil {
			return auth.ErrInvalid
		}
		z.Multistream(false)
		raw.Reset()
		count, readErr := io.Copy(raw, io.LimitReader(&z, want+1))
		if closeErr := z.Close(); readErr != nil || closeErr != nil || count != want || member.Len() != 0 {
			return auth.ErrInvalid
		}
		if err := writeV3(dst, raw.Bytes()); err != nil {
			return err
		}
		left -= want
	}
}
