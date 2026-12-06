//go:build amd64 && !purego

#include "textflag.h"

// Within-row cas0 irreversible 9/7 lifting.
//
// The row is contiguous, so both kernels keep it contiguous instead of paying
// for a transpose. Each one first splits the row into its even and odd samples
// in the caller's scratch, then lifts the two arrays in place and moves the
// result back. Splitting once is what makes the four lifting steps cheap: the
// neighbours of a sample of one parity are the two samples of the other parity
// at the same and the next index, so a lifting step is two unaligned 32-byte
// loads, an add, a multiply, a load and a store with no lane shuffling at all.
// A per-stage permute inside the interleaved row costs three permutes per four
// samples, more than twice the work.
//
// Every lane runs the operations of the scalar line transform in the scalar
// order (add, then multiply, then add) with separate single-precision
// roundings; no instruction is fused, so the coefficients are bit-identical.
// Both directions leave the scalar first/last mirrored sample, rows too short
// to fill a group and the ragged tail to the scalar form.

// func Forward97Cas0Row(data, tmp []float32)
//
// data holds the row and receives [L | H]; tmp is scratch of at least
// len(data) elements: the even samples land in tmp[0:sn], the odd samples in
// tmp[sn:], where sn = (width+1)/2.
TEXT ·Forward97Cas0Row(SB), NOSPLIT, $0-48
	MOVQ data_base+0(FP), DI
	MOVQ data_len+8(FP), R8
	MOVQ tmp_base+24(FP), SI

	CMPQ R8, $2
	JLT  fwdDone

	LEAQ 1(R8), R9
	SARQ $1, R9                  // R9 = sn = (width + 1) >> 1
	MOVQ R8, R10
	SUBQ R9, R10                 // R10 = dn = width - sn
	LEAQ (SI)(R9*4), R11         // R11 = &odd[0]

	// ---- Split the row: even samples to tmp[0:sn], odd to tmp[sn:].
	// A group of eight samples fills four lanes of each half.
	XORQ BX, BX                  // sample index
	MOVQ R8, R14
	SARQ $3, R14
	SHLQ $3, R14                 // 8 * (width >> 3)
	VMOVDQU ·dwt97RowIdxEven<>+0(SB), Y15
	VMOVDQU ·dwt97RowIdxOdd<>+0(SB), Y14
fwdSplit:
	CMPQ BX, R14
	JGE  fwdSplitTail
	VMOVDQU (DI)(BX*4), Y0
	VPERMPS Y0, Y15, Y1          // even lanes compacted to the low four
	VPERMPS Y0, Y14, Y2          // odd lanes compacted to the low four
	MOVQ BX, AX
	SARQ $1, AX
	VMOVDQU X1, (SI)(AX*4)
	VMOVDQU X2, (R11)(AX*4)
	ADDQ $8, BX
	JMP  fwdSplit
fwdSplitTail:
	CMPQ BX, R8
	JGE  fwdSplitDone
	MOVL (DI)(BX*4), AX
	MOVQ BX, DX
	SARQ $1, DX
	TESTQ $1, BX
	JNZ  fwdSplitOdd
	MOVL AX, (SI)(DX*4)
	JMP  fwdSplitNext
fwdSplitOdd:
	MOVL AX, (R11)(DX*4)
fwdSplitNext:
	INCQ BX
	JMP  fwdSplitTail
fwdSplitDone:

	// ---- Lifting. The pool holds alpha, beta, gamma, delta, 32 bytes each;
	// the high-pass step runs first and the low-pass step second, so one pass
	// over the pool lifts both pairs.
	LEAQ ·dwt97RowConsts<>+0(SB), R15
	MOVQ $2, CX
fwdPair:
	VMOVDQU (R15), Y10           // high-pass coefficient
	VMOVDQU 32(R15), Y11         // low-pass coefficient

	// high[i] += (even[i] + even[i+1]) * c, with the last high-pass sample
	// mirroring the even sample before it on an even width.
	MOVQ R10, R12                // imax = dn
	LEAQ -1(R9), R13             // sn - 1
	CMPQ R12, R13
	CMOVQGT R13, R12             // R12 = min(dn, sn-1)
	XORQ BX, BX
	MOVQ R12, R14
	SARQ $3, R14
	SHLQ $3, R14
