package jobs

// Generic media primitives: one frame from ffmpeg, raw ffprobe output. Everything done with
// the result (validation, similarity, charts, animation) happens on the server.

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"releasemakercommunity/companion/internal/proc"
)

const (
	FrameTimeout        = 3 * time.Minute
	FFprobeTimeout      = 6 * time.Hour
	maxFFprobeRawBytes  = 512 << 20
	maxFFprobeArgs      = 40
	maxFFprobeArgLength = 512
)

// toneMapFilters is ReleaseMaker 2.0's best-effort HDR10 -> SDR chain.
var toneMapFilters = []string{
	"zscale=t=linear:npl=100",
	"tonemap=hable",
	"zscale=t=bt709:m=bt709",
	"format=yuv420p",
}

// jpegQscale maps a 60..100 quality to ffmpeg mjpeg -q:v 2..8 (as ReleaseMaker 2.0).
func jpegQscale(quality int64) int64 {
	if quality < 60 {
		quality = 60
	}
	if quality > 100 {
		quality = 100
	}
	q := 2 + float64(100-quality)*6/40
	r := int64(q + 0.5)
	// Python's round() rounds half to even.
	if q-float64(int64(q)) == 0.5 && int64(q)%2 == 0 {
		r = int64(q)
	}
	if r < 2 {
		r = 2
	}
	return r
}

// FrameArgs builds the ffmpeg arguments ReleaseMaker 2.0 uses for one frame.
func FrameArgs(source string, timestampMs int64, output, format string, quality int64, toneMap, sarCorrect bool) []string {
	if timestampMs < 0 {
		timestampMs = 0
	}
	args := []string{"-y", "-ss", fmt.Sprintf("%.3f", float64(timestampMs)/1000.0), "-i", source, "-frames:v", "1"}
	var filters []string
	if sarCorrect {
		filters = append(filters, "scale=iw*sar:ih")
	}
	if toneMap {
		filters = append(filters, toneMapFilters...)
	}
	if len(filters) > 0 {
		args = append(args, "-vf", strings.Join(filters, ","))
	}
	if format == "jpg" {
		args = append(args, "-q:v", strconv.FormatInt(jpegQscale(quality), 10))
	}
	return append(args, output)
}

// RunFFmpeg runs ffmpeg and returns its stderr tail on failure. Replaceable in tests.
var RunFFmpeg = func(ctx context.Context, bin string, args []string) error {
	ctx, cancel := context.WithTimeout(ctx, FrameTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	proc.Hide(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return errors.New("FFmpeg timed out while extracting a frame")
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
		if len(lines) > 3 {
			lines = lines[len(lines)-3:]
		}
		detail := strings.TrimSpace(strings.Join(lines, " | "))
		if detail == "" {
			detail = "unknown error"
		}
		return errors.New("FFmpeg failed: " + detail)
	}
	return nil
}

// MediaFrame extracts one frame at native resolution and returns the image file.
func MediaFrame(ctx context.Context, env Env, params map[string]any) (map[string]any, error) {
	p, err := str(params, "path")
	if err != nil {
		return nil, err
	}
	real, jerr := inside(env, p)
	if jerr != nil {
		return nil, jerr
	}
	ts, err := intParam(params, "timestampMs", 0)
	if err != nil {
		return nil, err
	}
	format, _ := params["format"].(string)
	if format == "" {
		format = "png"
	}
	if format != "png" && format != "jpg" {
		return nil, fail("bad_params", "format must be png or jpg")
	}
	quality, err := intParam(params, "jpegQuality", 92)
	if err != nil {
		return nil, err
	}
	bin := env.Tool("ffmpeg")
	if bin == "" {
		return nil, fail("tool_missing", "FFmpeg is not installed: run `rmc-companion deps install`")
	}
	dir, err := os.MkdirTemp("", "rmc-frame-")
	if err != nil {
		return nil, fail("job_failed", "no temporary folder: %v", err)
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "frame."+format)
	args := FrameArgs(real, ts, out, format, quality, boolParam(params, "toneMap"), boolParam(params, "sarCorrect"))
	if err := RunFFmpeg(ctx, bin, args); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fail("ffmpeg_failed", "%s", err.Error())
	}
	data, err := os.ReadFile(out)
	if err != nil || len(data) == 0 {
		return nil, fail("ffmpeg_failed", "FFmpeg produced no image")
	}
	if len(data) > MaxTransferBytes {
		return nil, fail("too_large", "the frame is larger than %d bytes", MaxTransferBytes)
	}
	return map[string]any{"data": base64.StdEncoding.EncodeToString(data), "format": format, "size": len(data)}, nil
}

