//go:build amd64 && !purego

#include "textflag.h"

// func ConvertU8(dst []byte, src []int32, add, lo, hi int32)
//
// Adds add, clamps into [lo, hi] and writes one byte per sample, four samples
// per iteration. The clamp bounds select the sample range, so the same kernel
// serves signed and unsigned planes; PSHUFB drops the high bytes.
TEXT ·ConvertU8(SB), NOSPLIT, $0-60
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

	SHRQ $2, R9
	JZ   tail

loop:
	MOVOU (SI), X0
	VPADDD X4, X0, X0
	PMAXSD X2, X0
	PMINSD X3, X0
	PSHUFB ·u8Pack<>(SB), X0
	MOVL   X0, (DI)
	ADDQ   $16, SI
	ADDQ   $4, DI
	DECQ   R9
	JNZ  loop

tail:
	RET

// func InterleaveU8x3(dst []byte, c0, c1, c2 []int32, add, lo, hi int32)
//
// Packs four pixels of three component planes into twelve interleaved bytes.
// Each plane's placement mask selects the low byte of its four dwords and puts
// them at the red, green or blue byte positions, so one PSHUFB per plane both
// narrows and interleaves.
TEXT ·InterleaveU8x3(SB), NOSPLIT, $0-108
	MOVQ dst_base+0(FP), DI
	MOVQ c0_base+24(FP), SI
	MOVQ c1_base+48(FP), R8
	MOVQ c2_base+72(FP), R9
	MOVQ c0_len+32(FP), CX
	MOVL add+96(FP), AX
	MOVD AX, X8
	PSHUFD $0, X8, X8
	MOVL lo+100(FP), AX
	MOVD AX, X9
	PSHUFD $0, X9, X9
	MOVL hi+104(FP), AX
	MOVD AX, X10
	PSHUFD $0, X10, X10

	SHRQ $2, CX
	JZ   tail

loop:
	MOVOU (SI), X0
	VPADDD X8, X0, X0
	PMAXSD X9, X0
	PMINSD X10, X0
	MOVOU (R8), X1
	VPADDD X8, X1, X1
	PMAXSD X9, X1
	PMINSD X10, X1
	MOVOU (R9), X2
	VPADDD X8, X2, X2
	PMAXSD X9, X2
	PMINSD X10, X2
	PSHUFB ·rgb8R<>(SB), X0
	PSHUFB ·rgb8G<>(SB), X1
	PSHUFB ·rgb8B<>(SB), X2
	POR    X1, X0
	POR    X2, X0
	MOVQ   X0, (DI)
	PSHUFD $0xEE, X0, X1
	MOVL   X1, 8(DI)
	ADDQ   $16, SI
	ADDQ   $16, R8
	ADDQ   $16, R9
	ADDQ   $12, DI
	DECQ   CX
	JNZ  loop

tail:
	RET

// func InterleaveU8x4(dst []byte, c0, c1, c2, c3 []int32, add, lo, hi int32)
//
// Packs four pixels of four component planes into sixteen interleaved bytes:
// one PSHUFB per plane narrows it to four bytes in the low dword, then two word
// and one dword unpack interleave the four planes.
TEXT ·InterleaveU8x4(SB), NOSPLIT, $0-132
	MOVQ dst_base+0(FP), DI
	MOVQ c0_base+24(FP), SI
	MOVQ c1_base+48(FP), R8
	MOVQ c2_base+72(FP), R9
	MOVQ c3_base+96(FP), R10
	MOVQ c0_len+32(FP), CX
	MOVL add+120(FP), AX
	MOVD AX, X8
	PSHUFD $0, X8, X8
	MOVL lo+124(FP), AX
	MOVD AX, X9
	PSHUFD $0, X9, X9
	MOVL hi+128(FP), AX
	MOVD AX, X10
	PSHUFD $0, X10, X10

	SHRQ $2, CX
	JZ   tail

loop:
	MOVOU (SI), X0
	VPADDD X8, X0, X0
	PMAXSD X9, X0
	PMINSD X10, X0
	MOVOU (R8), X1
	VPADDD X8, X1, X1
	PMAXSD X9, X1
	PMINSD X10, X1
	MOVOU (R9), X2
	VPADDD X8, X2, X2
	PMAXSD X9, X2
	PMINSD X10, X2
	MOVOU (R10), X3
	VPADDD X8, X3, X3
	PMAXSD X9, X3
	PMINSD X10, X3
	PSHUFB ·u8Pack<>(SB), X0
	PSHUFB ·u8Pack<>(SB), X1
	PSHUFB ·u8Pack<>(SB), X2
	PSHUFB ·u8Pack<>(SB), X3
	VPUNPCKLBW X1, X0, X0
	VPUNPCKLBW X3, X2, X2
	VPUNPCKLWD X2, X0, X0
	MOVOU X0, (DI)
	ADDQ  $16, SI
	ADDQ  $16, R8
	ADDQ  $16, R9
	ADDQ  $16, R10
	ADDQ  $16, DI
	DECQ  CX
	JNZ loop

