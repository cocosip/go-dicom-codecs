//go:build amd64 && !purego

#include "textflag.h"

// func Forward53Cas0x4(block []int32, base, height int, tmp []int32)
//
// The cas0 branch of the forward 5/3 lifting over four columns at once. The
// gathered block lays sample y of the four columns of a quad at
// block[base+y*4+l], so one XMM register holds one sample of all four columns
// and the scalar arithmetic becomes one instruction per step. tmp has the same
// layout and receives the low-pass coefficients followed by the high-pass ones;
// the caller scatters it back.
//
// Unlike the inverse lifting this one never overwrites a sample it still has to
// read: the forward pass writes every high-pass coefficient, including the one
// the update step reads again, before it starts the low-pass update, so the
// quad block is read-only and every result goes to tmp. Mirrors the even branch
// of forward53_1D bit for bit.
TEXT ·Forward53Cas0x4(SB), NOSPLIT, $0-64
	MOVQ block_base+0(FP), DI
	MOVQ base+24(FP), AX
	SHLQ $2, AX
	ADDQ AX, DI                  // DI = &block[base]
	MOVQ height+32(FP), R8       // line length
	MOVQ tmp_base+40(FP), SI     // SI = &tmp[0]

	LEAQ 1(R8), R9
	SARQ $1, R9                  // sn = (width + 1) >> 1
	MOVQ R9, R10
	SHLQ $4, R10
	ADDQ SI, R10                 // R10 = &tmp[sn] = &high[0]

	// Predict: high[i] = in[2i+1] - ((in[2i] + in[2i+2]) >> 1).
	MOVOU (DI), X0               // in[0]
	LEAQ 16(DI), R12             // &in[1]
	MOVQ R10, R13                // &high[0]
	MOVQ R9, R15
	DECQ R15                     // sn - 1
	XORQ R11, R11                // i
predict:
	CMPQ R11, R15
	JGE  predictDone
	MOVOU (R12), X1              // in[2i+1]
	MOVOU 16(R12), X2            // in[2i+2]
	VPADDD X2, X0, X3
	VPSRAD $1, X3, X3
	VPSUBD X3, X1, X1            // high[i]
	MOVOU X1, (R13)
	MOVOU X2, X0
	ADDQ $32, R12
	ADDQ $16, R13
	INCQ R11
	JMP  predict

predictDone:
	TESTQ $1, R8
	JNZ   updateSetup
	// Even width: the last high sample has no right neighbour.
	MOVQ R8, AX
	SHLQ $4, AX
	LEAQ (DI)(AX*1), BX
	MOVOU -16(BX), X1            // in[width-1]
	MOVOU -32(BX), X2            // in[width-2]
	VPSUBD X2, X1, X1
	LEAQ (SI)(AX*1), BX
	MOVOU X1, -16(BX)            // high[sn-1] at tmp[width-1]

updateSetup:
	MOVOU ·forward53QuadTwos<>+0(SB), X8
	MOVQ R8, R15
	SUBQ R9, R15                 // dn = width - sn

	// low[0] = in[0] + ((high[0] + high[0] + 2) >> 2).
	MOVOU (R10), X1
	VPADDD X1, X1, X1
	VPADDD X8, X1, X1
	VPSRAD $2, X1, X1
	MOVOU (DI), X0
	VPADDD X1, X0, X0
	MOVOU X0, (SI)

	// low[i] = in[2i] + ((high[i-1] + high[i] + 2) >> 2) for i in 1..dn-1.
	MOVQ $1, R11
	LEAQ 32(DI), R12             // &in[2]
	MOVQ R10, R13                // &high[i-1]
	LEAQ 16(R10), R14            // &high[i]
	LEAQ 16(SI), AX              // &tmp[1]
update:
	CMPQ R11, R15
	JGE  updateDone
	MOVOU (R12), X0              // in[2i]
	MOVOU (R14), X1              // high[i]
	MOVOU (R13), X2              // high[i-1]
	VPADDD X1, X2, X3
	VPADDD X8, X3, X3
	VPSRAD $2, X3, X3
	VPADDD X3, X0, X0            // low[i]
	MOVOU X0, (AX)
	ADDQ $32, R12
	ADDQ $16, R13
	ADDQ $16, R14
	ADDQ $16, AX
	INCQ R11
	JMP  update

updateDone:
	TESTQ $1, R8
	JZ   done
	// Odd width: the last low sample mirrors high[dn-1].
	MOVOU (R13), X1
	VPADDD X1, X1, X1
	VPADDD X8, X1, X1
	VPSRAD $2, X1, X1
	MOVOU (R12), X0              // in[2dn]
	VPADDD X1, X0, X0            // low[dn]
	MOVOU X0, (AX)
done:
	RET

GLOBL ·forward53QuadTwos<>(SB), RODATA|NOPTR, $16
DATA ·forward53QuadTwos<>+0(SB)/8, $0x0000000200000002
DATA ·forward53QuadTwos<>+8(SB)/8, $0x0000000200000002
