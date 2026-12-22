package doctor

import (
	"context"
	"testing"
)

func stub(t *testing.T, found bool, out string) {
	t.Helper()
	origFind, origRun := Find, RunVersion
	t.Cleanup(func() { Find, RunVersion = origFind, origRun })
	Find = func(name string) (string, string) {
		if !found {
			return "", ""
		}
		return "/usr/bin/" + name, "path"
	}
	RunVersion = func(context.Context, string, []string) (string, error) { return out, nil }
}

func TestMissingTool(t *testing.T) {
	stub(t, false, "")
	for _, st := range Run(context.Background()) {
		if st.OK() {
			t.Fatalf("%s reported found", st.Name)
		}
	}
}

func TestVersionLines(t *testing.T) {
	stub(t, true, "MediaInfo Command line,\nMediaInfoLib - v24.12\n")
	st := Check(context.Background(), Tool{Name: "mediainfo"})
	if !st.OK() || st.Version != "MediaInfoLib - v24.12" {
		t.Fatalf("got %+v", st)
	}
	stub(t, true, "ffmpeg version 7.1 Copyright\nbuilt with gcc\n")
	st = Check(context.Background(), Tool{Name: "ffmpeg"})
	if st.Version != "ffmpeg version 7.1 Copyright" {
		t.Fatalf("got %q", st.Version)
	}
}
