package jobs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"releasemakercommunity/companion/internal/config"
	"releasemakercommunity/companion/internal/roots"
)

func tree(t *testing.T) (string, string, Env) {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, "media")
	files := map[string]string{
		"Movie/Movie.mkv":     "video",
		"Movie/Movie.ita.srt": "sub",
		"Movie/Extras/b.mkv":  "extra",
		"top.nfo":             "nfo",
	}
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(base, "private")
	_ = os.MkdirAll(outside, 0o755)
	_ = os.WriteFile(filepath.Join(outside, "secret.mkv"), []byte("s"), 0o644)
	env := Env{
		Roots: roots.New([]config.Root{{ID: "r1", Name: "media", Path: root}}),
		Tool:  func(string) string { return "" },
	}
	return root, outside, env
}

func code(err error) string {
	var jerr *Error
	if errors.As(err, &jerr) {
		return jerr.Code
	}
	return ""
}

func TestFSList(t *testing.T) {
	root, outside, env := tree(t)
	top, err := FSList(context.Background(), env, map[string]any{"path": ""})
	if err != nil || len(top["entries"].([]map[string]any)) != 1 {
		t.Fatalf("roots: %v %v", err, top)
	}
	res, err := FSList(context.Background(), env, map[string]any{"path": root})
	if err != nil {
		t.Fatal(err)
	}
	entries := res["entries"].([]map[string]any)
	if entries[0]["name"] != "Movie" || entries[0]["kind"] != "dir" || entries[1]["name"] != "top.nfo" {
		t.Fatalf("dirs first: %v", entries)
	}
	if res["parent"] != "" {
		t.Fatalf("the root has no parent inside the roots: %v", res["parent"])
	}
	inner, _ := FSList(context.Background(), env, map[string]any{"path": filepath.Join(root, "Movie")})
	if inner["parent"] == "" {
		t.Fatal("a sub folder has a parent")
	}
	if _, err := FSList(context.Background(), env, map[string]any{"path": outside}); code(err) != "outside_roots" {
		t.Fatalf("outside: %v", err)
	}
	if _, err := FSList(context.Background(), env, map[string]any{"path": 5}); code(err) != "bad_params" {
		t.Fatalf("bad params: %v", err)
	}
}

func TestLongFoldersAreCutAndSaySo(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	for i := 0; i < 6; i++ {
		p := filepath.Join(root, fmt.Sprintf("file%d.mkv", i))
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		when := now.Add(time.Duration(i) * time.Hour) // the last names are the newest
		if err := os.Chtimes(p, when, when); err != nil {
			t.Fatal(err)
		}
	}
	env := Env{Roots: roots.New([]config.Root{{ID: "a", Path: root, Name: "Root"}})}
	whole, err := FSList(context.Background(), env, map[string]any{"path": root})
	if err != nil || whole["truncated"] != false || len(whole["entries"].([]map[string]any)) != 6 {
		t.Fatalf("whole: %v %v", err, whole)
	}
	list, scan := maxListEntries, maxScanFiles
	maxListEntries, maxScanFiles = 2, 4
	t.Cleanup(func() { maxListEntries, maxScanFiles = list, scan })
	cut, _ := FSList(context.Background(), env, map[string]any{"path": root})
	entries := cut["entries"].([]map[string]any)
	if cut["truncated"] != true || len(entries) != 2 || entries[0]["name"] != "file5.mkv" {
		t.Fatalf("the newest stay: %v", cut)
	}
	if entries[0]["mtimeNs"].(int64) == 0 {
		t.Fatal("the date is part of the list")
	}
	res, err := MediaScan(context.Background(), env, map[string]any{"folders": []any{root}})
	if err != nil || res["truncated"] != true || len(names(res)) != 4 {
		t.Fatalf("scan: %v %v", err, res)
	}
}

func names(res map[string]any) []string {
	var out []string
	for _, f := range res["files"].([]map[string]any) {
		out = append(out, f["name"].(string))
	}
	return out
}

func TestMediaScan(t *testing.T) {
	root, outside, env := tree(t)
	movie := filepath.Join(root, "Movie")
	flat, err := MediaScan(context.Background(), env, map[string]any{"folders": []any{movie}})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(names(flat), ","); got != "Movie.ita.srt,Movie.mkv" && got != "Movie.mkv,Movie.ita.srt" {
		t.Fatalf("not recursive: %s", got)
	}
	deep, _ := MediaScan(context.Background(), env, map[string]any{"folders": []any{movie}, "recursive": true})
	if len(names(deep)) != 3 {
		t.Fatalf("recursive: %v", names(deep))
	}
	res, _ := MediaScan(context.Background(), env, map[string]any{
		"files": []any{filepath.Join(movie, "Movie.mkv"), filepath.Join(outside, "secret.mkv")},
	})
	if len(names(res)) != 1 || len(res["skipped"].([]map[string]any)) != 1 {
		t.Fatalf("outside file must be skipped: %v", res)
	}
	f := res["files"].([]map[string]any)[0]
	if f["size"].(int64) != 5 || f["mtimeNs"].(int64) == 0 {
		t.Fatalf("size and date: %v", f)
	}
}

func TestMediaAnalyze(t *testing.T) {
	root, outside, env := tree(t)
	env.Tool = func(string) string { return "/fake/mediainfo" }
	var calls [][]string
	orig := RunTool
	t.Cleanup(func() { RunTool = orig })
	RunTool = func(_ context.Context, path string, args ...string) (string, error) {
		calls = append(calls, args)
		if len(args) > 1 {
			return "<Mediainfo/>", nil
		}
		return "General\nFormat : Matroska\n", nil
	}
	var progress []int
	res, err := MediaAnalyze(context.Background(), env, map[string]any{"files": []any{
		map[string]any{"id": "a", "path": filepath.Join(root, "Movie", "Movie.mkv")},
		map[string]any{"id": "b", "path": filepath.Join(root, "Movie", "gone.mkv")},
		map[string]any{"id": "c", "path": filepath.Join(outside, "secret.mkv")},
	}}, func(done, total int, _ string) { progress = append(progress, done) })
	if err != nil {
		t.Fatal(err)
	}
	files := res["files"].([]map[string]any)
	if files[0]["xml"] != "<Mediainfo/>" || !strings.HasPrefix(files[0]["text"].(string), "General") {
		t.Fatalf("analyzed: %v", files[0])
	}
	if files[1]["missing"] != true {
		t.Fatalf("missing: %v", files[1])
	}
	if !strings.Contains(files[2]["error"].(string), "outside") {
		t.Fatalf("outside: %v", files[2])
	}
	if len(calls) != 2 || calls[0][0] != "--Output=OLDXML" || calls[0][1] != "--Full" {
		t.Fatalf("mediainfo runs only for the file inside the roots: %v", calls)
	}
	if progress[len(progress)-1] != 3 {
		t.Fatalf("progress ends at total: %v", progress)
	}
	env.Tool = func(string) string { return "" }
	if _, err := MediaAnalyze(context.Background(), env, map[string]any{"files": []any{
		map[string]any{"id": "a", "path": "x"},
	}}, nil); code(err) != "mediainfo_missing" {
		t.Fatalf("no mediainfo: %v", err)
	}
}
