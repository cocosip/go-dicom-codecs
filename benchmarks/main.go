// Command benchmarks measures and validates DICOM codec frame operations.
package main

import (
	"context"
	"encoding/csv"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/cocosip/go-dicom-codecs/jpeg/baseline"
	"github.com/cocosip/go-dicom-codecs/jpeg/extended"
	"github.com/cocosip/go-dicom-codecs/jpeg/lossless"
	"github.com/cocosip/go-dicom-codecs/jpeg/lossless14sv1"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/htj2k"
	j2klossless "github.com/cocosip/go-dicom-codecs/jpeg2000/lossless"
	j2klossy "github.com/cocosip/go-dicom-codecs/jpeg2000/lossy"
	jlslossless "github.com/cocosip/go-dicom-codecs/jpegls/lossless"
	"github.com/cocosip/go-dicom-codecs/jpegls/nearlossless"
	"github.com/cocosip/go-dicom-codecs/rle"
	"github.com/cocosip/go-dicom/pkg/dicom/codec"
)

type profile struct {
	family, name, settings string
	codec                  codec.Codec
	params                 codec.Parameters
	encode, decode         []string
	maxError               int // -1 reports lossy error without imposing a quality threshold.
}

func profiles() []profile {
	return []profile{
		{familyRLE, familyRLE, "PackBits", rle.NewRLECodec(), nil,
			[]string{fixtureMono8Flat, fixtureMono16Signed, fixtureRGB8Odd, "palette8"}, []string{"ref-rle"}, 0},
		{familyJPEG, profileJPEGBaseline, "quality=90; huffman=standard; color=422", baseline.NewBaselineCodec(90),
			baseline.NewBaselineParameters().WithOptimizeHuffmanTables(false),
			[]string{fixtureMono8Flat, fixtureRGB8Odd}, []string{"ref-jpeg422", "ref-jpeg444"}, -1},
		{familyJPEG, profileJPEGExtended, "quality=90; precision=12; huffman=standard", extended.NewExtendedCodec(12, 90),
			extended.NewExtendedParameters().WithQuality(90).WithBitDepth(12).WithOptimizeHuffmanTables(false),
			[]string{fixtureMono12Detail, fixtureMono12Smooth}, []string{"ref-jpeg-extended-12bit"}, -1},
		{familyJPEG, profileJPEGLossless, "predictor=2; point-transform=0", lossless.NewLosslessCodec(2), nil,
			[]string{"mono16-unsigned", fixtureRGB8Odd}, []string{"ref-jpeg-lossless-p14"}, 0},
		{familyJPEG, profileJPEGSV1, "predictor=1; point-transform=0", lossless14sv1.NewLosslessSV1Codec(), nil,
			[]string{fixtureMono16Signed}, []string{"ref-jpeg70"}, 0},
		{familyJPEGLS, profileJPEGLSLossless, "near=0", jlslossless.NewJPEGLSLosslessCodec(), nil,
			[]string{fixtureMono12Detail, fixtureMono16Signed, fixtureRGB8Odd}, []string{fixtureMono12Detail, fixtureRGB8Odd, "ref-jls80"}, 0},
		{familyJPEGLS, profileJPEGLSNear, "near=3", nearlossless.NewJPEGLSNearLosslessCodec(3), nil,
			[]string{fixtureMono12Detail, "mono10-inverted", fixtureRGB8Odd}, []string{fixtureMono12Detail, fixtureRGB8Odd, "ref-jls81"}, 3},
		{familyJPEG2000, profileJ2KLossless, "reversible=5/3; levels=5; progression=LRCP", j2klossless.NewCodec(), nil,
			[]string{fixtureMono12Detail, "mono14", fixtureRGB8Odd}, []string{"ref-j2k90"}, 0},
		{familyJPEG2000, profileJ2KLossy, "irreversible=9/7; levels=5; rate=16; layers=1; progression=LRCP", j2klossy.NewCodecWithRate(16),
			j2klossy.NewLossyParameters().WithRateLevels([]int{16}),
			[]string{fixtureMono12Detail, fixtureRGB8Odd}, []string{"ref-j2k91"}, -1},
		{familyHTJ2K, profileHTJ2KLossless, "reversible=5/3; levels=5; block=64x64; progression=RPCL", htj2k.NewLosslessCodec(), nil,
			[]string{fixtureMono12Smooth, fixtureMono16Signed}, []string{"ref-htj2k-lossless"}, 0},
		{familyHTJ2K, profileHTJ2KRPCL, "reversible=5/3; levels=5; block=64x64; progression=RPCL", htj2k.NewLosslessRPCLCodec(), nil,
			[]string{fixtureMono12Smooth}, []string{"ref-htj2k-lossless-rpcl"}, 0},
		{familyHTJ2K, profileHTJ2KLossy, "irreversible=9/7; levels=5; block=64x64; progression=RPCL; go-quality=80", htj2k.NewCodec(80), nil,
			[]string{fixtureMono12Smooth}, []string{"ref-htj2k-lossy"}, -1},
	}
}