fwdHighVec:
	CMPQ BX, R14
	JGE  fwdHighTail
	VMOVDQU (SI)(BX*4), Y0
	VMOVDQU 4(SI)(BX*4), Y1
	VADDPS Y1, Y0, Y0
	VMULPS Y10, Y0, Y0
	VMOVDQU (R11)(BX*4), Y2
	VADDPS Y0, Y2, Y2
	VMOVDQU Y2, (R11)(BX*4)
	ADDQ $8, BX
	JMP  fwdHighVec
fwdHighTail:
	CMPQ BX, R12
	JGE  fwdHighMirror
fwdHighScalar:
	VMOVSS (SI)(BX*4), X0
	VADDSS 4(SI)(BX*4), X0, X0
	VMULSS X10, X0, X0
	VADDSS (R11)(BX*4), X0, X0
	VMOVSS X0, (R11)(BX*4)
	INCQ BX
	CMPQ BX, R12
	JL   fwdHighScalar
fwdHighMirror:
	CMPQ R12, R10
	JGE  fwdLow
	LEAQ -1(R10), BX
	VMOVSS (SI)(BX*4), X0
	VADDSS X0, X0, X0
	VMULSS X10, X0, X0
	VADDSS (R11)(BX*4), X0, X0
	VMOVSS X0, (R11)(BX*4)

fwdLow:
	// even[0] += (odd[0] + odd[0]) * c, then
	// even[i] += (odd[i-1] + odd[i]) * c, with the last even sample mirroring
	// the odd sample before it on an odd width.
	VMOVSS (R11), X0
	VADDSS X0, X0, X0
	VMULSS X11, X0, X0
	VADDSS (SI), X0, X0
	VMOVSS X0, (SI)
	MOVQ $1, BX
	MOVQ R10, R14
	SUBQ $7, R14                 // last start is dn-8, so stop before dn-7
fwdLowVec:
	CMPQ BX, R14
	JGE  fwdLowTail
	VMOVDQU -4(R11)(BX*4), Y0
	VMOVDQU (R11)(BX*4), Y1
	VADDPS Y1, Y0, Y0
	VMULPS Y11, Y0, Y0
	VMOVDQU (SI)(BX*4), Y2
	VADDPS Y0, Y2, Y2
	VMOVDQU Y2, (SI)(BX*4)
	ADDQ $8, BX
	JMP  fwdLowVec
fwdLowTail:
	CMPQ BX, R10
	JGE  fwdLowMirror
fwdLowScalar:
	VMOVSS -4(R11)(BX*4), X0
	VADDSS (R11)(BX*4), X0, X0
	VMULSS X11, X0, X0
	VADDSS (SI)(BX*4), X0, X0
	VMOVSS X0, (SI)(BX*4)
	INCQ BX
	CMPQ BX, R10
	JL   fwdLowScalar
fwdLowMirror:
	CMPQ R9, R10
	JLE  fwdPairDone
	MOVQ R10, BX
	VMOVSS -4(R11)(BX*4), X0
	VADDSS X0, X0, X0
	VMULSS X11, X0, X0
	VADDSS (SI)(BX*4), X0, X0
	VMOVSS X0, (SI)(BX*4)
fwdPairDone:
	ADDQ $64, R15
	DECQ CX
	JNZ  fwdPair

	// ---- Copy back with the normalization folded in: the low-pass half takes
	// 1/K and the high-pass half K, so the row is read and written once.
	MOVQ R9, R14
	SARQ $3, R14
	XORQ BX, BX
	VMOVDQU ·dwt97RowConsts<>+128(SB), Y8
fwdCopyEvenVec:
	CMPQ BX, R14
	JGE  fwdCopyEvenTail
	VMOVDQU (SI)(BX*4), Y0
	VMULPS Y8, Y0, Y0
	VMOVDQU Y0, (DI)(BX*4)
	ADDQ $8, BX
	JMP  fwdCopyEvenVec
