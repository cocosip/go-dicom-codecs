//go:build amd64 && !purego

#include "textflag.h"

// func Inverse53Cas0Row(data, tmp []int32)
//
// The cas0 inverse 5/3 lifting over a whole contiguous row: the samples are
// reconstructed from the low-pass half data[0:sn] and the high-pass half
// data[sn:], where sn = (width+1)/2, in place. The row pass of the
// two-dimensional inverse transform used to run the scalar line transform on
// every row; this kernel lifts four output pairs at a time with the low- and
// high-pass neighbours in XMM lanes, so no transpose is needed.
//
// Every lane follows the scalar operations in the scalar order, so the integer
// wrapping and the arithmetic shifts match the scalar line transform bit for
// bit. The scalar form below covers the first pair, the mirrored end of an odd
// row and every row narrower than eight samples; the wavelet pass only asks for
// rows of sixteen samples or more.
//
// The low-pass samples are s0[0] = data[0] - ((high[0]+1)>>1) and
// s0[j] = data[j] - ((high[j-1]+high[j]+2)>>2), and the reconstructed pairs are
// (s0[j], high[j] + ((s0[j]+s0[j+1])>>1)); the last pair of an odd row mirrors
// the end. The vector groups need s0[j+4] for the last high sample, which is
// computed scalar and inserted into the shifted lane. Mirrors the even branch
// of inverse53_1D.
TEXT ·Inverse53Cas0Row(SB), NOSPLIT, $0-48
	MOVQ data_base+0(FP), DI
	MOVQ data_len+8(FP), R8
	MOVQ tmp_base+24(FP), SI

	CMPQ R8, $8
	JLT  rowDone

	VZEROUPPER
	LEAQ 1(R8), R9
	SARQ $1, R9                  // R9 = sn = (width + 1) >> 1
	MOVQ R8, R10
	SUBQ R9, R10                 // R10 = dn = width - sn

	// s0[0] = data[0] - ((d1[0] + 1) >> 1); tmp[0] = s0[0].
	MOVL (DI)(R9*4), AX          // d1[0] = data[sn]
	MOVL (DI), BX                // s1[0] = data[0]
	MOVL AX, CX
	ADDL $1, CX
	SARL $1, CX
	SUBL CX, BX
	MOVL BX, (SI)

	// tmp[1] = d1[0] + ((s0[0] + s0[1]) >> 1).
	MOVL 4(DI)(R9*4), R11        // d1[1] = data[sn+1]
	MOVL 4(DI), R12              // s1[1] = data[1]
	ADDL R11, AX                 // d1[0] + d1[1]
	ADDL $2, AX
	SARL $2, AX
	SUBL AX, R12                 // R12 = s0[1]
	ADDL R12, BX                 // s0[0] + s0[1]
	SARL $1, BX
	MOVL (DI)(R9*4), DX
	ADDL BX, DX
	MOVL DX, 4(SI)

	// ---- vector groups: j + 4 must stay inside both halves.
	MOVQ $1, R14                 // j
	MOVQ R9, R12
	CMPQ R12, R10
	CMOVQGT R10, R12
	SUBQ $5, R12                 // R12 = min(sn, dn) - 5
	CMPQ R12, $1
	JL   tailStart
vecLoop:
	MOVQ R14, R15
	SHLQ $2, R15                 // byte offset of data[j]
	VMOVDQU (DI)(R15*1), X0      // data[j..j+3]
	LEAQ (R9)(R14*1), R13        // sn + j
	VMOVDQU -4(DI)(R13*4), X1    // d1[j-1..j+2]
	VMOVDQU (DI)(R13*4), X2      // d1[j..j+3]
	VPADDD X2, X1, X3
	VPADDD ·inv53RowTwos<>(SB), X3, X3
	VPSRAD $2, X3, X3
	VPSUBD X3, X0, X4            // s0[j..j+3]

	// s0[j+4] = data[j+4] - ((d1[j+3] + d1[j+4] + 2) >> 2).
	MOVL 16(DI)(R15*1), R11      // data[j+4]
	MOVL 12(DI)(R13*4), BX       // d1[j+3]
	MOVL 16(DI)(R13*4), CX       // d1[j+4]
	ADDL CX, BX
	ADDL $2, BX
	SARL $2, BX
	SUBL BX, R11                 // R11 = s0[j+4]

	VPSRLDQ $4, X4, X5           // [s0[j+1], s0[j+2], s0[j+3], 0]
	VMOVD R11, X6
	VPSLLDQ $12, X6, X6          // s0[j+4] in the top lane
	VPOR X6, X5, X5
	VPADDD X5, X4, X7            // s0[j..j+3] + s0[j+1..j+4]
	VPSRAD $1, X7, X7
	VPADDD X7, X2, X7            // high[j..j+3] + ((s0[j]+s0[j+1])>>1)

	VPUNPCKLDQ X7, X4, X1        // [s0[j], h[j], s0[j+1], h[j+1]]
	VPUNPCKHDQ X7, X4, X2        // [s0[j+2], h[j+2], s0[j+3], h[j+3]]
	MOVQ R14, R15
	SHLQ $3, R15                 // byte offset of tmp[2j]
	VMOVDQU X1, (SI)(R15*1)
	VMOVDQU X2, 16(SI)(R15*1)
	ADDQ $4, R14
	CMPQ R14, R12
	JLE  vecLoop

