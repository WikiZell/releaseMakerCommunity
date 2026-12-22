package jobs

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Torrent clients the companion can talk to for the user (torrentclient.call). Each client
// has a fixed list of operations; the server sends the client's address and login with each
// job and normalizes the raw answers. The companion never deletes a torrent's files.

const (
	clientTimeout      = 30 * time.Second
	maxClientResponse  = 4 << 20
	maxTorrentFile     = 10 << 20
	maxClientParamText = 512
)

var infoHash = regexp.MustCompile(`^[0-9a-fA-F]{40}$|^[0-9a-fA-F]{64}$`)

// TorrentClientCall runs one operation against a torrent client in the user's network.
func TorrentClientCall(ctx context.Context, env Env, params map[string]any) (map[string]any, error) {
	client, _ := params["client"].(string)
	switch client {
	case "qbittorrent":
		return qbittorrentCall(ctx, params)
	}
	return nil, fail("bad_params", "unknown torrent client %q", client)
}

type qbt struct {
	base *url.URL
	http *http.Client
}

func clientText(params map[string]any, key string, max int) (string, error) {
	v, ok := params[key]
	if !ok || v == nil {
		return "", nil
	}
	s, ok := v.(string)
	if !ok || len(s) > max {
		return "", fail("bad_params", "%s is not valid", key)
	}
	return s, nil
}

func clientBase(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fail("bad_params", "the client's address must start with http:// or https://")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fail("bad_params", "the client's address must not hold a login, a query or a fragment")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u, nil
}

