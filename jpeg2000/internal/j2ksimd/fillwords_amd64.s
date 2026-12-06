//go:build amd64 && !purego

#include "textflag.h"

// func codeblockWords8(dst []uint32, data []int32, shift uint, maxVal *uint32)
//
// The sign/magnitude transform of eight coefficients per iteration:
// dst[i] = (data[i] < 0 ? 1<<31 : 0) | (|data[i]| << shift). *maxVal receives
// the OR of every shifted magnitude. len(data) is a multiple of eight and never
// exceeds len(dst); the caller finishes any trailing samples.
//
// VPABSD leaves the most negative int32 at 0x80000000, which is the magnitude
// the straight-line form produces too, so both agree on every input. The count
// register X0 is distinct from the shifted register, as a VEX shift requires.
TEXT ·codeblockWords8(SB), NOSPLIT, $0-64
	MOVQ dst_base+0(FP), DI
	MOVQ data_base+24(FP), SI
	MOVQ dst_len+8(FP), R8
	MOVQ shift+48(FP), CX
	MOVQ maxVal+56(FP), DX

	MOVD CX, X0                  // broadcast the shift count
	VMOVDQU ·codeblockSignBit<>(SB), Y5

	SARQ $3, R8                  // number of eight-sample groups
	VPXOR Y1, Y1, Y1             // accumulator: OR of the magnitudes
	XORQ R9, R9
loop:
	CMPQ R9, R8
	JGE  reduce
	VMOVDQU (SI), Y2             // in[8i]
	VPAND Y5, Y2, Y3             // sign bits
	VPABSD Y2, Y4                // |in[8i]|
	VPSLLD X0, Y4, Y4            // val = |in| << shift
	VPOR Y3, Y4, Y3              // signed word
	VPOR Y1, Y4, Y1              // maxVal |= val
	VMOVDQU Y3, (DI)
	ADDQ $32, SI
	ADDQ $32, DI
	INCQ R9
	JMP  loop

reduce:
	// Fold the eight lanes together: the high half, then the two halves of each
	// 64-bit slot, then each pair of dwords.
	VEXTRACTI128 $1, Y1, X2
	VPOR  X2, X1, X1
	VPSHUFD $0x4E, X1, X2
	VPOR  X2, X1, X1
	VPSHUFD $0xB1, X1, X2
	VPOR  X2, X1, X1
	VMOVD X1, AX
	MOVL  AX, (DX)
	VZEROUPPER
	RET

GLOBL ·codeblockSignBit<>(SB), RODATA|NOPTR, $32
DATA ·codeblockSignBit<>+0(SB)/8, $0x8000000080000000
DATA ·codeblockSignBit<>+8(SB)/8, $0x8000000080000000
DATA ·codeblockSignBit<>+16(SB)/8, $0x8000000080000000
DATA ·codeblockSignBit<>+24(SB)/8, $0x8000000080000000

// func maxAbs8(data []int32, out *int32)
//
// The largest absolute value of the eight-sample groups of data, reduced in
// signed lanes. VPABSD leaves the most negative int32 at 0x80000000, which a
// signed maximum reads as the smallest value, so that sample never raises the
// result even when every other sample is zero. len(data) is a multiple of
// eight; the caller covers the tail.
TEXT ·maxAbs8(SB), NOSPLIT, $0-32
	MOVQ data_base+0(FP), SI
	MOVQ data_len+8(FP), R8
	MOVQ out+24(FP), DX

	SARQ $3, R8
	VPXOR Y1, Y1, Y1             // running maximum, starting at zero
	XORQ R9, R9
loop:
	CMPQ R9, R8
	JGE  reduce
	VMOVDQU (SI), Y2
	VPABSD  Y2, Y2
	VPMAXSD Y1, Y2, Y1
	ADDQ $32, SI
	INCQ R9
	JMP  loop

reduce:
	VEXTRACTI128 $1, Y1, X2
	VPMAXSD X1, X2, X1
	VPSHUFD $0x4E, X1, X2
	VPMAXSD X1, X2, X1
	VPSHUFD $0xB1, X1, X2
	VPMAXSD X1, X2, X1
	VMOVD X1, AX
	MOVL  AX, (DX)
	VZEROUPPER
	RET
