# Reference Codec Adjustments

The performance comparison in
[codec-performance-validation.md](codec-performance-validation.md) measures the
pure-Go codecs against fo-dicom.Codecs. This document records the local
adjustments made to that reference build, why they were needed, how to
reproduce them, and how to align encoded-stream metadata so payload comparisons
are meaningful. The changes are local only and are not part of this module.

Two reference builds exist and must not be confused:

- The committed interoperability bundles under `test-data/htj2k/interop-v1/`
  are generated from the released fo-dicom.Codecs NuGet package by
  `tools/fo-dicom-reference-generator/`; they do not use the patched checkout.
- The developer benchmark harness under `.cache/benchcmp/` P/Invokes the
  patched native `Dicom.Native.dll` described here.

The JPEG 2000 and HTJ2K codec architecture is owned by
[jpeg2000-openjph-alignment.md](jpeg2000-openjph-alignment.md); this document
only records the benchmark reference adjustments.

## 1. Why the Reference Is Patched

The reference HTJ2K path could not be compared fairly with the Go encoder:

- The native encoder sized its output from the source length and treated a
  codestream larger than the source as a failure. Large or poorly compressible
  frames failed or produced padded output instead of growing the buffer.
- It passed `BitsAllocated` as the sample precision, ignored the high-bit
  shift, and assumed interleaved samples. 12-bit data stored in 16-bit words
  was encoded at 16-bit precision, planar input was read incorrectly, and
  signed samples crossed the sign boundary.
- The decoder assumed `BitsAllocated` precision and a single component layout
  and could not be constrained by the destination buffer.

The patch replaces the encode and decode stream functions with capacity-aware,
layout-validating implementations and adds explicit per-frame entry points that
receive the real sample layout. The legacy entry points remain and are adapted,
so existing callers keep working.

## 2. Baseline and Contents

- Repository: <https://github.com/fo-dicom/fo-dicom.Codecs>
- Base commit: `d026cec` (`prepare new patch release`, 2026-11-16)
- Patched files:
  - `Codec/DicomHtJpeg2000Codec.cs`
  - `Native/Common/OpenJPH/interface/ojph_interface.cpp`
  - `Native/Common/OpenJPH/interface/ojph_interface.h`
  - `Native/Dicom.Imaging.Codec.HtJpeg2000.cpp`
- Added test (untracked in the reference checkout):
  `Tests/Unit/HtJpeg2000SampleUnitTest.cs`
- Patch size: 4 files, +160/-206 lines. Patch SHA-256: `62722ef6d5589522dc928c97a9e79848ab46058a98422e3bb30737457360a2fa`.

The benchmark harness consumes the native build from
`Native/Windows64/build_x64/bin/x64/Release/Dicom.Native/Dicom.Native.dll`
(see `.cache/benchcmp/csharp/BenchCmp.csproj`). Rebuild that DLL after applying
the patch and check its timestamp before recording a baseline.

## 3. What the Patch Changes

### Native encoder (`ojph_interface.cpp`)

- Reads each sample through `storageBytes` (1 or 2), applies the high-bit
  `shift`, masks to `precision` (BitsStored), sign-extends signed samples, and
  honors the planar flag.
- Reports the produced codestream size in `size_outbuffer` and succeeds only
  when it fits the caller buffer with `capacity`; the caller can retry with the
  reported size.
- Validates precision (1..16), storage width, component count (1 or 3), and
  that the source length covers the described frame.
- Removes the old `if (encoder.getBuffer().size() < sourceLength)` acceptance
  test, which turned a larger codestream into a failure and encouraged
  oversized output buffers.

### Native decoder (`ojph_interface.cpp`)

- Takes `capacity`, `storageBytes`, `stored`, the expected sign, and the
  expected component count.
- Rejects streams whose SIZ header disagrees with the destination layout
  instead of silently truncating.
- Writes interleaved samples at the destination storage width, clips to the
  stored range, and reports the exact decoded size.

### Entry points (`Dicom.Imaging.Codec.HtJpeg2000.cpp`)

- `InvokeHTJ2KEncode` and `InvokeHTJ2KDecode` remain for existing callers and
  are adapted to the new stream functions.
- New `InvokeHTJ2KEncodeFrame` / `InvokeHTJ2KDecodeFrame` expose capacity,
  storage width, shift, planar layout, stored bits, sign, and component count.
- Exceptions are converted to `EncodeStatus::Failed` with a zero size.

### Managed codec (`DicomHtJpeg2000Codec.cs`)

- Encode passes `BitsStored` as precision, the high-bit shift, the storage
  width, and the planar flag; retries with a larger pooled buffer when the
  reported size exceeds the current one.
- Encode sets `PhotometricInterpretation` to `YbrRct`/`YbrIct` when the color
  transform ran and sets `HighBit` to `BitsStored - 1`.
- Decode uses the frame API with the destination layout, rejects incompatible
  streams, converts `YbrFull` to RGB when needed, sets interleaved planar RGB
  metadata, and sets `HighBit`.
- Rejects invalid input layouts before calling the native code.

### Added test

`Tests/Unit/HtJpeg2000SampleUnitTest.cs` checks that the SIZ precision equals
`BitsStored` and that lossless round-trips restore the source for 8/8, 16/12,
and 16/8 signed and unsigned data.

