//go:build amd64 && !purego

#include "textflag.h"

// Forward cas0 irreversible 9/7 lifting that ends with the coefficients already
// in the image rows, the writing twin of dwt97oct_amd64.s.
//
// dwt97oct_amd64.s lifts an oct in place, scales it in place a second time and
// deinterleaves it a third time into a result block, which the caller then
// scatters into the image: four extra passes over each oct block. The image row
// of a group holds the oct's eight columns contiguously, so the scaled,
// deinterleaved sample is still one YMM register and one 32-byte store at
// dst[row*dstStride+8*oct]. This kernel therefore lifts the octs of a group in
// place and then walks the rows once, writing every oct of a row before it moves
// on, so the two octs of a group fill their shared 64-byte cache line together
// instead of in two separate passes.
//
// The lifting arithmetic is unchanged (add, multiply, add in the scalar order
// with separate single-precision roundings), so every lane keeps the scalar line
// transform's bits. The trailing padded oct of a group never reaches this
// kernel; the caller keeps the dense block kernel for it.

// func Forward97Cas0x8Dst(block []float32, base, octs, height int, dst []float32, dstStride int)
//
// block[base+y*8+l] holds sample y of lane l of the first of octs octs. Each oct
// is lifted in place in the block (which the gather already filled as lifting
// scratch), then the low-pass coefficients land at dst[i*dstStride+8*o+l] scaled
// by 1/K and the high-pass ones at dst[(lowCount+i)*dstStride+8*o+l] scaled by K.
TEXT ·Forward97Cas0x8Dst(SB), NOSPLIT, $0-80
	MOVQ block_base+0(FP), DI
	MOVQ base+24(FP), AX
	SHLQ $2, AX
	ADDQ AX, DI                  // DI = &block[base]
	MOVQ octs+32(FP), R11
	MOVQ height+40(FP), R8
	MOVQ R8, R9
	SHLQ $5, R9                  // R9 = bytes between oct blocks: 32*height
	MOVQ R8, R10
	SARQ $1, R10                 // highCount
	MOVQ dst_base+48(FP), SI
	MOVQ DI, R14                 // R14 is the working buffer of the oct
octLoopD8:

	// ---- oddStep(alpha) ----
	VMOVUPS ·dwt97OctDstFwdConsts<>+0(SB), Y7
	MOVQ R14, R12
	LEAQ 64(R14), R13
	LEAQ 32(R14), AX
	MOVQ R10, CX
	DECQ CX
	JZ   fB1LastD8
fB1LoopD8:
	VMOVUPS (R12), Y4
	VMOVUPS (R13), Y6
	VADDPS Y6, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)
	ADDQ $64, R12
	ADDQ $64, R13
	ADDQ $64, AX
	DECQ CX
	JNZ  fB1LoopD8
fB1LastD8:
	VMOVUPS (R12), Y4
	VMOVUPS Y4, Y6
	TESTQ $1, R8
	JZ   fB1ApplyD8
	VMOVUPS (R13), Y6
fB1ApplyD8:
	VADDPS Y6, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)

	// ---- evenStep(beta) ----
	VMOVUPS ·dwt97OctDstFwdConsts<>+32(SB), Y7
	VMOVUPS 32(R14), Y4
	VADDPS Y4, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (R14), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (R14)
	LEAQ 64(R14), AX
	LEAQ 32(R14), R12
	LEAQ 96(R14), R13
	MOVQ R10, CX
	DECQ CX
	JZ   fA1TailD8
fA1LoopD8:
	VMOVUPS (R12), Y4
	VMOVUPS (R13), Y6
	VADDPS Y6, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)
	ADDQ $64, AX
	ADDQ $64, R12
	ADDQ $64, R13
	DECQ CX
	JNZ  fA1LoopD8
fA1TailD8:
	TESTQ $1, R8
	JZ   fB2StartD8
	VMOVUPS (R12), Y4            // row 2*count-1, the mirror of the last even
	VADDPS Y4, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)

	// ---- oddStep(gamma) ----
fB2StartD8:
	VMOVUPS ·dwt97OctDstFwdConsts<>+64(SB), Y7
	MOVQ R14, R12
	LEAQ 64(R14), R13
	LEAQ 32(R14), AX
	MOVQ R10, CX
	DECQ CX
	JZ   fB2LastD8
fB2LoopD8:
	VMOVUPS (R12), Y4
	VMOVUPS (R13), Y6
	VADDPS Y6, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)
	ADDQ $64, R12
	ADDQ $64, R13
	ADDQ $64, AX
	DECQ CX
	JNZ  fB2LoopD8
fB2LastD8:
	VMOVUPS (R12), Y4
	VMOVUPS Y4, Y6
	TESTQ $1, R8
	JZ   fB2ApplyD8
	VMOVUPS (R13), Y6
fB2ApplyD8:
	VADDPS Y6, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)

	// ---- evenStep(delta) ----
	VMOVUPS ·dwt97OctDstFwdConsts<>+96(SB), Y7
	VMOVUPS 32(R14), Y4
	VADDPS Y4, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (R14), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (R14)
	LEAQ 64(R14), AX
	LEAQ 32(R14), R12
	LEAQ 96(R14), R13
	MOVQ R10, CX
	DECQ CX
	JZ   fA2TailD8
fA2LoopD8:
	VMOVUPS (R12), Y4
	VMOVUPS (R13), Y6
	VADDPS Y6, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)
	ADDQ $64, AX
	ADDQ $64, R12
	ADDQ $64, R13
	DECQ CX
	JNZ  fA2LoopD8
fA2TailD8:
	TESTQ $1, R8
	JZ   fOctNextD8
	VMOVUPS (R12), Y4
	VADDPS Y4, Y4, Y5
	VMULPS Y7, Y5, Y5
	VMOVUPS (AX), Y3
	VADDPS Y5, Y3, Y3
	VMOVUPS Y3, (AX)