fwdCopyEvenTail:
	CMPQ BX, R9
	JGE  fwdCopyOddStart
fwdCopyEvenScalar:
	VMOVSS (SI)(BX*4), X0
	VMULSS X8, X0, X0
	VMOVSS X0, (DI)(BX*4)
	INCQ BX
	CMPQ BX, R9
	JL   fwdCopyEvenScalar

fwdCopyOddStart:
	LEAQ (DI)(R9*4), R13         // &data[sn]
	MOVQ R10, R14
	SARQ $3, R14
	XORQ BX, BX
	VMOVDQU ·dwt97RowConsts<>+160(SB), Y9
fwdCopyOddVec:
	CMPQ BX, R14
	JGE  fwdCopyOddTail
	VMOVDQU (R11)(BX*4), Y0
	VMULPS Y9, Y0, Y0
	VMOVDQU Y0, (R13)(BX*4)
	ADDQ $8, BX
	JMP  fwdCopyOddVec
fwdCopyOddTail:
	CMPQ BX, R10
	JGE  fwdDone
fwdCopyOddScalar:
	VMOVSS (R11)(BX*4), X0
	VMULSS X9, X0, X0
	VMOVSS X0, (R13)(BX*4)
	INCQ BX
	CMPQ BX, R10
	JL   fwdCopyOddScalar

fwdDone:
	VZEROUPPER
	RET

// func Inverse97Cas0Row(data, tmp []float32, kLow, kHigh float32)
//
// data holds [L | H] and receives the interleaved reconstruction; tmp is
// scratch of at least len(data) elements. kLow scales the low-pass samples and
// kHigh the high-pass ones, the only difference between the two engines.
TEXT ·Inverse97Cas0Row(SB), NOSPLIT, $0-56
	MOVQ data_base+0(FP), DI
	MOVQ data_len+8(FP), R8
	MOVQ tmp_base+24(FP), SI

	CMPQ R8, $2
	JLT  invDone

	LEAQ 1(R8), R9
	SARQ $1, R9                  // R9 = lowCount
	MOVQ R8, R10
	SUBQ R9, R10                 // R10 = highCount
	LEAQ (DI)(R9*4), R11         // R11 = &high[0]

	// ---- Scale: low-pass samples by kLow, high-pass samples by kHigh.
	MOVSS kLow+48(FP), X0
	VBROADCASTSS X0, Y15
	MOVSS kHigh+52(FP), X0
	VBROADCASTSS X0, Y14
	MOVQ R9, R14
	SARQ $3, R14
	SHLQ $3, R14
	XORQ BX, BX
invScaleLowVec:
	CMPQ BX, R14
	JGE  invScaleLowTail
	VMOVDQU (DI)(BX*4), Y0
	VMULPS Y15, Y0, Y0
	VMOVDQU Y0, (DI)(BX*4)
	ADDQ $8, BX
	JMP  invScaleLowVec
invScaleLowTail:
	CMPQ BX, R9
	JGE  invScaleHighStart
invScaleLowScalar:
	VMOVSS (DI)(BX*4), X0
	VMULSS X15, X0, X0
	VMOVSS X0, (DI)(BX*4)
	INCQ BX
	CMPQ BX, R9
	JL   invScaleLowScalar
invScaleHighStart:
	MOVQ R10, R14
	SARQ $3, R14
	SHLQ $3, R14
	XORQ BX, BX
invScaleHighVec:
	CMPQ BX, R14
	JGE  invScaleHighTail
	VMOVDQU (R11)(BX*4), Y0
	VMULPS Y14, Y0, Y0
	VMOVDQU Y0, (R11)(BX*4)
	ADDQ $8, BX
	JMP  invScaleHighVec
invScaleHighTail:
	CMPQ BX, R10
	JGE  invLiftStart
invScaleHighScalar:
	VMOVSS (R11)(BX*4), X0
	VMULSS X14, X0, X0
	VMOVSS X0, (R11)(BX*4)
	INCQ BX
	CMPQ BX, R10
	JL   invScaleHighScalar