tail:
	RET

// func InterleaveU16x3(dst []byte, c0, c1, c2 []int32, add, lo, hi, mask int32)
//
// Packs four pixels of three component planes into twenty-four interleaved
// little-endian 16-bit samples. Each plane narrows to four words, the red and
// green planes interleave into word pairs, and four placement masks spread the
// pairs and the blue words over the two output registers.
TEXT ·InterleaveU16x3(SB), NOSPLIT, $0-112
	MOVQ dst_base+0(FP), DI
	MOVQ c0_base+24(FP), SI
	MOVQ c1_base+48(FP), R8
	MOVQ c2_base+72(FP), R9
	MOVQ c0_len+32(FP), CX
	MOVL add+96(FP), AX
	MOVD AX, X8
	PSHUFD $0, X8, X8
	MOVL lo+100(FP), AX
	MOVD AX, X9
	PSHUFD $0, X9, X9
	MOVL hi+104(FP), AX
	MOVD AX, X10
	PSHUFD $0, X10, X10
	MOVL mask+108(FP), AX
	MOVD AX, X11
	PSHUFD $0, X11, X11

	SHRQ $2, CX
	JZ   tail

loop:
	MOVOU (SI), X0
	VPADDD X8, X0, X0
	PMAXSD X9, X0
	PMINSD X10, X0
	VPAND  X11, X0, X0
	PSHUFB ·u16Pack<>(SB), X0
	MOVOU (R8), X1
	VPADDD X8, X1, X1
	PMAXSD X9, X1
	PMINSD X10, X1
	VPAND  X11, X1, X1
	PSHUFB ·u16Pack<>(SB), X1
	MOVOU (R9), X2
	VPADDD X8, X2, X2
	PMAXSD X9, X2
	PMINSD X10, X2
	VPAND  X11, X2, X2
	PSHUFB ·u16Pack<>(SB), X2
	VPUNPCKLWD X1, X0, X3
	MOVOU      X3, X4
	PSHUFB     ·rgb16Pair0<>(SB), X3
	MOVOU      X2, X5
	PSHUFB     ·rgb16Blue0<>(SB), X5
	POR        X5, X3
	PSHUFB     ·rgb16Pair1<>(SB), X4
	PSHUFB     ·rgb16Blue1<>(SB), X2
	POR        X2, X4
	MOVOU      X3, (DI)
	MOVQ       X4, 16(DI)
	ADDQ       $16, SI
	ADDQ       $16, R8
	ADDQ       $16, R9
	ADDQ       $24, DI
	DECQ       CX
	JNZ        loop

tail:
	RET

// func InterleaveU16x4(dst []byte, c0, c1, c2, c3 []int32, add, lo, hi, mask int32)
//
// Packs four pixels of four component planes into thirty-two interleaved
// little-endian 16-bit samples. Each plane narrows to four words, then two word
// unpacks pair the planes and two dword unpacks interleave the pairs into the
// low and high output registers.
TEXT ·InterleaveU16x4(SB), NOSPLIT, $0-136
	MOVQ dst_base+0(FP), DI
	MOVQ c0_base+24(FP), SI
	MOVQ c1_base+48(FP), R8
	MOVQ c2_base+72(FP), R9
	MOVQ c3_base+96(FP), R10
	MOVQ c0_len+32(FP), CX
	MOVL add+120(FP), AX
	MOVD AX, X8
	PSHUFD $0, X8, X8
	MOVL lo+124(FP), AX
	MOVD AX, X9
	PSHUFD $0, X9, X9
	MOVL hi+128(FP), AX
	MOVD AX, X10
	PSHUFD $0, X10, X10
	MOVL mask+132(FP), AX
	MOVD AX, X11
	PSHUFD $0, X11, X11

	SHRQ $2, CX
	JZ   tail

