package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"releasemakercommunity/companion/internal/config"
	"releasemakercommunity/companion/internal/roots"
)

func envFor(t *testing.T, dir string) Env {
	t.Helper()
	return Env{Roots: roots.New([]config.Root{{ID: "r1", Name: "m", Path: dir}}), Tool: func(string) string { return "" }}
}

func codeOf(err error) string {
	var jerr *Error
	if errors.As(err, &jerr) {
		return jerr.Code
	}
	return ""
}

func TestJpegQscaleMatchesReleaseMaker2(t *testing.T) {
	// Python: [max(2, round(2 + (100 - q) * 6 / 40)) for q in range(60, 101)]
	want := []int64{8, 8, 8, 8, 7, 7, 7, 7, 7, 7, 6, 6, 6, 6, 6, 6, 6, 5, 5, 5, 5, 5, 5, 5, 4, 4, 4, 4, 4, 4, 4, 3, 3, 3, 3, 3, 3, 2, 2, 2, 2}
	for i, q := 0, int64(60); q <= 100; i, q = i+1, q+1 {
		if got := jpegQscale(q); got != want[i] {
			t.Fatalf("quality %d: got %d want %d", q, got, want[i])
		}
	}
}

func TestFrameArgsMatchReleaseMaker2(t *testing.T) {
	got := FrameArgs("in.mkv", 754321, "out.jpg", "jpg", 92, true, true)
	want := []string{"-y", "-ss", "754.321", "-i", "in.mkv", "-frames:v", "1",
		"-vf", "scale=iw*sar:ih,zscale=t=linear:npl=100,tonemap=hable,zscale=t=bt709:m=bt709,format=yuv420p",
		"-q:v", "3", "out.jpg"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	if got := FrameArgs("in.mkv", -5, "out.png", "png", 92, false, false); !reflect.DeepEqual(got,
		[]string{"-y", "-ss", "0.000", "-i", "in.mkv", "-frames:v", "1", "out.png"}) {
		t.Fatalf("png: %v", got)
	}
}

func TestMediaFrameRunsFFmpegInsideRootsOnly(t *testing.T) {
	dir := t.TempDir()
	video := filepath.Join(dir, "a.mkv")
	_ = os.WriteFile(video, []byte("x"), 0o644)
	env := envFor(t, dir)
	env.Tool = func(string) string { return "ffmpeg" }
	old := RunFFmpeg
	defer func() { RunFFmpeg = old }()
	RunFFmpeg = func(_ context.Context, _ string, args []string) error {
		return os.WriteFile(args[len(args)-1], []byte("PNGDATA"), 0o644)
	}
	res, err := MediaFrame(context.Background(), env, map[string]any{"path": video, "timestampMs": 1000.0})
	if err != nil {
		t.Fatal(err)
	}
	if res["data"] != base64.StdEncoding.EncodeToString([]byte("PNGDATA")) {
		t.Fatalf("data: %v", res["data"])
	}
	outside := filepath.Join(t.TempDir(), "b.mkv")
	_ = os.WriteFile(outside, []byte("x"), 0o644)
	if _, err := MediaFrame(context.Background(), env, map[string]any{"path": outside}); codeOf(err) != "outside_roots" {
		t.Fatalf("outside: %v", err)
	}
}

func TestFFprobeArgsAllowlist(t *testing.T) {
	ok := []any{"-v", "error", "-select_streams", "v:0", "-show_entries",
		"packet=pts_time,dts_time,duration_time,size,flags", "-of", "compact=p=0",
		"-read_intervals", "10%+5,100%+5", "-threads", "0", "-skip_loop_filter", "all"}
	if _, err := FFprobeArgs(ok); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]any{
		{"-i", "other.mkv"},
		{"-o", "out.txt"},
		{"-show_entries", "packet=size;rm"},
		{"-of", "json=x=../../etc"},
		{"-v"},
		{"-f", "lavfi"},
	} {
		if _, err := FFprobeArgs(bad); codeOf(err) != "bad_params" {
			t.Fatalf("%v must be refused, got %v", bad, err)
		}
	}
	if _, err := FFprobeArgs([]any{"-show_entries", "stream=codec_name,codec_long_name,duration:format=duration", "-of", "json"}); err != nil {
		t.Fatal(err)
	}
}

