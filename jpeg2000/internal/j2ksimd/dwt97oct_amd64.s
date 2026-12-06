//go:build amd64 && !purego

#include "textflag.h"

// Eight-lane cas0 irreversible 9/7 lifting, the YMM twin of dwt97_amd64.s.
//
// The oct block of the eight-column gather lays sample y of the eight columns
// of an oct at block[base+y*8+l], so one YMM register holds one sample of all
// eight columns and the scalar lifting step becomes one instruction group. Each
// step runs the same add, multiply, add sequence as the four-lane kernel, with
// one independent column per lane and no fused operation, so every lane keeps
// the scalar engine's single-precision rounding. The two directions and their
// coefficient order are documented in dwt97_amd64.s; the two kernels below only
// widen its L+1 layout from four to eight columns.

// func Inverse97Cas0x8(block []float32, base, height int, tmp []float32, kLow, kHigh float32)
//
// block[base+y*8+l] holds the [L | H] samples of one column of an oct. The
// kernel interleaves them, scales the even (low-pass) samples by kLow and the
// odd (high-pass) samples by kHigh, runs the inverse lifting in place on tmp,
// and leaves the interleaved reconstruction there for the caller to scatter.
TEXT ·Inverse97Cas0x8(SB), NOSPLIT, $0-72
	MOVQ block_base+0(FP), DI
	MOVQ base+24(FP), AX
	SHLQ $2, AX
	ADDQ AX, DI                  // DI = &block[base]
	MOVQ height+32(FP), R8
	MOVQ tmp_base+40(FP), SI     // SI = &tmp[0]
	MOVSS kLow+64(FP), X0
	VBROADCASTSS X0, Y0          // kLow in every lane
	MOVSS kHigh+68(FP), X1
	VBROADCASTSS X1, Y1          // kHigh in every lane

	LEAQ 1(R8), R9
	SARQ $1, R9                  // lowCount = (height + 1) >> 1
	MOVQ R8, R10
	SARQ $1, R10                 // highCount = height >> 1

	// Interleave the [L | H] input and scale it: even positions take a low-pass
	// sample times kLow, odd positions a high-pass sample times kHigh.
	MOVQ DI, R12                 // &low[0]
	MOVQ R9, BX
	SHLQ $5, BX
	LEAQ (DI)(BX*1), R13         // &high[0]
	MOVQ SI, AX                  // &out[0]
	MOVQ R10, CX
pairLoop8:
	VMOVUPS (R12), Y3
	VMULPS Y0, Y3, Y3
	VMOVUPS Y3, (AX)
	VMOVUPS (R13), Y3
	VMULPS Y1, Y3, Y3
	VMOVUPS Y3, 32(AX)
	ADDQ $32, R12
	ADDQ $32, R13
	ADDQ $64, AX
	DECQ CX
	JNZ  pairLoop8
	TESTQ $1, R8
	JZ   scaleDone8
	VMOVUPS (R12), Y3            // last low-pass sample of an odd height
	VMULPS Y0, Y3, Y3
	VMOVUPS Y3, (AX)
scaleDone8:

	// ---- evenStep(-delta) ----
	VMOVUPS ·dwt97OctInvConsts<>+0(SB), Y7
	VMOVUPS 32(SI), Y4           // out[1]
	VADDPS Y4, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (SI), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (SI)
	LEAQ 64(SI), AX              // &out[2]
	LEAQ 32(SI), R12             // &out[1]
	LEAQ 96(SI), R13             // &out[3]
	MOVQ R10, CX
	DECQ CX
	JZ   a1Tail8
a1Loop8:
	VMOVUPS (R12), Y4
	VMOVUPS (R13), Y6
	VADDPS Y6, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)
	ADDQ $64, AX
	ADDQ $64, R12
	ADDQ $64, R13
	DECQ CX
	JNZ  a1Loop8
a1Tail8:
	TESTQ $1, R8
	JZ    b1Start8
	VMOVUPS -32(AX), Y4          // mirror the last high sample
	VADDPS Y4, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)

	// ---- oddStep(-gamma) ----
b1Start8:
	VMOVUPS ·dwt97OctInvConsts<>+32(SB), Y7
	MOVQ SI, R12                 // &out[0]
	LEAQ 64(SI), R13             // &out[2]
	LEAQ 32(SI), AX              // &out[1]
	MOVQ R10, CX
	DECQ CX
	JZ   b1Last8
