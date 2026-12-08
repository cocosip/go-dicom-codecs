package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cocosip/go-dicom/pkg/dicom/pixel"
)

type referenceClient struct {
	process *exec.Cmd
	input   io.WriteCloser
	request io.Writer
	reply   io.Reader
}

func startReference(ctx context.Context, executable string) (*referenceClient, error) {
	path, err := filepath.Abs(executable)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	process := exec.CommandContext(ctx, path, "serve")
	process.Stderr = os.Stderr
	input, err := process.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := process.StdoutPipe()
	if err != nil {
		_ = input.Close()
		return nil, err
	}
	if err := process.Start(); err != nil {
		_ = input.Close()
		_ = output.Close()
		return nil, err
	}
	fmt.Fprintf(os.Stderr, "C/C++ reference %s, SHA-256 %s\n", path, digest(data))
	return &referenceClient{process, input, input, output}, nil
}

func (r *referenceClient) finish() error {
	_ = r.input.Close()
	return r.process.Wait()
}

func (r *referenceClient) abort() {
	if r.process.ProcessState == nil {
		_ = r.process.Process.Kill()
		_ = r.finish()
	}
}

func (r *referenceClient) measure(syntax string, input frame, encode bool, runs int) (frame, int64, error) {
	const (
		prefix   = "1.2.840.10008.1.2.4."
		maxFrame = 256 << 20
	)
	code, err := strconv.ParseUint(strings.TrimPrefix(syntax, prefix), 10, 32)
	if err != nil {
		return frame{}, 0, fmt.Errorf("reference does not support syntax %s", syntax)
	}
	s := layoutOf(input.info)
	if s.High+1 != s.Stored || s.Planar != 0 || (s.Allocated != 8 && s.Allocated != 16) ||
		(s.Samples != 1 && s.Samples != 3) || (encode && s.Samples == 3 && s.Photo != pixel.RGBPhotometric.Value) {
		return frame{}, 0, fmt.Errorf("frame layout is outside the native reference adapter")
	}
	if len(input.data) == 0 || len(input.data) > maxFrame {
		return frame{}, 0, fmt.Errorf("native reference input frame size is out of range")
	}
	// The radicom-codecs C/C++ adapter expects eleven little-endian words.
	request := [11]uint32{uint32(code), 0, uint32(max(1, runs)), uint32(s.Width), uint32(s.Height),
		uint32(s.Stored), uint32(s.Allocated / 8), uint32(s.Samples), 0, 0, uint32(len(input.data))}
	if encode {
		request[1] = 1
	}
	if s.Signed {
		request[8] = 1
	}
	if s.Samples == 3 {
		request[9] = 1
	}
	if err := binary.Write(r.request, binary.LittleEndian, request); err != nil {
		return frame{}, 0, fmt.Errorf("reference header: %w", err)
	}
	if _, err := r.request.Write(input.data); err != nil {
		return frame{}, 0, fmt.Errorf("reference input: %w", err)
	}
	var response [12]byte
	if _, err := io.ReadFull(r.reply, response[:]); err != nil {
		return frame{}, 0, fmt.Errorf("reference reply: %w", err)
	}
	size := binary.LittleEndian.Uint32(response[:4])
	if size == 0 || size > maxFrame {
		return frame{}, 0, fmt.Errorf("native reference failed or returned invalid frame length %d", size)
	}
	output := make([]byte, size)
	if _, err := io.ReadFull(r.reply, output); err != nil {
		return frame{}, 0, fmt.Errorf("reference frame: %w", err)
	}
	nanoseconds := math.Float64frombits(binary.LittleEndian.Uint64(response[4:])) * 1e6
	if math.IsNaN(nanoseconds) || nanoseconds < 1 || nanoseconds >= math.MaxInt64 {
		return frame{}, 0, fmt.Errorf("reference returned invalid timing")
	}
	info := input.info
	if code == 50 && s.Samples == 3 {
		info.PhotometricInterpretation = *pixel.RGBPhotometric
		if encode {
			info.PhotometricInterpretation = *pixel.YbrFull422
		}
	}
	return frame{info: info, data: output, compressed: encode}, int64(math.Round(nanoseconds)), nil
}

