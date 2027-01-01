// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package rcbridge

import (
	"bytes"
	"context"
	"errors"
	"io"
	"time"

	"github.com/rclone/rclone/backend/crypt"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/hash"
	"github.com/rclone/rclone/fs/object"
	"github.com/rclone/rclone/fs/operations"
)

// ErrNotCompared means that it is unknown whether two files are the same.
var ErrNotCompared = errors.New("the copy can't be compared")

// A file that is not in a remote, as far as it is needed for checksums.
type sourceObject struct {
	*object.StaticObjectInfo
	open func() (io.ReadCloser, error)
}

func (o sourceObject) Open(context.Context, ...fs.OpenOption) (io.ReadCloser, error) { return o.open() }

func (o sourceObject) SetModTime(context.Context, time.Time) error { return errors.ErrUnsupported }

func (o sourceObject) Remove(context.Context) error { return errors.ErrUnsupported }

func (o sourceObject) Update(context.Context, io.Reader, fs.ObjectInfo, ...fs.OpenOption) error {
	return errors.ErrUnsupported
}

// RbDocIsCopy returns whether a document currently has the same contents as
// something else. This normally only needs the checksum that the cloud knows. For
// encrypted documents, rclone encrypts the other file in the same way. Without a
// checksum, the whole copy has to be downloaded, unless it is larger than allowed.
func RbDocIsCopy(ctx context.Context, doc string, size int64, maxDownload int64, open func() (io.ReadCloser, error)) (same bool, err error) {
	defer recoverAsError(&err)

	f, path, err := getRootFsForDoc(doc)
	if err != nil {
		return false, err
	}
	// This doesn't use what was listed before.
	copied, err := f.NewObject(ctx, path)
	if err != nil {
		return false, err
	}
	if copied.Size() != size {
		return false, nil
	}

	source := sourceObject{object.NewStaticObjectInfo(path, time.Time{}, size, true, nil, nil), open}
	var expected, actual string
	if encrypted, ok := f.(*crypt.Fs); ok {
		file, ok := copied.(*crypt.Object)
		if !ok {
			return false, ErrNotCompared
		}
		if kind := encrypted.UnWrap().Hashes().GetOne(); kind != hash.None {
			if expected, err = file.UnWrap().Hash(ctx, kind); err != nil && !errors.Is(err, hash.ErrUnsupported) {
				return false, err
			}
			if expected != "" {
				if actual, err = encrypted.ComputeHash(ctx, file, source, kind); err != nil {
					return false, err
				}
			}
		}
	} else if kind := f.Hashes().GetOne(); kind != hash.None {
		if expected, err = copied.Hash(ctx, kind); err != nil && !errors.Is(err, hash.ErrUnsupported) {
			return false, err
		}
		if expected != "" {
			if actual, err = hashOf(open, kind); err != nil {
				return false, err
			}
		}
	}
	if expected != "" && actual != "" {
		return expected == actual, nil
	}
	if size > maxDownload {
		return false, ErrNotCompared
	}
	return isSameContent(ctx, copied, open)
}

func hashOf(open func() (io.ReadCloser, error), kind hash.Type) (sum string, err error) {
	in, err := open()
	if err != nil {
		return "", err
	}
	defer in.Close()
	hasher, err := hash.NewMultiHasherTypes(hash.NewHashSet(kind))
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(hasher, in); err != nil {
		return "", err
	}
	return hasher.Sums()[kind], nil
}

func isSameContent(ctx context.Context, copied fs.Object, open func() (io.ReadCloser, error)) (bool, error) {
	a, err := operations.Open(ctx, copied)
	if err != nil {
		return false, err
	}
	defer a.Close()
	b, err := open()
	if err != nil {
		return false, err
	}
	defer b.Close()

	x, y := make([]byte, 64*1024), make([]byte, 64*1024)
	for {
		n, errA := io.ReadFull(a, x)
		m, errB := io.ReadFull(b, y)
		if errA != nil && errA != io.EOF && errA != io.ErrUnexpectedEOF {
			return false, errA
		}
		if errB != nil && errB != io.EOF && errB != io.ErrUnexpectedEOF {
			return false, errB
		}
		if !bytes.Equal(x[:n], y[:m]) {
			return false, nil
		}
		if errA != nil || errB != nil {
			return errA != nil && errB != nil, nil
		}
	}
}

// RbDocHash returns the checksum that the cloud knows. It is empty if there is
// none. It can only be compared with others from the same remote.
func RbDocHash(ctx context.Context, doc string) (sum string, err error) {
	defer recoverAsError(&err)

	f, path, err := getRootFsForDoc(doc)
	if err != nil {
		return "", err
	}
	kind := f.Hashes().GetOne()
	if kind == hash.None {
		return "", nil
	}
	o, err := f.NewObject(ctx, path)
	if err != nil {
		return "", err
	}
	sum, err = o.Hash(ctx, kind)
	if errors.Is(err, hash.ErrUnsupported) {
		err = nil
	}
	return sum, err
}

// RbDocHasHashes returns whether RbDocHash can work for a remote.
func RbDocHasHashes(remote string) bool {
	f, err := getFs(remote)
	return err == nil && f.Hashes().GetOne() != hash.None
}

// RbDocReader reads parts of a document. Every part needs its own request.
type RbDocReader struct {
	ctx context.Context
	o   fs.Object
}

// RbDocOpenParts prepares reading parts of a document.
func RbDocOpenParts(ctx context.Context, doc string) (reader *RbDocReader, err error) {
	defer recoverAsError(&err)

	f, path, err := getRootFsForDoc(doc)
	if err != nil {
		return nil, err
	}
	o, err := f.NewObject(ctx, path)
	if err != nil {
		return nil, err
	}
	return &RbDocReader{ctx, o}, nil
}

// ReadAt implements io.ReaderAt.
func (r *RbDocReader) ReadAt(p []byte, off int64) (n int, err error) {
	defer recoverAsError(&err)

	if off < 0 || off >= r.o.Size() || len(p) == 0 {
		return 0, io.EOF
	}
	end := min(off+int64(len(p)), r.o.Size())
	in, err := r.o.Open(r.ctx, &fs.RangeOption{Start: off, End: end - 1})
	if err != nil {
		return 0, err
	}
	defer in.Close()
	n, err = io.ReadFull(in, p[:end-off])
	if err == nil && n < len(p) {
		err = io.EOF
	}
	return n, err
}

// RbDocOpenFrom reads a document from a position until its end. This needs only
// one request, no matter how much is read.
func RbDocOpenFrom(ctx context.Context, doc string, start int64) (in io.ReadCloser, err error) {
	defer recoverAsError(&err)

	reader, err := RbDocOpenParts(ctx, doc)
	if err != nil {
		return nil, err
	}
	if start == 0 {
		return reader.o.Open(ctx)
	}
	return reader.o.Open(ctx, &fs.RangeOption{Start: start, End: -1})
}
