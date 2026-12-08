#include <algorithm>
#include <cstdint>
#include <cstring>
#include <chrono>
#include <fstream>
#include <iomanip>
#include <iostream>
#include <iterator>
#include <memory>
#include <stdexcept>
#include <string>
#include <vector>
#include <fcntl.h>
#include <io.h>

#include "openjpeg.h"
#include "turbojpeg.h"
#include "charls/charls.h"
#include "interface/ojph_interface.h"

extern "C" {
tjhandle Tj3Init(int);
size_t Tj3JpegBufferSize(int, int, int);
int EncodeFrame(tjhandle, const void*, int, int, TJPF, int, int, int, int, int,
                unsigned char*, size_t*, TJCS*);
int Tj3DecompressHeader3(tjhandle, const unsigned char*, size_t, int*, int*, int*, TJPF*);
int DecodeFrame(tjhandle, int, const unsigned char*, size_t, void*, int, TJCS*);
void Tj3Destroy(tjhandle);

void* Charls_jpegls_encoder_create();
void Charls_jpegls_encoder_destroy(const charls_jpegls_encoder*);
int Charls_jpegls_encoder_set_frame_info(charls_jpegls_encoder*, charls_frame_info*);
int Charls_jpegls_encoder_set_near_lossless(charls_jpegls_encoder*, int32_t);
int Charls_jpegls_encoder_set_interleave_mode(charls_jpegls_encoder*, charls_interleave_mode);
int Charls_jpegls_encoder_set_destination_buffer(charls_jpegls_encoder*, void*, size_t);
int Charls_jpegls_encoder_encode_from_buffer(charls_jpegls_encoder*, const void*, size_t, uint32_t);
int Charls_jpegls_encoder_get_bytes_written(const charls_jpegls_encoder*, size_t*);
void* Charls_jpegls_decoder_create();
void Charls_jpegls_decoder_destroy(const charls_jpegls_decoder*);
int Charls_jpegls_decoder_set_source_buffer(charls_jpegls_decoder*, const void*, size_t);
int Charls_jpegls_decoder_read_header(charls_jpegls_decoder*);
int Charls_jpegls_decoder_get_destination_size(const charls_jpegls_decoder*, uint32_t, size_t*);
int Charls_jpegls_decoder_decode_to_buffer(charls_jpegls_decoder*, void*, size_t, uint32_t);

EncodeStatus InvokeHTJ2KEncodeFrame(Htj2k_outdata*, const unsigned char*, size_t,
    const Frameinfo*, int, size_t, unsigned, unsigned, unsigned);
void InvokeHTJ2KDecodeFrame(Decoded_outdata*, const unsigned char*, size_t,
    size_t, unsigned, unsigned, int, unsigned);
}

struct Frame {
    uint32_t width, height, stored, storage, samples, is_signed, rgb;
};

struct Stream {
    const uint8_t* input;
    uint8_t* output;
    size_t size;
    size_t offset = 0;
};

static OPJ_SIZE_T read(void* dst, OPJ_SIZE_T count, void* opaque) {
    auto& stream = *static_cast<Stream*>(opaque);
    count = std::min(count, stream.size - stream.offset);
    if (!count) return static_cast<OPJ_SIZE_T>(-1);
    std::memcpy(dst, stream.input + stream.offset, count);
    stream.offset += count;
    return count;
}

static OPJ_SIZE_T write(void* src, OPJ_SIZE_T count, void* opaque) {
    auto& stream = *static_cast<Stream*>(opaque);
    if (count > stream.size - stream.offset) return static_cast<OPJ_SIZE_T>(-1);
    std::memcpy(stream.output + stream.offset, src, count);
    stream.offset += count;
    return count;
}

static OPJ_BOOL seek(OPJ_OFF_T offset, void* opaque) {
    auto& stream = *static_cast<Stream*>(opaque);
    if (offset < 0 || uint64_t(offset) > stream.size) return OPJ_FALSE;
    stream.offset = size_t(offset);
    return OPJ_TRUE;
}

static OPJ_OFF_T skip(OPJ_OFF_T offset, void* opaque) {
    auto& stream = *static_cast<Stream*>(opaque);
    return seek(OPJ_OFF_T(stream.offset) + offset, opaque) ? offset : -1;
}