type job struct {
	profile
	fixture string
	encode  bool
}

// tick is the high-resolution clock the codec timers read. A zero value falls
// back to the wall clock, which keeps direct measureGo calls working in tests.
var tick = newClock()

var diagnosticFixtures = map[string]string{
	profileJPEGBaseline: "ybr422",
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil && err != flag.ErrHelp {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type options struct {
	fixtures, filter, selected, streams, reference string
	runs, rounds                                   int
}

func run(ctx context.Context, args []string, output io.Writer) error {
	if len(args) > 0 {
		switch args[0] {
		case "extract":
			return runExtract(ctx, args[1:], output)
		case "verify":
			return runVerify(ctx, args[1:], output)
		case "frames":
			return runFrames(ctx, args[1:], output)
		}
	}
	opts, err := parseOptions(args)
	if err != nil {
		return err
	}
	jobs, err := selectJobs(opts.filter, opts.selected)
	if err != nil {
		return err
	}
	if opts.streams != "" {
		if err := os.MkdirAll(opts.streams, 0o755); err != nil {
			return err
		}
	}
	work, err := loadInputs(ctx, opts.fixtures, jobs)
	if err != nil {
		return err
	}
	var ref *referenceClient
	if opts.reference != "" {
		ref, err = startReference(ctx, opts.reference)
		if err != nil {
			return err
		}
		defer ref.abort()
	}
	fmt.Fprintf(os.Stderr, "%s %s/%s, GOMAXPROCS=%d, %d selections, %d runs, %d rounds\n",
		runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.GOMAXPROCS(0), len(jobs), opts.runs, opts.rounds)
	failures, err := runJobs(ctx, jobs, work, opts, ref, output)
	if err != nil {
		return err
	}
	if ref != nil {
		if err := ref.finish(); err != nil {
			failures = append(failures, err.Error())
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("%d failed selections or frames:\n%s", len(failures), strings.Join(failures, "\n"))
	}
	return nil
}

func parseOptions(args []string) (options, error) {
	flags := flag.NewFlagSet("dicom-codec-bench", flag.ContinueOnError)
	var opts options
	flags.StringVar(&opts.fixtures, "fixtures", "", "override the embedded benchmark fixtures with a local directory")
	flags.StringVar(&opts.filter, "codec", "", "codec family or profile name")
	flags.StringVar(&opts.selected, "case", "", "fixture filename stem")
	flags.IntVar(&opts.runs, "runs", 5, "timed samples per case and operation")
	flags.IntVar(&opts.rounds, "rounds", 1, "rounds averaged per case; each round runs Go then native, alternating which side starts")
	flags.StringVar(&opts.streams, "streams", "", "directory for freezing or reusing generated decode inputs")
	flags.StringVar(&opts.reference, "reference", "", "path to the C/C++ reference executable")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	if flags.NArg() != 0 || opts.runs < 1 || opts.runs > 1000 || opts.rounds < 1 || opts.rounds > 1000 {
		return options{}, fmt.Errorf("expected flags only, -runs between 1 and 1000, and -rounds between 1 and 1000")
	}
	return opts, nil
}

func selectJobs(filter, selected string) ([]job, error) {
	var jobs []job
	for _, p := range profiles() {
		if filter != "" && filter != p.name && filter != p.family {
			continue
		}
		for _, name := range p.encode {
			if selected == "" || selected == name {
				jobs = append(jobs, job{p, name, true})
			}
		}
		for _, name := range p.decode {
			if selected == "" || selected == name {
				jobs = append(jobs, job{p, name, false})
			}
		}
		if diagnosticFixtures[p.name] == selected && selected != "" {
			jobs = append(jobs, job{p, selected, selected == "ybr422"})
		}
	}
	if len(jobs) == 0 {
		return nil, fmt.Errorf("no matching cases for codec %q and case %q", filter, selected)
	}
	return jobs, nil
}

func loadInputs(ctx context.Context, fixtures string, jobs []job) (map[string]fixture, error) {
	work := make(map[string]fixture)
	for _, j := range jobs {
		if _, loaded := work[j.fixture]; loaded {
			continue
		}
		input, err := loadFixture(ctx, fixtures, j.fixture)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", j.fixture, err)
		}
		work[j.fixture] = input
	}
	return work, nil
}

func runJobs(ctx context.Context, jobs []job, work map[string]fixture, opts options, ref *referenceClient, output io.Writer) ([]string, error) {
	csv := csv.NewWriter(output)
	header := []string{"case", "frame", "codec", "syntax", "operation", "settings", "input_kind", "input_sha256", "go_bytes", "go_sha256", "go_median_ns", "go_samples_ns",
		"reference_bytes", "reference_sha256", "reference_median_ns", "go_over_reference", "checks", "error"}
	if err := csv.Write(header); err != nil {
		return nil, err
	}
	var failures []string
	for _, j := range jobs {
		f := work[j.fixture]
		expected := j.codec.TransferSyntax().UID().UID()
		generated := !j.encode && slices.Contains(j.profile.encode, j.fixture)
		if j.encode || generated {
			expected = explicitLittleEndian
		}
		if f.syntax != expected {
			failures = append(failures, fmt.Sprintf("%s/%s: unexpected fixture transfer syntax %s", j.name, j.fixture, f.syntax))
			continue
		}
		for index, input := range f.frames {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			kind := "fixture"
			if generated {
				var err error
				input, kind, err = j.decodeInput(ctx, input, opts.streams, index)
				if err != nil {
					failures = append(failures, fmt.Sprintf("%s/%s frame %d: %v", j.name, j.fixture, index, err))
					continue
				}
			}
			row, err := j.measure(ctx, input, kind, opts.runs, opts.rounds, ref)
			failure := ""
			if err != nil {
				failure = err.Error()
				failures = append(failures, fmt.Sprintf("%s/%s frame %d: %s", j.name, j.fixture, index, failure))
			}
			fields := append([]string{j.fixture, strconv.Itoa(index), j.name, j.codec.TransferSyntax().UID().UID()}, row...)
			if err := csv.Write(append(fields, failure)); err != nil {
				return nil, err
			}
			csv.Flush()
			if err := csv.Error(); err != nil {
				return nil, err
			}
		}
	}
	return failures, nil
}

func (j job) decodeInput(ctx context.Context, source frame, directory string, index int) (frame, string, error) {
	var file string
	if directory != "" {
		file = filepath.Join(directory, fmt.Sprintf("%s-%s-%d-%s.bin", j.name, j.fixture, index, digest(source.data)))
		data, err := os.ReadFile(file)
		if err == nil {
			// Generated inputs are restricted to cases whose encoders preserve frame metadata.
			return frame{info: source.info, data: data, compressed: true}, "frozen-go", nil
		}
		if !os.IsNotExist(err) {
			return frame{}, "", err
		}
	}
	encoded, _, err := j.measureGo(ctx, source, true, 0)
	if err != nil {
		return frame{}, "", err
	}
	if encoded.info != source.info {
		return frame{}, "", fmt.Errorf("generated codestream changed the frame metadata")
	}
	if file == "" {
		return encoded, "generated-go", nil
	}
	temp, err := os.CreateTemp(directory, ".stream-*")
	if err != nil {
		return frame{}, "", err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	_, writeErr := temp.Write(encoded.data)
	closeErr := temp.Close()
	if writeErr != nil {
		return frame{}, "", writeErr
	}
	if closeErr != nil {
		return frame{}, "", closeErr
	}
	if err := os.Link(temp.Name(), file); err != nil {
		data, readErr := os.ReadFile(file)
		if readErr != nil {
			return frame{}, "", err
		}
		encoded.data = data
	}
	return encoded, "frozen-go", nil
}

func median(samples []int64) int64 {
	ordered := slices.Clone(samples)
	slices.Sort(ordered)
	middle := len(ordered) / 2
	if len(ordered)%2 == 1 {
		return ordered[middle]
	}
	return ordered[middle-1] + (ordered[middle]-ordered[middle-1])/2
}

func sampleList(samples []int64) string {
	fields := make([]string, len(samples))
	for i, sample := range samples {
		fields[i] = strconv.FormatInt(sample, 10)
	}
	return strings.Join(fields, " ")
}

func (j job) measureGo(ctx context.Context, input frame, encode bool, runs int) (frame, []int64, error) {
	params := j.params
	if params == nil {
		params = j.codec.DefaultParameters()
	}
	operation := j.codec.Decode
	if encode {
		operation = j.codec.Encode
	}
	warmInput := input.owned()
	warm := frame{info: input.info, compressed: encode}
	if err := operation(ctx, &warmInput, &warm, params); err != nil {
		return frame{}, nil, err
	}
	if len(warm.data) == 0 {
		return frame{}, nil, fmt.Errorf("codec returned an empty frame")
	}
	if !encode {
		warm.data = stripPixelPadding(layoutOf(warm.info), warm.data)
	}
	// Time each call individually, the way the C/C++ adapter and radicom-codecs
	// do. Input copies and output setup stay outside the timer, and the storage
	// an operation grows is carried into the next call so allocation is not
	// measured as codec work.
	samples := make([]int64, runs)
	var spare []byte
	for i := range samples {
		in := input.owned()
		out := frame{info: input.info, compressed: encode, spare: spare}
		start := tick.tick()
		err := operation(ctx, &in, &out, params)
		elapsed := tick.elapsed(start, tick.tick())
		if err != nil {
			return frame{}, nil, err
		}
		if elapsed <= 0 {
			return frame{}, nil, fmt.Errorf("timer did not advance")
		}
		samples[i] = elapsed
		spare = out.spare
	}
	return warm, samples, nil
}