b1Loop8:
	VMOVUPS (R12), Y4
	VMOVUPS (R13), Y6
	VADDPS Y6, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)
	ADDQ $64, R12
	ADDQ $64, R13
	ADDQ $64, AX
	DECQ CX
	JNZ  b1Loop8
b1Last8:
	VMOVUPS (R12), Y4            // left
	VMOVUPS Y4, Y6               // mirror unless the height is odd
	TESTQ $1, R8
	JZ   b1Apply8
	VMOVUPS (R13), Y6
b1Apply8:
	VADDPS Y6, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)

	// ---- evenStep(-beta) ----
	VMOVUPS ·dwt97OctInvConsts<>+64(SB), Y7
	VMOVUPS 32(SI), Y4
	VADDPS Y4, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (SI), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (SI)
	LEAQ 64(SI), AX
	LEAQ 32(SI), R12
	LEAQ 96(SI), R13
	MOVQ R10, CX
	DECQ CX
	JZ   a2Tail8
a2Loop8:
	VMOVUPS (R12), Y4
	VMOVUPS (R13), Y6
	VADDPS Y6, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)
	ADDQ $64, AX
	ADDQ $64, R12
	ADDQ $64, R13
	DECQ CX
	JNZ  a2Loop8
a2Tail8:
	TESTQ $1, R8
	JZ    b2Start8
	VMOVUPS -32(AX), Y4
	VADDPS Y4, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)

	// ---- oddStep(-alpha) ----
b2Start8:
	VMOVUPS ·dwt97OctInvConsts<>+96(SB), Y7
	MOVQ SI, R12
	LEAQ 64(SI), R13
	LEAQ 32(SI), AX
	MOVQ R10, CX
	DECQ CX
	JZ   b2Last8
b2Loop8:
	VMOVUPS (R12), Y4
	VMOVUPS (R13), Y6
	VADDPS Y6, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)
	ADDQ $64, R12
	ADDQ $64, R13
	ADDQ $64, AX
	DECQ CX
	JNZ  b2Loop8
b2Last8:
	VMOVUPS (R12), Y4
	VMOVUPS Y4, Y6
	TESTQ $1, R8
	JZ   b2Apply8
	VMOVUPS (R13), Y6
b2Apply8:
	VADDPS Y6, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)
	VZEROUPPER
	RET

// func Forward97Cas0x8(block []float32, base, height int, out []float32)
//
// Runs the cas0 forward lifting in place on the interleaved oct, scales the
// low-pass samples by 1/K and the high-pass samples by K, then deinterleaves
// into out as [L | H] for the caller to scatter.
TEXT ·Forward97Cas0x8(SB), NOSPLIT, $0-64
	MOVQ block_base+0(FP), DI
	MOVQ base+24(FP), AX
	SHLQ $2, AX
	ADDQ AX, DI                  // DI = &block[base]
	MOVQ DI, R14                 // R14 is the working buffer
	MOVQ height+32(FP), R8
	MOVQ out_base+40(FP), SI
	LEAQ 1(R8), R9
	SARQ $1, R9                  // lowCount
	MOVQ R8, R10
	SARQ $1, R10                 // highCount == high-pass count

	// ---- oddStep(alpha) ----
	VMOVUPS ·dwt97OctFwdConsts<>+0(SB), Y7
	MOVQ R14, R12
	LEAQ 64(R14), R13
	LEAQ 32(R14), AX
	MOVQ R10, CX
	DECQ CX
	JZ   fB1Last8
fB1Loop8:
	VMOVUPS (R12), Y4
	VMOVUPS (R13), Y6
	VADDPS Y6, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)
	ADDQ $64, R12
	ADDQ $64, R13
	ADDQ $64, AX
	DECQ CX
	JNZ  fB1Loop8
fB1Last8:
	VMOVUPS (R12), Y4
	VMOVUPS Y4, Y6
	TESTQ $1, R8
	JZ   fB1Apply8
	VMOVUPS (R13), Y6
fB1Apply8:
	VADDPS Y6, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)

	// ---- evenStep(beta) ----
	VMOVUPS ·dwt97OctFwdConsts<>+32(SB), Y7
	VMOVUPS 32(R14), Y4
	VADDPS Y4, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (R14), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (R14)
	LEAQ 64(R14), AX
	LEAQ 32(R14), R12
	LEAQ 96(R14), R13
	MOVQ R10, CX
	DECQ CX
	JZ   fA1Tail8