func digest(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// isJPEG2000Family reports whether a row is a JPEG 2000 codestream, whose
// encoder-identity COM segment is metadata rather than coded data.
func (j job) isJPEG2000Family() bool {
	return j.family == familyJPEG2000 || j.family == familyHTJ2K
}

// stripMainHeaderComments removes COM marker segments from the JPEG 2000 main
// header, so the coded bytes can be compared without either encoder's identity
// string. It returns the input unchanged when the stream does not parse as a
// main header, which keeps a malformed stream from passing as equal.
func stripMainHeaderComments(data []byte) []byte {
	out := make([]byte, 0, len(data))
	i := 0
	for i+2 <= len(data) {
		if data[i] != 0xFF {
			return data
		}
		marker := data[i+1]
		if marker == 0x4F { // SOC carries no length
			out = append(out, data[i:i+2]...)
			i += 2
			continue
		}
		if marker == 0x90 { // SOT ends the main header
			break
		}
		if i+4 > len(data) {
			return data
		}
		length := int(binary.BigEndian.Uint16(data[i+2 : i+4]))
		if length < 2 || i+2+length > len(data) {
			return data
		}
		if marker != 0x64 { // COM
			out = append(out, data[i:i+2+length]...)
		}
		i += 2 + length
	}
	return append(out, data[i:]...)
}

// mainHeaderCommentPayload returns the first COM segment payload of the main
// header, without the marker and length words.
func mainHeaderCommentPayload(data []byte) ([]byte, bool) {
	for i := 0; i+4 <= len(data); {
		if data[i] != 0xFF {
			return nil, false
		}
		marker := data[i+1]
		if marker == 0x4F { // SOC
			i += 2
			continue
		}
		if marker == 0x90 { // SOT ends the main header
			return nil, false
		}
		length := int(binary.BigEndian.Uint16(data[i+2 : i+4]))
		if length < 2 || i+2+length > len(data) {
			return nil, false
		}
		if marker == 0x64 { // COM
			return data[i+4 : i+2+length], true
		}
		i += 2 + length
	}
	return nil, false
}

// referenceCommentText converts a reference COM payload into the comment this
// module's encoder must be given. The payload starts with the two-byte
// registration value 0x0001, which both writers emit themselves, so only the
// text after it is configured.
func referenceCommentText(payload []byte) (string, bool) {
	if len(payload) < 3 || payload[0] != 0 || payload[1] != 1 {
		return "", false
	}
	return string(payload[2:]), true
}

// alignReferenceComment reads the COM text the reference writes for this frame
// and passes the same text to this module's encoder. The comparison then
// reports a difference only where the coded bytes differ, not where each
// encoder names itself.
func (j job) alignReferenceComment(ctx context.Context, input frame, ref *referenceClient) (job, error) {
	if ref == nil || !j.encode || !j.isJPEG2000Family() {
		return j, nil
	}
	reference, _, err := ref.measure(j.codec.TransferSyntax().UID().UID(), input, true, 0)
	if err != nil {
		return j, err
	}
	payload, ok := mainHeaderCommentPayload(reference.data)
	if !ok {
		return j, nil
	}
	comment, ok := referenceCommentText(payload)
	if !ok {
		return j, nil
	}
	params := j.params
	if params == nil {
		params = j.codec.DefaultParameters()
	}
	if params == nil {
		return j, nil
	}
	cloned := params.Clone()
	setter, ok := cloned.(interface{ SetParameter(string, interface{}) })
	if !ok {
		return j, nil
	}
	setter.SetParameter("comment", comment)
	j.params = cloned
	return j, nil
}

func (j job) measure(ctx context.Context, input frame, kind string, runs, rounds int, ref *referenceClient) ([]string, error) {
	operation := "decode"
	if j.encode {
		operation = "encode"
	}
	row := []string{operation, j.settings, kind, digest(input.data), "", "", "", "", "", "", "", "", ""}
	aligned, alignErr := j.alignReferenceComment(ctx, input, ref)
	if alignErr != nil {
		return row, alignErr
	}
	j = aligned
	wantReference := ref != nil
	if j.family == familyRLE {
		ref = nil
	}
	// Alternate which implementation starts each round and keep the two sides
	// close together, so both meet the same cache and load conditions. One
	// round reproduces the original single-pass behaviour.
	var goTimes, refTimes []int64
	var goOutput, referenceOutput frame
	for round := range rounds {
		referenceFirst := ref != nil && round%2 == 1
		if referenceFirst {
			out, refMedian, err := ref.measure(j.codec.TransferSyntax().UID().UID(), input, j.encode, runs)
			if err != nil {
				return row, err
			}
			referenceOutput = out
			refTimes = append(refTimes, refMedian)
		}
		out, times, err := j.measureGo(ctx, input, j.encode, runs)
		if err != nil {
			return row, err
		}
		goOutput = out
		goTimes = append(goTimes, times...)
		if ref == nil || referenceFirst {
			continue
		}
		out, refMedian, err := ref.measure(j.codec.TransferSyntax().UID().UID(), input, j.encode, runs)
		if err != nil {
			return row, err
		}
		referenceOutput = out
		refTimes = append(refTimes, refMedian)
	}
	row[4] = strconv.Itoa(len(goOutput.data))
	row[5] = digest(goOutput.data)
	row[6] = strconv.FormatInt(median(goTimes), 10)
	row[7] = sampleList(goTimes)
	if len(refTimes) > 0 {
		row[8] = strconv.Itoa(len(referenceOutput.data))
		row[9] = digest(referenceOutput.data)
		row[10] = strconv.FormatInt(median(refTimes), 10)
		row[11] = fmt.Sprintf("%.3f", float64(median(goTimes))/float64(median(refTimes)))
	}
	var checks []string
	var err error
	if j.encode {
		checks, err = j.checkEncoders(ctx, ref, input, goOutput, referenceOutput)
	} else {
		checks, err = j.checkDecoders(input, goOutput, referenceOutput, ref != nil)
	}
	if wantReference && ref == nil {
		checks = append(checks, "native_reference_unavailable")
	}
	row[12] = strings.Join(checks, "; ")
	return row, err
}

func (j job) checkEncoders(ctx context.Context, ref *referenceClient, source, goOutput, referenceOutput frame) ([]string, error) {
	type stream struct {
		name string
		data frame
	}
	streams := []stream{{"go", goOutput}}
	var checks []string
	var failures []error
	if ref != nil {
		equal := bytes.Equal(goOutput.data, referenceOutput.data)
		checks = append(checks, fmt.Sprintf("encoded_bytes_equal=%t", equal))
		if j.isJPEG2000Family() {
			// The COM segment names the encoder, not the coded image. Report the
			// comparison without it so a matching codestream is not hidden by a
			// difference the caller can only reproduce by copying that identity.
			checks = append(checks, fmt.Sprintf("encoded_bytes_equal_without_com=%t",
				bytes.Equal(stripMainHeaderComments(goOutput.data), stripMainHeaderComments(referenceOutput.data))))
		}
		streams = append(streams, stream{"reference", referenceOutput})
	}
	validate := func(decoder, producer string, output frame, err error) {
		var check string
		if err == nil {
			check, err = j.checkReconstruction(source, output)
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("%s decoding %s stream: %w", decoder, producer, err))
			return
		}
		checks = append(checks, decoder+"_from_"+producer+"="+check)
	}
	for _, stream := range streams {
		decoded, _, goErr := j.measureGo(ctx, stream.data, false, 0)
		validate("go", stream.name, decoded, goErr)
		if ref == nil {
			continue
		}
		other, _, refErr := ref.measure(j.codec.TransferSyntax().UID().UID(), stream.data, false, 0)
		validate("reference", stream.name, other, refErr)
		if goErr != nil || refErr != nil {
			continue
		}
		pair, err := j.checkDecoders(stream.data, decoded, other, true)
		if err != nil {
			failures = append(failures, fmt.Errorf("compare decoders on %s stream: %w", stream.name, err))
		} else {
			checks = append(checks, stream.name+"_"+pair[0])
		}
	}
	return checks, errors.Join(failures...)
}

