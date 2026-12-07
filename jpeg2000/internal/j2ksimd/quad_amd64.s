//go:build amd64 && !purego

#include "textflag.h"

// func PrepareQuadPair(cb []uint32, top, below, shift int, eQ []int32, s []uint32) uint32
//
// Derives two horizontally adjacent cleanup quads (four columns, eight samples)
// at once. The two row slices load as four contiguous words each; the unpack
// interleaves them into the quad-major order [top0,bottom0,top1,bottom1,...], so
// lanes 0..3 are the first quad and lanes 4..7 the second.
//
// Frame: cb 0..23, top 24, below 32, shift 40, eQ 48..71, s 72..95, ret 96.
TEXT ·PrepareQuadPair(SB), NOSPLIT, $0-100
	MOVQ cb_base+0(FP), AX
	MOVQ top+24(FP), BX
	MOVQ below+32(FP), CX
	MOVQ eQ_base+48(FP), DI
	MOVQ s_base+72(FP), SI

	LEAQ (AX)(BX*4), R8
	LEAQ (AX)(CX*4), R9
	VMOVDQU (R8), X0
	VMOVDQU (R9), X1
	VPUNPCKLDQ X1, X0, X2
	VPUNPCKHDQ X1, X0, X3
	VINSERTI128 $1, X3, Y2, Y0

	// val = ((t+t) >> p) &^ 1. The doubled word keeps only the magnitude
	// because the sign lives in bit 31, so no per-sample masking is needed.
	VMOVD shift+40(FP), X4
	VPADDD Y0, Y0, Y1
	VPSRLD X4, Y1, Y1
	VPAND ·kNot1<>(SB), Y1, Y1

	// s = val - 2 + sign, written for every lane; the writer only reads the
	// lanes whose rho bit is set.
	VPSRLD $31, Y0, Y6
	VPSUBD ·k2<>(SB), Y1, Y3
	VPADDD Y6, Y3, Y3
	VMOVDQU Y3, (SI)

	// Significance mask: all ones where val is nonzero.
	VPXOR Y5, Y5, Y5
	VPCMPEQD Y5, Y1, Y7
	VPCMPEQD Y5, Y5, Y2
	VPXOR Y2, Y7, Y7

	// Exponent = bits.Len32(val-1), computed through the float exponent field.
	// Values below 2^24 convert exactly; larger ones keep their top 24 bits,
	// which preserves the leading one and therefore the length.
	VPSUBD ·k1<>(SB), Y1, Y4
	VPSRLD $24, Y4, Y6
	VPCMPEQD Y5, Y6, Y6
	VPOR ·kFF00<>(SB), Y6, Y6
	VPAND Y6, Y4, Y4
	VCVTDQ2PS Y4, Y4
	VPSRLD $23, Y4, Y4
	VPSUBD ·k126<>(SB), Y4, Y4
	VPMAXSD Y5, Y4, Y4
	VPAND Y7, Y4, Y4
	VMOVDQU Y4, (DI)

	// Horizontal maxima: each 128-bit half ends up holding its quad's maximum.
	// The exponent copy in Y9 stays live for the equal-to-maximum mask below.
	VMOVDQA Y4, Y9
	VPSHUFD $0x4E, Y4, Y6
	VPMAXSD Y6, Y4, Y4
	VPSHUFD $0xB1, Y4, Y6
	VPMAXSD Y6, Y4, Y4
	VPCMPEQD Y4, Y9, Y9
	VPAND Y7, Y9, Y9
	VPEXTRD $0, X4, AX
	VEXTRACTI128 $1, Y4, X6
	VPEXTRD $0, X6, R10

	// Expected-significance bits: the significant samples whose exponent equals
	// their quad's maximum, reduced to one nibble per quad.
	VPAND ·kBits<>(SB), Y9, Y9
	VEXTRACTI128 $1, Y9, X6
	VPOR X6, X9, X9
	VPSHUFD $0x4E, X9, X6
	VPOR X6, X9, X9
	VPSHUFD $0xB1, X9, X6
	VPOR X6, X9, X9
	VPEXTRD $0, X9, R12

	// Significance bits, one lane mask per sample, reduced to eight bits:
	// bits 0..3 are rho0 and bits 4..7 are rho1.
	VPAND ·kBits<>(SB), Y7, Y7
	VEXTRACTI128 $1, Y7, X6
	VPOR X6, X7, X7
	VPSHUFD $0x4E, X7, X6
	VPOR X6, X7, X7
	VPSHUFD $0xB1, X7, X6
	VPOR X6, X7, X7
	VPEXTRD $0, X7, R11

	SHLL $8, AX
	SHLL $16, R10
	SHLL $24, R12
	ORL R11, AX
	ORL R10, AX
	ORL R12, AX
	MOVL AX, ret+96(FP)
	VZEROUPPER
	RET

GLOBL ·kNot1<>(SB), RODATA|NOPTR, $32
DATA ·kNot1<>+0(SB)/8, $0xFFFFFFFEFFFFFFFE
DATA ·kNot1<>+8(SB)/8, $0xFFFFFFFEFFFFFFFE
DATA ·kNot1<>+16(SB)/8, $0xFFFFFFFEFFFFFFFE
DATA ·kNot1<>+24(SB)/8, $0xFFFFFFFEFFFFFFFE

GLOBL ·k2<>(SB), RODATA|NOPTR, $32
DATA ·k2<>+0(SB)/8, $0x0000000200000002
DATA ·k2<>+8(SB)/8, $0x0000000200000002
DATA ·k2<>+16(SB)/8, $0x0000000200000002
DATA ·k2<>+24(SB)/8, $0x0000000200000002

GLOBL ·k1<>(SB), RODATA|NOPTR, $32
DATA ·k1<>+0(SB)/8, $0x0000000100000001
DATA ·k1<>+8(SB)/8, $0x0000000100000001
DATA ·k1<>+16(SB)/8, $0x0000000100000001
DATA ·k1<>+24(SB)/8, $0x0000000100000001

GLOBL ·kFF00<>(SB), RODATA|NOPTR, $32
DATA ·kFF00<>+0(SB)/8, $0xFFFFFF00FFFFFF00
DATA ·kFF00<>+8(SB)/8, $0xFFFFFF00FFFFFF00
DATA ·kFF00<>+16(SB)/8, $0xFFFFFF00FFFFFF00
DATA ·kFF00<>+24(SB)/8, $0xFFFFFF00FFFFFF00

GLOBL ·k126<>(SB), RODATA|NOPTR, $32
DATA ·k126<>+0(SB)/8, $0x0000007E0000007E
DATA ·k126<>+8(SB)/8, $0x0000007E0000007E
DATA ·k126<>+16(SB)/8, $0x0000007E0000007E
DATA ·k126<>+24(SB)/8, $0x0000007E0000007E

// kBits turns a lane-wide significance mask into its sample bit.
GLOBL ·kBits<>(SB), RODATA|NOPTR, $32
DATA ·kBits<>+0(SB)/8, $0x0000000200000001
DATA ·kBits<>+8(SB)/8, $0x0000000800000004
DATA ·kBits<>+16(SB)/8, $0x0000002000000010
DATA ·kBits<>+24(SB)/8, $0x0000008000000040
