// Package ollama is a small HTTP client for the model-management endpoints
// of a local Ollama daemon.
package ollama

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Model is a model installed on the daemon (GET /api/tags).
type Model struct {
	Name       string    `json:"name"`
	Model      string    `json:"model"`
	ModifiedAt time.Time `json:"modified_at"`
	Size       int64     `json:"size"`
	Digest     string    `json:"digest"`
	Details    Details   `json:"details"`
}

// Details describes a model's family and quantization.
type Details struct {
	ParentModel       string   `json:"parent_model"`
	Format            string   `json:"format"`
	Family            string   `json:"family"`
	Families          []string `json:"families"`
	ParameterSize     string   `json:"parameter_size"`
	QuantizationLevel string   `json:"quantization_level"`
}

// RunningModel is a model currently loaded in memory (GET /api/ps).
type RunningModel struct {
	Model
	ExpiresAt     time.Time `json:"expires_at"`
	SizeVRAM      int64     `json:"size_vram"`
	ContextLength int       `json:"context_length"`
}

// Show is the response from POST /api/show.
type Show struct {
	License    string    `json:"license"`
	Modelfile  string    `json:"modelfile"`
	Parameters string    `json:"parameters"`
	Template   string    `json:"template"`
	System     string    `json:"system"`
	Details    Details   `json:"details"`
	ModifiedAt time.Time `json:"modified_at"`
}

// PullProgress is one NDJSON status object from POST /api/pull.
type PullProgress struct {
	Status    string `json:"status"`
	Digest    string `json:"digest,omitempty"`
	Total     int64  `json:"total,omitempty"`
	Completed int64  `json:"completed,omitempty"`
	Error     string `json:"error,omitempty"`
}

// APIError is a non-2xx response from the daemon.
type APIError struct {
	Status int
	Body   string
}

func (e *APIError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("ollama: %s", e.Body)
	}
	return fmt.Sprintf("ollama: http %d", e.Status)
}

// Client talks to one Ollama daemon.
type Client struct {
	baseURL string
	http    *http.Client
}

// New builds a client for host. An empty host uses OLLAMA_HOST, then
// 127.0.0.1:11434. A host without a scheme is treated as http.
func New(host string) (*Client, error) {
	base, err := normalizeHost(host)
	if err != nil {
		return nil, err
	}
	return &Client{
		baseURL: base,
		http:    &http.Client{},
	}, nil
}

// Host is the normalized base URL, without a trailing slash.
func (c *Client) Host() string { return c.baseURL }

func normalizeHost(host string) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		host = strings.TrimSpace(os.Getenv("OLLAMA_HOST"))
	}
	if host == "" {
		host = "127.0.0.1:11434"
	}
	if !strings.Contains(host, "://") {
		host = "http://" + host
	}
	u, err := url.Parse(host)
	if err != nil {
		return "", fmt.Errorf("invalid ollama host %q: %w", host, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("invalid ollama host %q: scheme must be http or https", host)
	}
	if u.Host == "" {
		return "", fmt.Errorf("invalid ollama host %q", host)
	}
	u.Path = ""
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/"), nil
}

// Version returns the daemon version (GET /api/version).
func (c *Client) Version(ctx context.Context) (string, error) {
	var out struct {
		Version string `json:"version"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/version", nil, &out); err != nil {
		return "", err
	}
	return out.Version, nil
}

// List returns locally installed models (GET /api/tags).
func (c *Client) List(ctx context.Context) ([]Model, error) {
	var out struct {
		Models []Model `json:"models"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/tags", nil, &out); err != nil {
		return nil, err
	}
	if out.Models == nil {
		out.Models = []Model{}
	}
	return out.Models, nil
}

// PS returns models loaded in memory (GET /api/ps).
func (c *Client) PS(ctx context.Context) ([]RunningModel, error) {
	var out struct {
		Models []RunningModel `json:"models"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/ps", nil, &out); err != nil {
		return nil, err
	}
	if out.Models == nil {
		out.Models = []RunningModel{}
	}
	return out.Models, nil
}

// Show returns details for one model (POST /api/show).
func (c *Client) Show(ctx context.Context, name string) (Show, error) {
	var out Show
	err := c.do(ctx, http.MethodPost, "/api/show", map[string]any{"model": name}, &out)
	return out, err
}

// Pull downloads a model and invokes fn for each progress event.
// Cancelling ctx aborts the download.
func (c *Client) Pull(ctx context.Context, name string, fn func(PullProgress)) error {
	reqBody, err := json.Marshal(map[string]any{"model": name, "stream": true})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/pull", bytes.NewReader(reqBody))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return readAPIError(resp)
	}

	sc := bufio.NewScanner(resp.Body)
	buf := make([]byte, 0, 64*1024)
	sc.Buffer(buf, 1024*1024)
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var p PullProgress
		if err := json.Unmarshal(line, &p); err != nil {
			return fmt.Errorf("pull: %w", err)
		}
		if p.Error != "" {
			return fmt.Errorf("pull: %s", p.Error)
		}
		if fn != nil {
			fn(p)
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return ctx.Err()
}

// Delete removes a local model (DELETE /api/delete).
func (c *Client) Delete(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/api/delete", map[string]any{"model": name}, nil)
}

// Copy duplicates a local model (POST /api/copy).
func (c *Client) Copy(ctx context.Context, source, destination string) error {
	return c.do(ctx, http.MethodPost, "/api/copy", map[string]any{
		"source":      source,
		"destination": destination,
	}, nil)
}

// Stop unloads a model from memory. Ollama has no stop endpoint; this matches
// `ollama stop` by calling POST /api/generate with keep_alive 0.
func (c *Client) Stop(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodPost, "/api/generate", map[string]any{
		"model":      name,
		"prompt":     "",
		"stream":     false,
		"keep_alive": 0,
	}, nil)
}

func (c *Client) do(ctx context.Context, method, path string, body any, dest any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return readAPIError(resp)
	}
	if dest == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(dest)
}

func readAPIError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	msg := strings.TrimSpace(string(b))
	var er struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(b, &er) == nil && er.Error != "" {
		msg = er.Error
	}
	return &APIError{Status: resp.StatusCode, Body: msg}
}