func TestTorrentPiecesMatchPythonHashing(t *testing.T) {
	dir := t.TempDir()
	data := make([]byte, 0, 76800)
	for i := 0; i < 300; i++ {
		for b := 0; b < 256; b++ {
			data = append(data, byte(b))
		}
	}
	// Split across two files: pieces cross the file boundary.
	_ = os.WriteFile(filepath.Join(dir, "a.bin"), data[:30000], 0o644)
	_ = os.WriteFile(filepath.Join(dir, "b.bin"), data[30000:], 0o644)
	res, err := TorrentPieces(context.Background(), envFor(t, dir), map[string]any{
		"pieceLength": 16384.0,
		"files": []any{
			map[string]any{"path": filepath.Join(dir, "a.bin"), "size": 30000.0},
			map[string]any{"path": filepath.Join(dir, "b.bin"), "size": 46800.0},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	pieces, _ := base64.StdEncoding.DecodeString(res["pieces"].(string))
	sum := sha256.Sum256(pieces)
	if hex.EncodeToString(sum[:]) != "5696ca4dc565af08a1e45d8444f87f3a70a302abcb013e5955ef325c68836067" || res["count"] != 5 {
		t.Fatalf("pieces differ from Python: %x count %v", sum, res["count"])
	}
	_, err = TorrentPieces(context.Background(), envFor(t, dir), map[string]any{
		"pieceLength": 16384.0,
		"files":       []any{map[string]any{"path": filepath.Join(dir, "a.bin"), "size": 99999.0}},
	}, nil)
	if codeOf(err) != "size_changed" {
		t.Fatalf("short file: %v", err)
	}
}

func TestFSWriteReadDeleteStayInsideRoots(t *testing.T) {
	dir := t.TempDir()
	env := envFor(t, dir)
	exportDir := filepath.Join(dir, "Exports", "Release")
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

	// Parent must exist: Exports does not, so mkdir of Exports/Release is refused.
	if _, err := FSWrite(context.Background(), env, map[string]any{"dir": exportDir, "mkdir": true,
		"files": []any{map[string]any{"name": "a.txt", "data": b64("x")}}}); err == nil {
		t.Fatal("nested mkdir outside an existing folder must fail")
	}
	_ = os.MkdirAll(filepath.Join(dir, "Exports"), 0o755)
	res, err := FSWrite(context.Background(), env, map[string]any{"dir": exportDir, "mkdir": true,
		"files": []any{
			map[string]any{"name": "a.txt", "data": b64("hello")},
			map[string]any{"name": "shots/01.png", "data": b64("png")},
		}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res["files"].([]map[string]any)) != 2 {
		t.Fatalf("written: %v", res)
	}
	if _, err := FSWrite(context.Background(), env, map[string]any{"dir": exportDir,
		"files": []any{map[string]any{"name": "a.txt", "data": b64("again")}}}); codeOf(err) != "exists" {
		t.Fatalf("no overwrite by default: %v", err)
	}
	if _, err := FSWrite(context.Background(), env, map[string]any{"dir": exportDir,
		"files": []any{map[string]any{"name": "a.txt", "data": b64(" world"), "append": true}}}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../evil.txt", "/abs.txt", "a/../../b.txt", "C:\\x.txt"} {
		if _, err := FSWrite(context.Background(), env, map[string]any{"dir": exportDir,
			"files": []any{map[string]any{"name": bad, "data": b64("x")}}}); codeOf(err) != "bad_params" {
			t.Fatalf("%q must be refused: %v", bad, err)
		}
	}
	read, err := FSRead(context.Background(), env, map[string]any{"path": filepath.Join(exportDir, "a.txt")})
	if err != nil {
		t.Fatal(err)
	}
	if read["data"] != b64("hello world") || read["eof"] != true {
		t.Fatalf("read: %v", read)
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outside, []byte("s"), 0o644)
	if _, err := FSRead(context.Background(), env, map[string]any{"path": outside}); codeOf(err) != "outside_roots" {
		t.Fatalf("read outside: %v", err)
	}
	if _, err := FSWrite(context.Background(), env, map[string]any{"dir": filepath.Dir(outside),
		"files": []any{map[string]any{"name": "x.txt", "data": b64("x")}}}); codeOf(err) != "outside_roots" {
		t.Fatalf("write outside: %v", err)
	}
	hashed, err := FSHash(context.Background(), env, map[string]any{"paths": []any{filepath.Join(exportDir, "a.txt")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("hello world"))
	if hashed["files"].([]map[string]any)[0]["hash"] != hex.EncodeToString(sum[:]) {
		t.Fatalf("hash: %v", hashed)
	}
	if _, err := FSDelete(context.Background(), env, map[string]any{"paths": []any{dir}}); codeOf(err) != "outside_roots" {
		t.Fatalf("an approved folder must not be deleted: %v", err)
	}
	del, err := FSDelete(context.Background(), env, map[string]any{"paths": []any{
		filepath.Join(exportDir, "a.txt"), filepath.Join(exportDir, "shots"), filepath.Join(exportDir, "gone.txt")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(del["removed"].([]string)) != 1 || len(del["failed"].([]map[string]any)) != 1 || len(del["missing"].([]string)) != 1 {
		t.Fatalf("delete: a file goes, a non-empty folder stays: %v", del)
	}
	if _, err := FSDelete(context.Background(), env, map[string]any{"paths": []any{outside}}); codeOf(err) != "outside_roots" {
		t.Fatalf("delete outside: %v", err)
	}
}

func TestFSWriteNeverFollowsLinksOutOfRoots(t *testing.T) {
	dir := t.TempDir()
	env := envFor(t, dir)
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	_ = os.WriteFile(secret, []byte("s"), 0o644)
	if err := os.Symlink(outside, filepath.Join(dir, "linkdir")); err != nil {
		t.Skip("symlinks not available:", err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, "linkfile.txt")); err != nil {
		t.Skip("symlinks not available:", err)
	}
	b64 := base64.StdEncoding.EncodeToString([]byte("x"))
	for _, name := range []string{"linkdir/new/a.txt", "linkdir/b.txt"} {
		if _, err := FSWrite(context.Background(), env, map[string]any{"dir": dir,
			"files": []any{map[string]any{"name": name, "data": b64}}}); codeOf(err) != "outside_roots" {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "new")); err == nil {
		t.Fatal("no folder may be created outside the approved folders")
	}
	if _, err := FSWrite(context.Background(), env, map[string]any{"dir": dir,
		"files": []any{map[string]any{"name": "linkfile.txt", "data": b64, "append": true}}}); codeOf(err) != "outside_roots" {
		t.Fatalf("append through a link: %v", err)
	}
	if got, _ := os.ReadFile(secret); string(got) != "s" {
		t.Fatalf("file outside changed: %q", got)
	}
}