loop:
	MOVOU (SI), X0
	VPADDD X8, X0, X0
	PMAXSD X9, X0
	PMINSD X10, X0
	VPAND  X11, X0, X0
	PSHUFB ·u16Pack<>(SB), X0
	MOVOU (R8), X1
	VPADDD X8, X1, X1
	PMAXSD X9, X1
	PMINSD X10, X1
	VPAND  X11, X1, X1
	PSHUFB ·u16Pack<>(SB), X1
	MOVOU (R9), X2
	VPADDD X8, X2, X2
	PMAXSD X9, X2
	PMINSD X10, X2
	VPAND  X11, X2, X2
	PSHUFB ·u16Pack<>(SB), X2
	MOVOU (R10), X3
	VPADDD X8, X3, X3
	PMAXSD X9, X3
	PMINSD X10, X3
	VPAND  X11, X3, X3
	PSHUFB ·u16Pack<>(SB), X3
	VPUNPCKLWD X1, X0, X4
	VPUNPCKLWD X3, X2, X5
	VPUNPCKHDQ X5, X4, X6
	VPUNPCKLDQ X5, X4, X4
	MOVOU      X4, (DI)
	MOVOU      X6, 16(DI)
	ADDQ       $16, SI
	ADDQ       $16, R8
	ADDQ       $16, R9
	ADDQ       $16, R10
	ADDQ       $32, DI
	DECQ       CX
	JNZ        loop

tail:
	RET

// func InterleaveU8x3RCT(dst []byte, y, cb, cr []int32, add, lo, hi int32)
//
// Reconstructs g = y - ((cb+cr)>>2), r = cr+g and b = cb+g for four pixels,
// then packs them into twelve interleaved bytes with the same placement masks
// as InterleaveU8x3. Folding the reversible color transform into the packer
// saves a pass over the three planes.
TEXT ·InterleaveU8x3RCT(SB), NOSPLIT, $0-108
	MOVQ dst_base+0(FP), DI
	MOVQ y_base+24(FP), SI
	MOVQ cb_base+48(FP), R8
	MOVQ cr_base+72(FP), R9
	MOVQ y_len+32(FP), CX
	MOVL add+96(FP), AX
	MOVD AX, X8
	PSHUFD $0, X8, X8
	MOVL lo+100(FP), AX
	MOVD AX, X9
	PSHUFD $0, X9, X9
	MOVL hi+104(FP), AX
	MOVD AX, X10
	PSHUFD $0, X10, X10

	SHRQ $2, CX
	JZ   tail

loop:
	MOVOU (SI), X0
	MOVOU (R8), X1
	MOVOU (R9), X2
	VPADDD X2, X1, X3
	VPSRAD $2, X3, X3
	VPSUBD X3, X0, X4            // g
	VPADDD X4, X2, X0            // r
	VPADDD X4, X1, X1            // b
	VPADDD X8, X0, X0
	PMAXSD X9, X0
	PMINSD X10, X0
	VPADDD X8, X4, X4
	PMAXSD X9, X4
	PMINSD X10, X4
	VPADDD X8, X1, X1
	PMAXSD X9, X1
	PMINSD X10, X1
	PSHUFB ·rgb8R<>(SB), X0
	PSHUFB ·rgb8G<>(SB), X4
	PSHUFB ·rgb8B<>(SB), X1
	POR    X4, X0
	POR    X1, X0
	MOVQ   X0, (DI)
	PSHUFD $0xEE, X0, X3
	MOVL   X3, 8(DI)
	ADDQ   $16, SI
	ADDQ   $16, R8
	ADDQ   $16, R9
	ADDQ   $12, DI
	DECQ   CX
	JNZ  loop

tail:
	RET

// func InterleaveU16x3RCT(dst []byte, y, cb, cr []int32, add, lo, hi, mask int32)
//
// InterleaveU16x3 over Y/Cb/Cr planes. The color transform runs on the four
// dwords first; the packing then follows the plain three-component kernel.
TEXT ·InterleaveU16x3RCT(SB), NOSPLIT, $0-112
	MOVQ dst_base+0(FP), DI
	MOVQ y_base+24(FP), SI
	MOVQ cb_base+48(FP), R8
	MOVQ cr_base+72(FP), R9
	MOVQ y_len+32(FP), CX
	MOVL add+96(FP), AX
	MOVD AX, X8
	PSHUFD $0, X8, X8
	MOVL lo+100(FP), AX
	MOVD AX, X9
	PSHUFD $0, X9, X9
	MOVL hi+104(FP), AX
	MOVD AX, X10
	PSHUFD $0, X10, X10
	MOVL mask+108(FP), AX
	MOVD AX, X11
	PSHUFD $0, X11, X11

	SHRQ $2, CX
	JZ   tail

