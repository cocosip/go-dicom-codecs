package dicomcodec

import (
	"fmt"

	"github.com/cocosip/go-dicom/pkg/dicom/codec"
	"github.com/cocosip/go-dicom/pkg/dicom/pixel"
)

// PrepareFrameForEncode converts fo-dicom YBR frame layouts to RGB. Only the
// HTJ2K adapter needs this preparation; unsupported layouts and conversion
// failures leave the frame unchanged.
func PrepareFrameForEncode(frameData []byte, frameInfo codec.FrameInfo) []byte {
	var (
		converted []byte
		err       error
	)
	switch frameInfo.PhotometricInterpretation.Value {
	case pixel.YbrFull.Value:
		converted, err = convertFoDicomYBRFullToRGB(frameData)
	case pixel.YbrFull422.Value:
		converted, err = convertFoDicomYBRFull422ToRGB(frameData, int(frameInfo.Width))
	default:
		return frameData
	}
	if err != nil {
		return frameData
	}
	return converted
}

func convertFoDicomYBRFullToRGB(data []byte) ([]byte, error) {
	if len(data)%3 != 0 {
		return nil, fmt.Errorf("invalid YBR_FULL length %d", len(data))
	}
	converted := make([]byte, len(data))
	for offset := 0; offset < len(data); offset += 3 {
		y := float64(data[offset])
		cb := float64(data[offset+1])
		cr := float64(data[offset+2])
		converted[offset] = foDicomYBRByte(y + 1.4020*(cr-128) + 0.5)
		converted[offset+1] = foDicomYBRByte(y - 0.3441*(cb-128) - 0.7141*(cr-128) + 0.5)
		converted[offset+2] = foDicomYBRByte(y + 1.7720*(cb-128) + 0.5)
	}
	return converted, nil
}

func convertFoDicomYBRFull422ToRGB(data []byte, width int) ([]byte, error) {
	if width <= 0 {
		return nil, fmt.Errorf("width must be positive")
	}
	if len(data)%4 != 0 {
		return nil, fmt.Errorf("invalid YBR_FULL_422 length %d", len(data))
	}
	converted := make([]byte, len(data)/4*6)
	for input, output, column := 0, 0, 0; input < len(data); {
		y1 := float64(data[input])
		y2 := float64(data[input+1])
		cb := float64(data[input+2])
		cr := float64(data[input+3])
		input += 4

		converted[output] = foDicomYBRByte(y1 + 1.4020*(cr-128) + 0.5)
		converted[output+1] = foDicomYBRByte(y1 - 0.3441*(cb-128) - 0.7141*(cr-128) + 0.5)
		converted[output+2] = foDicomYBRByte(y1 + 1.7720*(cb-128) + 0.5)
		output += 3
		column++
		if column == width {
			column = 0
			continue
		}

		converted[output] = foDicomYBRByte(y2 + 1.4020*(cr-128) + 0.5)
		converted[output+1] = foDicomYBRByte(y2 - 0.3441*(cb-128) - 0.7141*(cr-128) + 0.5)
		converted[output+2] = foDicomYBRByte(y2 + 1.7720*(cb-128) + 0.5)
		output += 3
		column++
		if column == width {
			column = 0
		}
	}
	return converted, nil
}

func foDicomYBRByte(value float64) byte {
	if value < 0 {
		return 0
	}
	if value > 255 {
		return 255
	}
	return byte(value)
}