## 4. How to Apply

```powershell
git clone https://github.com/fo-dicom/fo-dicom.Codecs <fo-dicom-checkout>
git -C <fo-dicom-checkout> checkout d026cec

# Save Appendix A as htj2k-reference.patch, then:
git -C <fo-dicom-checkout> apply .\htj2k-reference.patch
git -C <fo-dicom-checkout> status --short
```

Replace `<fo-dicom-checkout>` with the directory where you cloned the
reference. Any location works; the paths below are relative to that checkout.

Rebuild the native library and the managed project from the patched tree. The
harness path expects the x64 Release native output:

```powershell
# Native build output consumed by the benchmark:
# Native\Windows64\build_x64\bin\x64\Release\Dicom.Native\Dicom.Native.dll
dumpbin /exports <that dll> | Select-String 'InvokeHTJ2K|Opj_|Charls_'
```

The current build exports `InvokeHTJ2KEncode`, `InvokeHTJ2KEncodeFrame`,
`InvokeHTJ2KDecode`, `InvokeHTJ2KDecodeFrame`, and the `Opj_*` / `Charls_*`
entry points. Exports of the fo-dicom wrappers such as `JpegLSEncode` depend on
which native projects the local CMake configuration builds; confirm the exports
the harness needs before starting the JPEG or JPEG-LS family.

## 5. Using the Patched Reference in DICOM

- DLL only: replace `Dicom.Native.dll` in the application output or RID folder
  with the patched build. The fo-dicom.Codecs managed wrappers call the same
  entry points, so HTJ2K encode and decode use the fixed code.
- Managed and native: rebuild `FellowOakDicom.Imaging.NativeCodec.dll` from the
  patched tree as well if the application should pick up the buffer-retry path
  and the metadata updates (`YbrRct`/`YbrIct`, `HighBit`).
- In DICOM terms, the fix makes the encapsulated HTJ2K codestream's SIZ
  precision equal to `BitsStored` and the decoded Pixel Data equal to the
  stored sample values. 12-bit data in 16-bit words no longer decodes at 16-bit
  precision, planar input is read correctly, and signed samples no longer wrap.
- The benchmark harness calls the legacy entry points directly, so only the
  native DLL is needed there.

## 6. COM (Comment) Marker Alignment

JPEG 2000 and HTJ2K codestreams may carry a `COM` marker (`0xFF64`) in the main
header. The Go encoders write one unconditionally, with their own default text:

| Family | Reference COM text | Go default COM text | Match |
| --- | --- | --- | --- |
| JPEG 2000 | `Created by OpenJPEG version 2.5.4` | `go-dicom-codecs <version>` | no (set it to the reference text) |
| HTJ2K | `OpenJPH Ver 0.32.0.` | `go-dicom-codecs <version>` | no (set it to the reference text) |
| JPEG (libjpeg-turbo) | no COM (JFIF APP0 only) | no COM | n/a |
| JPEG-LS (CharLS) | no COM with default options | no COM | n/a |

The default is `openjpeg.DefaultComment` / `openjph.DefaultComment`
(`go-dicom-codecs <version>`), so the Go output identifies itself rather than
copying an upstream version string. `<version>` comes from the module version
recorded in the build (`internal/version`, via `debug.ReadBuildInfo`): for
example `go-dicom-codecs v1.0.1` when used as a module dependency, or
`go-dicom-codecs devel` for a working-tree build. The reference text comes from
the bundled native library and changes when that library is updated, so read it
from the frozen reference codestream rather than assuming it.

The CI and release workflows inject the version explicitly
(`-ldflags "-X .../internal/version.buildVersion=<tag>"`), so release builds do
not depend on the toolchain's build info. The committed classic byte baselines
pin `Comment` to a fixed text, so the frozen fixtures do not change with the
build version.

Tests can set the comment to the reference text without changing the default:

- `openjpeg.EncodeParams.Comment` and `openjph.EncodeParams.Comment` override
  the text written by `writeVersionCOM`.
- The high-level parameter sets expose the same field (`Comment`, also
  settable through `SetParameter("comment", ...)` or `WithComment`), so the
  DICOM codec path carries it through.
- The benchmark harness reads `BENCH_COMMENT` on the Go side; set it to the
  reference text for the family being compared.

Effect: the codestreams differ by the COM text, not by image data. Decoders
ignore `COM`, so decoded pixels and cross-decode checks are unaffected.
Byte-for-byte codestream comparisons must either:

1. set `Comment` / `BENCH_COMMENT` to the reference text, or
2. strip `COM` marker segments from both codestreams before comparing and
   record that normalization in the result.

The same rule applies to any other implementation under comparison: use the
reference text so the streams are identical, or normalize the comment out.
Do not fail a family on a COM difference alone.

Reading the reference comment (Python):

```python
import sys

data = open(sys.argv[1], "rb").read()
i = 0
while True:
    i = data.find(b"\xff\x64", i)
    if i < 0:
        break
    length = int.from_bytes(data[i + 2:i + 4], "big")
    print(length, data[i + 6:i + 2 + length])
    i += 2
```