invLiftStart:
	// ---- Lifting: delta and beta on the low-pass samples, gamma and alpha on
	// the high-pass ones. The pool is delta, gamma, beta, alpha.
	LEAQ ·dwt97RowInvConsts<>+0(SB), R15
	MOVQ $2, CX
invPair:
	VMOVDQU (R15), Y10           // low-pass coefficient
	VMOVDQU 32(R15), Y11         // high-pass coefficient

	// low[0] -= c * 2*high[0], then low[i] -= c * (high[i-1] + high[i]); an odd
	// width leaves the last low-pass sample mirroring the last high-pass one.
	VMOVSS (R11), X0
	VADDSS X0, X0, X0
	VMULSS X10, X0, X0
	VMOVSS (DI), X1
	VSUBSS X0, X1, X1
	VMOVSS X1, (DI)
	MOVQ $1, BX
	MOVQ R10, R14
	SUBQ $7, R14                 // last start is highCount-8
invLowVec:
	CMPQ BX, R14
	JGE  invLowTail
	VMOVDQU -4(R11)(BX*4), Y0
	VMOVDQU (R11)(BX*4), Y1
	VADDPS Y1, Y0, Y0
	VMULPS Y10, Y0, Y0
	VMOVDQU (DI)(BX*4), Y2
	VSUBPS Y0, Y2, Y2
	VMOVDQU Y2, (DI)(BX*4)
	ADDQ $8, BX
	JMP  invLowVec
invLowTail:
	CMPQ BX, R10
	JGE  invLowMirror
invLowScalar:
	VMOVSS -4(R11)(BX*4), X0
	VADDSS (R11)(BX*4), X0, X0
	VMULSS X10, X0, X0
	VMOVSS (DI)(BX*4), X1
	VSUBSS X0, X1, X1
	VMOVSS X1, (DI)(BX*4)
	INCQ BX
	CMPQ BX, R10
	JL   invLowScalar
invLowMirror:
	CMPQ R9, R10
	JLE  invHigh
	MOVQ R10, BX
	VMOVSS -4(R11)(BX*4), X0
	VADDSS X0, X0, X0
	VMULSS X10, X0, X0
	VMOVSS (DI)(BX*4), X1
	VSUBSS X0, X1, X1
	VMOVSS X1, (DI)(BX*4)

invHigh:
	// high[i] -= c * (low[i] + low[i+1]); the last high-pass sample mirrors the
	// last low-pass one when the two counts are equal.
	XORQ BX, BX
	LEAQ -8(R9), R13             // low[i+1..i+8] needs i <= lowCount-9
	MOVQ R10, R14
	SUBQ $8, R14                 // the last high-pass sample stays scalar
	CMPQ R14, R13
	CMOVQGT R13, R14             // R14 = min(highCount-8, lowCount-8)
invHighVec:
	CMPQ BX, R14
	JGE  invHighTail
	VMOVDQU (DI)(BX*4), Y0
	VMOVDQU 4(DI)(BX*4), Y1
	VADDPS Y1, Y0, Y0
	VMULPS Y11, Y0, Y0
	VMOVDQU (R11)(BX*4), Y2
	VSUBPS Y0, Y2, Y2
	VMOVDQU Y2, (R11)(BX*4)
	ADDQ $8, BX
	JMP  invHighVec
invHighTail:
	LEAQ -1(R10), R13            // i < highCount-1 keeps both neighbours
	CMPQ BX, R13
	JGE  invHighLast
invHighScalar:
	VMOVSS (DI)(BX*4), X0
	VADDSS 4(DI)(BX*4), X0, X0
	VMULSS X11, X0, X0
	VMOVSS (R11)(BX*4), X1
	VSUBSS X0, X1, X1
	VMOVSS X1, (R11)(BX*4)
	INCQ BX
	CMPQ BX, R13
	JL   invHighScalar
invHighLast:
	MOVQ R13, BX
	VMOVSS (DI)(BX*4), X0
	CMPQ R9, R10
	JLE  invHighMirror
	VADDSS 4(DI)(BX*4), X0, X0
	JMP  invHighApply
invHighMirror:
	VADDSS X0, X0, X0
