//go:build amd64 && !purego

#include "textflag.h"

// func ConvertMono16(dst []int32, src []byte, mask, dcShift int32, shift uint) int
//
// Normalizes eight samples per iteration: zero-extend each 16-bit sample to 32
// bits, mask it to the stored precision, sign-extend it with the same left and
// right shift pair the scalar path uses (a zero shift leaves unsigned input
// alone) and subtract the DC offset. It returns the number of samples written,
// always a multiple of eight; the caller finishes the tail. src must hold at
// least two bytes per sample of dst.
TEXT ·ConvertMono16(SB), NOSPLIT, $0-72
	MOVQ dst_base+0(FP), DI
	MOVQ dst_len+8(FP), R10
	MOVQ src_base+24(FP), SI
	MOVL mask+48(FP), AX
	MOVD AX, X4
	VPBROADCASTD X4, Y4
	MOVL dcShift+52(FP), AX
	MOVD AX, X5
	VPBROADCASTD X5, Y5
	MOVQ shift+56(FP), CX
	VMOVD CX, X6

	SHRQ $3, R10
	MOVQ R10, R9
	SHLQ $3, R10
	TESTQ R9, R9
	JZ   done

loop:
	VMOVDQU (SI), X0
	VPMOVZXWD X0, Y0
	VPAND   Y4, Y0, Y0
	VPSLLD  X6, Y0, Y0
	VPSRAD  X6, Y0, Y0
	VPSUBD  Y5, Y0, Y0
	VMOVDQU Y0, (DI)
	ADDQ    $16, SI
	ADDQ    $32, DI
	DECQ    R9
	JNZ  loop

done:
	MOVQ R10, ret+64(FP)
	VZEROUPPER
	RET
