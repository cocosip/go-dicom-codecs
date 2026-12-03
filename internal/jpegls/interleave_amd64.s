//go:build amd64 && !purego

#include "textflag.h"

// func interleave3Bytes(dst, r0, r1, r2 []byte)
//
// Interleaves whole blocks of sixteen pixels from three byte rows, writing
// three bytes per pixel. The caller passes only whole blocks.
TEXT ·interleave3Bytes(SB), NOSPLIT, $0-96
	MOVQ dst_base+0(FP), DI
	MOVQ r0_base+24(FP), SI
	MOVQ r1_base+48(FP), BX
	MOVQ r2_base+72(FP), CX
	MOVQ r0_len+32(FP), R8
	SHRQ $4, R8
	JZ   done

loop:
	MOVOU (SI), X6
	MOVOU (BX), X7
	MOVOU (CX), X8

	// output chunk 0
	MOVOU X6, X0
	PSHUFB ·interleaveMask0_0(SB), X0
	MOVOU X7, X1
	PSHUFB ·interleaveMask0_1(SB), X1
	POR X1, X0
	MOVOU X8, X2
	PSHUFB ·interleaveMask0_2(SB), X2
	POR X2, X0
	MOVOU X0, 0(DI)

	// output chunk 1
	MOVOU X6, X0
	PSHUFB ·interleaveMask1_0(SB), X0
	MOVOU X7, X1
	PSHUFB ·interleaveMask1_1(SB), X1
	POR X1, X0
	MOVOU X8, X2
	PSHUFB ·interleaveMask1_2(SB), X2
	POR X2, X0
	MOVOU X0, 16(DI)

	// output chunk 2
	MOVOU X6, X0
	PSHUFB ·interleaveMask2_0(SB), X0
	MOVOU X7, X1
	PSHUFB ·interleaveMask2_1(SB), X1
	POR X1, X0
	MOVOU X8, X2
	PSHUFB ·interleaveMask2_2(SB), X2
	POR X2, X0
	MOVOU X0, 32(DI)

	ADDQ $48, DI
	ADDQ $16, SI
	ADDQ $16, BX
	ADDQ $16, CX
	DECQ R8
	JNZ  loop

done:
	RET

// func cpuid(eax, ecx uint32) (a, b, c, d uint32)
TEXT ·cpuid(SB), NOSPLIT, $0-24
	MOVL eax+0(FP), AX
	MOVL ecx+4(FP), CX
	MOVQ BX, R11
	CPUID
	MOVL AX, a+8(FP)
	MOVL BX, b+12(FP)
	MOVL CX, c+16(FP)
	MOVL DX, d+20(FP)
	MOVQ R11, BX
	RET

GLOBL ·interleaveMask0_0(SB), RODATA|NOPTR, $16
DATA ·interleaveMask0_0+0(SB)/8, $0x8002808001808000
DATA ·interleaveMask0_0+8(SB)/8, $0x0580800480800380

GLOBL ·interleaveMask0_1(SB), RODATA|NOPTR, $16
DATA ·interleaveMask0_1+0(SB)/8, $0x0280800180800080
DATA ·interleaveMask0_1+8(SB)/8, $0x8080048080038080

GLOBL ·interleaveMask0_2(SB), RODATA|NOPTR, $16
DATA ·interleaveMask0_2+0(SB)/8, $0x8080018080008080
DATA ·interleaveMask0_2+8(SB)/8, $0x8004808003808002

GLOBL ·interleaveMask1_0(SB), RODATA|NOPTR, $16
DATA ·interleaveMask1_0+0(SB)/8, $0x8080078080068080
DATA ·interleaveMask1_0+8(SB)/8, $0x800a808009808008

GLOBL ·interleaveMask1_1(SB), RODATA|NOPTR, $16
DATA ·interleaveMask1_1+0(SB)/8, $0x8007808006808005
DATA ·interleaveMask1_1+8(SB)/8, $0x0a80800980800880

GLOBL ·interleaveMask1_2(SB), RODATA|NOPTR, $16
DATA ·interleaveMask1_2+0(SB)/8, $0x0780800680800580
DATA ·interleaveMask1_2+8(SB)/8, $0x8080098080088080

GLOBL ·interleaveMask2_0(SB), RODATA|NOPTR, $16
DATA ·interleaveMask2_0+0(SB)/8, $0x0d80800c80800b80
DATA ·interleaveMask2_0+8(SB)/8, $0x80800f80800e8080

GLOBL ·interleaveMask2_1(SB), RODATA|NOPTR, $16
DATA ·interleaveMask2_1+0(SB)/8, $0x80800c80800b8080
DATA ·interleaveMask2_1+8(SB)/8, $0x800f80800e80800d

GLOBL ·interleaveMask2_2(SB), RODATA|NOPTR, $16
DATA ·interleaveMask2_2+0(SB)/8, $0x800c80800b80800a
DATA ·interleaveMask2_2+8(SB)/8, $0x0f80800e80800d80
