//go:build amd64 && !purego

#include "textflag.h"

// func ConvertU16(dst []byte, src []int32, add, lo, hi, mask int32)
//
// Adds add, clamps into [lo, hi], masks to the sample depth and writes each
// sample as two little-endian bytes, four samples per iteration. PSHUFB can
// then drop the two high bytes of every dword and pack the rest for signed and
// unsigned planes alike.
TEXT ·ConvertU16(SB), NOSPLIT, $0-64
	MOVQ dst_base+0(FP), DI
	MOVQ src_base+24(FP), SI
	MOVQ src_len+32(FP), R9
	MOVL add+48(FP), AX
	MOVD AX, X4
	PSHUFD $0, X4, X4
	MOVL lo+52(FP), AX
	MOVD AX, X2
	PSHUFD $0, X2, X2
	MOVL hi+56(FP), AX
	MOVD AX, X3
	PSHUFD $0, X3, X3
	MOVL mask+60(FP), AX
	MOVD AX, X5
	PSHUFD $0, X5, X5

	SHRQ $2, R9
	JZ   tail

loop:
	MOVOU (SI), X0
	VPADDD X4, X0, X0
	PMAXSD X2, X0
	PMINSD X3, X0
	VPAND  X5, X0, X0
	PSHUFB ·u16Mask<>(SB), X0
	MOVQ   X0, (DI)
	ADDQ   $16, SI
	ADDQ   $8, DI
	DECQ   R9
	JNZ  loop

tail:
	RET

GLOBL ·u16Mask<>(SB), RODATA|NOPTR, $16
DATA ·u16Mask<>+0(SB)/8, $0x0D0C090805040100
DATA ·u16Mask<>+8(SB)/8, $0x8080808080808080