For JPEG (JPEG-LS included) the segment is `0xFFFE` with a two-byte length and
plain text; CharLS writes `charls X.Y.Z` (with a trailing NUL) when the
`include_version_number` option is enabled. The default CharLS options do not
enable it, and the Go JPEG-LS encoder writes no comment, so both sides agree.
Confirm against the frozen stream when the JPEG-LS family starts.

## Appendix A: Full Patch

```diff
diff --git a/Codec/DicomHtJpeg2000Codec.cs b/Codec/DicomHtJpeg2000Codec.cs
index e93e100..5b91580 100644
--- a/Codec/DicomHtJpeg2000Codec.cs
+++ b/Codec/DicomHtJpeg2000Codec.cs
@@ -108,6 +108,15 @@ namespace FellowOakDicom.Imaging.NativeCodec
 
     public abstract class DicomHtJpeg2000NativeCodec : DicomHtJpeg2000Codec
     {
+        [DllImport("Dicom.Native", EntryPoint = "InvokeHTJ2KEncodeFrame")]
+        private static extern unsafe EncodeStatus EncodeFrame(ref Htj2k_outdata output, byte* source,
+            ulong length, ref Frameinfo info, OPJ_PROG_ORDER order, ulong capacity, uint storageBytes,
+            uint shift, uint planar);
+
+        [DllImport("Dicom.Native", EntryPoint = "InvokeHTJ2KDecodeFrame")]
+        private static extern unsafe void DecodeFrame(ref Raw_outdata output, byte* source,
+            ulong length, ulong capacity, uint storageBytes, uint stored, int signed, uint components);
+
         // Encode HTJ2K for win_x64
         [DllImport("Dicom.Native.dll", CharSet = CharSet.Unicode, CallingConvention = CallingConvention.StdCall, EntryPoint = "InvokeHTJ2KEncode")]
         public static extern unsafe EncodeStatus InvokeHTJ2KEncode_win(ref Htj2k_outdata j2c_outinfo, byte* source, ulong sourceLength, ref Frameinfo frameinfo, OPJ_PROG_ORDER progressionOrder = OPJ_PROG_ORDER.PROG_UNKNOWN);
@@ -196,6 +205,16 @@ namespace FellowOakDicom.Imaging.NativeCodec
                             "Use a lossless transfer syntax or convert the pixel data to RGB before encoding.");
                 }
 
+                if (oldPixelData.SamplesPerPixel > 1 || oldPixelData.PhotometricInterpretation == PhotometricInterpretation.PaletteColor)
+                {
+                    if (oldPixelData.PixelRepresentation == PixelRepresentation.Signed)
+                        throw new DicomCodecException("HTJ2K color and palette encoding requires unsigned pixels.");
+                }
+                if ((oldPixelData.BitsAllocated != 8 && oldPixelData.BitsAllocated != 16) ||
+                    oldPixelData.BitsStored == 0 || oldPixelData.HighBit >= oldPixelData.BitsAllocated ||
+                    oldPixelData.HighBit + 1 < oldPixelData.BitsStored)
+                    throw new DicomCodecException("Invalid HTJ2K input sample layout.");
+
                 DicomHtJpeg2000Params jparams = (DicomHtJpeg2000Params)parameters;
 
                 if (jparams == null)
@@ -229,7 +248,7 @@ namespace FellowOakDicom.Imaging.NativeCodec
                     {
                         width = oldPixelData.Width,
                         height = oldPixelData.Height,
-                        bitsPerSample = (byte)oldPixelData.BitsAllocated,
+                        bitsPerSample = (byte)oldPixelData.BitsStored,
                         componentCount = (byte)oldPixelData.SamplesPerPixel,
                         isSigned = oldPixelData.PixelRepresentation == PixelRepresentation.Signed,
                         isUsingColorTransform = oldPixelData.SamplesPerPixel > 1
@@ -251,23 +270,26 @@ namespace FellowOakDicom.Imaging.NativeCodec
                     {   
                         Htj2k_outdata j2c_outinfo;
 
-                        fixed (byte * pjpegHT2KData = jpegHT2KData)
                         {
-                            j2c_outinfo = new Htj2k_outdata
-                            {
-                                buffer = pjpegHT2KData
-                            };
-
-                            EncodeStatus status = EncodeStatus.Unknown;
-
-                            if (Platform.Current.Equals(Platform.Type.win_x64) || Platform.Current.Equals(Platform.Type.win_arm64))
-                                status = InvokeHTJ2KEncode_win(ref j2c_outinfo, (byte*)frameArray.Pointer, (ulong)frameData.Data.Length, ref frameinfo, progressionOrder);
-                            else
-                                status = InvokeHTJ2KEncode(ref j2c_outinfo, (byte*)frameArray.Pointer, (ulong)frameData.Data.Length, ref frameinfo, progressionOrder);
-
-                            if (!status.Equals(EncodeStatus.Success))
+                            var planar = oldPixelData.SamplesPerPixel > 1 && oldPixelData.PlanarConfiguration == PlanarConfiguration.Planar;
+                            var shift = (uint)(oldPixelData.HighBit + 1 - oldPixelData.BitsStored);
+                            while (true)
                             {
-                                throw new DicomCodecException("Error in HTJ2K encode stream => output buffer data has an incorrect size");
+                                EncodeStatus status;
+                                fixed (byte* output = jpegHT2KData)
+                                {
+                                    j2c_outinfo = new Htj2k_outdata { buffer = output };
+                                    status = EncodeFrame(ref j2c_outinfo, (byte*)frameArray.Pointer, (ulong)frameArray.Count,
+                                        ref frameinfo, progressionOrder, (ulong)jpegHT2KData.Length,
+                                        (uint)oldPixelData.BytesAllocated, shift, planar ? 1u : 0u);
+                                }
+
+                                if (status == EncodeStatus.Success) break;
+                                if (j2c_outinfo.size_outbuffer <= (ulong)jpegHT2KData.Length || j2c_outinfo.size_outbuffer > int.MaxValue)
+                                    throw new DicomCodecException("HTJ2K encoding failed.");
+                                var larger = pool.Rent((int)j2c_outinfo.size_outbuffer);
+                                pool.Return(jpegHT2KData);
+                                jpegHT2KData = larger;
                             }
 
                             // The pooled array is returned to the pool in the finally block below, so it
@@ -292,6 +314,13 @@ namespace FellowOakDicom.Imaging.NativeCodec
                             if (oldPixelData.NumberOfFrames == 1)
                                 buffer = EvenLengthBuffer.Create(buffer);
 
+                            if (frameinfo.isUsingColorTransform)
+                            {
+                                newPixelData.PhotometricInterpretation = frameinfo.isReversible
+                                    ? PhotometricInterpretation.YbrRct : PhotometricInterpretation.YbrIct;
+                                newPixelData.PlanarConfiguration = PlanarConfiguration.Interleaved;
+                            }
+                            newPixelData.HighBit = (ushort)(newPixelData.BitsStored - 1);
                             newPixelData.AddFrame(buffer);
                         }
                     }
@@ -333,15 +362,6 @@ namespace FellowOakDicom.Imaging.NativeCodec
                 {
                     IByteBuffer htjpeg2kData = oldPixelData.GetFrame(frame);
 
-                    //Converting photmetricinterpretation YbrFull or YbrFull422 to RGB
-                    if (oldPixelData.PhotometricInterpretation == PhotometricInterpretation.YbrFull)
-                    {
-                        htjpeg2kData = PixelDataConverter.YbrFullToRgb(htjpeg2kData);
-                    }
-                    else if (oldPixelData.PhotometricInterpretation == PhotometricInterpretation.YbrFull422)
-                    {
-                        htjpeg2kData = PixelDataConverter.YbrFull422ToRgb(htjpeg2kData, oldPixelData.Width);
-                    }
 
                     PinnedByteArray htjpeg2kArray = new PinnedByteArray(htjpeg2kData.Data);
 
@@ -374,10 +394,11 @@ namespace FellowOakDicom.Imaging.NativeCodec
                                     buffer = prawdata
                                 };
 
-                                if (Platform.Current.Equals(Platform.Type.win_x64) || Platform.Current.Equals(Platform.Type.win_arm64))
-                                    InvokeHTJ2KDecode_win(ref raw_Outdata, (byte*)htjpeg2kArray.Pointer, (ulong)htjpeg2kArray.Count);
-                                else
-                                    InvokeHTJ2KDecode(ref raw_Outdata, (byte*)htjpeg2kArray.Pointer, (ulong)htjpeg2kArray.Count); ;
+                                DecodeFrame(ref raw_Outdata, (byte*)htjpeg2kArray.Pointer, (ulong)htjpeg2kArray.Count,
+                                    (ulong)frameData.Length, (uint)newPixelData.BytesAllocated, newPixelData.BitsStored,
+                                    (int)newPixelData.PixelRepresentation, newPixelData.SamplesPerPixel);
+                                if (raw_Outdata.size_outbuffer == 0)
+                                    throw new DicomCodecException("HTJ2K stream is incompatible with the destination pixel layout.");
 
                                 // Same reason as in Encode: copy out of the pooled array before it goes
                                 // back to the pool, and at the exact decoded size instead of the pool
@@ -394,6 +415,14 @@ namespace FellowOakDicom.Imaging.NativeCodec
                                 if (oldPixelData.NumberOfFrames == 1)
                                     buffer = EvenLengthBuffer.Create(buffer);
 
+                                if (newPixelData.SamplesPerPixel == 3)
+                                {
+                                    if (oldPixelData.PhotometricInterpretation == PhotometricInterpretation.YbrFull)
+                                        buffer = PixelDataConverter.YbrFullToRgb(buffer);
+                                    newPixelData.PhotometricInterpretation = PhotometricInterpretation.Rgb;
+                                    newPixelData.PlanarConfiguration = PlanarConfiguration.Interleaved;
+                                }
+                                newPixelData.HighBit = (ushort)(newPixelData.BitsStored - 1);
                                 newPixelData.AddFrame(buffer);
                             }
                         }
@@ -460,4 +489,4 @@ namespace FellowOakDicom.Imaging.NativeCodec
             }
         }
     }
-}
\ No newline at end of file
+}
diff --git a/Native/Common/OpenJPH/interface/ojph_interface.cpp b/Native/Common/OpenJPH/interface/ojph_interface.cpp
index 5efa01d..c5721ee 100644
--- a/Native/Common/OpenJPH/interface/ojph_interface.cpp
+++ b/Native/Common/OpenJPH/interface/ojph_interface.cpp
@@ -11,8 +11,14 @@
 using namespace ojph;
 using namespace std;
 
-EncodeStatus HTJpeg2000EncodeStream(Htj2k_outdata *j2c_outinfo, const unsigned char *source, size_t sourceLength, const struct Frameinfo *finfo, ojph::PROGRESSION_ORDER progression_order)
+EncodeStatus HTJpeg2000EncodeStream(Htj2k_outdata *j2c_outinfo, const unsigned char *source, size_t sourceLength, const Frameinfo *finfo, ojph::PROGRESSION_ORDER progression_order, size_t capacity, unsigned storageBytes, unsigned shift, bool planar)
 {
+    const unsigned precision = finfo->bitsPerSample;
+    if (precision == 0 || precision > 16 || storageBytes < 1 || storageBytes > 2 ||
+        precision + shift > 8 * storageBytes || !finfo->width || !finfo->height ||
+        (finfo->componentCount != 1 && finfo->componentCount != 3) ||
+        size_t(finfo->width) * finfo->height * finfo->componentCount * storageBytes > sourceLength)
+        return EncodeStatus::Failed;
     size_t decompositions_ = 5;
     bool request_tlm_marker_ = true;
     bool set_tilepart_divisions_at_components_ = false;
@@ -95,58 +101,38 @@ EncodeStatus HTJpeg2000EncodeStream(Htj2k_outdata *j2c_outinfo, const unsigned c
     codestream.write_headers(&encoder);
 
     // Encode the image
-    const ui8 bytesPerPixel = finfo->bitsPerSample / 8;
     ui32 next_comp;
-    line_buf *cur_line = codestream.exchange(NULL, next_comp);
-
-    siz = codestream.access_siz();
-    ui32 height = siz.get_image_extent().y - siz.get_image_offset().y;
-
-    for (size_t y = 0; y < height; y++)
+    line_buf *line = codestream.exchange(NULL, next_comp);
+    const size_t width = finfo->width;
+    const size_t height = finfo->height;
+    const size_t components = finfo->componentCount;
+    const unsigned mask = (1u << precision) - 1;
+    const int sign = finfo->isSigned ? 1 << (precision - 1) : 0;
+    std::vector<size_t> rows(components, 0);
+    for (size_t n = 0; n < height * components; ++n)
     {
-        for (size_t c = 0; c < siz.get_num_components(); c++)
+        const size_t c = next_comp;
+        const size_t row = rows[c]++;
+        const size_t stride = planar ? 1 : components;
+        const size_t start = planar ? (c * height + row) * width : row * width * components + c;
+        const unsigned char *input = source + start * storageBytes;
+        for (size_t x = 0; x < width; ++x)
         {
-            int *dp = cur_line->i32;
-
-            if (finfo->bitsPerSample <= 8)
-            {
-                uint8_t *pIn = (uint8_t *)(source + (y * finfo->width * bytesPerPixel * siz.get_num_components()) + c);
-                for (size_t x = 0; x < finfo->width; x++)
-                {
-                    *dp++ = *pIn;
-                    pIn += siz.get_num_components();
-                }
-            }
-            else
-            {
-                if (finfo->isSigned)
-                {
-                    int16_t *pIn = (int16_t *)(source + (y * finfo->width * bytesPerPixel));
-                    for (size_t x = 0; x < finfo->width; x++)
-                    {
-                        *dp++ = *pIn++;
-                    }
-                }
-                else
-                {
-                    uint16_t *pIn = (uint16_t *)(source + (y * finfo->width * bytesPerPixel));
-                    for (size_t x = 0; x < finfo->width; x++)
-                    {
-                        *dp++ = *pIn++;
-                    }
-                }
-            }
-
-            cur_line = codestream.exchange(cur_line, next_comp);
+            const unsigned char *p = input + x * stride * storageBytes;
+            const unsigned word = storageBytes == 1 ? p[0] : p[0] | (unsigned(p[1]) << 8);
+            const int value = int((word >> shift) & mask);
+            line->i32[x] = (value ^ sign) - sign;
         }
+        line = codestream.exchange(line, next_comp);
     }
 
     codestream.flush();
     EncodeStatus status;
 
-    if (encoder.getBuffer().size() < sourceLength)
+    j2c_outinfo->size_outbuffer = encoder.getBuffer().size();
+    if (j2c_outinfo->size_outbuffer <= capacity)
     {
-        j2c_outinfo->size_outbuffer = encoder.getBuffer().size();
+        // The caller owns the output buffer and can retry at the reported size.
         memcpy(j2c_outinfo->j2c_buffer, encoder.getBuffer().data(), sizeof(unsigned char) * j2c_outinfo->size_outbuffer);
         status = EncodeStatus::Success;
     }
@@ -162,7 +148,7 @@ EncodeStatus HTJpeg2000EncodeStream(Htj2k_outdata *j2c_outinfo, const unsigned c
     return status;
 }
 
-void HTJpeg2000DecodeStream(Decoded_outdata *raw_outinfo, const unsigned char *source, size_t sourceLength)
+void HTJpeg2000DecodeStream(Decoded_outdata *raw_outinfo, const unsigned char *source, size_t sourceLength, size_t capacity, unsigned storageBytes, unsigned stored, int expectedSign, unsigned expectedComponents)
 {
     ojph::codestream codestream;
     ojph::mem_infile mem_file;
@@ -175,146 +161,61 @@ void HTJpeg2000DecodeStream(Decoded_outdata *raw_outinfo, const unsigned char *s
     // getting and setting decoding parameters
     Frameinfo frameInfo;
     param_siz siz = codestream.access_siz();
-    frameInfo.width = siz.get_image_extent().x - siz.get_image_offset().x;
+    raw_outinfo->size_outbuffer = 0;
+    const auto extent = siz.get_image_extent();
+    const auto origin = siz.get_image_offset();
+    if (extent.x <= origin.x || extent.y <= origin.y || extent.x - origin.x > 65535 ||
+        extent.y - origin.y > 65535 || (siz.get_num_components() != 1 && siz.get_num_components() != 3))
+        return;
+    frameInfo.width = extent.x - origin.x;
     frameInfo.height = siz.get_image_extent().y - siz.get_image_offset().y;
     frameInfo.componentCount = siz.get_num_components();
     frameInfo.bitsPerSample = siz.get_bit_depth(0);
     frameInfo.isSigned = siz.is_signed(0);
 
-    Ipoint imageOffset;
-    imageOffset.x = siz.get_image_offset().x;
-    imageOffset.y = siz.get_image_offset().y;
-
-    Isize tileSize;
-    tileSize.width = siz.get_tile_size().w;
-    tileSize.height = siz.get_tile_size().h;
-
-    Ipoint tileOffset;
-    tileOffset.x = siz.get_tile_offset().x;
-    tileOffset.y = siz.get_tile_offset().y;
-
-    param_cod cod = codestream.access_cod();
-    size_t numDecompositions = cod.get_num_decompositions();
-    bool isReversible = cod.is_reversible();
-    int progressionOrder = cod.get_progression_order();
-
-    Isize blockDimensions;
-    blockDimensions.width = cod.get_block_dims().w;
-    blockDimensions.height = cod.get_block_dims().h;
-
-    int numLayers_ = cod.get_num_layers();
-    frameInfo.isUsingColorTransform = cod.is_using_color_transform();
-
-    // calculate the resolution at the requested decomposition level and allocate destination buffer
-    int decompositionLevel = 0;
-    Isize sizeAtDecompositionLevel(frameInfo.width, frameInfo.height);
-
-    const size_t bytesPerPixel = (frameInfo.bitsPerSample + 8 - 1) / 8;
-    const size_t destinationSize = sizeAtDecompositionLevel.width * sizeAtDecompositionLevel.height * frameInfo.componentCount * bytesPerPixel;
-    vector<uint8_t> decoded_buffer;
-    decoded_buffer.resize(destinationSize);
-
-    // set the level to read to and reconstruction level to the specified decompositionLevel
-    codestream.restrict_input_resolution(decompositionLevel, decompositionLevel);
-
-    if (frameInfo.componentCount == 1)
-    {
-        codestream.set_planar(true);
-    }
-    else
+    const unsigned precision = frameInfo.bitsPerSample;
+    if (!stored) stored = precision;
+    if (!storageBytes) storageBytes = (precision + 7) / 8;
+    if (!stored || stored > precision || precision > 16 ||
+        (storageBytes != 1 && storageBytes != 2) || stored > storageBytes * 8 ||
+        (expectedSign >= 0 && frameInfo.isSigned != static_cast<bool>(expectedSign)) ||
+        (expectedComponents && expectedComponents != frameInfo.componentCount))
+        return;
+
+    const size_t width = frameInfo.width;
+    const size_t height = frameInfo.height;
+    const size_t components = frameInfo.componentCount;
+    for (unsigned c = 0; c < components; ++c)
     {
-        if (frameInfo.isUsingColorTransform)
-        {
-            codestream.set_planar(false);
-        }
-        else
-        {
-            codestream.set_planar(true);
-        }
+        if (siz.get_bit_depth(c) != precision || siz.is_signed(c) != frameInfo.isSigned ||
+            siz.get_downsampling(c).x != 1 || siz.get_downsampling(c).y != 1)
+            return;
     }
+    const size_t destinationSize = width * height * components * storageBytes;
+    if (destinationSize > capacity) return;
+    const int lower = frameInfo.isSigned ? -(1 << (stored - 1)) : 0;
+    const int upper = lower + (1 << stored) - 1;
+    codestream.restrict_input_resolution(0, 0);
+    codestream.set_planar(!codestream.access_cod().is_using_color_transform());
     codestream.create();
 
-    // Extract the data line by line
-    ui32 comp_num;
-    for (uint32_t y = 0; y < sizeAtDecompositionLevel.height; y++)
+    std::vector<size_t> rows(components, 0);
+    for (size_t n = 0; n < height * components; ++n)
     {
-        size_t lineStart = y * sizeAtDecompositionLevel.width * frameInfo.componentCount * bytesPerPixel;
-        if (frameInfo.componentCount == 1)
-        {
-            line_buf *line = codestream.pull(comp_num);
-            if (frameInfo.bitsPerSample <= 8)
-            {
-                unsigned char *pOut = (unsigned char *)&(decoded_buffer)[lineStart];
-                for (size_t x = 0; x < sizeAtDecompositionLevel.width; x++)
-                {
-                    int val = line->i32[x];
-                    pOut[x] = std::max(0, std::min(val, UCHAR_MAX));
-                }
-            }
-            else
-            {
-                if (frameInfo.isSigned)
-                {
-                    short *pOut = (short *)&(decoded_buffer)[lineStart];
-                    for (size_t x = 0; x < sizeAtDecompositionLevel.width; x++)
-                    {
-                        int val = line->i32[x];
-                        pOut[x] = std::max(SHRT_MIN, std::min(val, SHRT_MAX));
-                    }
-                }
-                else
-                {
-                    unsigned short *pOut = (unsigned short *)&(decoded_buffer)[lineStart];
-                    for (size_t x = 0; x < sizeAtDecompositionLevel.width; x++)
-                    {
-                        int val = line->i32[x];
-                        pOut[x] = std::max(0, std::min(val, USHRT_MAX));
-                    }
-                }
-            }
-        }
-        else
+        ui32 c;
+        line_buf *line = codestream.pull(c);
+        const size_t start = rows[c]++ * width * components + c;
+        unsigned char *out = raw_outinfo->raw_buffer + start * storageBytes;
+        for (size_t x = 0; x < width; ++x)
         {
-            for (int c = 0; c < frameInfo.componentCount; c++)
-            {
-                line_buf *line = codestream.pull(comp_num);
-                if (frameInfo.bitsPerSample <= 8)
-                {
-                    uint8_t *pOut = &(decoded_buffer)[lineStart] + c;
-                    for (size_t x = 0; x < sizeAtDecompositionLevel.width; x++)
-                    {
-                        int val = line->i32[x];
-                        pOut[x * frameInfo.componentCount] = std::max(0, std::min(val, UCHAR_MAX));
-                    }
-                }
-                else
-                {
-                    if (frameInfo.isSigned)
-                    {
-                        short *pOut = (short *)&(decoded_buffer)[lineStart] + c;
-                        for (size_t x = 0; x < sizeAtDecompositionLevel.width; x++)
-                        {
-                            int val = line->i32[x];
-                            pOut[x * frameInfo.componentCount] = std::max(SHRT_MIN, std::min(val, SHRT_MAX));
-                        }
-                    }
-                    else
-                    {
-                        unsigned short *pOut = (unsigned short *)&(decoded_buffer)[lineStart] + c;
-                        for (size_t x = 0; x < sizeAtDecompositionLevel.width; x++)
-                        {
-                            int val = line->i32[x];
-                            pOut[x * frameInfo.componentCount] = std::max(0, std::min(val, USHRT_MAX));
-                        }
-                    }
-                }
-            }
+            const unsigned value = unsigned(std::max(lower, std::min(upper, line->i32[x])));
+            unsigned char *p = out + x * components * storageBytes;
+            p[0] = static_cast<unsigned char>(value);
+            if (storageBytes == 2) p[1] = static_cast<unsigned char>(value >> 8);
         }
     }
-
     raw_outinfo->size_outbuffer = destinationSize;
-    memcpy(raw_outinfo->raw_buffer, decoded_buffer.data(), sizeof(unsigned char) * raw_outinfo->size_outbuffer);
 
     codestream.close();
-    decoded_buffer.clear();
-}
\ No newline at end of file
+    return;
+}
diff --git a/Native/Common/OpenJPH/interface/ojph_interface.h b/Native/Common/OpenJPH/interface/ojph_interface.h
index fcef04b..8add7eb 100644
--- a/Native/Common/OpenJPH/interface/ojph_interface.h
+++ b/Native/Common/OpenJPH/interface/ojph_interface.h
@@ -85,5 +85,5 @@ enum EncodeStatus
     Unknown = -1
 };
 
-EncodeStatus HTJpeg2000EncodeStream(Htj2k_outdata* htj2k_outinfo, const unsigned char* source, size_t sourceLength, const struct Frameinfo* finfo, ojph::PROGRESSION_ORDER progression_order);
-void HTJpeg2000DecodeStream(Decoded_outdata* raw_outinfo, const unsigned char* source, size_t sourceLength);
\ No newline at end of file
+EncodeStatus HTJpeg2000EncodeStream(Htj2k_outdata* output, const unsigned char* source, size_t sourceLength, const Frameinfo* info, ojph::PROGRESSION_ORDER order, size_t capacity, unsigned storageBytes, unsigned shift, bool planar);
+void HTJpeg2000DecodeStream(Decoded_outdata* output, const unsigned char* source, size_t sourceLength, size_t capacity, unsigned storageBytes, unsigned stored, int expectedSign, unsigned expectedComponents);
diff --git a/Native/Dicom.Imaging.Codec.HtJpeg2000.cpp b/Native/Dicom.Imaging.Codec.HtJpeg2000.cpp
index 15f2371..b950ff1 100644
--- a/Native/Dicom.Imaging.Codec.HtJpeg2000.cpp
+++ b/Native/Dicom.Imaging.Codec.HtJpeg2000.cpp
@@ -30,12 +30,36 @@ extern "C" {
 
 EXPORT_OpenJPH EncodeStatus InvokeHTJ2KEncode(struct Htj2k_outdata* j2c_outinfo, const unsigned char *source, size_t sourceLength, const struct Frameinfo *finfo, ojph::PROGRESSION_ORDER progression_order)
 {
-    return HTJpeg2000EncodeStream(j2c_outinfo, source, sourceLength, finfo, progression_order);
+    return HTJpeg2000EncodeStream(j2c_outinfo, source, sourceLength, finfo, progression_order,
+        sourceLength, (finfo->bitsPerSample + 7) / 8, 0, false);
 }
 
 EXPORT_OpenJPH void InvokeHTJ2KDecode(struct Decoded_outdata* raw_outinfo, const unsigned char* source, size_t sourceLength)
 {
-    HTJpeg2000DecodeStream(raw_outinfo, source, sourceLength);
+    HTJpeg2000DecodeStream(raw_outinfo, source, sourceLength, SIZE_MAX, 0, 0, -1, 0);
+}
+
+EXPORT_OpenJPH EncodeStatus InvokeHTJ2KEncodeFrame(Htj2k_outdata* output, const unsigned char* source,
+    size_t length, const Frameinfo* info, ojph::PROGRESSION_ORDER order, size_t capacity,
+    unsigned storageBytes, unsigned shift, unsigned planar)
+{
+    output->size_outbuffer = 0;
+    try {
+        return HTJpeg2000EncodeStream(output, source, length, info, order, capacity, storageBytes, shift, planar != 0);
+    } catch (const std::exception&) {
+        return EncodeStatus::Failed;
+    }
+}
+
+EXPORT_OpenJPH void InvokeHTJ2KDecodeFrame(Decoded_outdata* output, const unsigned char* source,
+    size_t length, size_t capacity, unsigned storageBytes, unsigned stored, int isSigned, unsigned components)
+{
+    output->size_outbuffer = 0;
+    try {
+        HTJpeg2000DecodeStream(output, source, length, capacity, storageBytes, stored, isSigned, components);
+    } catch (const std::exception&) {
+        output->size_outbuffer = 0;
+    }
 }
 
 
@@ -45,4 +69,4 @@ EXPORT_OpenJPH void InvokeHTJ2KDecode(struct Decoded_outdata* raw_outinfo, const
 
 }//Codec
 }//Imaging
-}//Dicom
\ No newline at end of file
+}//Dicom

```

