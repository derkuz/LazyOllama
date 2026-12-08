package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNormalizeHost(t *testing.T) {
	t.Setenv("OLLAMA_HOST", "")

	c, err := New("")
	if err != nil {
		t.Fatal(err)
	}
	if c.Host() != "http://127.0.0.1:11434" {
		t.Fatalf("default host: %s", c.Host())
	}

	c, err = New("127.0.0.1:9999")
	if err != nil {
		t.Fatal(err)
	}
	if c.Host() != "http://127.0.0.1:9999" {
		t.Fatalf("bare host: %s", c.Host())
	}

	c, err = New("http://localhost:11434/")
	if err != nil {
		t.Fatal(err)
	}
	if c.Host() != "http://localhost:11434" {
		t.Fatalf("trailing slash: %s", c.Host())
	}

	t.Setenv("OLLAMA_HOST", "10.0.0.8:11434")
	c, err = New("  ")
	if err != nil {
		t.Fatal(err)
	}
	if c.Host() != "http://10.0.0.8:11434" {
		t.Fatalf("env host: %s", c.Host())
	}

	if _, err := New("://bad"); err == nil {
		t.Fatal("expected invalid host error")
	}
	if _, err := New("ftp://localhost:11434"); err == nil {
		t.Fatal("expected scheme error")
	}
}

func TestListPSShow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			if r.Method != http.MethodGet {
				t.Errorf("tags method %s", r.Method)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"models":[{"name":"llama3.2","model":"llama3.2","modified_at":"2025-10-03T23:34:03.409490317-07:00","size":2000000000,"digest":"abc","details":{"family":"llama","parameter_size":"3B","quantization_level":"Q4_K_M","format":"gguf"}}]}`)
		case "/api/ps":
			if r.Method != http.MethodGet {
				t.Errorf("ps method %s", r.Method)
			}
			_, _ = io.WriteString(w, `{"models":[{"name":"llama3.2","size":100,"digest":"abc","expires_at":"2025-10-17T16:47:07.93355-07:00","size_vram":80,"context_length":4096,"details":{"family":"llama","quantization_level":"Q4_K_M"}}]}`)
		case "/api/show":
			if r.Method != http.MethodPost {
				t.Errorf("show method %s", r.Method)
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body["model"] != "llama3.2" {
				t.Errorf("show model %#v", body["model"])
			}
			_, _ = io.WriteString(w, `{"modelfile":"FROM llama3.2","parameters":"stop <|eot_id|>","template":"{{ .Prompt }}","license":"LLAMA","details":{"family":"llama","parameter_size":"3B","quantization_level":"Q4_K_M"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	models, err := c.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].Name != "llama3.2" || models[0].Size != 2000000000 {
		t.Fatalf("list: %+v", models)
	}
	if models[0].Details.QuantizationLevel != "Q4_K_M" || models[0].Details.Family != "llama" {
		t.Fatalf("details: %+v", models[0].Details)
	}
	if models[0].ModifiedAt.IsZero() {
		t.Fatal("expected modified_at")
	}

	running, err := c.PS(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(running) != 1 || running[0].Name != "llama3.2" || running[0].SizeVRAM != 80 || running[0].ContextLength != 4096 {
		t.Fatalf("ps: %+v", running)
	}
	if running[0].ExpiresAt.IsZero() {
		t.Fatal("expected expires_at")
	}

	show, err := c.Show(ctx, "llama3.2")
	if err != nil {
		t.Fatal(err)
	}
	if show.Modelfile != "FROM llama3.2" || show.Parameters == "" || show.License != "LLAMA" {
		t.Fatalf("show: %+v", show)
	}
	if show.Details.ParameterSize != "3B" {
		t.Fatalf("show details: %+v", show.Details)
	}
}

func TestListEmpty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	c, _ := New(srv.URL)
	models, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if models == nil || len(models) != 0 {
		t.Fatalf("got %#v", models)
	}
}

func TestDeleteCopyStop(t *testing.T) {
	var gotMethod, gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotBody = nil
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"done":true}`)
	}))
	defer srv.Close()
	c, _ := New(srv.URL)
	ctx := context.Background()

	if err := c.Delete(ctx, "old:latest"); err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodDelete || gotPath != "/api/delete" || gotBody["model"] != "old:latest" {
		t.Fatalf("delete %s %s %#v", gotMethod, gotPath, gotBody)
	}

	if err := c.Copy(ctx, "src", "dst"); err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodPost || gotPath != "/api/copy" || gotBody["source"] != "src" || gotBody["destination"] != "dst" {
		t.Fatalf("copy %s %s %#v", gotMethod, gotPath, gotBody)
	}

	if err := c.Stop(ctx, "llama3.2"); err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodPost || gotPath != "/api/generate" {
		t.Fatalf("stop %s %s", gotMethod, gotPath)
	}
	if gotBody["model"] != "llama3.2" || gotBody["stream"] != false {
		t.Fatalf("stop body %#v", gotBody)
	}
	switch v := gotBody["keep_alive"].(type) {
	case float64:
		if v != 0 {
			t.Fatalf("keep_alive %v", v)
		}
	default:
		t.Fatalf("keep_alive type %T (%v)", gotBody["keep_alive"], gotBody["keep_alive"])
	}
}

func TestAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":"model not found"}`)
	}))
	defer srv.Close()
	c, _ := New(srv.URL)
	_, err := c.Show(context.Background(), "missing")
	var api *APIError
	if !errors.As(err, &api) {
		t.Fatalf("got %v", err)
	}
	if api.Status != 404 || api.Body != "model not found" {
		t.Fatalf("%+v", api)
	}
}

func TestPullProgress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/pull" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["model"] != "tiny" || body["stream"] != true {
			t.Errorf("pull body %#v", body)
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = io.WriteString(w, "{\"status\":\"pulling manifest\"}\n{\"status\":\"downloading\",\"digest\":\"abc\",\"total\":100,\"completed\":40}\n\n{\"status\":\"success\"}\n")
	}))
	defer srv.Close()
	c, _ := New(srv.URL)

	var got []PullProgress
	err := c.Pull(context.Background(), "tiny", func(p PullProgress) {
		got = append(got, p)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("events: %+v", got)
	}
	if got[0].Status != "pulling manifest" || got[1].Completed != 40 || got[1].Total != 100 || got[2].Status != "success" {
		t.Fatalf("events: %+v", got)
	}
}

func TestPullErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "{\"status\":\"pulling manifest\"}\n{\"error\":\"no such model\"}\n")
	}))
	defer srv.Close()
	c, _ := New(srv.URL)
	err := c.Pull(context.Background(), "nope", func(PullProgress) {})
	if err == nil || !strings.Contains(err.Error(), "no such model") {
		t.Fatalf("got %v", err)
	}
}

func TestPullCancel(t *testing.T) {
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		flusher, _ := w.(http.Flusher)
		_, _ = io.WriteString(w, "{\"status\":\"pulling manifest\"}\n")
		flusher.Flush()
		close(started)
		<-r.Context().Done()
	}))
	defer srv.Close()
	c, _ := New(srv.URL)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-started
		cancel()
	}()

	err := c.Pull(ctx, "slow", func(PullProgress) {})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestDaemonDown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	u := srv.URL
	srv.Close()

	c, err := New(u)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err = c.List(ctx)
	if err == nil {
		t.Fatal("expected error talking to a closed server")
	}
}

func TestVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/version" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"version":"0.11.4"}`)
	}))
	defer srv.Close()
	c, _ := New(srv.URL)
	v, err := c.Version(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if v != "0.11.4" {
		t.Fatalf("version %s", v)
	}
}
