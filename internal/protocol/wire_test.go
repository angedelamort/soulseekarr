package protocol

import (
	"bytes"
	"encoding/hex"
	"io"
	"testing"
)

type byteReader struct{ io.Reader }

func (r byteReader) Read(p []byte) (int, error) { return r.Reader.Read(p[:min(1, len(p))]) }

type byteWriter struct{ io.Writer }

func (w byteWriter) Write(p []byte) (int, error) { return w.Writer.Write(p[:min(1, len(p))]) }

func TestFramingGolden(t *testing.T) {
	for _, v := range []struct {
		short bool
		code  uint32
		body  []byte
		hex   string
	}{
		{false, 2, []byte{0x7c, 0xc4, 0, 0}, "08000000020000007cc40000"},
		{true, 0, []byte{0x32, 0, 0, 0}, "050000000032000000"},
		{true, 1, []byte{1, 0, 0, 0, 'u', 1, 0, 0, 0, 'F', 0, 0, 0, 0}, "0f000000010100000075010000004600000000"},
	} {
		var b bytes.Buffer
		if err := Write(byteWriter{&b}, v.short, v.code, v.body); err != nil {
			t.Fatal(err)
		}
		if hex.EncodeToString(b.Bytes()) != v.hex {
			t.Fatalf("frame = %x, want %s", b.Bytes(), v.hex)
		}
		code, body, err := Read(byteReader{&b}, v.short)
		if err != nil || code != v.code || !bytes.Equal(body, v.body) {
			t.Fatalf("code %d, body %x, err %v", code, body, err)
		}
	}
}
func TestMalformedAndCompressedLimits(t *testing.T) {
	for _, data := range []string{"00000000", "ffffffff", "03000000000000", "040000000100"} {
		b, _ := hex.DecodeString(data)
		if _, _, err := Read(bytes.NewReader(b), false); err == nil {
			t.Fatalf("accepted %s", data)
		}
	}
	if _, err := Unzip([]byte("bad zlib header")); err == nil {
		t.Fatal("accepted bad zlib stream")
	}
	if _, err := Zip(make([]byte, MaxExpanded+1)); err == nil {
		t.Fatal("accepted oversized uncompressed payload")
	}
	d := Decode([]byte{0xff, 0xff, 0xff, 0xff})
	if f := d.Files(MaxFiles); d.Err == nil || len(f) != 0 {
		t.Fatal("accepted oversized file count")
	}
}
func FuzzBoundedDecoder(f *testing.F) {
	f.Add([]byte{5, 0, 0, 0, 1, 0, 0, 0, 0})
	f.Add([]byte{0xff, 0xff, 0xff, 0xff})
	f.Fuzz(func(t *testing.T, b []byte) {
		for _, short := range []bool{true, false} {
			_, p, err := Read(bytes.NewReader(b), short)
			if err == nil {
				_ = Decode(p).Files(MaxFiles)
				_, _ = Unzip(p)
			}
		}
	})
}
