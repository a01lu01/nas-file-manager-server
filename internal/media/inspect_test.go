package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"testing"
)

func TestInspectionRecognizesHeadersWithoutReadingWholeFiles(t *testing.T) {
	bitmap := image.NewRGBA(image.Rect(0, 0, 7, 9))
	for _, encoding := range []struct {
		name   string
		encode func(io.Writer) error
	}{
		{"png", func(w io.Writer) error { return png.Encode(w, bitmap) }},
		{"jpeg", func(w io.Writer) error { return jpeg.Encode(w, bitmap, nil) }},
		{"gif", func(w io.Writer) error { return gif.Encode(w, bitmap, nil) }},
	} {
		t.Run(encoding.name, func(t *testing.T) {
			var data bytes.Buffer
			if err := encoding.encode(&data); err != nil {
				t.Fatal(err)
			}
			data.Write(make([]byte, 1<<20))
			result, err := Inspect(context.Background(), bytes.NewReader(data.Bytes()))
			if err != nil || result.Status != "header_recognized" || result.Kind != "image" ||
				result.Width != 7 || result.Height != 9 || result.BytesRead > MaxInspectionBytes {
				t.Fatal(result, err)
			}
		})
	}
	for _, brand := range []struct{ value, mime, kind string }{
		{"mp42", "video/mp4", "video"}, {"qt  ", "video/quicktime", "video"},
		{"heic", "image/heif", "image"}, {"avif", "image/avif", "image"},
	} {
		t.Run(brand.value, func(t *testing.T) {
			data := make([]byte, 1<<20)
			binary.BigEndian.PutUint32(data[:4], 20)
			copy(data[4:], "ftyp"+brand.value+"\x00\x00\x00\x00"+brand.value)
			result, err := Inspect(context.Background(), bytes.NewReader(data))
			if err != nil || result.Status != "header_recognized" || result.MediaType != brand.mime || result.Kind != brand.kind || result.BytesRead != 512 {
				t.Fatal(result, err)
			}
		})
	}
}

type emptyReader struct{}

func (emptyReader) Read([]byte) (int, error) { return 0, nil }

func TestInspectionBudgetsAndInvalidHeaders(t *testing.T) {
	for _, sample := range []struct {
		data   []byte
		status string
	}{
		{nil, "empty"}, {[]byte("this file is not a media header"), "unrecognized"},
		{[]byte{0xff, 0xd8, 0xff}, "invalid_header"},
	} {
		result, err := Inspect(context.Background(), bytes.NewReader(sample.data))
		if err != nil || result.Status != sample.status {
			t.Fatal(result, err)
		}
	}
	var normal bytes.Buffer
	if err := jpeg.Encode(&normal, image.NewRGBA(image.Rect(0, 0, 1, 1)), nil); err != nil {
		t.Fatal(err)
	}
	data := []byte{0xff, 0xd8}
	segment := append([]byte{0xff, 0xe1, 0x10, 0x00}, make([]byte, 4094)...)
	for range 20 {
		data = append(data, segment...)
	}
	data = append(data, normal.Bytes()[2:]...)
	result, err := Inspect(context.Background(), bytes.NewReader(data))
	if err != nil || result.Status != "budget_exceeded" || result.BytesRead > MaxInspectionBytes {
		t.Fatal(result, err)
	}
	result, err = Inspect(context.Background(), emptyReader{})
	if err != nil || result.Status != "budget_exceeded" || result.BytesRead != 0 {
		t.Fatal(result, err)
	}
}

type failingReader struct {
	prefix  io.Reader
	failure error
}

func (r failingReader) Read(data []byte) (int, error) {
	n, err := r.prefix.Read(data)
	if errors.Is(err, io.EOF) {
		return n, r.failure
	}
	return n, err
}

func TestInspectionPreservesCancellationAndTransportErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Inspect(ctx, bytes.NewReader([]byte("data"))); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	transport := errors.New("mock transport failure with private data")
	data := append([]byte{0xff, 0xd8, 0xff, 0xe1, 0x10, 0x00}, make([]byte, 506)...)
	if _, err := Inspect(context.Background(), failingReader{bytes.NewReader(data), transport}); !errors.Is(err, transport) {
		t.Fatal(err)
	}
}
