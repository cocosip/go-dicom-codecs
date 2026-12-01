package openjpeg

import (
	"testing"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/common/codestream"
)

func TestVersionCOMUsesConfiguredComment(t *testing.T) {
	const custom = "reference encoder comment"

	tests := []struct {
		name    string
		comment string
		want    string
	}{
		{name: "default", want: DefaultComment()},
		{name: "custom", comment: custom, want: custom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := DefaultEncodeParams(8, 8, 1, 8, false)
			params.NumLevels = 1
			params.Comment = tt.comment
			stream, err := NewEncoder(params).EncodeComponents([][]int32{make([]int32, 8*8)})
			if err != nil {
				t.Fatalf("encode failed: %v", err)
			}
			cs, err := codestream.NewParser(stream).Parse()
			if err != nil {
				t.Fatalf("parse codestream failed: %v", err)
			}
			var found bool
			for i := range cs.COM {
				if cs.COM[i].Rcom != 1 {
					continue
				}
				found = true
				if got := string(cs.COM[i].Data); got != tt.want {
					t.Fatalf("COM data = %q, want %q", got, tt.want)
				}
			}
			if !found {
				t.Fatal("missing version COM segment")
			}
		})
	}
}