fOctNextD8:
	ADDQ R9, R14
	DECQ R11
	JNZ  octLoopD8

	// ---- Normalize and deinterleave straight into the image rows. Each half is
	// one sequential sweep of the destination: the low-pass rows take block row
	// 2i times 1/K, the high-pass rows take block row 2i+1 times K. Every oct of
	// a row is written before the next row, so a group's two octs fill their
	// shared cache line together.
	MOVQ dstStride+72(FP), R12
	SHLQ $2, R12                 // R12 = bytes between destination rows
	VMOVUPS ·dwt97OctDstFwdConsts<>+128(SB), Y0   // 1/K
	VMOVUPS ·dwt97OctDstFwdConsts<>+160(SB), Y1   // K
	MOVQ octs+32(FP), R13        // R13 = oct count
	MOVQ DI, R14                 // src row 0
	MOVQ SI, AX                  // dst row 0
	LEAQ 1(R8), BX
	SARQ $1, BX                  // lowCount
lowRowsD8:
	TESTQ BX, BX
	JZ   highRowsD8
	XORQ DX, DX
	XORQ R11, R11
	MOVQ R13, CX
lowStoreD8:
	VMOVUPS (R14)(DX*1), Y3
	VMULPS Y0, Y3, Y3
	VMOVUPS Y3, (AX)(R11*1)
	ADDQ R9, DX
	ADDQ $32, R11
	DECQ CX
	JNZ  lowStoreD8
	ADDQ $64, R14
	ADDQ R12, AX
	DECQ BX
	JMP  lowRowsD8

highRowsD8:
	MOVQ R8, R10
	SARQ $1, R10                 // highCount
	LEAQ 1(R8), BX
	SARQ $1, BX                  // lowCount
	IMULQ R12, BX
	ADDQ SI, BX                  // dst row lowCount
	LEAQ 32(DI), R15             // src row 1
highRowsLoopD8:
	TESTQ R10, R10
	JZ   doneD8
	XORQ DX, DX
	XORQ R11, R11
	MOVQ R13, CX
highStoreD8:
	VMOVUPS (R15)(DX*1), Y3
	VMULPS Y1, Y3, Y3
	VMOVUPS Y3, (BX)(R11*1)
	ADDQ R9, DX
	ADDQ $32, R11
	DECQ CX
	JNZ  highStoreD8
	ADDQ $64, R15
	ADDQ R12, BX
	DECQ R10
	JMP  highRowsLoopD8
doneD8:
	VZEROUPPER
	RET

// The forward lifting coefficients alpha, beta, gamma and delta broadcast to
// eight lanes, followed by 1/K and K for the normalization. They repeat the
// pool of dwt97oct_amd64.s, which is static to its own object file.
GLOBL ·dwt97OctDstFwdConsts<>(SB), RODATA|NOPTR, $192
DATA ·dwt97OctDstFwdConsts<>+0(SB)/8, $0xbfcb0673bfcb0673    // alpha = -1.586134342
DATA ·dwt97OctDstFwdConsts<>+8(SB)/8, $0xbfcb0673bfcb0673
DATA ·dwt97OctDstFwdConsts<>+16(SB)/8, $0xbfcb0673bfcb0673
DATA ·dwt97OctDstFwdConsts<>+24(SB)/8, $0xbfcb0673bfcb0673
DATA ·dwt97OctDstFwdConsts<>+32(SB)/8, $0xbd5901aebd5901ae   // beta = -0.052980118
DATA ·dwt97OctDstFwdConsts<>+40(SB)/8, $0xbd5901aebd5901ae
DATA ·dwt97OctDstFwdConsts<>+48(SB)/8, $0xbd5901aebd5901ae
DATA ·dwt97OctDstFwdConsts<>+56(SB)/8, $0xbd5901aebd5901ae
DATA ·dwt97OctDstFwdConsts<>+64(SB)/8, $0x3f6206763f620676   // gamma = 0.882911075
DATA ·dwt97OctDstFwdConsts<>+72(SB)/8, $0x3f6206763f620676
DATA ·dwt97OctDstFwdConsts<>+80(SB)/8, $0x3f6206763f620676
DATA ·dwt97OctDstFwdConsts<>+88(SB)/8, $0x3f6206763f620676
DATA ·dwt97OctDstFwdConsts<>+96(SB)/8, $0x3ee313553ee31355   // delta = 0.443506852
DATA ·dwt97OctDstFwdConsts<>+104(SB)/8, $0x3ee313553ee31355
DATA ·dwt97OctDstFwdConsts<>+112(SB)/8, $0x3ee313553ee31355
DATA ·dwt97OctDstFwdConsts<>+120(SB)/8, $0x3ee313553ee31355
DATA ·dwt97OctDstFwdConsts<>+128(SB)/8, $0x3f5019c33f5019c3  // 1/K = 0.812893066
DATA ·dwt97OctDstFwdConsts<>+136(SB)/8, $0x3f5019c33f5019c3
DATA ·dwt97OctDstFwdConsts<>+144(SB)/8, $0x3f5019c33f5019c3
DATA ·dwt97OctDstFwdConsts<>+152(SB)/8, $0x3f5019c33f5019c3
DATA ·dwt97OctDstFwdConsts<>+160(SB)/8, $0x3f9d76583f9d7658  // K = 1.230174105
DATA ·dwt97OctDstFwdConsts<>+168(SB)/8, $0x3f9d76583f9d7658
DATA ·dwt97OctDstFwdConsts<>+176(SB)/8, $0x3f9d76583f9d7658
DATA ·dwt97OctDstFwdConsts<>+184(SB)/8, $0x3f9d76583f9d7658
