//go:build amd64 && !purego

#include "textflag.h"

// Four-lane cas0 irreversible 9/7 lifting. The quad block of the column gather
// lays sample y of the four columns of a quad at block[y*4+l], so one XMM
// register holds one sample of all four columns and the scalar lifting step
// becomes one instruction group.
//
// The two lifting shapes of the CDF 9/7 filter alternate between the even and
// the odd samples. evenStep updates out[2i] from its two odd neighbours and
// oddStep updates out[2i+1] from its two even neighbours, mirroring the single
// available neighbour at a boundary like the scalar symmetric extension. Both
// run the same arithmetic as the scalar engines, with count highCount samples
// per parity; an odd height leaves one extra even sample that evenStep's tail
// updates against itself.
//
// Coefficient order differs between the engines and the directions:
//   inverse: evenStep(-delta), oddStep(-gamma), evenStep(-beta), oddStep(-alpha)
//   forward: oddStep(alpha), evenStep(beta), oddStep(gamma), evenStep(delta)
// A negative coefficient is baked as such and every step adds c*(left+right).
// For finite samples that is bit-identical to the scalar engines' subtract of a
// positive coefficient, because IEEE subtraction and addition with a negated
// operand round the same exact result.

// func Inverse97Cas0x4(block []float32, base, height int, tmp []float32, kLow, kHigh float32)
//
// block[base+y*4+l] holds the [L | H] samples of one column of a quad. The
// kernel interleaves them, scales the even (low-pass) samples by kLow and the
// odd (high-pass) samples by kHigh, runs the inverse lifting in place on tmp,
// and leaves the interleaved reconstruction there for the caller to scatter.
// The HT engine passes the 1/K high-pass scale and the classic engine passes
// OpenJPEG's two_invK scale; the two engines share the lifting below.
TEXT ·Inverse97Cas0x4(SB), NOSPLIT, $0-72
	MOVQ block_base+0(FP), DI
	MOVQ base+24(FP), AX
	SHLQ $2, AX
	ADDQ AX, DI                  // DI = &block[base]
	MOVQ height+32(FP), R8
	MOVQ tmp_base+40(FP), SI     // SI = &tmp[0]
	MOVSS kLow+64(FP), X0
	PSHUFD $0, X0, X0            // kLow in every lane
	MOVSS kHigh+68(FP), X1
	PSHUFD $0, X1, X1            // kHigh in every lane

	LEAQ 1(R8), R9
	SARQ $1, R9                  // lowCount = (height + 1) >> 1
	MOVQ R8, R10
	SARQ $1, R10                 // highCount = height >> 1

	// Interleave the [L | H] input and scale it: even positions take a low-pass
	// sample times kLow, odd positions a high-pass sample times kHigh.
	MOVQ DI, R12                 // &low[0]
	MOVQ R9, BX
	SHLQ $4, BX
	LEAQ (DI)(BX*1), R13         // &high[0]
	MOVQ SI, AX                  // &out[0]
	MOVQ R10, CX
pairLoop:
	MOVOU (R12), X3
	VMULPS X0, X3, X3
	MOVOU X3, (AX)
	MOVOU (R13), X3
	VMULPS X1, X3, X3
	MOVOU X3, 16(AX)
	ADDQ $16, R12
	ADDQ $16, R13
	ADDQ $32, AX
	DECQ CX
	JNZ  pairLoop
	TESTQ $1, R8
	JZ   scaleDone
	MOVOU (R12), X3              // last low-pass sample of an odd height
	VMULPS X0, X3, X3
	MOVOU X3, (AX)
scaleDone:

	// ---- evenStep(-delta) ----
	MOVOU ·dwt97InvConsts<>+0(SB), X7
	MOVOU 16(SI), X4             // out[1]
	VADDPS X4, X4, X5
	VMULPS X7, X5, X5
	MOVOU (SI), X3
	VADDPS X5, X3, X3
	MOVOU X3, (SI)
	LEAQ 32(SI), AX              // &out[2]
	LEAQ 16(SI), R12             // &out[1]
	LEAQ 48(SI), R13             // &out[3]
	MOVQ R10, CX
	DECQ CX
	JZ   a1Tail
a1Loop:
	MOVOU (R12), X4
	MOVOU (R13), X6
	VADDPS X6, X4, X5
	VMULPS X7, X5, X5
	MOVOU (AX), X3
	VADDPS X5, X3, X3
	MOVOU X3, (AX)
	ADDQ $32, AX
	ADDQ $32, R12
	ADDQ $32, R13
	DECQ CX
	JNZ  a1Loop
