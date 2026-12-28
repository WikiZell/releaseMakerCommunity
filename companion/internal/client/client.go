// Package client talks to the server's companion API over HTTPS: pairing and identity.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// HTTP is replaceable in tests.
var HTTP = &http.Client{Timeout: 30 * time.Second}

// ErrUnauthorized means the device token was revoked or is unknown.
var ErrUnauthorized = errors.New("this companion is not linked any more: pair it again")

// APIError is an error answer from the server.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("server answered HTTP %d", e.Status)
}

func do(ctx context.Context, method, url, token string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized && token != "" {
		return ErrUnauthorized
	}
	if resp.StatusCode >= 300 {
		apiErr := &APIError{Status: resp.StatusCode}
		var payload struct {
			Detail json.RawMessage `json:"detail"`
		}
		if json.Unmarshal(data, &payload) == nil {
			var detail struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			}
			if json.Unmarshal(payload.Detail, &detail) == nil {
				apiErr.Code, apiErr.Message = detail.Code, detail.Message
			} else {
				_ = json.Unmarshal(payload.Detail, &apiErr.Message) // a plain sentence
			}
		}
		return apiErr
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// Pairing is the answer to a pairing start.
type Pairing struct {
	PairingID  string `json:"pairingId"`
	Code       string `json:"code"`
	PollSecret string `json:"pollSecret"`
	ExpiresIn  int    `json:"expiresIn"`
	Interval   int    `json:"interval"`
}

// StartPairing asks the server for a code to show to the user.
func StartPairing(ctx context.Context, server, name, platform, version string) (*Pairing, error) {
	var p Pairing
	body := map[string]string{"name": name, "platform": platform, "version": version}
	if err := do(ctx, http.MethodPost, server+"/api/device/pair/start", "", body, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// Linked is the answer once the user entered the code.
type Linked struct {
	Status     string `json:"status"`
	Token      string `json:"token"`
	DeviceID   string `json:"deviceId"`
	DeviceName string `json:"deviceName"`
	Username   string `json:"username"`
}

// WaitForApproval polls until the user enters the code, the code expires or ctx ends.
func WaitForApproval(ctx context.Context, server string, p *Pairing) (*Linked, error) {
	interval := time.Duration(max(p.Interval, 1)) * time.Second
	deadline := time.Now().Add(time.Duration(max(p.ExpiresIn, 60)) * time.Second)
	body := map[string]string{"pairingId": p.PairingID, "pollSecret": p.PollSecret}
	var lastErr error
	for time.Now().Before(deadline) {
		lastErr = nil
		var res Linked
		if err := do(ctx, http.MethodPost, server+"/api/device/pair/poll", "", body, &res); err != nil {
			var apiErr *APIError
			switch {
			case ctx.Err() != nil:
				return nil, ctx.Err()
			case !errors.As(err, &apiErr), apiErr.Status >= 500:
				// The connection dropped or the server is restarting: the code is still good.
				lastErr = err
			case apiErr.Status == http.StatusTooManyRequests:
				interval *= 2
			default:
				return nil, err
			}
		} else if res.Status == "approved" {
			return &res, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(interval):
		}
	}
	if lastErr != nil {
		return nil, fmt.Errorf("the server did not answer: %w", lastErr)
	}
	return nil, errors.New("the code expired: start the pairing again")
}

// Me is the device's identity on the server.
type Me struct {
	DeviceID      string `json:"deviceId"`
	DeviceName    string `json:"deviceName"`
	Username      string `json:"username"`
	DisplayName   string `json:"displayName"`
	ServerVersion string `json:"serverVersion"`
}

// GetMe checks the token and returns who this device belongs to.
func GetMe(ctx context.Context, server, token string) (*Me, error) {
	var me Me
	if err := do(ctx, http.MethodGet, server+"/api/device/me", token, nil, &me); err != nil {
		return nil, err
	}
	return &me, nil
}

// ServerVersion is the companion version the server goes with (its health check says it). The
// web app has a version of its own; older servers had one for both.
func ServerVersion(ctx context.Context, server string) (string, error) {
	var out struct {
		Version   string `json:"version"`
		Companion string `json:"companion"`
	}
	if err := do(ctx, http.MethodGet, server+"/api/health", "", nil, &out); err != nil {
		return "", err
	}
	if out.Companion != "" {
		return out.Companion, nil
	}
	return out.Version, nil
}
