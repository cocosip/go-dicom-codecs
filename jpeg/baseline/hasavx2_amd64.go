//go:build amd64 && !purego

package baseline

import "github.com/cocosip/go-dicom-codecs/jpeg/standard"

func hasAVX2() bool { return standard.HasAVX2() }
