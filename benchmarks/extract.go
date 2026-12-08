package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/cocosip/go-dicom/pkg/dicom/dataset"
	"github.com/cocosip/go-dicom/pkg/dicom/element"
	"github.com/cocosip/go-dicom/pkg/dicom/parser"
	"github.com/cocosip/go-dicom/pkg/dicom/pixel"
	"github.com/cocosip/go-dicom/pkg/dicom/tag"
	"github.com/cocosip/go-dicom/pkg/dicom/transfer"
	"github.com/cocosip/go-dicom/pkg/dicom/vr"
	"github.com/cocosip/go-dicom/pkg/dicom/writer"
	"github.com/cocosip/go-dicom/pkg/imaging/pixeldata"
)

type selection struct {
	ID           string     `json:"id"`
	Root         string     `json:"root"`
	Path         string     `json:"path"`
	Frames       []int      `json:"frames"`
	Crop         *[4]uint16 `json:"crop,omitempty"`
	Encoded      bool       `json:"encoded,omitempty"`
	TrimJPEGTail bool       `json:"trim_jpeg_tail,omitempty"`
	Codec        string     `json:"codec,omitempty"`
}

type fixtureRecord struct {
	ID          string   `json:"id"`
	Syntax      string   `json:"transfer_syntax"`
	Shape       shape    `json:"shape"`
	FrameSHA256 []string `json:"frame_sha256"`
}

var fixtureID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

func runVerify(ctx context.Context, args []string, output io.Writer) error {
	flags := flag.NewFlagSet("dicom-codec-bench verify", flag.ContinueOnError)
	dir := flags.String("fixtures", "", "rebuilt directory to compare against the embedded fixtures")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *dir == "" || flags.NArg() != 0 {
		return fmt.Errorf("verify requires -fixtures and accepts flags only")
	}
	names, err := fs.Glob(bundledFixtures, "fixtures/*.dcm")
	if err != nil {
		return err
	}
	var mismatches []string
	for _, path := range names {
		id := strings.TrimSuffix(filepath.Base(path), ".dcm")
		original, err := loadFixture(ctx, "", id)
		if err != nil {
			return err
		}
		rebuilt, err := loadFixture(ctx, *dir, id)
		if err != nil {
			return err
		}
		a, b := describeFixture(id, original), describeFixture(id, rebuilt)
		if a.Syntax != b.Syntax || a.Shape != b.Shape || !slices.Equal(a.FrameSHA256, b.FrameSHA256) {
			mismatches = append(mismatches, id)
		}
	}
	if len(mismatches) != 0 {
		return fmt.Errorf("fixture transfer syntax, layout or frame hashes differ: %s", strings.Join(mismatches, ", "))
	}
	_, err = fmt.Fprintf(output, "Verified %d fixture layouts and frame hashes against the embedded corpus\n", len(names))
	return err
}

func runExtract(ctx context.Context, args []string, output io.Writer) error {
	flags := flag.NewFlagSet("dicom-codec-bench extract", flag.ContinueOnError)
	manifest := flags.String("selection", "benchmarks/selection.json", "source selection JSON")
	destination := flags.String("out", "", "new output directory")
	native := flags.String("reference", "", "C/C++ reference executable for generated streams")
	roots := make(map[string]string)
	flags.Func("root", "source root name=directory (repeatable)", func(value string) error {
		name, dir, ok := strings.Cut(value, "=")
		if !ok || !fixtureID.MatchString(name) || dir == "" || roots[name] != "" {
			return fmt.Errorf("expected a unique source root name=directory")
		}
		roots[name] = dir
		return nil
	})
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *destination == "" || flags.NArg() != 0 {
		return fmt.Errorf("extract requires -out and accepts flags only")
	}
	return extractCorpus(ctx, *manifest, *destination, *native, roots, output)
}

