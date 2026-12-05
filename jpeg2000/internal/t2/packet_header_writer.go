package t2

// packetHeaderWriter encodes one packet header for the band-ordered precincts.
// The classic JPEG 2000 writer and the HTJ2K writer use different tag-tree
// algorithms, so each stays a separate implementation behind this interface.
type packetHeaderWriter interface {
	encode(pe *PacketEncoder, precincts []*Precinct, layer int) ([]byte, []CodeBlockIncl, error)
}

// encodePacketHeaderWithTagTreeMulti encodes a packet header across all bands of
// a precinct with the encoder's selected writer.
func (pe *PacketEncoder) encodePacketHeaderWithTagTreeMulti(precincts []*Precinct, layer int) ([]byte, []CodeBlockIncl, error) {
	return pe.header.encode(pe, precincts, layer)
}
