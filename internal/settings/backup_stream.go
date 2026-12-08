package settings

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/vioira/viorka/internal/auth"
)

const backupMagic = "VIORKA-BACKUP\x02"
const backupChunk = 256 << 10
const maxFrame = backupChunk + 1024
const maxArchive = maxSnapshot + (maxSnapshot/backupChunk+1)*2048

// Frames authenticate their position and backup ID. An authenticated empty
// frame terminates the stream, so dropping even the last data frame is detected.
func frameAAD(id string, index uint64) []byte {
	return binary.BigEndian.AppendUint64([]byte(backupMagic+id), index)
}

func encryptBackup(ctx context.Context, dst io.Writer, src io.Reader, aead cipher.AEAD, id string) error {
	if _, err := io.WriteString(dst, backupMagic); err != nil {
		return err
	}
	raw := make([]byte, backupChunk)
	var compressed bytes.Buffer
	zip := gzip.NewWriter(&compressed)
	var total int
	for index := uint64(0); ; index++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := io.ReadFull(src, raw)
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return err
		}
		total += n
		if total > maxSnapshot {
			return fmt.Errorf("snapshot exceeds size limit")
		}
		compressed.Reset()
		if n > 0 {
			zip.Reset(&compressed)
			if _, err = zip.Write(raw[:n]); err != nil {
				return err
			}
			if err = zip.Close(); err != nil {
				return err
			}
		}
		nonce := make([]byte, aead.NonceSize())
		if _, err = rand.Read(nonce); err != nil {
			return err
		}
		frame := aead.Seal(nonce, nonce, compressed.Bytes(), frameAAD(id, index))
		if err = binary.Write(dst, binary.BigEndian, uint32(len(frame))); err != nil {
			return err
		}
		if _, err = dst.Write(frame); err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
	}
}

func decryptBackup(ctx context.Context, dst io.Writer, source io.Reader, aead cipher.AEAD, id string) error {
	src := bufio.NewReader(source)
	header, _ := src.Peek(len(backupMagic))
	if string(header) != backupMagic {
		// V1 used one authenticated ciphertext. Its original size bound applies.
		data, err := io.ReadAll(io.LimitReader(src, maxSnapshot+int64(aead.NonceSize()+aead.Overhead())+1))
		if err != nil {
			return err
		}
		n := aead.NonceSize()
		if len(data) < n+aead.Overhead() || len(data) > maxSnapshot+n+aead.Overhead() {
			return auth.ErrInvalid
		}
		raw, err := aead.Open(data[n:n], data[:n], data[n:], []byte(id))
		if err != nil {
			return auth.ErrInvalid
		}
		_, err = dst.Write(raw)
		return err
	}
	if _, err := src.Discard(len(backupMagic)); err != nil {
		return err
	}
	frame := make([]byte, maxFrame)
	var total int64
	for index := uint64(0); index <= maxSnapshot/backupChunk+1; index++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		var size uint32
		if err := binary.Read(src, binary.BigEndian, &size); err != nil || size > maxFrame || int(size) < aead.NonceSize()+aead.Overhead() {
			return auth.ErrInvalid
		}
		buf := frame[:size]
		if _, err := io.ReadFull(src, buf); err != nil {
			return auth.ErrInvalid
		}
		n := aead.NonceSize()
		data, err := aead.Open(buf[n:n], buf[:n], buf[n:], frameAAD(id, index))
		if err != nil {
			return auth.ErrInvalid
		}
		if len(data) == 0 {
			if _, err = src.ReadByte(); !errors.Is(err, io.EOF) {
				return auth.ErrInvalid
			}
			return nil
		}
		zip, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return auth.ErrInvalid
		}
		count, err := io.Copy(dst, io.LimitReader(zip, backupChunk+1))
		closeErr := zip.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		total += count
		if count == 0 || count > backupChunk || total > maxSnapshot {
			return auth.ErrInvalid
		}
	}
	return auth.ErrInvalid
}