invHighApply:
	VMULSS X11, X0, X0
	VMOVSS (R11)(BX*4), X1
	VSUBSS X0, X1, X1
	VMOVSS X1, (R11)(BX*4)
	ADDQ $64, R15
	DECQ CX
	JNZ  invPair

	// ---- Interleave into tmp: tmp[2i] = low[i], tmp[2i+1] = high[i].
	MOVQ R10, R14
	SARQ $3, R14
	SHLQ $3, R14
	XORQ BX, BX
invInterVec:
	CMPQ BX, R14
	JGE  invInterTail
	VMOVDQU (DI)(BX*4), Y0
	VMOVDQU (R11)(BX*4), Y1
	VUNPCKLPS Y1, Y0, Y2         // l0,h0,l1,h1 | l4,h4,l5,h5
	VUNPCKHPS Y1, Y0, Y3         // l2,h2,l3,h3 | l6,h6,l7,h7
	VPERM2F128 $0x20, Y3, Y2, Y4
	VPERM2F128 $0x31, Y3, Y2, Y5
	MOVQ BX, AX
	SHLQ $3, AX
	VMOVDQU Y4, (SI)(AX*1)
	VMOVDQU Y5, 32(SI)(AX*1)
	ADDQ $8, BX
	JMP  invInterVec
invInterTail:
	CMPQ BX, R10
	JGE  invInterLast
invInterScalar:
	MOVQ BX, AX
	SHLQ $1, AX
	MOVL (DI)(BX*4), DX
	MOVL DX, (SI)(AX*4)
	MOVL (R11)(BX*4), DX
	MOVL DX, 4(SI)(AX*4)
	INCQ BX
	CMPQ BX, R10
	JL   invInterScalar
invInterLast:
	CMPQ R9, R10
	JLE  invCopy
	MOVQ R8, AX
	DECQ AX
	MOVQ R9, BX
	DECQ BX
	MOVL (DI)(BX*4), DX
	MOVL DX, (SI)(AX*4)

invCopy:
	MOVQ R8, R14
	SARQ $3, R14
	SHLQ $3, R14
	XORQ BX, BX
invCopyVec:
	CMPQ BX, R14
	JGE  invCopyTail
	VMOVDQU (SI)(BX*4), Y0
	VMOVDQU Y0, (DI)(BX*4)
	ADDQ $8, BX
	JMP  invCopyVec
invCopyTail:
	CMPQ BX, R8
	JGE  invDone
invCopyScalar:
	MOVL (SI)(BX*4), AX
	MOVL AX, (DI)(BX*4)
	INCQ BX
	CMPQ BX, R8
	JL   invCopyScalar

invDone:
	VZEROUPPER
	RET

// The forward lifting coefficients alpha, beta, gamma, delta broadcast to
// eight lanes, then 1/K and K for the normalization.
GLOBL ·dwt97RowConsts<>(SB), RODATA|NOPTR, $192
DATA ·dwt97RowConsts<>+0(SB)/8, $0xbfcb0673bfcb0673   // alpha = -1.586134342
DATA ·dwt97RowConsts<>+8(SB)/8, $0xbfcb0673bfcb0673
DATA ·dwt97RowConsts<>+16(SB)/8, $0xbfcb0673bfcb0673
DATA ·dwt97RowConsts<>+24(SB)/8, $0xbfcb0673bfcb0673
DATA ·dwt97RowConsts<>+32(SB)/8, $0xbd5901aebd5901ae  // beta = -0.052980118
DATA ·dwt97RowConsts<>+40(SB)/8, $0xbd5901aebd5901ae
DATA ·dwt97RowConsts<>+48(SB)/8, $0xbd5901aebd5901ae
DATA ·dwt97RowConsts<>+56(SB)/8, $0xbd5901aebd5901ae
DATA ·dwt97RowConsts<>+64(SB)/8, $0x3f6206763f620676  // gamma = 0.882911075
DATA ·dwt97RowConsts<>+72(SB)/8, $0x3f6206763f620676
DATA ·dwt97RowConsts<>+80(SB)/8, $0x3f6206763f620676
DATA ·dwt97RowConsts<>+88(SB)/8, $0x3f6206763f620676
DATA ·dwt97RowConsts<>+96(SB)/8, $0x3ee313553ee31355  // delta = 0.443506852
DATA ·dwt97RowConsts<>+104(SB)/8, $0x3ee313553ee31355
DATA ·dwt97RowConsts<>+112(SB)/8, $0x3ee313553ee31355
DATA ·dwt97RowConsts<>+120(SB)/8, $0x3ee313553ee31355
DATA ·dwt97RowConsts<>+128(SB)/8, $0x3f5019c33f5019c3 // 1/K = 0.812893066
DATA ·dwt97RowConsts<>+136(SB)/8, $0x3f5019c33f5019c3
DATA ·dwt97RowConsts<>+144(SB)/8, $0x3f5019c33f5019c3
DATA ·dwt97RowConsts<>+152(SB)/8, $0x3f5019c33f5019c3
DATA ·dwt97RowConsts<>+160(SB)/8, $0x3f9d76583f9d7658 // K = 1.230174105
DATA ·dwt97RowConsts<>+168(SB)/8, $0x3f9d76583f9d7658
DATA ·dwt97RowConsts<>+176(SB)/8, $0x3f9d76583f9d7658
DATA ·dwt97RowConsts<>+184(SB)/8, $0x3f9d76583f9d7658