// ffprobe options the server may use, with the values each accepts. ffprobe only reads; the
// input is always the checked path, added last by the companion.
var ffprobeOptions = map[string]*regexp.Regexp{
	"-v":                regexp.MustCompile(`^(quiet|panic|fatal|error|warning|info)$`),
	"-select_streams":   regexp.MustCompile(`^[vasdt](:[0-9]{1,3})?$`),
	"-show_entries":     regexp.MustCompile(`^[a-z_]+(=[a-z_,]*)?(:[a-z_]+(=[a-z_,]*)?)*$`),
	"-of":               regexp.MustCompile(`^(json|xml|flat|ini|default|compact|csv)(=[a-z]+=[a-z0-9_]{1,8}(:[a-z]+=[a-z0-9_]{1,8})*)?$`),
	"-read_intervals":   regexp.MustCompile(`^[0-9.:%+#,]{1,400}$`),
	"-threads":          regexp.MustCompile(`^[0-9]{1,3}$`),
	"-skip_loop_filter": regexp.MustCompile(`^(none|default|noref|bidir|nokey|nointra|all)$`),
	"-skip_idct":        regexp.MustCompile(`^(none|default|noref|bidir|nokey|nointra|all)$`),
	"-skip_frame":       regexp.MustCompile(`^(none|default|noref|bidir|nokey|nointra|all)$`),
	"-analyzeduration":  regexp.MustCompile(`^[0-9]{1,12}$`),
	"-probesize":        regexp.MustCompile(`^[0-9]{1,12}$`),
}

var ffprobeFlags = map[string]bool{
	"-show_streams": true, "-show_format": true, "-show_packets": true, "-show_frames": true,
	"-show_chapters": true, "-count_frames": true, "-count_packets": true, "-hide_banner": true,
}

// FFprobeArgs checks the server's options against the allowlist.
func FFprobeArgs(raw []any) ([]string, error) {
	if len(raw) > maxFFprobeArgs {
		return nil, fail("bad_params", "too many ffprobe options")
	}
	var args []string
	for i := 0; i < len(raw); i++ {
		opt, ok := raw[i].(string)
		if !ok {
			return nil, fail("bad_params", "ffprobe options must be text")
		}
		if ffprobeFlags[opt] {
			args = append(args, opt)
			continue
		}
		re, ok := ffprobeOptions[opt]
		if !ok {
			return nil, fail("bad_params", "ffprobe option %q is not allowed", opt)
		}
		if i+1 >= len(raw) {
			return nil, fail("bad_params", "ffprobe option %q needs a value", opt)
		}
		val, ok := raw[i+1].(string)
		if !ok || len(val) > maxFFprobeArgLength || !re.MatchString(val) {
			return nil, fail("bad_params", "bad value for ffprobe option %q", opt)
		}
		args = append(args, opt, val)
		i++
	}
	return args, nil
}