fA1Loop8:
	VMOVUPS (R12), Y4
	VMOVUPS (R13), Y6
	VADDPS Y6, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)
	ADDQ $64, AX
	ADDQ $64, R12
	ADDQ $64, R13
	DECQ CX
	JNZ  fA1Loop8
fA1Tail8:
	TESTQ $1, R8
	JZ   fB2Start8
	VMOVUPS -32(AX), Y4
	VADDPS Y4, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)

	// ---- oddStep(gamma) ----
fB2Start8:
	VMOVUPS ·dwt97OctFwdConsts<>+64(SB), Y7
	MOVQ R14, R12
	LEAQ 64(R14), R13
	LEAQ 32(R14), AX
	MOVQ R10, CX
	DECQ CX
	JZ   fB2Last8
fB2Loop8:
	VMOVUPS (R12), Y4
	VMOVUPS (R13), Y6
	VADDPS Y6, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)
	ADDQ $64, R12
	ADDQ $64, R13
	ADDQ $64, AX
	DECQ CX
	JNZ  fB2Loop8
fB2Last8:
	VMOVUPS (R12), Y4
	VMOVUPS Y4, Y6
	TESTQ $1, R8
	JZ   fB2Apply8
	VMOVUPS (R13), Y6
fB2Apply8:
	VADDPS Y6, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)

	// ---- evenStep(delta) ----
	VMOVUPS ·dwt97OctFwdConsts<>+96(SB), Y7
	VMOVUPS 32(R14), Y4
	VADDPS Y4, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (R14), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (R14)
	LEAQ 64(R14), AX
	LEAQ 32(R14), R12
	LEAQ 96(R14), R13
	MOVQ R10, CX
	DECQ CX
	JZ   fA2Tail8
fA2Loop8:
	VMOVUPS (R12), Y4
	VMOVUPS (R13), Y6
	VADDPS Y6, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)
	ADDQ $64, AX
	ADDQ $64, R12
	ADDQ $64, R13
	DECQ CX
	JNZ  fA2Loop8
fA2Tail8:
	TESTQ $1, R8
	JZ   fScale8
	VMOVUPS -32(AX), Y4
	VADDPS Y4, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)

	// Normalization: even samples * 1/K, odd samples * K.
fScale8:
	VMOVUPS ·dwt97OctFwdConsts<>+128(SB), Y0
	VMOVUPS ·dwt97OctFwdConsts<>+160(SB), Y1
	MOVQ R14, R12
	XORQ BX, BX
	LEAQ -1(R8), R15
fScaleLoop8:
	CMPQ BX, R15
	JGE  fScaleTail8
	VMOVUPS (R12), Y3
	VMULPS Y0, Y3, Y3
	VMOVUPS Y3, (R12)
	VMOVUPS 32(R12), Y3
	VMULPS Y1, Y3, Y3
	VMOVUPS Y3, 32(R12)
	ADDQ $64, R12
	ADDQ $2, BX
	JMP  fScaleLoop8
fScaleTail8:
	CMPQ BX, R8
	JGE  fDeinterleave8
	VMOVUPS (R12), Y3
	VMULPS Y0, Y3, Y3
	VMOVUPS Y3, (R12)

	// Deinterleave to [L | H]: low-pass samples once, then high-pass samples.
fDeinterleave8:
	MOVQ R14, R12
	MOVQ SI, AX
	MOVQ R9, CX
lowLoop8:
	VMOVUPS (R12), Y3
	VMOVUPS Y3, (AX)
	ADDQ $64, R12
	ADDQ $32, AX
	DECQ CX
	JNZ  lowLoop8

	MOVQ R14, R12
	ADDQ $32, R12                // &data[1]
	MOVQ R9, BX
	SHLQ $5, BX
	LEAQ (SI)(BX*1), AX          // &out[lowCount]
	MOVQ R10, CX
highLoop8:
	VMOVUPS (R12), Y3
	VMOVUPS Y3, (AX)
	ADDQ $64, R12
	ADDQ $32, AX
	DECQ CX
	JNZ  highLoop8
	VZEROUPPER
	RET