a1Tail:
	TESTQ $1, R8
	JZ    b1Start
	MOVOU -16(AX), X4            // mirror the last high sample
	VADDPS X4, X4, X5
	VMULPS X7, X5, X5
	MOVOU (AX), X3
	VADDPS X5, X3, X3
	MOVOU X3, (AX)

	// ---- oddStep(-gamma) ----
b1Start:
	MOVOU ·dwt97InvConsts<>+16(SB), X7
	MOVQ SI, R12                 // &out[0]
	LEAQ 32(SI), R13             // &out[2]
	LEAQ 16(SI), AX              // &out[1]
	MOVQ R10, CX
	DECQ CX
	JZ   b1Last
b1Loop:
	MOVOU (R12), X4
	MOVOU (R13), X6
	VADDPS X6, X4, X5
	VMULPS X7, X5, X5
	MOVOU (AX), X3
	VADDPS X5, X3, X3
	MOVOU X3, (AX)
	ADDQ $32, R12
	ADDQ $32, R13
	ADDQ $32, AX
	DECQ CX
	JNZ  b1Loop
b1Last:
	MOVOU (R12), X4              // left
	MOVOU X4, X6                 // mirror unless the height is odd
	TESTQ $1, R8
	JZ   b1Apply
	MOVOU (R13), X6
b1Apply:
	VADDPS X6, X4, X5
	VMULPS X7, X5, X5
	MOVOU (AX), X3
	VADDPS X5, X3, X3
	MOVOU X3, (AX)

	// ---- evenStep(-beta) ----
	MOVOU ·dwt97InvConsts<>+32(SB), X7
	MOVOU 16(SI), X4
	VADDPS X4, X4, X5
	VMULPS X7, X5, X5
	MOVOU (SI), X3
	VADDPS X5, X3, X3
	MOVOU X3, (SI)
	LEAQ 32(SI), AX
	LEAQ 16(SI), R12
	LEAQ 48(SI), R13
	MOVQ R10, CX
	DECQ CX
	JZ   a2Tail
a2Loop:
	MOVOU (R12), X4
	MOVOU (R13), X6
	VADDPS X6, X4, X5
	VMULPS X7, X5, X5
	MOVOU (AX), X3
	VADDPS X5, X3, X3
	MOVOU X3, (AX)
	ADDQ $32, AX
	ADDQ $32, R12
	ADDQ $32, R13
	DECQ CX
	JNZ  a2Loop
a2Tail:
	TESTQ $1, R8
	JZ    b2Start
	MOVOU -16(AX), X4
	VADDPS X4, X4, X5
	VMULPS X7, X5, X5
	MOVOU (AX), X3
	VADDPS X5, X3, X3
	MOVOU X3, (AX)

	// ---- oddStep(-alpha) ----
b2Start:
	MOVOU ·dwt97InvConsts<>+48(SB), X7
	MOVQ SI, R12
	LEAQ 32(SI), R13
	LEAQ 16(SI), AX
	MOVQ R10, CX
	DECQ CX
	JZ   b2Last
b2Loop:
	MOVOU (R12), X4
	MOVOU (R13), X6
	VADDPS X6, X4, X5
	VMULPS X7, X5, X5
	MOVOU (AX), X3
	VADDPS X5, X3, X3
	MOVOU X3, (AX)
	ADDQ $32, R12
	ADDQ $32, R13
	ADDQ $32, AX
	DECQ CX
	JNZ  b2Loop
b2Last:
	MOVOU (R12), X4
	MOVOU X4, X6
	TESTQ $1, R8
	JZ   b2Apply
	MOVOU (R13), X6
b2Apply:
	VADDPS X6, X4, X5
	VMULPS X7, X5, X5
	MOVOU (AX), X3
	VADDPS X5, X3, X3
	MOVOU X3, (AX)
	RET

// func Forward97Cas0x4(block []float32, base, height int, out []float32)
//
// Runs the cas0 forward lifting in place on the interleaved quad, scales the
// low-pass samples by 1/K and the high-pass samples by K, then deinterleaves
// into out as [L | H] for the caller to scatter. The lifting happens in block
// and deinterleaving writes out, so no sample is overwritten before it is read.
TEXT ·Forward97Cas0x4(SB), NOSPLIT, $0-64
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
	MOVOU ·dwt97FwdConsts<>+0(SB), X7
	MOVQ R14, R12
	LEAQ 32(R14), R13
	LEAQ 16(R14), AX
	MOVQ R10, CX
	DECQ CX
	JZ   fB1Last
