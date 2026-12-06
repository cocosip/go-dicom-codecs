//go:build amd64 && !purego

#include "textflag.h"

// func Forward53Cas0Row(data, tmp []int32)
//
// The cas0 forward 5/3 lifting over a whole contiguous row. The row pass in the
// two-dimensional transform used to run the scalar line transform on every row;
// this kernel keeps the row in place and lifts four samples at a time, so no
// transpose is needed to fill a SIMD lane.
//
// Predict: two overlapping YMM loads at data+2i and data+2i+2 add the low-pass
// neighbours into the even lanes, and VPERMD compacts the odd lanes into the
// high-pass samples. Update: one YMM load of the even samples plus two XMM loads
// of the high-pass coefficients produce four low-pass samples. Every lane
// carries out the scalar operations in the scalar order, so the integer
// wrapping and arithmetic shift match the scalar line transform bit for bit.
//
// The vector loops only cover the samples whose loads stay inside the row; the
// first low-pass sample, the mirrored high- and low-pass ends, and the ragged
// tail of each pass keep the scalar form below. The high-pass coefficients go
// to tmp first because the update step still has to read the even samples the
// copy to data[sn:] would overwrite. Mirrors the even branch of forward53_1D.
TEXT ·Forward53Cas0Row(SB), NOSPLIT, $0-48
	MOVQ data_base+0(FP), DI
	MOVQ data_len+8(FP), R8
	MOVQ tmp_base+24(FP), SI

	CMPQ R8, $2
	JLT  rowDone
	JE   rowWidth2

	LEAQ 1(R8), R9
	SARQ $1, R9                  // R9 = sn = (width + 1) >> 1
	MOVQ R8, R10
	SUBQ R9, R10                 // R10 = dn = width - sn
	MOVQ R9, R11
	DECQ R11                     // R11 = nh = sn - 1 predict-loop highs

	VMOVDQU ·fwd53RowIdx<>+0(SB), Y2    // even lanes compacted to the low four
	VMOVDQU ·fwd53RowIdx<>+32(SB), Y3   // odd lanes compacted to the low four

	// ---- predict: four high-pass samples per group.
	// A group starting at i reads data[2i..2i+9], so it is only safe while
	// 8g+1 <= width-1 and 4g <= nh.
	MOVQ R11, R12
	SARQ $2, R12                 // nh >> 2
	MOVQ R8, R13
	SUBQ $2, R13
	SARQ $3, R13                 // (width - 2) >> 3
	CMPQ R12, R13
	CMOVQGT R13, R12
	SHLQ $2, R12                 // high index where the vector part ends
	XORQ R14, R14                // i
	CMPQ R14, R12
	JGE  predictTail
predictLoop:
	LEAQ (DI)(R14*8), R15
	VMOVDQU (R15), Y0            // data[2i..2i+7]
	VMOVDQU 8(R15), Y1           // data[2i+2..2i+9]
	VPADDD Y1, Y0, Y1
	VPSRAD $1, Y1, Y1            // even lanes: (data[2j] + data[2j+2]) >> 1
	VPERMD Y0, Y3, Y0            // odd lanes: high-pass samples
	VPERMD Y1, Y2, Y1            // even lanes compacted
	VPSUBD Y1, Y0, Y0            // high[i..i+3]
	LEAQ (R9)(R14*1), R15
	VMOVDQU X0, (SI)(R15*4)
	ADDQ $4, R14
	CMPQ R14, R12
	JL   predictLoop
predictTail:
	CMPQ R14, R11
	JGE  predictSpecial
predictScalar:
	LEAQ (DI)(R14*8), R15
	MOVL 4(R15), AX              // data[2i+1]
	MOVL (R15), BX
	ADDL 8(R15), BX
	SARL $1, BX
	SUBL BX, AX
	LEAQ (R9)(R14*1), BX
	MOVL AX, (SI)(BX*4)
	INCQ R14
	CMPQ R14, R11
	JL   predictScalar
predictSpecial:
	// Even width: the last high-pass sample has no right neighbour.
	TESTQ $1, R8
	JNZ  updateStart
	MOVQ R8, R15
	SHLQ $2, R15                 // 4*width, a byte offset
	MOVL -4(DI)(R15*1), AX       // data[width-1]
	SUBL -8(DI)(R15*1), AX       // data[width-2]
	MOVL AX, -4(SI)(R15*1)       // tmp[width-1] = high[sn-1]

updateStart:
	// low[0] = data[0] + ((high[0] + high[0] + 2) >> 2).
	MOVL (SI)(R9*4), AX
	ADDL AX, AX
	ADDL $2, AX
	SARL $2, AX
	ADDL (DI), AX
	MOVL AX, (DI)

	// ---- update: four low-pass samples per group. The group covers i..i+3 and
	// needs data[2i..2i+7] plus high[i-1..i+3], so i+3 <= dn-1.
	MOVQ $1, R14                 // i
	MOVQ R10, R12
	SUBQ $5, R12
	JS   updateScalar
	SARQ $2, R12
	INCQ R12                     // group count