tailStart:
	// Scalar pairs from j on: tmp[2j-1] = high[j-1] + ((s0[j-1]+s0[j])>>1)
	// and tmp[2j] = s0[j]. The pair the last vector group wrote is recomputed
	// with the same arithmetic, which keeps this tail uniform.
	MOVQ R14, R15
	SHLQ $3, R15
	MOVL -8(SI)(R15*1), BX       // s0[j-1]
	LEAQ (R9)(R14*1), R13        // sn + j
	MOVL -4(DI)(R13*4), DX       // d1[j-1]
	MOVQ R9, R11
	DECQ R11                     // even: end = sn-1
	TESTQ $1, R8
	JZ   tailLoop
	DECQ R11                     // odd: end = sn-2
tailLoop:
	LEAQ (R9)(R14*1), R13        // sn + j
	MOVL (DI)(R13*4), R12        // d1[j]
	MOVL DX, AX
	ADDL R12, AX                 // d1[j-1] + d1[j]
	ADDL $2, AX
	SARL $2, AX
	MOVL (DI)(R14*4), CX         // s1[j] = data[j]
	SUBL AX, CX                  // CX = s0[j]
	MOVQ R14, R15
	SHLQ $3, R15
	MOVL CX, (SI)(R15*1)         // tmp[2j] = s0[j]
	MOVL BX, AX
	ADDL CX, AX
	SARL $1, AX
	ADDL DX, AX
	MOVL AX, -4(SI)(R15*1)       // tmp[2j-1] = d1[j-1] + ((s0[j-1]+s0[j])>>1)
	MOVL CX, BX                  // s0[j-1] = s0[j]
	MOVL R12, DX                 // d1[j-1] = d1[j]
	INCQ R14
	CMPQ R14, R11
	JLE  tailLoop

	// The mirrored end.
	TESTQ $1, R8
	JZ   endEven
	MOVL -4(DI)(R9*4), AX        // s1 of the last low sample
	MOVL DX, CX
	ADDL $1, CX
	SARL $1, CX
	SUBL CX, AX                  // s0[sn-1]
	MOVQ R8, R15
	SHLQ $2, R15
	MOVL AX, -4(SI)(R15*1)       // tmp[width-1]
	ADDL AX, BX
	SARL $1, BX
	ADDL DX, BX
	MOVL BX, -8(SI)(R15*1)       // tmp[width-2]
	JMP  copyRow
endEven:
	MOVL BX, AX
	MOVL DX, BX
	ADDL AX, BX                  // h[sn-1] = d1[sn-1] + s0[sn-1]
	MOVQ R8, R15
	SHLQ $2, R15
	MOVL BX, -4(SI)(R15*1)

copyRow:
	// data[0:width] = tmp[0:width].
	MOVQ R8, R12
	XORQ R13, R13
copyLoop:
	CMPQ R12, $8
	JLT  copyQuad
	VMOVDQU (SI)(R13*4), Y0
	VMOVDQU Y0, (DI)(R13*4)
	ADDQ $8, R13
	SUBQ $8, R12
	JMP  copyLoop
copyQuad:
	CMPQ R12, $4
	JLT  copyTail
	VMOVDQU (SI)(R13*4), X0
	VMOVDQU X0, (DI)(R13*4)
	ADDQ $4, R13
	SUBQ $4, R12
copyTail:
	TESTQ R12, R12
	JZ   rowDone
copyScalar:
	MOVL (SI)(R13*4), AX
	MOVL AX, (DI)(R13*4)
	INCQ R13
	DECQ R12
	JNZ  copyScalar

rowDone:
	VZEROUPPER
	RET

GLOBL ·inv53RowTwos<>(SB), RODATA|NOPTR, $16
DATA ·inv53RowTwos<>+0(SB)/8, $0x0000000200000002
DATA ·inv53RowTwos<>+8(SB)/8, $0x0000000200000002