// StartFFprobe starts ffprobe with its stdout piped. Replaceable in tests.
var StartFFprobe = func(ctx context.Context, bin string, args []string) (io.ReadCloser, func() (string, error), error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	proc.Hide(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	wait := func() (string, error) {
		err := cmd.Wait()
		return stderr.String(), err
	}
	return out, wait, nil
}

// MediaFFprobe runs ffprobe with allowlisted options on one file and returns its output,
// gzip-compressed. With "progressFields" and "totalMs" it reports progress from the time
// values it sees. A "stop" from the server ends ffprobe and keeps what was read.
func MediaFFprobe(ctx context.Context, env Env, params map[string]any, progress Progress) (map[string]any, error) {
	p, err := str(params, "path")
	if err != nil {
		return nil, err
	}
	real, jerr := inside(env, p)
	if jerr != nil {
		return nil, jerr
	}
	rawArgs, _ := params["args"].([]any)
	args, err := FFprobeArgs(rawArgs)
	if err != nil {
		return nil, err
	}
	var fields []string
	if list, ok := params["progressFields"].([]any); ok {
		for _, f := range list {
			if s, ok := f.(string); ok && len(s) < 64 {
				fields = append(fields, s+"=")
			}
		}
	}
	totalMs, _ := intParam(params, "totalMs", 0)
	bin := env.Tool("ffprobe")
	if bin == "" {
		return nil, fail("tool_missing", "ffprobe is not installed: run `rmc-companion deps install`")
	}

	runCtx, cancel := context.WithTimeout(ctx, FFprobeTimeout)
	defer cancel()
	stdout, wait, err := StartFFprobe(runCtx, bin, append(args, real))
	if err != nil {
		return nil, fail("ffprobe_failed", "could not run ffprobe: %v", err)
	}
	var stopped atomic.Bool
	if env.Stop != nil {
		go func() {
			select {
			case <-env.Stop:
				stopped.Store(true)
				cancel()
			case <-runCtx.Done():
			}
		}()
	}

	var packed bytes.Buffer
	gz := gzip.NewWriter(&packed)
	reader := bufio.NewReaderSize(stdout, 256<<10)
	var rawBytes int64
	lines := 0
	var lastReport time.Time
	for {
		line, rerr := reader.ReadString('\n')
		if len(line) > 0 {
			rawBytes += int64(len(line))
			if rawBytes > maxFFprobeRawBytes {
				cancel()
				_, _ = wait()
				return nil, fail("too_large", "ffprobe output is too large")
			}
			_, _ = gz.Write([]byte(line))
			lines++
			if progress != nil && totalMs > 0 && len(fields) > 0 && time.Since(lastReport) > 300*time.Millisecond {
				if ms, ok := timeIn(line, fields); ok {
					lastReport = time.Now()
					if ms > totalMs {
						ms = totalMs
					}
					progress(int(ms), int(totalMs), "")
				}
			}
		}
		if rerr != nil {
			break
		}
	}
	stderr, werr := wait()
	if ctx.Err() != nil && !stopped.Load() {
		return nil, ctx.Err()
	}
	if werr != nil && !stopped.Load() {
		if runCtx.Err() == context.DeadlineExceeded {
			return nil, fail("ffprobe_failed", "ffprobe took too long")
		}
		msg := strings.TrimSpace(stderr)
		if len(msg) > 300 {
			msg = msg[len(msg)-300:]
		}
		return nil, fail("ffprobe_failed", "ffprobe failed: %s", msg)
	}
	if err := gz.Close(); err != nil {
		return nil, fail("job_failed", "could not pack ffprobe output")
	}
	if packed.Len() > MaxTransferBytes {
		return nil, fail("too_large", "ffprobe output is too large")
	}
	return map[string]any{
		"output":  base64.StdEncoding.EncodeToString(packed.Bytes()),
		"gzip":    true,
		"lines":   lines,
		"stopped": stopped.Load(),
	}, nil
}

func timeIn(line string, fields []string) (int64, bool) {
	for _, f := range fields {
		i := strings.Index(line, f)
		if i < 0 {
			continue
		}
		rest := line[i+len(f):]
		end := strings.IndexAny(rest, "|,\n\r")
		if end >= 0 {
			rest = rest[:end]
		}
		if v, err := strconv.ParseFloat(strings.TrimSpace(rest), 64); err == nil {
			return int64(v * 1000), true
		}
	}
	return 0, false
}