func newQbt(params map[string]any) (*qbt, error) {
	raw, err := clientText(params, "url", maxClientParamText)
	if err != nil {
		return nil, err
	}
	base, err := clientBase(raw)
	if err != nil {
		return nil, err
	}
	jar, _ := cookiejar.New(nil)
	return &qbt{
		base: base,
		http: &http.Client{
			Timeout: clientTimeout,
			Jar:     jar,
			// The address is the one the user entered; never follow it elsewhere.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (q *qbt) endpoint(path string, query url.Values) string {
	u := *q.base
	u.Path = q.base.Path + "/api/v2/" + path
	u.RawQuery = query.Encode()
	return u.String()
}

type clientAnswer struct {
	Status int
	Body   string
}

func (q *qbt) do(ctx context.Context, method, path string, query url.Values, body io.Reader, contentType string) (clientAnswer, error) {
	req, err := http.NewRequestWithContext(ctx, method, q.endpoint(path, query), body)
	if err != nil {
		return clientAnswer{}, fail("bad_params", "the client's address is not valid")
	}
	// qBittorrent refuses API calls whose Referer/Origin do not match its own address.
	origin := q.base.Scheme + "://" + q.base.Host
	req.Header.Set("Referer", origin+"/")
	req.Header.Set("Origin", origin)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := q.http.Do(req)
	if err != nil {
		var netErr net.Error
		if errors.Is(err, context.Canceled) {
			return clientAnswer{}, err
		}
		if errors.As(err, &netErr) && netErr.Timeout() {
			return clientAnswer{}, fail("client_unreachable", "qBittorrent at %s did not answer in time", origin)
		}
		return clientAnswer{}, fail("client_unreachable", "qBittorrent at %s cannot be reached from this computer: %v", origin, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxClientResponse))
	return clientAnswer{Status: resp.StatusCode, Body: string(data)}, nil
}

func (q *qbt) form(ctx context.Context, path string, values url.Values) (clientAnswer, error) {
	return q.do(ctx, http.MethodPost, path, nil, strings.NewReader(values.Encode()), "application/x-www-form-urlencoded")
}

func (q *qbt) get(ctx context.Context, path string, query url.Values) (clientAnswer, error) {
	return q.do(ctx, http.MethodGet, path, query, nil, "")
}

func (q *qbt) login(ctx context.Context, username, password string) error {
	if username == "" {
		return nil // the client lets this network in without a login
	}
	answer, err := q.form(ctx, "auth/login", url.Values{"username": {username}, "password": {password}})
	if err != nil {
		return err
	}
	body := strings.TrimSpace(answer.Body)
	switch {
	case answer.Status == http.StatusForbidden:
		return fail("client_auth", "qBittorrent refused this computer: too many failed logins, or its address is banned")
	// qBittorrent 4 and 5.0/5.1 answer 200 "Ok."; 5.2 and later answer 204 with no body.
	case answer.Status == http.StatusNoContent, answer.Status == http.StatusOK && (body == "Ok." || body == ""):
		return nil
	case answer.Status == http.StatusOK && body == "Fails.", answer.Status == http.StatusUnauthorized:
		return fail("client_auth", "qBittorrent did not accept the username or password")
	default:
		if len(body) > 200 {
			body = body[:200]
		}
		return fail("client_http", "qBittorrent answered %d to the login: %s", answer.Status, body)
	}
}

func ok(answer clientAnswer, err error) (clientAnswer, error) {
	if err != nil {
		return answer, err
	}
	if answer.Status == http.StatusForbidden || answer.Status == http.StatusUnauthorized {
		return answer, fail("client_auth", "qBittorrent asks for a login: add the username and password")
	}
	if answer.Status < 200 || answer.Status > 299 {
		body := answer.Body
		if len(body) > 200 {
			body = body[:200]
		}
		return answer, fail("client_http", "qBittorrent answered %d: %s", answer.Status, strings.TrimSpace(body))
	}
	return answer, nil
}

func qbittorrentCall(ctx context.Context, params map[string]any) (map[string]any, error) {
	q, err := newQbt(params)
	if err != nil {
		return nil, err
	}
	op, _ := params["op"].(string)
	username, err := clientText(params, "username", maxClientParamText)
	if err != nil {
		return nil, err
	}
	password, err := clientText(params, "password", maxClientParamText)
	if err != nil {
		return nil, err
	}
	hash := ""
	if op != "probe" && op != "add" {
		hash, _ = params["hash"].(string)
		if !infoHash.MatchString(hash) {
			return nil, fail("bad_params", "hash must be a torrent info hash")
		}
		hash = strings.ToLower(hash)
	}
	if err := q.login(ctx, username, password); err != nil {
		return nil, err
	}
	hashes := url.Values{"hashes": {hash}}

	switch op {
	case "probe":
		out := map[string]any{}
		for key, path := range map[string]string{
			"version":         "app/version",
			"webapiVersion":   "app/webapiVersion",
			"categories":      "torrents/categories",
			"defaultSavePath": "app/defaultSavePath",
		} {
			answer, err := ok(q.get(ctx, path, nil))
			if err != nil {
				return nil, err
			}
			out[key] = answer.Body
		}
		return out, nil

	case "add":
		category, err := clientText(params, "category", maxClientParamText)
		if err != nil {
			return nil, err
		}
		encoded, _ := params["torrent"].(string)
		if encoded == "" || base64.StdEncoding.DecodedLen(len(encoded)) > maxTorrentFile {
			return nil, fail("bad_params", "torrent must be a .torrent file")
		}
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, fail("bad_params", "torrent must be a .torrent file")
		}
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		part, _ := form.CreateFormFile("torrents", "release.torrent")
		_, _ = part.Write(data)
		fields := map[string]string{
			// Added stopped (paused before qBittorrent 5) and checked, never downloaded:
			// the server starts it only when the check finds every piece.
			"paused":        "true",
			"stopped":       "true",
			"skip_checking": "false",
			"autoTMM":       "true",
			"category":      category,
		}
		for name, value := range fields {
			_ = form.WriteField(name, value)
		}
		_ = form.Close()
		answer, err := ok(q.do(ctx, http.MethodPost, "torrents/add", nil, &body, form.FormDataContentType()))
		if err != nil {
			return nil, err
		}
		return map[string]any{"body": answer.Body}, nil

	case "info":
		answer, err := ok(q.get(ctx, "torrents/info", hashes))
		if err != nil {
			return nil, err
		}
		return map[string]any{"body": answer.Body}, nil

	case "files":
		answer, err := ok(q.get(ctx, "torrents/files", url.Values{"hash": {hash}}))
		if err != nil {
			return nil, err
		}
		return map[string]any{"body": answer.Body}, nil

	case "recheck":
		if _, err := ok(q.form(ctx, "torrents/recheck", hashes)); err != nil {
			return nil, err
		}
		return map[string]any{}, nil

	case "start", "stop":
		// qBittorrent 5 renamed resume/pause to start/stop.
		legacy := map[string]string{"start": "resume", "stop": "pause"}[op]
		answer, err := q.form(ctx, "torrents/"+op, hashes)
		if err == nil && answer.Status == http.StatusNotFound {
			answer, err = q.form(ctx, "torrents/"+legacy, hashes)
		}
		if _, err := ok(answer, err); err != nil {
			return nil, err
		}
		return map[string]any{}, nil

	case "remove":
		// Removes the torrent from the client only; its files are always kept.
		values := url.Values{"hashes": {hash}, "deleteFiles": {"false"}}
		if _, err := ok(q.form(ctx, "torrents/delete", values)); err != nil {
			return nil, err
		}
		return map[string]any{}, nil
	}
	return nil, fail("bad_params", "unknown qBittorrent operation %q", op)
}