// runFrames writes the pixel payload the matrix feeds to a codec for one
// fixture, using the same loader the benchmark uses, so the printed hash can be
// matched against the CSV input_sha256 column and the extraction manifest.
func runFrames(ctx context.Context, args []string, output io.Writer) error {
	flags := flag.NewFlagSet("dicom-codec-bench frames", flag.ContinueOnError)
	fixtures := flags.String("fixtures", "", "override the embedded benchmark fixtures with a local directory")
	name := flags.String("case", "", "fixture filename stem")
	index := flags.Int("frame", -1, "fixture frame index; -1 writes every frame")
	dir := flags.String("out", "", "directory for the raw frame files")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *name == "" || *dir == "" || flags.NArg() != 0 {
		return fmt.Errorf("frames requires -case and -out and accepts flags only")
	}
	if *index < -1 {
		return fmt.Errorf("-frame must be -1 or a non-negative index")
	}
	loaded, err := loadFixture(ctx, *fixtures, *name)
	if err != nil {
		return err
	}
	if *index >= len(loaded.frames) {
		return fmt.Errorf("%s has %d frames; -frame %d is out of range", *name, len(loaded.frames), *index)
	}
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		return err
	}
	for i, f := range loaded.frames {
		if *index >= 0 && i != *index {
			continue
		}
		s := layoutOf(f.info)
		path := filepath.Join(*dir, fmt.Sprintf("%s-f%d.bin", *name, i))
		if err := os.WriteFile(path, f.data, 0o644); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(output, "%s f%d %dx%dx%d stored=%d allocated=%d signed=%t photo=%s compressed=%t bytes=%d sha256=%s\n",
			*name, i, s.Width, s.Height, s.Samples, s.Stored, s.Allocated, s.Signed, s.Photo,
			f.compressed, len(f.data), digest(f.data)); err != nil {
			return err
		}
	}
	return nil
}

type frameKey struct {
	syntax, digest string
	layout         shape
}

func extractCorpus(ctx context.Context, manifest, destination, native string, roots map[string]string, output io.Writer) error {
	entries, err := readSelection(manifest)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		if err != nil {
			return err
		}
		return fmt.Errorf("output directory already exists: %s", destination)
	}
	if err := validateSelection(entries, roots, native); err != nil {
		return err
	}
	parent := filepath.Dir(destination)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".fixture-extract-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	var ref *referenceClient
	records, err := extractFixtures(ctx, entries, roots, native, stage, &ref)
	if ref != nil {
		defer ref.abort()
	}
	if err != nil {
		return err
	}
	if ref != nil {
		if err := ref.finish(); err != nil {
			return err
		}
	}
	report, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, "manifest.json"), append(report, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.Rename(stage, destination); err != nil {
		return err
	}
	_, err = fmt.Fprintf(output, "Extracted %d fixtures into %s\n", len(records), destination)
	return err
}

func readSelection(manifest string) ([]selection, error) {
	content, err := os.ReadFile(manifest)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	var entries []selection
	if err := decoder.Decode(&entries); err != nil {
		return nil, err
	}
	if decoder.Decode(new(any)) != io.EOF || len(entries) == 0 {
		return nil, fmt.Errorf("selection must be one nonempty JSON array")
	}
	return entries, nil
}

func validateSelection(entries []selection, roots map[string]string, native string) error {
	seenIDs := make(map[string]bool)
	for _, entry := range entries {
		if !fixtureID.MatchString(entry.ID) || seenIDs[entry.ID] || len(entry.Frames) == 0 {
			return fmt.Errorf("invalid or repeated fixture ID or missing frame indices: %q", entry.ID)
		}
		if entry.Codec == "" {
			if roots[entry.Root] == "" || !filepath.IsLocal(entry.Path) ||
				(entry.Encoded && entry.Crop != nil) || (entry.TrimJPEGTail && !entry.Encoded) {
				return fmt.Errorf("%s: invalid source root, path or extraction options", entry.ID)
			}
		} else if entry.Root != "" || !seenIDs[entry.Path] || entry.Encoded ||
			entry.Crop != nil || entry.TrimJPEGTail || native == "" {
			return fmt.Errorf("%s: native generation requires -reference and an earlier source fixture", entry.ID)
		}
		seenIDs[entry.ID] = true
	}
	return nil
}