// func GatherOctsF32(dst, src []float32, srcStride, octs, height int)
//
// dst[o*8*height+y*8+l] = src[y*srcStride+8*o+l]. Two octs are the sixteen
// contiguous columns of a 64-byte row and are unrolled, so a row is read with
// two 32-byte loads and written to its two oct blocks with two 32-byte stores.
TEXT ·GatherOctsF32(SB), NOSPLIT, $0-72
	MOVQ dst_base+0(FP), DI
	MOVQ src_base+24(FP), SI
	MOVQ srcStride+48(FP), R8
	SHLQ $2, R8
	MOVQ octs+56(FP), R9
	MOVQ height+64(FP), CX
	TESTQ CX, CX
	JLE   gatherOctsDone
	TESTQ R9, R9
	JLE   gatherOctsDone

	MOVQ CX, R10
	SHLQ $5, R10                  // bytes between oct blocks: 8*height float32
	CMPQ R9, $2
	JNE  gatherOctsRow

gatherOcts2Loop:
	VMOVUPS (SI), Y0
	VMOVUPS 32(SI), Y1
	VMOVUPS Y0, (DI)
	VMOVUPS Y1, (DI)(R10*1)
	ADDQ  R8, SI
	ADDQ  $32, DI
	DECQ  CX
	JNZ   gatherOcts2Loop
	VZEROUPPER
	RET

gatherOctsRow:
	MOVQ SI, R12                  // start of this source row
	MOVQ DI, R13                  // first oct block of this row
	MOVQ R9, R14

gatherOctsLoop:
	VMOVUPS (R12), Y0
	VMOVUPS Y0, (R13)
	ADDQ  $32, R12
	ADDQ  R10, R13
	DECQ  R14
	JNZ   gatherOctsLoop
	ADDQ  R8, SI
	ADDQ  $32, DI
	DECQ  CX
	JNZ   gatherOctsRow
	VZEROUPPER
	RET

gatherOctsDone:
	RET

// func ScatterOctsF32(dst []float32, dstStride int, src []float32, octs, height int)
//
// dst[y*dstStride+8*o+l] = src[o*8*height+y*8+l], the mirror of GatherOctsF32.
TEXT ·ScatterOctsF32(SB), NOSPLIT, $0-72
	MOVQ dst_base+0(FP), DI
	MOVQ dstStride+24(FP), R8
	SHLQ $2, R8
	MOVQ src_base+32(FP), SI
	MOVQ octs+56(FP), R9
	MOVQ height+64(FP), CX
	TESTQ CX, CX
	JLE   scatterOctsDone
	TESTQ R9, R9
	JLE   scatterOctsDone

	MOVQ CX, R10
	SHLQ $5, R10                  // bytes between oct blocks: 8*height float32
	CMPQ R9, $2
	JNE  scatterOctsRow

scatterOcts2Loop:
	VMOVUPS (SI), Y0
	VMOVUPS (SI)(R10*1), Y1
	VMOVUPS Y0, (DI)
	VMOVUPS Y1, 32(DI)
	ADDQ  R8, DI
	ADDQ  $32, SI
	DECQ  CX
	JNZ   scatterOcts2Loop
	VZEROUPPER
	RET

scatterOctsRow:
	MOVQ SI, R12                  // start of the first oct block of this row
	MOVQ DI, R13                  // start of this destination row
	MOVQ R9, R14

scatterOctsLoop:
	VMOVUPS (R12), Y0
	VMOVUPS Y0, (R13)
	ADDQ  R10, R12
	ADDQ  $32, R13
	DECQ  R14
	JNZ   scatterOctsLoop
	ADDQ  $32, SI
	ADDQ  R8, DI
	DECQ  CX
	JNZ   scatterOctsRow
	VZEROUPPER
	RET

scatterOctsDone:
	RET