// The inverse lifting coefficients in step order: delta, gamma, beta, alpha,
// each broadcast to eight lanes.
GLOBL ·dwt97RowInvConsts<>(SB), RODATA|NOPTR, $128
DATA ·dwt97RowInvConsts<>+0(SB)/8, $0x3ee313553ee31355   // delta
DATA ·dwt97RowInvConsts<>+8(SB)/8, $0x3ee313553ee31355
DATA ·dwt97RowInvConsts<>+16(SB)/8, $0x3ee313553ee31355
DATA ·dwt97RowInvConsts<>+24(SB)/8, $0x3ee313553ee31355
DATA ·dwt97RowInvConsts<>+32(SB)/8, $0x3f6206763f620676  // gamma
DATA ·dwt97RowInvConsts<>+40(SB)/8, $0x3f6206763f620676
DATA ·dwt97RowInvConsts<>+48(SB)/8, $0x3f6206763f620676
DATA ·dwt97RowInvConsts<>+56(SB)/8, $0x3f6206763f620676
DATA ·dwt97RowInvConsts<>+64(SB)/8, $0xbd5901aebd5901ae  // beta
DATA ·dwt97RowInvConsts<>+72(SB)/8, $0xbd5901aebd5901ae
DATA ·dwt97RowInvConsts<>+80(SB)/8, $0xbd5901aebd5901ae
DATA ·dwt97RowInvConsts<>+88(SB)/8, $0xbd5901aebd5901ae
DATA ·dwt97RowInvConsts<>+96(SB)/8, $0xbfcb0673bfcb0673  // alpha
DATA ·dwt97RowInvConsts<>+104(SB)/8, $0xbfcb0673bfcb0673
DATA ·dwt97RowInvConsts<>+112(SB)/8, $0xbfcb0673bfcb0673
DATA ·dwt97RowInvConsts<>+120(SB)/8, $0xbfcb0673bfcb0673

// VPERMPS index vectors that compact the even and the odd lanes of an
// interleaved group of eight samples into the low four lanes.
GLOBL ·dwt97RowIdxEven<>(SB), RODATA|NOPTR, $32
DATA ·dwt97RowIdxEven<>+0(SB)/8, $0x0000000200000000
DATA ·dwt97RowIdxEven<>+8(SB)/8, $0x0000000600000004
DATA ·dwt97RowIdxEven<>+16(SB)/8, $0
DATA ·dwt97RowIdxEven<>+24(SB)/8, $0

GLOBL ·dwt97RowIdxOdd<>(SB), RODATA|NOPTR, $32
DATA ·dwt97RowIdxOdd<>+0(SB)/8, $0x0000000300000001
DATA ·dwt97RowIdxOdd<>+8(SB)/8, $0x0000000700000005
DATA ·dwt97RowIdxOdd<>+16(SB)/8, $0
DATA ·dwt97RowIdxOdd<>+24(SB)/8, $0