func extractFixtures(ctx context.Context, entries []selection, roots map[string]string, native, stage string, ref **referenceClient) ([]fixtureRecord, error) {
	var records []fixtureRecord
	seenFrames := make(map[frameKey]string)
	for _, entry := range entries {
		if entry.Codec != "" && *ref == nil {
			client, err := startReference(ctx, native)
			if err != nil {
				return nil, err
			}
			*ref = client
		}
		record, err := extractEntry(ctx, entry, roots, stage, *ref)
		if err != nil {
			return nil, err
		}
		if err := claimFrames(seenFrames, record); err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}

func extractEntry(ctx context.Context, entry selection, roots map[string]string, stage string, ref *referenceClient) (fixtureRecord, error) {
	root, path := roots[entry.Root], entry.Path
	if entry.Codec != "" {
		root, path = stage, path+".dcm"
	}
	parsed, err := readExtractionSource(root, path)
	if err != nil {
		return fixtureRecord{}, fmt.Errorf("%s: %w", entry.ID, err)
	}
	if strings.EqualFold(strings.TrimSpace(parsed.Dataset.TryGetString(tag.BurnedInAnnotation)), "YES") {
		return fixtureRecord{}, fmt.Errorf("%s: source declares Burned In Annotation YES", entry.ID)
	}
	frames, syntax, err := extractFrames(ctx, entry, parsed, ref)
	if err != nil {
		return fixtureRecord{}, fmt.Errorf("%s: %w", entry.ID, err)
	}
	if err := writeFixture(ctx, filepath.Join(stage, entry.ID+".dcm"), entry.ID, parsed.Dataset, syntax, frames); err != nil {
		return fixtureRecord{}, fmt.Errorf("%s: %w", entry.ID, err)
	}
	written, err := loadFixture(ctx, stage, entry.ID)
	if err != nil {
		return fixtureRecord{}, err
	}
	return describeFixture(entry.ID, written), nil
}

func claimFrames(seen map[frameKey]string, record fixtureRecord) error {
	for _, hash := range record.FrameSHA256 {
		key := frameKey{record.Syntax, hash, record.Shape}
		if prior := seen[key]; prior != "" {
			return fmt.Errorf("%s: duplicate frame already selected in %s", record.ID, prior)
		}
		seen[key] = record.ID
	}
	return nil
}

func readExtractionSource(root, path string) (*parser.ParseResult, error) {
	rootFS, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rootFS.Close() }()
	file, err := rootFS.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return parser.Parse(file, parser.WithReadOption(parser.ReadAll))
}

func extractFrames(ctx context.Context, entry selection, parsed *parser.ParseResult, ref *referenceClient) ([]frame, *transfer.Syntax, error) {
	pixels, err := benchmarkPixelData(parsed.Dataset)
	if err != nil {
		return nil, nil, err
	}
	info := pixels.FrameInfo()
	if err := info.Validate(); err != nil {
		return nil, nil, err
	}
	syntax := transfer.ExplicitVRLittleEndian
	var generate, decode *profile
	for _, p := range profiles() {
		if entry.Codec != "" && entry.Codec == p.name {
			generate = &p
		}
		if pixels.Encapsulated() && p.codec.TransferSyntax().UID().UID() == parsed.TransferSyntax.UID().UID() {
			decode = &p
		}
	}
	if entry.Encoded {
		if !pixels.Encapsulated() {
			return nil, nil, fmt.Errorf("expected an encapsulated source")
		}
		syntax = parsed.TransferSyntax
	} else if generate != nil {
		syntax = generate.codec.TransferSyntax()
	} else if entry.Codec != "" {
		return nil, nil, fmt.Errorf("unknown native reference profile %q", entry.Codec)
	}
	var frames []frame
	for _, index := range entry.Frames {
		data, err := pixels.Frame(ctx, index)
		if err != nil {
			return nil, nil, err
		}
		f := frame{info: info, data: data, compressed: pixels.Encapsulated()}
		if entry.Encoded {
			if entry.TrimJPEGTail {
				if len(data) < 5 || !bytes.HasPrefix(data, []byte{0xff, 0xd8}) ||
					!bytes.Equal(data[len(data)-3:len(data)-1], []byte{0xff, 0xd9}) {
					return nil, nil, fmt.Errorf("expected exactly one byte after JPEG EOI")
				}
				f.data = data[:len(data)-1]
			}
		} else {
			if f.compressed {
				if decode == nil {
					return nil, nil, fmt.Errorf("unsupported source transfer syntax %s", parsed.TransferSyntax.UID().UID())
				}
				f, _, err = (job{profile: *decode}).measureGo(ctx, f, false, 0)
				if err != nil {
					return nil, nil, err
				}
			}
			if entry.Crop != nil {
				f, err = cropFrame(f, *entry.Crop)
				if err != nil {
					return nil, nil, err
				}
			}
			if generate != nil {
				f, _, err = ref.measure(syntax.UID().UID(), f, true, 0)
				if err != nil {
					return nil, nil, err
				}
			}
		}
		frames = append(frames, f)
	}
	return frames, syntax, nil
}