loop:
	MOVOU (SI), X0
	MOVOU (R8), X1
	MOVOU (R9), X2
	VPADDD X2, X1, X3
	VPSRAD $2, X3, X3
	VPSUBD X3, X0, X4            // g
	VPADDD X4, X2, X0            // r
	VPADDD X4, X1, X1            // b
	VPADDD X8, X0, X0
	PMAXSD X9, X0
	PMINSD X10, X0
	VPAND  X11, X0, X0
	PSHUFB ·u16Pack<>(SB), X0
	VPADDD X8, X4, X4
	PMAXSD X9, X4
	PMINSD X10, X4
	VPAND  X11, X4, X4
	PSHUFB ·u16Pack<>(SB), X4
	VPADDD X8, X1, X1
	PMAXSD X9, X1
	PMINSD X10, X1
	VPAND  X11, X1, X1
	PSHUFB ·u16Pack<>(SB), X1
	VPUNPCKLWD X4, X0, X3
	MOVOU      X3, X5
	PSHUFB     ·rgb16Pair0<>(SB), X3
	MOVOU      X1, X6
	PSHUFB     ·rgb16Blue0<>(SB), X6
	POR        X6, X3
	PSHUFB     ·rgb16Pair1<>(SB), X5
	PSHUFB     ·rgb16Blue1<>(SB), X1
	POR        X1, X5
	MOVOU      X3, (DI)
	MOVQ       X5, 16(DI)
	ADDQ       $16, SI
	ADDQ       $16, R8
	ADDQ       $16, R9
	ADDQ       $24, DI
	DECQ       CX
	JNZ        loop

tail:
	RET

// u8Pack keeps the low byte of each dword in the low four bytes.
GLOBL ·u8Pack<>(SB), RODATA|NOPTR, $16
DATA ·u8Pack<>+0(SB)/8, $0x808080800C080400
DATA ·u8Pack<>+8(SB)/8, $0x8080808080808080

// u16Pack keeps the low two bytes of each dword in the low four words.
GLOBL ·u16Pack<>(SB), RODATA|NOPTR, $16
DATA ·u16Pack<>+0(SB)/8, $0x0D0C090805040100
DATA ·u16Pack<>+8(SB)/8, $0x8080808080808080

// rgb8R/rgb8G/rgb8B scatter the low byte of each source dword to the red,
// green and blue byte of four consecutive pixels.
GLOBL ·rgb8R<>(SB), RODATA|NOPTR, $16
DATA ·rgb8R<>+0(SB)/8, $0x8008808004808000
DATA ·rgb8R<>+8(SB)/8, $0x8080808080800C80
GLOBL ·rgb8G<>(SB), RODATA|NOPTR, $16
DATA ·rgb8G<>+0(SB)/8, $0x0880800480800080
DATA ·rgb8G<>+8(SB)/8, $0x80808080800C8080
GLOBL ·rgb8B<>(SB), RODATA|NOPTR, $16
DATA ·rgb8B<>+0(SB)/8, $0x8080048080008080
DATA ·rgb8B<>+8(SB)/8, $0x808080800C808008

// rgb16Pair0 places red/green word pairs at output word slots 0, 1 and 3, 4
// and 6, 7; rgb16Blue0 places blue words at slots 2 and 5.
GLOBL ·rgb16Pair0<>(SB), RODATA|NOPTR, $16
DATA ·rgb16Pair0<>+0(SB)/8, $0x0504808003020100
DATA ·rgb16Pair0<>+8(SB)/8, $0x0B0A090880800706
GLOBL ·rgb16Blue0<>(SB), RODATA|NOPTR, $16
DATA ·rgb16Blue0<>+0(SB)/8, $0x8080010080808080
DATA ·rgb16Blue0<>+8(SB)/8, $0x8080808003028080

// rgb16Pair1 places red/green word pairs of the fourth pixel at output word
// slots 1 and 2; rgb16Blue1 places the third and fourth blue word at slots 0
// and 3.
GLOBL ·rgb16Pair1<>(SB), RODATA|NOPTR, $16
DATA ·rgb16Pair1<>+0(SB)/8, $0x80800F0E0D0C8080
DATA ·rgb16Pair1<>+8(SB)/8, $0x8080808080808080
GLOBL ·rgb16Blue1<>(SB), RODATA|NOPTR, $16
DATA ·rgb16Blue1<>+0(SB)/8, $0x0706808080800504
DATA ·rgb16Blue1<>+8(SB)/8, $0x8080808080808080