// The forward lifting coefficients alpha, beta, gamma and delta broadcast to
// eight lanes, followed by 1/K and K for the normalization. They repeat the
// four-lane pool of dwt97_amd64.s.
GLOBL ·dwt97OctFwdConsts<>(SB), RODATA|NOPTR, $192
DATA ·dwt97OctFwdConsts<>+0(SB)/8, $0xbfcb0673bfcb0673    // alpha = -1.586134342
DATA ·dwt97OctFwdConsts<>+8(SB)/8, $0xbfcb0673bfcb0673
DATA ·dwt97OctFwdConsts<>+16(SB)/8, $0xbfcb0673bfcb0673
DATA ·dwt97OctFwdConsts<>+24(SB)/8, $0xbfcb0673bfcb0673
DATA ·dwt97OctFwdConsts<>+32(SB)/8, $0xbd5901aebd5901ae   // beta = -0.052980118
DATA ·dwt97OctFwdConsts<>+40(SB)/8, $0xbd5901aebd5901ae
DATA ·dwt97OctFwdConsts<>+48(SB)/8, $0xbd5901aebd5901ae
DATA ·dwt97OctFwdConsts<>+56(SB)/8, $0xbd5901aebd5901ae
DATA ·dwt97OctFwdConsts<>+64(SB)/8, $0x3f6206763f620676   // gamma = 0.882911075
DATA ·dwt97OctFwdConsts<>+72(SB)/8, $0x3f6206763f620676
DATA ·dwt97OctFwdConsts<>+80(SB)/8, $0x3f6206763f620676
DATA ·dwt97OctFwdConsts<>+88(SB)/8, $0x3f6206763f620676
DATA ·dwt97OctFwdConsts<>+96(SB)/8, $0x3ee313553ee31355   // delta = 0.443506852
DATA ·dwt97OctFwdConsts<>+104(SB)/8, $0x3ee313553ee31355
DATA ·dwt97OctFwdConsts<>+112(SB)/8, $0x3ee313553ee31355
DATA ·dwt97OctFwdConsts<>+120(SB)/8, $0x3ee313553ee31355
DATA ·dwt97OctFwdConsts<>+128(SB)/8, $0x3f5019c33f5019c3  // 1/K = 0.812893066
DATA ·dwt97OctFwdConsts<>+136(SB)/8, $0x3f5019c33f5019c3
DATA ·dwt97OctFwdConsts<>+144(SB)/8, $0x3f5019c33f5019c3
DATA ·dwt97OctFwdConsts<>+152(SB)/8, $0x3f5019c33f5019c3
DATA ·dwt97OctFwdConsts<>+160(SB)/8, $0x3f9d76583f9d7658  // K = 1.230174105
DATA ·dwt97OctFwdConsts<>+168(SB)/8, $0x3f9d76583f9d7658
DATA ·dwt97OctFwdConsts<>+176(SB)/8, $0x3f9d76583f9d7658
DATA ·dwt97OctFwdConsts<>+184(SB)/8, $0x3f9d76583f9d7658

// The inverse lifting coefficients broadcast to eight lanes, in step order:
// -delta, -gamma, -beta, -alpha. They are the four-lane pool of dwt97_amd64.s
// widened to thirty-two bytes each, so the add of a negated product keeps the
// four-lane kernel's exact rounding.
GLOBL ·dwt97OctInvConsts<>(SB), RODATA|NOPTR, $128
DATA ·dwt97OctInvConsts<>+0(SB)/8, $0xbee31355bee31355   // -delta
DATA ·dwt97OctInvConsts<>+8(SB)/8, $0xbee31355bee31355
DATA ·dwt97OctInvConsts<>+16(SB)/8, $0xbee31355bee31355
DATA ·dwt97OctInvConsts<>+24(SB)/8, $0xbee31355bee31355
DATA ·dwt97OctInvConsts<>+32(SB)/8, $0xbf620676bf620676  // -gamma
DATA ·dwt97OctInvConsts<>+40(SB)/8, $0xbf620676bf620676
DATA ·dwt97OctInvConsts<>+48(SB)/8, $0xbf620676bf620676
DATA ·dwt97OctInvConsts<>+56(SB)/8, $0xbf620676bf620676
DATA ·dwt97OctInvConsts<>+64(SB)/8, $0x3d5901ae3d5901ae  // -beta
DATA ·dwt97OctInvConsts<>+72(SB)/8, $0x3d5901ae3d5901ae
DATA ·dwt97OctInvConsts<>+80(SB)/8, $0x3d5901ae3d5901ae
DATA ·dwt97OctInvConsts<>+88(SB)/8, $0x3d5901ae3d5901ae
DATA ·dwt97OctInvConsts<>+96(SB)/8, $0x3fcb06733fcb0673  // -alpha
DATA ·dwt97OctInvConsts<>+104(SB)/8, $0x3fcb06733fcb0673
DATA ·dwt97OctInvConsts<>+112(SB)/8, $0x3fcb06733fcb0673
DATA ·dwt97OctInvConsts<>+120(SB)/8, $0x3fcb06733fcb0673
