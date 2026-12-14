//go:build amd64 && !purego

#include "textflag.h"

// func RoundFloat32ToInt32(dst []int32, src []float32, scale float32) int
//
// Scales eight float32 samples per iteration and converts them to int32 with
// the MXCSR rounding mode, which is round to nearest, ties to even. It returns
// the number of samples written, always a multiple of eight; the caller
// finishes the tail with the scalar loop. src must hold at least len(dst)
// samples.
TEXT ·RoundFloat32ToInt32(SB), NOSPLIT, $0-64
	MOVQ dst_base+0(FP), DI
	MOVQ dst_len+8(FP), R10
	MOVQ src_base+24(FP), SI
	VBROADCASTSS scale+48(FP), Y5

	SHRQ $3, R10
	MOVQ R10, R9
	SHLQ $3, R10
	TESTQ R9, R9
	JZ   done

loop:
	VMOVUPS  (SI), Y0
	VMULPS   Y5, Y0, Y0
	VCVTPS2DQ Y0, Y0
	VMOVDQU  Y0, (DI)
	ADDQ     $32, SI
	ADDQ     $32, DI
	DECQ     R9
	JNZ  loop

done:
	MOVQ R10, ret+56(FP)
	VZEROUPPER
	RET
