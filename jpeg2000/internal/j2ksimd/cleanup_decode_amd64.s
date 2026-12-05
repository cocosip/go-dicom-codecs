//go:build amd64 && !purego

#include "textflag.h"

// func UnpackMagSgn(dst []int32, src []uint32, shift int)
//
// Magnitude/sign unpack of one cleanup block, eight coefficients per pass:
// dst = ((src & 0x7FFFFFFF) >> shift) with the sign bit of src applied.
//
// Frame: dst 0..23, src 24..47, shift 48..55.
TEXT ·UnpackMagSgn(SB), NOSPLIT, $0-56
	MOVQ dst_base+0(FP), AX
	MOVQ src_base+24(FP), BX
	MOVQ src_len+32(FP), R8
	MOVQ shift+48(FP), CX

	MOVQ R8, R11
	SHRQ $3, R11
	JZ   tail

	// X4 holds the shift for every lane; it must not alias the destination,
	// because a register count operand would then be read per lane.
	VMOVD CX, X4
	VPXOR Y3, Y3, Y3
	VPCMPEQD Y5, Y5, Y5
	VPSRLD $1, Y5, Y3
vecLoop:
	VMOVDQU (BX), Y0
	VPAND Y3, Y0, Y1
	VPSRLD X4, Y1, Y1
	VPSRAD $31, Y0, Y2
	VPXOR Y2, Y1, Y1
	VPSUBD Y2, Y1, Y1
	VMOVDQU Y1, (AX)
	ADDQ $32, BX
	ADDQ $32, AX
	DECQ R11
	JNZ vecLoop
	VZEROUPPER

tail:
	ANDQ $7, R8
	JZ   done
tailLoop:
	MOVL (BX), R9
	MOVL R9, R10
	ANDL $0x7FFFFFFF, R10
	SHRL CL, R10
	SARL $31, R9
	XORL R9, R10
	SUBL R9, R10
	MOVL R10, (AX)
	ADDQ $4, BX
	ADDQ $4, AX
	DECQ R8
	JNZ tailLoop

done:
	RET