static size_t openjpeg(const Frame& f, unsigned syntax, bool encode,
                       const uint8_t* input, size_t input_size, uint8_t* output, size_t capacity) {
    Stream buffer{input, output, encode ? capacity : input_size};
    auto stream = std::unique_ptr<opj_stream_t, decltype(&opj_stream_destroy)>(
        opj_stream_default_create(encode ? OPJ_FALSE : OPJ_TRUE), opj_stream_destroy);
    auto codec = std::unique_ptr<opj_codec_t, decltype(&opj_destroy_codec)>(
        encode ? opj_create_compress(OPJ_CODEC_J2K) : opj_create_decompress(OPJ_CODEC_J2K),
        opj_destroy_codec);
    if (!stream || !codec) return 0;
    opj_stream_set_user_data(stream.get(), &buffer, nullptr);
    opj_stream_set_user_data_length(stream.get(), buffer.size);
    opj_stream_set_seek_function(stream.get(), seek);
    opj_stream_set_skip_function(stream.get(), skip);
    const auto count = size_t(f.width) * f.height;
    const auto bytes = count * f.samples * f.storage;
    if (encode) {
        if (input_size != bytes) return 0;
        opj_stream_set_write_function(stream.get(), write);
        opj_image_cmptparm_t component[3]{};
        for (unsigned c = 0; c < f.samples; ++c) {
            component[c].dx = component[c].dy = 1;
            component[c].w = f.width;
            component[c].h = f.height;
            component[c].prec = f.stored;
            component[c].sgnd = f.is_signed;
        }
        auto image = std::unique_ptr<opj_image_t, decltype(&opj_image_destroy)>(
            opj_image_create(f.samples, component, f.rgb ? OPJ_CLRSPC_SRGB : OPJ_CLRSPC_GRAY),
            opj_image_destroy);
        if (!image) return 0;
        image->x1 = f.width;
        image->y1 = f.height;
        for (size_t i = 0; i < count; ++i) {
            for (unsigned c = 0; c < f.samples; ++c) {
                const auto* sample = input + (i * f.samples + c) * f.storage;
                uint32_t value = sample[0];
                if (f.storage == 2) value |= uint32_t(sample[1]) << 8;
                const auto sign = f.is_signed ? 1u << (f.stored - 1) : 0u;
                image->comps[c].data[i] = int((value & ((1u << f.stored) - 1)) ^ sign) - int(sign);
            }
        }
        opj_cparameters_t params;
        opj_set_default_encoder_parameters(&params);
        params.tcp_numlayers = 1;
        params.cp_disto_alloc = 1;
        // The Go profiles express `rate` against the allocated container, so ask
        // OpenJPEG for the same coded-precision ratio: a 12-bit frame in 16-bit
        // storage requests 12 rather than 16. Both sides then budget the same
        // packet bytes instead of comparing different compression targets.
        params.tcp_rates[0] = syntax == 91 ? 16.0 * double(f.stored) / double(f.storage * 8) : 0;
        params.irreversible = syntax == 91;
        params.tcp_mct = f.rgb;
        if (!opj_setup_encoder(codec.get(), &params, image.get())
            || !opj_codec_set_threads(codec.get(), 1)
            || !opj_start_compress(codec.get(), image.get(), stream.get())
            || !opj_encode(codec.get(), stream.get())
            || !opj_end_compress(codec.get(), stream.get())) return 0;
        return buffer.offset;
    }
    if (capacity < bytes) return 0;
    opj_stream_set_read_function(stream.get(), read);
    opj_dparameters_t params;
    opj_set_default_decoder_parameters(&params);
    if (!opj_setup_decoder(codec.get(), &params) || !opj_codec_set_threads(codec.get(), 1)) return 0;
    opj_image_t* ptr = nullptr;
    const auto header = opj_read_header(stream.get(), codec.get(), &ptr);
    auto image = std::unique_ptr<opj_image_t, decltype(&opj_image_destroy)>(ptr, opj_image_destroy);
    if (!header || !image || image->numcomps != f.samples) return 0;
    for (unsigned c = 0; c < f.samples; ++c)
        if (image->comps[c].w != f.width || image->comps[c].h != f.height) return 0;
    if (!opj_decode(codec.get(), stream.get(), image.get())
        || !opj_end_decompress(codec.get(), stream.get())) return 0;
    for (size_t i = 0; i < count; ++i) {
        for (unsigned c = 0; c < f.samples; ++c) {
            const auto sample = uint16_t(image->comps[c].data[i]);
            auto* dst = output + (i * f.samples + c) * f.storage;
            dst[0] = uint8_t(sample);
            if (f.storage == 2) dst[1] = uint8_t(sample >> 8);
        }
    }
    return bytes;
}

