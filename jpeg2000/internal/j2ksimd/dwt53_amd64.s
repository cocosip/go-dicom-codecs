//go:build amd64 && !purego

#include "textflag.h"

// func Inverse53Cas0x4(block []int32, base, height int, tmp []int32)
//
// The cas0 branch of the inverse 5/3 lifting over four columns at once. The
// gathered block lays sample y of the four columns of a quad at
// block[base+y*4+l], so one XMM register holds one sample of all four columns
// and the scalar update becomes a single instruction. tmp has the same layout
// and receives the reconstruction; the caller scatters it back, because the
// lifting reads a sample after it has emitted the output row that would
// overwrite it. Mirrors OpenJPEG's opj_idwt53_h_cas0 bit for bit.
TEXT ·Inverse53Cas0x4(SB), NOSPLIT, $0-64
	MOVQ block_base+0(FP), DI
	MOVQ base+24(FP), AX
	SHLQ $2, AX
	ADDQ AX, DI                  // DI = &block[base]
	MOVQ height+32(FP), R8
	MOVQ tmp_base+40(FP), SI

	LEAQ 1(R8), R9
	SARQ $1, R9                  // sn = (width + 1) >> 1
	SHLQ $4, R9                  // sn samples of four lanes

	MOVOU ·inverse53QuadConsts<>+0(SB), X7
	MOVOU ·inverse53QuadConsts<>+16(SB), X8
	MOVOU (DI), X0               // s1n = in_even[0]
	MOVOU (DI)(R9*1), X1         // d1n = in_odd[0]
	VPADDD X7, X1, X5
	VPSRAD $1, X5, X5
	VPSUBD X5, X0, X2            // s0n = s1n - ((d1n + 1) >> 1)

	LEAQ 16(DI), R12             // &in_even[1]
	LEAQ 16(DI)(R9*1), R13       // &in_odd[1]
	MOVQ SI, AX                  // &tmp[0]
	MOVQ R8, R10
	SUBQ $3, R10                 // width - 3
	XORQ R11, R11                // i

loop:
	// CMP keeps the Intel operand order: flags carry R11 - R10, so this
	// leaves the loop once i reaches width - 3.
	CMPQ R11, R10
	JGE  tail
	MOVOU X1, X3                 // d1c = d1n
	MOVOU X2, X4                 // s0c = s0n
	MOVOU (R12), X0              // s1n = in_even[j]
	MOVOU (R13), X1              // d1n = in_odd[j]
	VPADDD X1, X3, X5
	VPADDD X8, X5, X5            // d1c + d1n + 2
	VPSRAD $2, X5, X5
	VPSUBD X5, X0, X2            // s0n = s1n - ((d1c + d1n + 2) >> 2)
	MOVOU X4, (AX)               // tmp[i] = s0c
	VPADDD X2, X4, X6            // s0c + s0n
	VPSRAD $1, X6, X6
	VPADDD X6, X3, X6            // tmp[i+1] = d1c + ((s0c + s0n) >> 1)
	MOVOU X6, 16(AX)
	ADDQ $16, R12
	ADDQ $16, R13
	ADDQ $32, AX
	ADDQ $2, R11
	JMP  loop

tail:
	MOVOU X2, (AX)               // tmp[i] = s0n
	TESTQ $1, R8
	JZ   even

	MOVQ R8, R9
	DECQ R9
	SARQ $1, R9
	SHLQ $4, R9
	MOVOU (DI)(R9*1), X5         // in_even at (width - 1) / 2
	VPADDD X7, X1, X6
	VPSRAD $1, X6, X6
	VPSUBD X6, X5, X5            // active = data[(width-1)/2] - ((d1n + 1) >> 1)
	MOVQ R8, R9
	DECQ R9
	SHLQ $4, R9
	MOVOU X5, (SI)(R9*1)         // tmp[width-1] = active
	VPADDD X5, X2, X6            // s0n + active
	VPSRAD $1, X6, X6
	VPADDD X6, X1, X6            // tmp[width-2] = d1n + ((s0n + active) >> 1)
	SUBQ $16, R9
	MOVOU X6, (SI)(R9*1)
	RET

even:
	VPADDD X2, X1, X6
	MOVQ R8, R9
	DECQ R9
	SHLQ $4, R9
	MOVOU X6, (SI)(R9*1)         // tmp[width-1] = d1n + s0n
	RET

GLOBL ·inverse53QuadConsts<>(SB), RODATA|NOPTR, $32
DATA ·inverse53QuadConsts<>+0(SB)/8, $0x0000000100000001
DATA ·inverse53QuadConsts<>+8(SB)/8, $0x0000000100000001
DATA ·inverse53QuadConsts<>+16(SB)/8, $0x0000000200000002
DATA ·inverse53QuadConsts<>+24(SB)/8, $0x0000000200000002