fB1Loop:
	MOVOU (R12), X4
	MOVOU (R13), X6
	VADDPS X6, X4, X5
	VMULPS X7, X5, X5
	MOVOU (AX), X3
	VADDPS X5, X3, X3
	MOVOU X3, (AX)
	ADDQ $32, R12
	ADDQ $32, R13
	ADDQ $32, AX
	DECQ CX
	JNZ  fB1Loop
fB1Last:
	MOVOU (R12), X4
	MOVOU X4, X6
	TESTQ $1, R8
	JZ   fB1Apply
	MOVOU (R13), X6
fB1Apply:
	VADDPS X6, X4, X5
	VMULPS X7, X5, X5
	MOVOU (AX), X3
	VADDPS X5, X3, X3
	MOVOU X3, (AX)

	// ---- evenStep(beta) ----
	MOVOU ·dwt97FwdConsts<>+16(SB), X7
	MOVOU 16(R14), X4
	VADDPS X4, X4, X5
	VMULPS X7, X5, X5
	MOVOU (R14), X3
	VADDPS X5, X3, X3
	MOVOU X3, (R14)
	LEAQ 32(R14), AX
	LEAQ 16(R14), R12
	LEAQ 48(R14), R13
	MOVQ R10, CX
	DECQ CX
	JZ   fA1Tail
fA1Loop:
	MOVOU (R12), X4
	MOVOU (R13), X6
	VADDPS X6, X4, X5
	VMULPS X7, X5, X5
	MOVOU (AX), X3
	VADDPS X5, X3, X3
	MOVOU X3, (AX)
	ADDQ $32, AX
	ADDQ $32, R12
	ADDQ $32, R13
	DECQ CX
	JNZ  fA1Loop
fA1Tail:
	TESTQ $1, R8
	JZ   fB2Start
	MOVOU -16(AX), X4
	VADDPS X4, X4, X5
	VMULPS X7, X5, X5
	MOVOU (AX), X3
	VADDPS X5, X3, X3
	MOVOU X3, (AX)

	// ---- oddStep(gamma) ----
fB2Start:
	MOVOU ·dwt97FwdConsts<>+32(SB), X7
	MOVQ R14, R12
	LEAQ 32(R14), R13
	LEAQ 16(R14), AX
	MOVQ R10, CX
	DECQ CX
	JZ   fB2Last
fB2Loop:
	MOVOU (R12), X4
	MOVOU (R13), X6
	VADDPS X6, X4, X5
	VMULPS X7, X5, X5
	MOVOU (AX), X3
	VADDPS X5, X3, X3
	MOVOU X3, (AX)
	ADDQ $32, R12
	ADDQ $32, R13
	ADDQ $32, AX
	DECQ CX
	JNZ  fB2Loop
fB2Last:
	MOVOU (R12), X4
	MOVOU X4, X6
	TESTQ $1, R8
	JZ   fB2Apply
	MOVOU (R13), X6
fB2Apply:
	VADDPS X6, X4, X5
	VMULPS X7, X5, X5
	MOVOU (AX), X3
	VADDPS X5, X3, X3
	MOVOU X3, (AX)

	// ---- evenStep(delta) ----
	MOVOU ·dwt97FwdConsts<>+48(SB), X7
	MOVOU 16(R14), X4
	VADDPS X4, X4, X5
	VMULPS X7, X5, X5
	MOVOU (R14), X3
	VADDPS X5, X3, X3
	MOVOU X3, (R14)
	LEAQ 32(R14), AX
	LEAQ 16(R14), R12
	LEAQ 48(R14), R13
	MOVQ R10, CX
	DECQ CX
	JZ   fA2Tail
fA2Loop:
	MOVOU (R12), X4
	MOVOU (R13), X6
	VADDPS X6, X4, X5
	VMULPS X7, X5, X5
	MOVOU (AX), X3
	VADDPS X5, X3, X3
	MOVOU X3, (AX)
	ADDQ $32, AX
	ADDQ $32, R12
	ADDQ $32, R13
	DECQ CX
	JNZ  fA2Loop
fA2Tail:
	TESTQ $1, R8
	JZ   fScale
	MOVOU -16(AX), X4
	VADDPS X4, X4, X5
	VMULPS X7, X5, X5
	MOVOU (AX), X3
	VADDPS X5, X3, X3
	MOVOU X3, (AX)

	// Normalization: even samples * 1/K, odd samples * K.