func (j job) checkReconstruction(source, decoded frame) (string, error) {
	want, decodedShape := layoutOf(source.info), layoutOf(decoded.info)
	if want != decodedShape && j.maxError < 0 && want.Photo == pixel.YbrFull422.Value {
		// The encoder receives packed YBR and both decoders produce full RGB.
		want.Photo = pixel.RGBPhotometric.Value
		if err := checkLayout(want, decoded); err != nil {
			return "", err
		}
		return "RGB (packed YBR source)", nil
	}
	if err := checkLayout(want, decoded); err != nil {
		return "", err
	}
	return j.comparePixels(want, source.data, decoded.data, j.maxError)
}

func (j job) checkDecoders(input, goOutput, other frame, compare bool) ([]string, error) {
	want := layoutOf(input.info)
	if j.name == profileJPEGBaseline && want.Samples == 3 {
		want.Photo = pixel.RGBPhotometric.Value
		want.Planar = uint16(pixel.InterleavedPlanar)
	}
	if err := checkLayout(want, goOutput); err != nil {
		return nil, err
	}
	if !compare {
		return []string{"decoded_layout_checked"}, nil
	}
	if err := checkLayout(want, other); err != nil {
		return nil, err
	}
	limit := -1
	if j.maxError == 0 || j.family == familyJPEGLS {
		limit = 0 // A JPEG-LS codestream decodes deterministically, including NEAR > 0.
	}
	check, err := j.comparePixels(want, goOutput.data, other.data, limit)
	return []string{"decoder_error=" + check}, err
}

func checkLayout(want shape, decoded frame) error {
	if got := layoutOf(decoded.info); got != want {
		return fmt.Errorf("decoded metadata mismatch: want %+v, got %+v", want, got)
	}
	if expected := want.decodedBytes(); len(decoded.data) != expected {
		return fmt.Errorf("decoded length mismatch: want %d, got %d", expected, len(decoded.data))
	}
	return nil
}

func (j job) comparePixels(s shape, source, decoded []byte, limit int) (string, error) {
	if limit == 0 && !bytes.Equal(source, decoded) {
		return "", fmt.Errorf("decoded pixel bytes differ")
	}
	stats, err := pixelError(s, source, decoded)
	if err != nil {
		return "", err
	}
	if limit >= 0 && stats.max > limit {
		return "", fmt.Errorf("max sample error %d exceeds %d", stats.max, limit)
	}
	return fmt.Sprintf("max=%d mse=%.3f", stats.max, stats.mse), nil
}
