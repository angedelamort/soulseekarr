// Package protocol implements the bounded wire formats in the Nicotine+ Soulseek guide.
package protocol

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"io"
	"math"
)

const (
	MaxFrame    = 4 << 20
	MaxExpanded = 12 << 20
	MaxFiles    = 20000
)

var ErrMessage = errors.New("invalid Soulseek message")

// Server and P frames have a 32-bit code. Init and D frames have an 8-bit code.
func Read(r io.Reader, short bool) (uint32, []byte, error) {
	var size [4]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return 0, nil, err
	}
	n := binary.LittleEndian.Uint32(size[:])
	width := uint32(4)
	if short {
		width = 1
	}
	if n < width || n > MaxFrame {
		return 0, nil, ErrMessage
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return 0, nil, err
	}
	if short {
		return uint32(b[0]), b[1:], nil
	}
	return binary.LittleEndian.Uint32(b), b[4:], nil
}

func Write(w io.Writer, short bool, code uint32, body []byte) error {
	width := 4
	if short {
		if code > 255 {
			return ErrMessage
		}
		width = 1
	}
	if len(body) > MaxFrame-width {
		return ErrMessage
	}
	var h [8]byte
	binary.LittleEndian.PutUint32(h[:4], uint32(len(body)+width))
	binary.LittleEndian.PutUint32(h[4:], code)
	if err := WriteAll(w, h[:4+width]); err != nil {
		return err
	}
	return WriteAll(w, body)
}

func WriteAll(w io.Writer, p []byte) error {
	for len(p) != 0 {
		n, err := w.Write(p)
		if err != nil {
			return err
		}
		if n <= 0 || n > len(p) {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}

type Encoder []byte

func (e *Encoder) U8(v byte)       { *e = append(*e, v) }
func (e *Encoder) U32(v uint32)    { *e = binary.LittleEndian.AppendUint32(*e, v) }
func (e *Encoder) U64(v uint64)    { *e = binary.LittleEndian.AppendUint64(*e, v) }
func (e *Encoder) String(v string) { e.U32(uint32(len(v))); *e = append(*e, v...) }

type Decoder struct {
	data []byte
	Err  error
}

func Decode(b []byte) *Decoder    { return &Decoder{data: b} }
func (d *Decoder) Remaining() int { return len(d.data) }
func (d *Decoder) take(n int) []byte {
	if d.Err != nil || n < 0 || n > len(d.data) {
		d.Err = ErrMessage
		return nil
	}
	b := d.data[:n]
	d.data = d.data[n:]
	return b
}
func (d *Decoder) U8() byte {
	if b := d.take(1); b != nil {
		return b[0]
	}
	return 0
}
func (d *Decoder) U32() uint32 {
	if b := d.take(4); b != nil {
		return binary.LittleEndian.Uint32(b)
	}
	return 0
}
func (d *Decoder) U64() uint64 {
	if b := d.take(8); b != nil {
		return binary.LittleEndian.Uint64(b)
	}
	return 0
}
func (d *Decoder) String() string { return string(d.take(d.Count(8192))) }
func (d *Decoder) Count(limit int) int {
	n := d.U32()
	if n > uint32(limit) {
		d.Err = ErrMessage
		return 0
	}
	return int(n)
}
func Unzip(b []byte) ([]byte, error) {
	r, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, ErrMessage
	}
	defer r.Close()
	out, err := io.ReadAll(io.LimitReader(r, MaxExpanded+1))
	if err != nil || len(out) > MaxExpanded {
		return nil, ErrMessage
	}
	return out, nil
}
func Zip(b []byte) ([]byte, error) {
	if len(b) > MaxExpanded {
		return nil, ErrMessage
	}
	var out bytes.Buffer
	w := zlib.NewWriter(&out)
	if _, err := w.Write(b); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	if out.Len() > MaxFrame-4 {
		return nil, ErrMessage
	}
	return out.Bytes(), nil
}

type File struct {
	Path                                    string
	Size                                    int64
	Bitrate, Duration, SampleRate, BitDepth *uint32
}

func (d *Decoder) Files(limit int) []File {
	n := d.Count(limit)
	files := make([]File, 0, min(n, d.Remaining()/21))
	for i := 0; i < n && d.Err == nil; i++ {
		f := d.File()
		if d.Err == nil {
			files = append(files, f)
		}
	}
	return files
}

func (d *Decoder) File() File {
	code := d.U8()
	f := File{Path: d.String()}
	size := d.U64()
	_ = d.String()
	for n := d.Count(32); n > 0 && d.Err == nil; n-- {
		key, value := d.U32(), d.U32()
		switch key {
		case 0:
			f.Bitrate = &value
		case 1:
			f.Duration = &value
		case 4:
			f.SampleRate = &value
		case 5:
			f.BitDepth = &value
		}
	}
	if code == 0 || size > math.MaxInt64 || f.Path == "" {
		d.Err = ErrMessage
		return File{}
	}
	f.Size = int64(size)
	return f
}

func (e *Encoder) Files(files []File) {
	e.U32(uint32(len(files)))
	for _, f := range files {
		e.U8(1)
		e.String(f.Path)
		e.U64(uint64(f.Size))
		e.String("")
		attrs := []*uint32{f.Bitrate, f.Duration, nil, nil, f.SampleRate, f.BitDepth}
		var count uint32
		for _, v := range attrs {
			if v != nil {
				count++
			}
		}
		e.U32(count)
		for k, v := range attrs {
			if v != nil {
				e.U32(uint32(k))
				e.U32(*v)
			}
		}
	}
}
