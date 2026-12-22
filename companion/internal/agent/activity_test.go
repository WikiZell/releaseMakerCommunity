package agent

import "testing"

func TestDescribeShowsOnlyLongJobsWithTheFileName(t *testing.T) {
	cases := []struct {
		kind   string
		params map[string]any
		want   string
	}{
		{"media.analyze", map[string]any{"files": []any{map[string]any{"path": `D:\Movies\The.Matrix.mkv`}}}, "MediaInfo analysis: The.Matrix.mkv"},
		{"media.frame", map[string]any{"path": "/media/a/b/movie.mkv"}, "Taking a screenshot: movie.mkv"},
		{"media.scan", map[string]any{"files": []any{"a.mkv", "b.mkv", "c.mkv"}}, "Reading media files: a.mkv +2"},
		{"tools.install", map[string]any{}, "Installing ffmpeg and MediaInfo"},
		{"fs.list", map[string]any{"path": "/x"}, ""},
		{"host.browse", map[string]any{"path": "/x"}, ""},
	}
	for _, c := range cases {
		if got := describe(c.kind, c.params); got != c.want {
			t.Errorf("describe(%s) = %q, want %q", c.kind, got, c.want)
		}
	}
}

func TestBeginEndAndSummary(t *testing.T) {
	var seen [][]Activity
	a := &Agent{OnActivity: func(list []Activity) { seen = append(seen, list) }}
	a.begin("1", "media.frame", map[string]any{"path": "/m/one.mkv"})
	a.begin("2", "fs.list", map[string]any{"path": "/m"}) // not shown
	a.begin("3", "torrent.pieces", map[string]any{"path": "/m/two.mkv"})
	if got := Summary(a.Activities()); got != "Taking a screenshot: one.mkv (+1 more)" {
		t.Fatalf("summary = %q", got)
	}
	a.end("1")
	a.end("2")
	a.end("3")
	if got := Summary(a.Activities()); got != "Idle" {
		t.Fatalf("summary = %q", got)
	}
	if len(seen) != 4 {
		t.Fatalf("OnActivity called %d times, want 4", len(seen))
	}
}
