//go:build amd64 && !purego

#include "textflag.h"

// func yCbCrRowAVX2(y, cb, cr, out *byte, count int)
//
// Converts count luma samples of one row to interleaved RGB. Chroma must
// already be at full width (fancy upsampled for 4:2:2). The arithmetic is
// libjpeg's build_ycc_rgb_table / ycc_rgb_convert: R and B round with
// ONE_HALF before the shift, and G adds both scaled terms before rounding.
TEXT ·yCbCrRowAVX2(SB), NOSPLIT|NOFRAME, $0-40
	MOVQ y+0(FP), SI
	MOVQ cb+8(FP), BX
	MOVQ cr+16(FP), CX
	MOVQ out+24(FP), DI
	MOVQ count+32(FP), DX
	VMOVDQU ·colorCbB(SB), Y9
	VMOVDQU ·colorCrG(SB), Y10
	VMOVDQU ·colorCbG(SB), Y11
	VMOVDQU ·colorCrR(SB), Y12
	VPXOR Y13, Y13, Y13
	VMOVDQU ·color128(SB), Y14
	VMOVDQU ·color255(SB), Y15
	TESTQ DX, DX
	JLE done

loop:
	// Luma samples as 8 x int32.
	VMOVQ 0(SI), X0
	VPMOVZXBD X0, Y0

	// Chroma samples as 8 x int32.
	VMOVQ 0(BX), X1
	VPMOVZXBD X1, Y1
	VMOVQ 0(CX), X2
	VPMOVZXBD X2, Y2
	VPSUBD Y14, Y1, Y1
	VPSUBD Y14, Y2, Y2

	// rAdd = (91881*(cr-128) + 32768) >> 16
	VPMULLD Y12, Y2, Y3
	VPADDD ·colorHalf(SB), Y3, Y3
	VPSRAD $16, Y3, Y3
	// gAdd = ((-22554*(cb-128) + 32768) + -46802*(cr-128)) >> 16
	VPMULLD Y11, Y1, Y4
	VPMULLD Y10, Y2, Y5
	VPADDD Y5, Y4, Y4
	VPADDD ·colorHalf(SB), Y4, Y4
	VPSRAD $16, Y4, Y4
	// bAdd = (116130*(cb-128) + 32768) >> 16
	VPMULLD Y9, Y1, Y5
	VPADDD ·colorHalf(SB), Y5, Y5
	VPSRAD $16, Y5, Y5

	VPADDD Y3, Y0, Y3
	VPADDD Y4, Y0, Y4
	VPADDD Y5, Y0, Y5
	VPMAXSD Y13, Y3, Y3
	VPMINSD Y15, Y3, Y3
	VPMAXSD Y13, Y4, Y4
	VPMINSD Y15, Y4, Y4
	VPMAXSD Y13, Y5, Y5
	VPMINSD Y15, Y5, Y5

	// Pack r/g and b to bytes: lane 0 = r0..r7 and b0..b7, lane 1 = g0..g7.
	VPACKSSDW Y4, Y3, Y6
	VPERMQ $0xD8, Y6, Y6
	VPACKUSWB Y13, Y6, Y6
	VPACKSSDW Y13, Y5, Y7
	VPERMQ $0xD8, Y7, Y7
	VPACKUSWB Y13, Y7, Y7
	VEXTRACTI128 $1, Y6, X4
	VMOVDQA X6, X3
	VMOVDQA X7, X5

	// Pixels 0-3.
	VPUNPCKLBW X4, X3, X6
	VPUNPCKLBW X13, X5, X7
	VPSHUFB ·colorMaskRG(SB), X6, X6
	VPSHUFB ·colorMaskB(SB), X7, X7
	VPOR X7, X6, X6
	VMOVQ X6, 0(DI)
	VPSRLDQ $8, X6, X6
	VMOVD X6, 8(DI)

	// Pixels 4-7.
	VPSRLDQ $4, X3, X3
	VPSRLDQ $4, X4, X4
	VPSRLDQ $4, X5, X5
	VPUNPCKLBW X4, X3, X6
	VPUNPCKLBW X13, X5, X7
	VPSHUFB ·colorMaskRG(SB), X6, X6
	VPSHUFB ·colorMaskB(SB), X7, X7
	VPOR X7, X6, X6
	VMOVQ X6, 12(DI)
	VPSRLDQ $8, X6, X6
	VMOVD X6, 20(DI)

	ADDQ $8, SI
	ADDQ $8, BX
	ADDQ $8, CX
	ADDQ $24, DI
	SUBQ $8, DX
	JGT loop
done:
	VZEROUPPER
	RET

DATA ·colorCbB+0(SB)/4, $0x1c5a2
DATA ·colorCbB+4(SB)/4, $0x1c5a2
DATA ·colorCbB+8(SB)/4, $0x1c5a2
DATA ·colorCbB+12(SB)/4, $0x1c5a2
DATA ·colorCbB+16(SB)/4, $0x1c5a2
DATA ·colorCbB+20(SB)/4, $0x1c5a2
DATA ·colorCbB+24(SB)/4, $0x1c5a2
DATA ·colorCbB+28(SB)/4, $0x1c5a2
GLOBL ·colorCbB(SB), RODATA|NOPTR, $32

