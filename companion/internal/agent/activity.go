package agent

import (
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Activity is one job the companion is running, as the tray and the web app show it.
type Activity struct {
	Kind      string `json:"kind"`
	Label     string `json:"label"`
	StartedAt string `json:"startedAt"`
	seq       int
}

// activityLabels name the jobs worth showing; quick lookups (listing a folder, reading a
// small file) are not shown.
var activityLabels = map[string]string{
	"media.scan":     "Reading media files",
	"media.analyze":  "MediaInfo analysis",
	"media.frame":    "Taking a screenshot",
	"media.ffprobe":  "Bitrate analysis",
	"fs.hash":        "Checking files",
	"torrent.pieces": "Hashing for the torrent",

	"torrentclient.create": "Creating the torrent in the client",
	"fs.write":             "Writing",
	"tools.install":        "Installing ffmpeg and MediaInfo",
}

// describe is the label of a job, or "" when it is not shown.
func describe(kind string, params map[string]any) string {
	label, ok := activityLabels[kind]
	if !ok {
		return ""
	}
	if name := firstName(params); name != "" {
		return label + ": " + name
	}
	return label
}

// firstName is the file or folder name a job works on (never its full path).
func firstName(params map[string]any) string {
	for _, key := range []string{"path", "file", "folder"} {
		if s, ok := params[key].(string); ok && s != "" {
			return base(s)
		}
	}
	for _, key := range []string{"files", "paths", "folders"} {
		list, _ := params[key].([]any)
		if len(list) == 0 {
			continue
		}
		name := ""
		switch first := list[0].(type) {
		case string:
			name = base(first)
		case map[string]any:
			if p, ok := first["path"].(string); ok {
				name = base(p)
			}
		}
		if name == "" {
			continue
		}
		if len(list) > 1 {
			return name + " +" + strconv.Itoa(len(list)-1)
		}
		return name
	}
	return ""
}

func base(p string) string {
	p = strings.TrimRight(strings.ReplaceAll(p, "\\", "/"), "/")
	return filepath.Base(filepath.FromSlash(p))
}

// begin records a running job; end removes it. Both tell OnActivity.
func (a *Agent) begin(id, kind string, params map[string]any) {
	label := describe(kind, params)
	if label == "" {
		return
	}
	a.mu.Lock()
	if a.activity == nil {
		a.activity = map[string]Activity{}
	}
	a.activityVersion++
	a.activity[id] = Activity{
		Kind: kind, Label: label, StartedAt: time.Now().UTC().Format(time.RFC3339), seq: a.activityVersion,
	}
	list := a.activitiesLocked()
	a.mu.Unlock()
	if a.OnActivity != nil {
		a.OnActivity(list)
	}
}

func (a *Agent) end(id string) {
	a.mu.Lock()
	if _, ok := a.activity[id]; !ok {
		a.mu.Unlock()
		return
	}
	delete(a.activity, id)
	a.activityVersion++
	list := a.activitiesLocked()
	a.mu.Unlock()
	if a.OnActivity != nil {
		a.OnActivity(list)
	}
}

// Activities is what the companion is doing now, oldest first.
func (a *Agent) Activities() []Activity {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.activitiesLocked()
}

func (a *Agent) activitiesLocked() []Activity {
	out := make([]Activity, 0, len(a.activity))
	for _, item := range a.activity {
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].seq < out[j].seq })
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

func (a *Agent) activityStamp() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.activityVersion
}

// Summary is one line for the tray: "Idle", or the oldest job and how many more.
func Summary(list []Activity) string {
	switch len(list) {
	case 0:
		return "Idle"
	case 1:
		return list[0].Label
	default:
		return list[0].Label + " (+" + strconv.Itoa(len(list)-1) + " more)"
	}
}