updateLoop:
	LEAQ (DI)(R14*8), R15
	VMOVDQU (R15), Y0            // data[2i..2i+7]
	LEAQ (R9)(R14*1), R15
	VMOVDQU (SI)(R15*4), X1      // high[i..i+3]
	VMOVDQU -4(SI)(R15*4), X4    // high[i-1..i+2]
	VPADDD X4, X1, X1
	VPADDD ·fwd53RowTwos<>(SB), X1, X1
	VPSRAD $2, X1, X1
	VPERMD Y0, Y2, Y0            // even samples compacted
	VPADDD X1, X0, X0
	VMOVDQU X0, (DI)(R14*4)      // low[i..i+3]
	ADDQ $4, R14
	DECQ R12
	JNZ  updateLoop
updateScalar:
	CMPQ R14, R10
	JGE  updateSpecial
updateLoopScalar:
	MOVQ R14, R15
	SHLQ $1, R15
	MOVL (DI)(R15*4), AX         // data[2i]
	LEAQ (R9)(R14*1), R15
	MOVL (SI)(R15*4), BX
	ADDL -4(SI)(R15*4), BX
	ADDL $2, BX
	SARL $2, BX
	ADDL BX, AX
	MOVL AX, (DI)(R14*4)
	INCQ R14
	CMPQ R14, R10
	JL   updateLoopScalar
updateSpecial:
	// Odd width: the last low-pass sample mirrors high[dn-1].
	TESTQ $1, R8
	JZ   copyHighs
	MOVQ R10, R15
	SHLQ $1, R15
	MOVL (DI)(R15*4), AX         // data[2dn]
	LEAQ (R9)(R10*1), R15
	MOVL -4(SI)(R15*4), BX       // high[dn-1]
	ADDL BX, BX
	ADDL $2, BX
	SARL $2, BX
	ADDL BX, AX
	MOVL AX, (DI)(R10*4)         // low[dn]

copyHighs:
	// data[sn:sn+dn] = tmp[sn:sn+dn]; the buffers are distinct.
	MOVQ R10, R12
	LEAQ (SI)(R9*4), R13
	LEAQ (DI)(R9*4), R14
copyLoop:
	CMPQ R12, $8
	JLT  copyQuad
	VMOVDQU (R13), Y0
	VMOVDQU Y0, (R14)
	ADDQ $32, R13
	ADDQ $32, R14
	SUBQ $8, R12
	JMP  copyLoop
copyQuad:
	CMPQ R12, $4
	JLT  copyTail
	VMOVDQU (R13), X0
	VMOVDQU X0, (R14)
	ADDQ $16, R13
	ADDQ $16, R14
	SUBQ $4, R12
copyTail:
	TESTQ R12, R12
	JZ   rowDone
copyScalar:
	MOVL (R13), AX
	MOVL AX, (R14)
	ADDQ $4, R13
	ADDQ $4, R14
	DECQ R12
	JNZ  copyScalar
	JMP  rowDone

rowWidth2:
	// Two samples: high[0] = data[1] - data[0], the mirrored update, then the
	// high-pass copy of scalar forward53_1D.
	MOVL 4(DI), AX
	SUBL (DI), AX                // high[0]
	MOVL AX, BX
	ADDL AX, BX
	ADDL $2, BX
	SARL $2, BX
	ADDL (DI), BX
	MOVL BX, (DI)                // low[0]
	MOVL AX, 4(DI)               // high[0]

rowDone:
	VZEROUPPER
	RET

GLOBL ·fwd53RowIdx<>(SB), RODATA|NOPTR, $64
DATA ·fwd53RowIdx<>+0(SB)/8, $0x0000000200000000
DATA ·fwd53RowIdx<>+8(SB)/8, $0x0000000600000004
DATA ·fwd53RowIdx<>+16(SB)/8, $0
DATA ·fwd53RowIdx<>+24(SB)/8, $0
DATA ·fwd53RowIdx<>+32(SB)/8, $0x0000000300000001
DATA ·fwd53RowIdx<>+40(SB)/8, $0x0000000700000005
DATA ·fwd53RowIdx<>+48(SB)/8, $0
DATA ·fwd53RowIdx<>+56(SB)/8, $0

GLOBL ·fwd53RowTwos<>(SB), RODATA|NOPTR, $16
DATA ·fwd53RowTwos<>+0(SB)/8, $0x0000000200000002
DATA ·fwd53RowTwos<>+8(SB)/8, $0x0000000200000002