## Appendix B: Added Test

```csharp
using FellowOakDicom.Imaging.Codec;
using FellowOakDicom.IO.Buffer;
using Microsoft.VisualStudio.TestTools.UnitTesting;

namespace FellowOakDicom.Imaging.NativeCodec.Test
{
    [TestClass]
    public class HtJpeg2000SampleUnitTest
    {
        [TestMethod]
        [DataRow((ushort)8, (ushort)8, true)]
        [DataRow((ushort)16, (ushort)12, false)]
        [DataRow((ushort)16, (ushort)8, false)]
        public void LosslessUsesStoredPrecisionAndRestoresSamples(ushort allocated, ushort stored, bool signed)
        {
            new DicomSetupBuilder().RegisterServices(s => s.AddFellowOakDicom()
                .AddTranscoderManager<NativeTranscoderManager>()).SkipValidation().Build();
            var ds = new DicomDataset(DicomTransferSyntax.ExplicitVRLittleEndian);
            ds.AddOrUpdate(DicomTag.Rows, (ushort)128);
            ds.AddOrUpdate(DicomTag.Columns, (ushort)128);
            ds.AddOrUpdate(DicomTag.SamplesPerPixel, (ushort)1);
            ds.AddOrUpdate(DicomTag.PhotometricInterpretation, "MONOCHROME2");
            ds.AddOrUpdate(DicomTag.BitsAllocated, allocated);
            ds.AddOrUpdate(DicomTag.BitsStored, stored);
            ds.AddOrUpdate(DicomTag.HighBit, (ushort)(stored - 1));
            ds.AddOrUpdate(DicomTag.PixelRepresentation, (ushort)(signed ? 1 : 0));
            int stride = allocated / 8;
            var raw = new byte[128 * 128 * stride];
            for (int i = 0; i < 128 * 128; ++i)
            {
                int value = i & ((1 << stored) - 1);
                raw[i * stride] = (byte)value;
                if (stride == 2) raw[i * stride + 1] = (byte)(value >> 8);
            }
            DicomPixelData.Create(ds, true).AddFrame(new MemoryByteBuffer(raw));
            foreach (var syntax in new[] { DicomTransferSyntax.HTJ2KLossless, DicomTransferSyntax.HTJ2KLosslessRPCL })
            {
                var encoded = ds.Clone(syntax);
                byte header = DicomPixelData.Create(encoded).GetFrame(0).Data[42];
                Assert.AreEqual((int)stored, 1 + (header & 127));
                Assert.AreEqual(signed, (header & 128) != 0);
                var decoded = encoded.Clone(DicomTransferSyntax.ExplicitVRLittleEndian);
                CollectionAssert.AreEqual(raw, DicomPixelData.Create(decoded).GetFrame(0).Data);
            }
        }
    }
}

```