fScale:
	MOVOU ·dwt97FwdConsts<>+64(SB), X0
	MOVOU ·dwt97FwdConsts<>+80(SB), X1
	MOVQ R14, R12
	XORQ BX, BX
	LEAQ -1(R8), R15
fScaleLoop:
	CMPQ BX, R15
	JGE  fScaleTail
	MOVOU (R12), X3
	VMULPS X0, X3, X3
	MOVOU X3, (R12)
	MOVOU 16(R12), X3
	VMULPS X1, X3, X3
	MOVOU X3, 16(R12)
	ADDQ $32, R12
	ADDQ $2, BX
	JMP  fScaleLoop
fScaleTail:
	CMPQ BX, R8
	JGE  fDeinterleave
	MOVOU (R12), X3
	VMULPS X0, X3, X3
	MOVOU X3, (R12)

	// Deinterleave to [L | H]: low-pass samples once, then high-pass samples.
fDeinterleave:
	MOVQ R14, R12
	MOVQ SI, AX
	MOVQ R9, CX
lowLoop:
	MOVOU (R12), X3
	MOVOU X3, (AX)
	ADDQ $32, R12
	ADDQ $16, AX
	DECQ CX
	JNZ  lowLoop

	MOVQ R14, R12
	ADDQ $16, R12                // &data[1]
	MOVQ R9, BX
	SHLQ $4, BX
	LEAQ (SI)(BX*1), AX          // &out[lowCount]
	MOVQ R10, CX
highLoop:
	MOVOU (R12), X3
	MOVOU X3, (AX)
	ADDQ $32, R12
	ADDQ $16, AX
	DECQ CX
	JNZ  highLoop
	RET

// Positive floating-point constants of the forward lifting, broadcast to four
// lanes, followed by 1/K and K for the normalization.
GLOBL ·dwt97FwdConsts<>(SB), RODATA|NOPTR, $96
DATA ·dwt97FwdConsts<>+0(SB)/8, $0xbfcb0673bfcb0673  // alpha = -1.586134342
DATA ·dwt97FwdConsts<>+8(SB)/8, $0xbfcb0673bfcb0673
DATA ·dwt97FwdConsts<>+16(SB)/8, $0xbd5901aebd5901ae // beta = -0.052980118
DATA ·dwt97FwdConsts<>+24(SB)/8, $0xbd5901aebd5901ae
DATA ·dwt97FwdConsts<>+32(SB)/8, $0x3f6206763f620676 // gamma = 0.882911075
DATA ·dwt97FwdConsts<>+40(SB)/8, $0x3f6206763f620676
DATA ·dwt97FwdConsts<>+48(SB)/8, $0x3ee313553ee31355 // delta = 0.443506852
DATA ·dwt97FwdConsts<>+56(SB)/8, $0x3ee313553ee31355
DATA ·dwt97FwdConsts<>+64(SB)/8, $0x3f5019c33f5019c3 // 1/K = 0.812893066
DATA ·dwt97FwdConsts<>+72(SB)/8, $0x3f5019c33f5019c3
DATA ·dwt97FwdConsts<>+80(SB)/8, $0x3f9d76583f9d7658 // K = 1.230174105
DATA ·dwt97FwdConsts<>+88(SB)/8, $0x3f9d76583f9d7658

// The inverse lifting coefficients: -delta, -gamma, -beta, -alpha.
GLOBL ·dwt97InvConsts<>(SB), RODATA|NOPTR, $64
DATA ·dwt97InvConsts<>+0(SB)/8, $0xbee31355bee31355  // -delta
DATA ·dwt97InvConsts<>+8(SB)/8, $0xbee31355bee31355
DATA ·dwt97InvConsts<>+16(SB)/8, $0xbf620676bf620676 // -gamma
DATA ·dwt97InvConsts<>+24(SB)/8, $0xbf620676bf620676
DATA ·dwt97InvConsts<>+32(SB)/8, $0x3d5901ae3d5901ae // -beta
DATA ·dwt97InvConsts<>+40(SB)/8, $0x3d5901ae3d5901ae
DATA ·dwt97InvConsts<>+48(SB)/8, $0x3fcb06733fcb0673 // -alpha
DATA ·dwt97InvConsts<>+56(SB)/8, $0x3fcb06733fcb0673