func cropFrame(source frame, rectangle [4]uint16) (frame, error) {
	s := layoutOf(source.info)
	x, y, width, height := int(rectangle[0]), int(rectangle[1]), int(rectangle[2]), int(rectangle[3])
	if width == 0 || height == 0 || x+width > int(s.Width) || y+height > int(s.Height) {
		return frame{}, fmt.Errorf("crop is outside the source frame")
	}
	if source.compressed || s.Planar != 0 || (s.Allocated != 8 && s.Allocated != 16) {
		return frame{}, fmt.Errorf("crop requires unpacked 8- or 16-bit interleaved pixels")
	}
	bytesPerPixel := int(s.Samples) * int(s.Allocated/8)
	if s.Photo == pixel.YbrFull422.Value {
		if s.Allocated != 8 || (int(s.Width)|x|width)&1 != 0 {
			return frame{}, fmt.Errorf("packed YBR_FULL_422 requires 8-bit samples and even horizontal bounds")
		}
		bytesPerPixel = 2
	}
	stride := int(s.Width) * bytesPerPixel
	pixels := stripPixelPadding(s, source.data)
	if len(pixels) != stride*int(s.Height) {
		return frame{}, fmt.Errorf("native frame length does not match dimensions")
	}
	cropped := make([]byte, 0, width*height*bytesPerPixel)
	for row := y; row < y+height; row++ {
		start := row*stride + x*bytesPerPixel
		cropped = append(cropped, pixels[start:start+width*bytesPerPixel]...)
	}
	source.info.Width, source.info.Height = rectangle[2], rectangle[3]
	source.data = cropped
	return source, nil
}

func writeFixture(ctx context.Context, path, id string, source *dataset.Dataset, syntax *transfer.Syntax, frames []frame) error {
	target := dataset.NewWithTransferSyntax(syntax)
	s := layoutOf(frames[0].info)
	representation := uint16(0)
	if s.Signed {
		representation = 1
	}
	for _, item := range []struct {
		tag   *tag.Tag
		value uint16
	}{
		{tag.Columns, s.Width}, {tag.Rows, s.Height}, {tag.SamplesPerPixel, s.Samples},
		{tag.BitsAllocated, s.Allocated}, {tag.BitsStored, s.Stored}, {tag.HighBit, s.High},
		{tag.PixelRepresentation, representation}, {tag.PlanarConfiguration, s.Planar},
	} {
		if item.tag == tag.PlanarConfiguration && s.Samples == 1 {
			continue
		}
		if err := target.Add(element.NewUnsignedShort(item.tag, []uint16{item.value})); err != nil {
			return err
		}
	}
	hash := fnv.New64a()
	_, _ = io.WriteString(hash, id)
	for _, elem := range []element.Element{
		element.NewString(tag.SOPClassUID, vr.UI, []string{"1.2.840.10008.5.1.4.1.1.7"}),
		element.NewString(tag.SOPInstanceUID, vr.UI, []string{fmt.Sprintf("2.25.253728193650242205976105460186264900.%d", hash.Sum64())}),
		element.NewString(tag.PhotometricInterpretation, vr.CS, []string{s.Photo}),
		element.NewString(tag.PatientIdentityRemoved, vr.CS, []string{"YES"}),
		element.NewString(tag.DeidentificationMethod, vr.LO, []string{"Rebuilt from a pixel module allowlist"}),
	} {
		if err := target.Add(elem); err != nil {
			return err
		}
	}
	if s.Photo == pixel.PaletteColor.Value {
		for _, field := range []*tag.Tag{
			tag.RedPaletteColorLookupTableDescriptor, tag.GreenPaletteColorLookupTableDescriptor, tag.BluePaletteColorLookupTableDescriptor,
			tag.RedPaletteColorLookupTableData, tag.GreenPaletteColorLookupTableData, tag.BluePaletteColorLookupTableData,
			tag.SegmentedRedPaletteColorLookupTableData, tag.SegmentedGreenPaletteColorLookupTableData, tag.SegmentedBluePaletteColorLookupTableData,
		} {
			if elem, found := source.Get(field); found {
				if err := target.Add(elem); err != nil {
					return err
				}
			}
		}
	}
	pixels, err := pixeldata.NewForDataset(target)
	if err != nil {
		return err
	}
	for _, f := range frames {
		if layoutOf(f.info) != s || f.compressed != syntax.IsEncapsulated() {
			return fmt.Errorf("inconsistent extracted frame metadata")
		}
		if err := pixels.AddFrame(ctx, f.data); err != nil {
			return err
		}
	}
	if err := pixels.WriteToDataset(target); err != nil {
		return err
	}
	var content bytes.Buffer
	if err := writer.WriteContext(ctx, &content, target); err != nil {
		return err
	}
	return os.WriteFile(path, content.Bytes(), 0o644)
}

func describeFixture(id string, f fixture) fixtureRecord {
	record := fixtureRecord{ID: id, Syntax: f.syntax, Shape: layoutOf(f.frames[0].info)}
	for _, f := range f.frames {
		record.FrameSHA256 = append(record.FrameSHA256, digest(f.data))
	}
	return record
}
