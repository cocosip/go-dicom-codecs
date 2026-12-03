package j2kparams

// MCTBindingParams describes Part 2 multi-component transform binding parameters.
// Fields map to MCT/MCC/MCO marker semantics in JPEG 2000 Part 2.
type MCTBindingParams struct {
	AssocType      uint8
	ComponentIDs   []uint16
	MCTRecordOrder []uint8
	MCOPrecision   uint8
	MCONormScale   float64
	Matrix         [][]float64
	Inverse        [][]float64
	Offsets        []int32
	ElementType    uint8
}
