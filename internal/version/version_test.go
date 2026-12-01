package version

import "testing"

func TestCommentIncludesModuleVersion(t *testing.T) {
	if Module() == "" {
		t.Fatal("Module() is empty")
	}
	if got, want := Comment(), "go-dicom-codecs "+Module(); got != want {
		t.Fatalf("Comment() = %q, want %q", got, want)
	}
}

func TestNormalize(t *testing.T) {
	for input, want := range map[string]string{
		"":           devel,
		"  ":         devel,
		"(devel)":    devel,
		" v1.0.1 ":   "v1.0.1",
		"v0.9.0+dev": "v0.9.0+dev",
	} {
		if got := normalize(input); got != want {
			t.Errorf("normalize(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestBuildVersionOverridesBuildInfo(t *testing.T) {
	previous := buildVersion
	defer func() { buildVersion = previous }()

	buildVersion = ""
	if got := Module(); got != buildInfoVersion {
		t.Fatalf("Module() = %q, want build info %q", got, buildInfoVersion)
	}

	buildVersion = "v9.9.9"
	if got, want := Module(), "v9.9.9"; got != want {
		t.Fatalf("Module() = %q, want injected %q", got, want)
	}
	if got, want := Comment(), "go-dicom-codecs v9.9.9"; got != want {
		t.Fatalf("Comment() = %q, want %q", got, want)
	}

	buildVersion = "(devel)"
	if got := Module(); got != buildInfoVersion {
		t.Fatalf("Module() = %q, want fallback %q", got, buildInfoVersion)
	}
}