DATA ·colorCrG+0(SB)/4, $0xffff492e
DATA ·colorCrG+4(SB)/4, $0xffff492e
DATA ·colorCrG+8(SB)/4, $0xffff492e
DATA ·colorCrG+12(SB)/4, $0xffff492e
DATA ·colorCrG+16(SB)/4, $0xffff492e
DATA ·colorCrG+20(SB)/4, $0xffff492e
DATA ·colorCrG+24(SB)/4, $0xffff492e
DATA ·colorCrG+28(SB)/4, $0xffff492e
GLOBL ·colorCrG(SB), RODATA|NOPTR, $32

DATA ·colorCbG+0(SB)/4, $0xffffa7e6
DATA ·colorCbG+4(SB)/4, $0xffffa7e6
DATA ·colorCbG+8(SB)/4, $0xffffa7e6
DATA ·colorCbG+12(SB)/4, $0xffffa7e6
DATA ·colorCbG+16(SB)/4, $0xffffa7e6
DATA ·colorCbG+20(SB)/4, $0xffffa7e6
DATA ·colorCbG+24(SB)/4, $0xffffa7e6
DATA ·colorCbG+28(SB)/4, $0xffffa7e6
GLOBL ·colorCbG(SB), RODATA|NOPTR, $32

DATA ·colorCrR+0(SB)/4, $0x166e9
DATA ·colorCrR+4(SB)/4, $0x166e9
DATA ·colorCrR+8(SB)/4, $0x166e9
DATA ·colorCrR+12(SB)/4, $0x166e9
DATA ·colorCrR+16(SB)/4, $0x166e9
DATA ·colorCrR+20(SB)/4, $0x166e9
DATA ·colorCrR+24(SB)/4, $0x166e9
DATA ·colorCrR+28(SB)/4, $0x166e9
GLOBL ·colorCrR(SB), RODATA|NOPTR, $32

DATA ·colorHalf+0(SB)/4, $0x8000
DATA ·colorHalf+4(SB)/4, $0x8000
DATA ·colorHalf+8(SB)/4, $0x8000
DATA ·colorHalf+12(SB)/4, $0x8000
DATA ·colorHalf+16(SB)/4, $0x8000
DATA ·colorHalf+20(SB)/4, $0x8000
DATA ·colorHalf+24(SB)/4, $0x8000
DATA ·colorHalf+28(SB)/4, $0x8000
GLOBL ·colorHalf(SB), RODATA|NOPTR, $32

DATA ·color128+0(SB)/4, $0x80
DATA ·color128+4(SB)/4, $0x80
DATA ·color128+8(SB)/4, $0x80
DATA ·color128+12(SB)/4, $0x80
DATA ·color128+16(SB)/4, $0x80
DATA ·color128+20(SB)/4, $0x80
DATA ·color128+24(SB)/4, $0x80
DATA ·color128+28(SB)/4, $0x80
GLOBL ·color128(SB), RODATA|NOPTR, $32

DATA ·color255+0(SB)/4, $0xff
DATA ·color255+4(SB)/4, $0xff
DATA ·color255+8(SB)/4, $0xff
DATA ·color255+12(SB)/4, $0xff
DATA ·color255+16(SB)/4, $0xff
DATA ·color255+20(SB)/4, $0xff
DATA ·color255+24(SB)/4, $0xff
DATA ·color255+28(SB)/4, $0xff
GLOBL ·color255(SB), RODATA|NOPTR, $32

DATA ·colorMaskRG+0(SB)/1, $0x00
DATA ·colorMaskRG+1(SB)/1, $0x01
DATA ·colorMaskRG+2(SB)/1, $0x80
DATA ·colorMaskRG+3(SB)/1, $0x02
DATA ·colorMaskRG+4(SB)/1, $0x03
DATA ·colorMaskRG+5(SB)/1, $0x80
DATA ·colorMaskRG+6(SB)/1, $0x04
DATA ·colorMaskRG+7(SB)/1, $0x05
DATA ·colorMaskRG+8(SB)/1, $0x80
DATA ·colorMaskRG+9(SB)/1, $0x06
DATA ·colorMaskRG+10(SB)/1, $0x07
DATA ·colorMaskRG+11(SB)/1, $0x80
DATA ·colorMaskRG+12(SB)/1, $0x80
DATA ·colorMaskRG+13(SB)/1, $0x80
DATA ·colorMaskRG+14(SB)/1, $0x80
DATA ·colorMaskRG+15(SB)/1, $0x80
GLOBL ·colorMaskRG(SB), RODATA|NOPTR, $16

DATA ·colorMaskB+0(SB)/1, $0x80
DATA ·colorMaskB+1(SB)/1, $0x80
DATA ·colorMaskB+2(SB)/1, $0x00
DATA ·colorMaskB+3(SB)/1, $0x80
DATA ·colorMaskB+4(SB)/1, $0x80
DATA ·colorMaskB+5(SB)/1, $0x02
DATA ·colorMaskB+6(SB)/1, $0x80
DATA ·colorMaskB+7(SB)/1, $0x80
DATA ·colorMaskB+8(SB)/1, $0x04
DATA ·colorMaskB+9(SB)/1, $0x80
DATA ·colorMaskB+10(SB)/1, $0x80
DATA ·colorMaskB+11(SB)/1, $0x06
DATA ·colorMaskB+12(SB)/1, $0x80
DATA ·colorMaskB+13(SB)/1, $0x80
DATA ·colorMaskB+14(SB)/1, $0x80
DATA ·colorMaskB+15(SB)/1, $0x80
GLOBL ·colorMaskB(SB), RODATA|NOPTR, $16
