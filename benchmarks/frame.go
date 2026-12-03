package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/binary"
	"fmt"
	"os"

	"github.com/cocosip/go-dicom/pkg/dicom/codec"
	"github.com/cocosip/go-dicom/pkg/dicom/dataset"
	"github.com/cocosip/go-dicom/pkg/dicom/element"
	"github.com/cocosip/go-dicom/pkg/dicom/parser"
	"github.com/cocosip/go-dicom/pkg/dicom/pixel"
	"github.com/cocosip/go-dicom/pkg/dicom/tag"
	"github.com/cocosip/go-dicom/pkg/dicom/vr"
	"github.com/cocosip/go-dicom/pkg/imaging/pixeldata"
)

const explicitLittleEndian = "1.2.840.10008.1.2.1"

//go:embed fixtures/*.dcm
var bundledFixtures embed.FS

type frame struct {
	info       codec.FrameInfo
	data       []byte
	compressed bool
	// spare is destination storage lent to a decoder, so the timed operation
	// writes into reused memory the way the native reference does instead of
	// paying for a fresh frame allocation on every call.
	spare []byte
}

// Each codec call owns its input and may reuse the underlying storage.
func (f frame) owned() frame {
	f.data = bytes.Clone(f.data)
	return f
}

func (f *frame) FrameInfo() codec.FrameInfo { return f.info }
func (f *frame) Encapsulated() bool         { return f.compressed }
func (f *frame) FrameCount() int {
	if f.data == nil {
		return 0
	}
	return 1
}
func (f *frame) Frame(ctx context.Context, index int) ([]byte, error) {
	if index != 0 || f.data == nil {
		return nil, fmt.Errorf("missing frame %d", index)
	}
	return f.data, ctx.Err()
}
func (f *frame) SetFrameInfo(info codec.FrameInfo) error {
	if err := info.Validate(); err != nil {
		return err
	}
	f.info = info
	return nil
}
func (f *frame) AddFrame(ctx context.Context, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(data) == 0 {
		return fmt.Errorf("expected exactly one nonempty output frame")
	}
	// A frame decoded into lent storage may be delivered more than once when the
	// caller reuses that storage.
	if f.data != nil && !sameStorage(f.data, data) {
		return fmt.Errorf("expected exactly one nonempty output frame")
	}
	f.data = data
	return nil
}

// LendFrameBuffer hands destination storage to a decoder that supports it.
func (f *frame) LendFrameBuffer(capacity int) []byte {
	if cap(f.spare) < capacity {
		f.spare = make([]byte, capacity)
	} else {
		f.spare = f.spare[:capacity]
	}
	return f.spare
}

func sameStorage(a, b []byte) bool {
	return len(a) > 0 && len(b) > 0 && &a[0] == &b[0]
}

type fixture struct {
	syntax string
	frames []frame
}

func loadFixture(ctx context.Context, directory, name string) (fixture, error) {
	files := os.DirFS(directory)
	path := name + ".dcm"
	if directory == "" {
		files = bundledFixtures
		path = "fixtures/" + path
	}
	file, err := files.Open(path)
	if err != nil {
		return fixture{}, fmt.Errorf("open benchmark fixture: %w", err)
	}
	defer func() { _ = file.Close() }()
	result, err := parser.Parse(file, parser.WithReadOption(parser.ReadAll))
	if err != nil {
		return fixture{}, fmt.Errorf("open %s: %w", path, err)
	}
	pixels, err := benchmarkPixelData(result.Dataset)
	if err != nil {
		return fixture{}, err
	}
	info := pixels.FrameInfo()
	if err := info.Validate(); err != nil {
		return fixture{}, err
	}
	loaded := fixture{syntax: result.TransferSyntax.UID().UID()}
	for i := range pixels.FrameCount() {
		data, err := pixels.Frame(ctx, i)
		if err != nil {
			return fixture{}, err
		}
		if len(data) == 0 {
			return fixture{}, fmt.Errorf("empty frame %d", i)
		}
		loaded.frames = append(loaded.frames, frame{info: info, data: data, compressed: pixels.Encapsulated()})
	}
	if len(loaded.frames) == 0 {
		return fixture{}, fmt.Errorf("no pixel frames")
	}
	return loaded, nil
}

func benchmarkPixelData(ds *dataset.Dataset) (*pixeldata.Data, error) {
	if ds.TryGetString(tag.PhotometricInterpretation) != pixel.PaletteColor.Value ||
		ds.InternalTransferSyntax().IsEncapsulated() {
		return pixeldata.FromDataset(ds)
	}
	// Pixel data loading normally renders palette indices to RGB.
	read := ds.Clone()
	if err := read.AddOrUpdate(element.NewString(tag.PhotometricInterpretation, vr.CS, []string{pixel.Monochrome2.Value})); err != nil {
		return nil, err
	}
	data, err := pixeldata.FromDataset(read)
	if err != nil {
		return nil, err
	}
	info := data.FrameInfo()
	info.PhotometricInterpretation = *pixel.PaletteColor
	return data, data.SetFrameInfo(info)
}

type shape struct {
	Width, Height, Samples  uint16
	Allocated, Stored, High uint16
	Planar                  uint16
	Signed                  bool
	Photo                   string
}

func layoutOf(info codec.FrameInfo) shape {
	return shape{
		Width: info.Width, Height: info.Height, Samples: info.SamplesPerPixel,
		Allocated: info.BitDepth.BitsAllocated, Stored: info.BitDepth.BitsStored, High: info.BitDepth.HighBit,
		Planar: uint16(info.PlanarConfiguration), Signed: info.PixelRepresentation.IsSigned(),
		Photo: info.PhotometricInterpretation.Value,
	}
}

func (s shape) decodedBytes() int {
	samples := int(s.Samples)
	if s.Photo == pixel.YbrFull422.Value {
		samples = 2
	}
	return int(s.Width) * int(s.Height) * samples * int(s.Allocated/8)
}

func stripPixelPadding(s shape, data []byte) []byte {
	if expected := s.decodedBytes(); expected%2 == 1 && len(data) == expected+1 && data[expected] == 0 {
		return data[:expected]
	}
	return data
}

type errorStats struct {
	max int
	mse float64
}

func pixelError(s shape, source, decoded []byte) (errorStats, error) {
	want := s.decodedBytes()
	if want == 0 || len(source) != want || len(decoded) != want ||
		(s.Allocated != 8 && s.Allocated != 16) || s.Stored == 0 || s.Stored > s.High+1 || s.High >= s.Allocated {
		return errorStats{}, fmt.Errorf("pixel size or precision mismatch: expected %d bytes, got %d and %d", want, len(source), len(decoded))
	}
	step := int(s.Allocated / 8)
	shift := s.High + 1 - s.Stored
	modulus := 1 << s.Stored
	read := func(data []byte) int {
		value := int(data[0])
		if step == 2 {
			value = int(binary.LittleEndian.Uint16(data))
		}
		value = (value >> shift) & (modulus - 1)
		if s.Signed && value >= modulus/2 {
			value -= modulus
		}
		return value
	}
	var result errorStats
	var squared uint64
	for i := 0; i < want; i += step {
		diff := read(source[i:]) - read(decoded[i:])
		result.max = max(result.max, diff, -diff)
		squared += uint64(int64(diff) * int64(diff))
	}
	result.mse = float64(squared) / float64(want/step)
	return result, nil
}
