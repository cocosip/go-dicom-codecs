package classic

import (
	"testing"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/params"
)

// Verify the ROI context the encoder scales with: the shift belongs to the ROI
// samples under both styles, and the mask decides which samples those are.
func TestROIShiftDirectionByStyle(t *testing.T) {
	rect := &j2kparams.ROIParams{X0: 0, Y0: 0, Width: 4, Height: 4, Shift: 2}

	// MaxShift: ROI blocks carry shift, background stays 0.
	maxParams := DefaultEncodeParams(8, 8, 1, 8, false)
	maxParams.ROIConfig = &j2kparams.ROIConfig{
		DefaultStyle: j2kparams.ROIStyleMaxShift,
		ROIs: []j2kparams.ROIRegion{
			{Rect: rect},
		},
	}
	maxEnc := NewEncoder(maxParams)
	if err := maxEnc.resolveROI(); err != nil {
		t.Fatalf("resolveROI (MaxShift) failed: %v", err)
	}
	roiBlock := codeBlockInfo{compIdx: 0, globalX0: 1, globalY0: 1, width: 2, height: 2}
	bgBlock := codeBlockInfo{compIdx: 0, globalX0: 5, globalY0: 5, width: 2, height: 2}
	style, shift, inside := maxEnc.roiContext(roiBlock)
	if style != byte(j2kparams.ROIStyleMaxShift) || !inside || shift != 2 {
		t.Fatalf("MaxShift ROI block = style %d, inside %v, shift %d; want %d, true, 2",
			style, inside, shift, j2kparams.ROIStyleMaxShift)
	}
	if _, _, inside := maxEnc.roiContext(bgBlock); inside {
		t.Fatal("MaxShift background block should not intersect the ROI")
	}

	// General Scaling scales the masked ROI samples by the explicit shift; only
	// the mask, not the style, selects them.
	gsParams := DefaultEncodeParams(8, 8, 1, 8, false)
	gsParams.ROIConfig = &j2kparams.ROIConfig{
		DefaultStyle: j2kparams.ROIStyleGeneralScaling,
		ROIs: []j2kparams.ROIRegion{
			{Rect: rect},
		},
	}
	gsEnc := NewEncoder(gsParams)
	if err := gsEnc.resolveROI(); err != nil {
		t.Fatalf("resolveROI (GeneralScaling) failed: %v", err)
	}
	style, shift, inside = gsEnc.roiContext(roiBlock)
	if style != byte(j2kparams.ROIStyleGeneralScaling) || !inside || shift != 2 {
		t.Fatalf("GeneralScaling ROI block = style %d, inside %v, shift %d; want %d, true, 2",
			style, inside, shift, j2kparams.ROIStyleGeneralScaling)
	}
	if _, _, inside := gsEnc.roiContext(bgBlock); inside {
		t.Fatal("GeneralScaling background block should not intersect the ROI")
	}
}
