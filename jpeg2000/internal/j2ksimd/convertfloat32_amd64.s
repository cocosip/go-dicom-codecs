//go:build amd64 && !purego

#include "textflag.h"

// func ConvertInt32ToFloat32(dst []float32, src []int32, levelShift int32, scale float32) int
//
// Subtracts the level shift, converts eight samples per iteration to float32
// and scales them. Every input this encoder produces fits in 16 bits, so the
// integer-to-float conversion is exact and matches the Go conversion bit for
// bit. It returns the number of samples written, always a multiple of eight;
// the caller finishes the tail. src must hold at least len(dst) samples.
TEXT ·ConvertInt32ToFloat32(SB), NOSPLIT, $0-64
	MOVQ dst_base+0(FP), DI
	MOVQ dst_len+8(FP), R10
	MOVQ src_base+24(FP), SI
	MOVL levelShift+48(FP), AX
	MOVD AX, X4
	VPBROADCASTD X4, Y4
	VBROADCASTSS scale+52(FP), Y5

	SHRQ $3, R10
	MOVQ R10, R9
	SHLQ $3, R10
	TESTQ R9, R9
	JZ   done

loop:
	VMOVDQU (SI), Y0
	VPSUBD  Y4, Y0, Y0
	VCVTDQ2PS Y0, Y0
	VMULPS  Y5, Y0, Y0
	VMOVDQU Y0, (DI)
	ADDQ    $32, SI
	ADDQ    $32, DI
	DECQ    R9
	JNZ  loop

done:
	MOVQ R10, ret+56(FP)
	VZEROUPPER
	RET
