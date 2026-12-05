//go:build amd64 && !purego

#include "textflag.h"

// func Transpose4x4(dst []int32, dstStride int, src []int32, srcStride int)
//
// dst[i*dstStride+j] = src[j*srcStride+i] for i, j in 0..3. Uses the VEX forms,
// matching the other amd64 kernels in this module.
TEXT ·Transpose4x4(SB), NOSPLIT, $0-64
	MOVQ dst_base+0(FP), DI
	MOVQ dstStride+24(FP), R8
	SHLQ $2, R8
	MOVQ src_base+32(FP), SI
	MOVQ srcStride+56(FP), R9
	SHLQ $2, R9

	MOVOU (SI), X0
	ADDQ  R9, SI
	MOVOU (SI), X1
	ADDQ  R9, SI
	MOVOU (SI), X2
	ADDQ  R9, SI
	MOVOU (SI), X3

	VPUNPCKLDQ X1, X0, X4
	VPUNPCKHDQ X1, X0, X0
	VPUNPCKLDQ X3, X2, X5
	VPUNPCKHDQ X3, X2, X2

	VPUNPCKLQDQ X5, X4, X6
	VPUNPCKHQDQ X5, X4, X4
	VPUNPCKLQDQ X2, X0, X7
	VPUNPCKHQDQ X2, X0, X0

	MOVOU X6, (DI)
	ADDQ  R8, DI
	MOVOU X4, (DI)
	ADDQ  R8, DI
	MOVOU X7, (DI)
	ADDQ  R8, DI
	MOVOU X0, (DI)
	RET

// func Transpose4x4F32(dst []float32, dstStride int, src []float32, srcStride int)
//
// The float32 tile transpose moves bit patterns only, so it is the integer
// kernel with the same instruction sequence.
TEXT ·Transpose4x4F32(SB), NOSPLIT, $0-64
	MOVQ dst_base+0(FP), DI
	MOVQ dstStride+24(FP), R8
	SHLQ $2, R8
	MOVQ src_base+32(FP), SI
	MOVQ srcStride+56(FP), R9
	SHLQ $2, R9

	MOVOU (SI), X0
	ADDQ  R9, SI
	MOVOU (SI), X1
	ADDQ  R9, SI
	MOVOU (SI), X2
	ADDQ  R9, SI
	MOVOU (SI), X3

	VPUNPCKLDQ X1, X0, X4
	VPUNPCKHDQ X1, X0, X0
	VPUNPCKLDQ X3, X2, X5
	VPUNPCKHDQ X3, X2, X2

	VPUNPCKLQDQ X5, X4, X6
	VPUNPCKHQDQ X5, X4, X4
	VPUNPCKLQDQ X2, X0, X7
	VPUNPCKHQDQ X2, X0, X0

	MOVOU X6, (DI)
	ADDQ  R8, DI
	MOVOU X4, (DI)
	ADDQ  R8, DI
	MOVOU X7, (DI)
	ADDQ  R8, DI
	MOVOU X0, (DI)
	RET

// func GatherQuads(dst, src []int32, srcStride, quads, height int)
//
// dst[q*4*height+y*4+l] = src[y*srcStride+4*q+l]. Each pass over a row stores
// all of its quads, so the sixteen columns of a row share one cache line read;
// four quads is the full group of a 64-byte line and is unrolled.
TEXT ·GatherQuads(SB), NOSPLIT, $0-72
	MOVQ dst_base+0(FP), DI
	MOVQ src_base+24(FP), SI
	MOVQ srcStride+48(FP), R8
	SHLQ $2, R8
	MOVQ quads+56(FP), R9
	MOVQ height+64(FP), CX
	TESTQ CX, CX
	JLE   gatherDone
	TESTQ R9, R9
	JLE   gatherDone

	MOVQ CX, R10
	SHLQ $4, R10                  // bytes between quad blocks: 4*height int32
	CMPQ R9, $4
	JNE  rowLoop
	LEAQ (R10)(R10*2), R11        // 3*R10

quad4Loop:
	MOVOU (SI), X0
	MOVOU 16(SI), X1
	MOVOU 32(SI), X2
	MOVOU 48(SI), X3
	MOVOU X0, (DI)
	MOVOU X1, (DI)(R10*1)
	MOVOU X2, (DI)(R10*2)
	MOVOU X3, (DI)(R11*1)
	ADDQ  R8, SI
	ADDQ  $16, DI
	DECQ  CX
	JNZ   quad4Loop
	RET

rowLoop:
	MOVQ SI, R12                  // start of this source row
	MOVQ DI, R13                  // first quad block of this row
	MOVQ R9, R14

quadLoop:
	MOVOU (R12), X0
	MOVOU X0, (R13)
	ADDQ  $16, R12
	ADDQ  R10, R13
	DECQ  R14
	JNZ   quadLoop
	ADDQ  R8, SI
	ADDQ  $16, DI
	DECQ  CX
	JNZ   rowLoop
	RET

gatherDone:
	RET

// func ScatterQuads(dst []int32, dstStride int, src []int32, quads, height int)
//
// dst[y*dstStride+4*q+l] = src[q*4*height+y*4+l], the mirror of GatherQuads.
TEXT ·ScatterQuads(SB), NOSPLIT, $0-72
	MOVQ dst_base+0(FP), DI
	MOVQ dstStride+24(FP), R8
	SHLQ $2, R8
	MOVQ src_base+32(FP), SI
	MOVQ quads+56(FP), R9
	MOVQ height+64(FP), CX
	TESTQ CX, CX
	JLE   scatterDone
	TESTQ R9, R9
	JLE   scatterDone

	MOVQ CX, R10
	SHLQ $4, R10                  // bytes between quad blocks: 4*height int32
	CMPQ R9, $4
	JNE  rowLoop
	LEAQ (R10)(R10*2), R11        // 3*R10

quad4Loop:
	MOVOU (SI), X0
	MOVOU (SI)(R10*1), X1
	MOVOU (SI)(R10*2), X2
	MOVOU (SI)(R11*1), X3
	MOVOU X0, (DI)
	MOVOU X1, 16(DI)
	MOVOU X2, 32(DI)
	MOVOU X3, 48(DI)
	ADDQ  R8, DI
	ADDQ  $16, SI
	DECQ  CX
	JNZ   quad4Loop
	RET

rowLoop:
	MOVQ SI, R12                  // start of the first quad block of this row
	MOVQ DI, R13                  // start of this destination row
	MOVQ R9, R14

quadLoop:
	MOVOU (R12), X0
	MOVOU X0, (R13)
	ADDQ  R10, R12
	ADDQ  $16, R13
	DECQ  R14
	JNZ   quadLoop
	ADDQ  $16, SI
	ADDQ  R8, DI
	DECQ  CX
	JNZ   rowLoop
	RET

scatterDone:
	RET

// func GatherQuadsF32(dst, src []float32, srcStride, quads, height int)
//
// The float32 quad gather moves bit patterns only, and a float32 has the same
// width as an int32, so the frame layout and addressing of the integer kernel
// are identical and this is a tail call.
TEXT ·GatherQuadsF32(SB), NOSPLIT, $0-72
	JMP ·GatherQuads(SB)

// func ScatterQuadsF32(dst []float32, dstStride int, src []float32, quads, height int)
//
// The float32 quad scatter is ScatterQuads over the same four-byte elements.
TEXT ·ScatterQuadsF32(SB), NOSPLIT, $0-72
	JMP ·ScatterQuads(SB)