static size_t jpeg(const Frame& f, unsigned syntax, bool encode,
                   const uint8_t* input, size_t input_size, uint8_t* output, size_t capacity) {
    auto handle = std::unique_ptr<void, decltype(&Tj3Destroy)>(
        Tj3Init(encode ? TJINIT_COMPRESS : TJINIT_DECOMPRESS), Tj3Destroy);
    if (!handle) return 0;
    auto format = f.samples == 1 ? TJPF_GRAY : TJPF_RGB;
    TJCS color{};
    if (encode) {
        const auto subsampling = f.samples == 1 ? TJSAMP_GRAY : syntax >= 57 ? TJSAMP_444 : TJSAMP_422;
        if (capacity < Tj3JpegBufferSize(f.width, f.height, subsampling)) return 0;
        size_t length = capacity;
        if (EncodeFrame(handle.get(), input, f.width, f.height, format, f.stored,
            syntax == 50 ? 0 : syntax == 51 ? 1 : 4, 90, subsampling,
            syntax == 57 ? 2 : 1, output, &length, &color) != 0) return 0;
        return length <= capacity ? length : 0;
    }
    int width = 0, height = 0, precision = 0;
    if (Tj3DecompressHeader3(handle.get(), input, input_size, &precision, &width, &height, &format)
        || width != int(f.width) || height != int(f.height)
        || (format == TJPF_GRAY ? 1u : 3u) != f.samples
        || unsigned((precision + 7) / 8) != f.storage) return 0;
    const auto bytes = size_t(f.width) * f.height * f.storage * f.samples;
    if (capacity < bytes || DecodeFrame(handle.get(), precision, input, input_size,
        output, f.samples == 1 ? TJPF_GRAY : TJPF_RGB, &color)) return 0;
    return bytes;
}

static size_t jpeg_ls(const Frame& f, unsigned syntax, bool encode, const uint8_t* input,
                     size_t input_size, uint8_t* output, size_t capacity) {
    size_t bytes = 0;
    if (encode) {
        auto handle = std::unique_ptr<charls_jpegls_encoder, decltype(&Charls_jpegls_encoder_destroy)>(
            static_cast<charls_jpegls_encoder*>(Charls_jpegls_encoder_create()), Charls_jpegls_encoder_destroy);
        charls_frame_info frame{f.width, f.height, int32_t(f.stored), int32_t(f.samples)};
        if (!handle || Charls_jpegls_encoder_set_frame_info(handle.get(), &frame)
            || Charls_jpegls_encoder_set_near_lossless(handle.get(), syntax == 81 ? 3 : 0)
            || Charls_jpegls_encoder_set_interleave_mode(handle.get(), static_cast<charls_interleave_mode>(f.samples == 1 ? 0 : 2))
            || Charls_jpegls_encoder_set_destination_buffer(handle.get(), output, capacity)
            || Charls_jpegls_encoder_encode_from_buffer(handle.get(), input, input_size, 0)
            || Charls_jpegls_encoder_get_bytes_written(handle.get(), &bytes)) return 0;
    } else {
        auto handle = std::unique_ptr<charls_jpegls_decoder, decltype(&Charls_jpegls_decoder_destroy)>(
            static_cast<charls_jpegls_decoder*>(Charls_jpegls_decoder_create()), Charls_jpegls_decoder_destroy);
        if (!handle || Charls_jpegls_decoder_set_source_buffer(handle.get(), input, input_size)
            || Charls_jpegls_decoder_read_header(handle.get())
            || Charls_jpegls_decoder_get_destination_size(handle.get(), 0, &bytes)
            || bytes > capacity
            || Charls_jpegls_decoder_decode_to_buffer(handle.get(), output, capacity, 0)) return 0;
    }
    return bytes;
}

static size_t benchmark_frame(
    const Frame* frame, unsigned syntax, unsigned encode, const uint8_t* input,
    size_t input_size, uint8_t* output, size_t capacity) {
    if (!frame || !frame->width || !frame->height || (frame->samples != 1 && frame->samples != 3)
        || (frame->storage != 1 && frame->storage != 2) || !frame->stored
        || frame->stored > frame->storage * 8) return 0;
    switch (syntax) {
    case 50: case 51: case 57: case 70:
        return jpeg(*frame, syntax, encode != 0, input, input_size, output, capacity);
    case 80: case 81:
        return jpeg_ls(*frame, syntax, encode != 0, input, input_size, output, capacity);
    case 90: case 91:
        return openjpeg(*frame, syntax, encode != 0, input, input_size, output, capacity);
    case 201: case 202: case 203:
        if (encode) {
            Frameinfo info{};
            info.width = uint16_t(frame->width);
            info.height = uint16_t(frame->height);
            info.bitsPerSample = uint8_t(frame->stored);
            info.componentCount = uint8_t(frame->samples);
            info.isSigned = frame->is_signed != 0;
            info.isUsingColorTransform = frame->rgb != 0;
            info.isReversible = syntax != 203;
            Htj2k_outdata encoded{output, 0};
            // -1 keeps OpenJPH's own progression default (RPCL), which is what
            // the HTJ2K profiles encode; only RPCL itself has to be requested.
            const auto result = InvokeHTJ2KEncodeFrame(&encoded, input, input_size, &info,
                syntax == 202 ? 2 : -1, capacity, frame->storage, 0, 0);
            return result == Success ? encoded.size_outbuffer : 0;
        } else {
            Decoded_outdata decoded{output, 0};
            InvokeHTJ2KDecodeFrame(&decoded, input, input_size, capacity, frame->storage,
                frame->stored, int(frame->is_signed), frame->samples);
            return decoded.size_outbuffer;
        }
    default:
        return 0;
    }
}

struct Measurement {
    double median_ms;
    std::vector<uint8_t> output;
};

static Measurement measure(const Frame& frame, unsigned syntax, bool encode, unsigned runs,
                           const std::vector<uint8_t>& input) {
    if (runs == 0 || runs > 100000 || frame.width > 65535 || frame.height > 65535
        || frame.samples > 3 || frame.storage > 2
        || size_t(frame.width) * frame.height * frame.samples * frame.storage > 256 * 1024 * 1024) {
        throw std::runtime_error("run count or frame layout out of range");
    }
    const auto raw_size = size_t(frame.width) * frame.height * frame.samples * frame.storage;
    if (encode && input.size() != raw_size) throw std::runtime_error("incorrect native frame length");
    std::vector<uint8_t> output(encode ? raw_size * 8 + 65536 : raw_size);
    const auto operation = [&] {
        return benchmark_frame(&frame, syntax, encode, input.data(), input.size(),
            output.data(), output.size());
    };
    const auto length = operation();
    if (!length || length > output.size()) throw std::runtime_error("native codec failed");
    std::vector<double> timings;
    timings.reserve(runs);
    for (unsigned i = 0; i < runs; ++i) {
        const auto start = std::chrono::steady_clock::now();
        const auto size = operation();
        const auto stop = std::chrono::steady_clock::now();
        if (size != length) throw std::runtime_error("native codec returned a different length");
        timings.push_back(std::chrono::duration<double, std::milli>(stop - start).count());
    }
    std::sort(timings.begin(), timings.end());
    output.resize(length);
    return {(timings[(runs - 1) / 2] + timings[runs / 2]) / 2, std::move(output)};
}

static void serve() {
    _setmode(_fileno(stdin), _O_BINARY);
    _setmode(_fileno(stdout), _O_BINARY);
    std::cin.tie(nullptr);
    uint32_t request[11];
    while (std::cin.read(reinterpret_cast<char*>(request), sizeof(request))) {
        const auto size = request[10];
        if (size > 256 * 1024 * 1024) throw std::runtime_error("input frame exceeds pipe limit");
        std::vector<uint8_t> input(size);
        if (!std::cin.read(reinterpret_cast<char*>(input.data()), size)) {
            throw std::runtime_error("incomplete input frame");
        }
        const Frame frame{request[3], request[4], request[5], request[6], request[7], request[8], request[9]};
        Measurement result{};
        try {
            result = measure(frame, request[0], request[1] != 0, request[2], input);
        } catch (const std::exception& error) {
            std::cerr << error.what() << '\n';
        }
        const auto length = static_cast<uint32_t>(result.output.size());
        std::cout.write(reinterpret_cast<const char*>(&length), sizeof(length));
        std::cout.write(reinterpret_cast<const char*>(&result.median_ms), sizeof(result.median_ms));
        if (length) std::cout.write(reinterpret_cast<const char*>(result.output.data()), length);
        std::cout.flush();
        if (!std::cout) throw std::runtime_error("cannot write response");
    }
    if (std::cin.gcount()) throw std::runtime_error("incomplete benchmark request");
}

int main(int argc, char** argv) try {
    if (argc == 2 && std::strcmp(argv[1], "serve") == 0) {
        serve();
        return 0;
    }
    if (argc != 13) {
        throw std::runtime_error("usage: INPUT OUTPUT SYNTAX encode|decode RUNS WIDTH HEIGHT STORED STORAGE SAMPLES SIGNED RGB");
    }
    std::ifstream file(argv[1], std::ios::binary);
    if (!file) throw std::runtime_error("cannot open frame input");
    const std::vector<uint8_t> input((std::istreambuf_iterator<char>(file)), {});
    const auto number = [&](int i) { return static_cast<unsigned>(std::stoul(argv[i])); };
    const Frame frame{number(6), number(7), number(8), number(9), number(10), number(11), number(12)};
    const bool encode = std::strcmp(argv[4], "encode") == 0;
    if (!encode && std::strcmp(argv[4], "decode") != 0)
        throw std::runtime_error("expected encode or decode");
    const auto output = measure(frame, number(3), encode, number(5), input);
    std::ofstream result(argv[2], std::ios::binary);
    result.write(reinterpret_cast<const char*>(output.output.data()), output.output.size());
    if (!result) throw std::runtime_error("cannot write frame output");
    std::cout << std::fixed << std::setprecision(6)
              << output.median_ms << '\n';
    return 0;
} catch (const std::exception& error) {
    std::cerr << error.what() << '\n';
    return 1;
}
