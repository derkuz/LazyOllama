package ui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"lazyollama/internal/ollama"
)

func testClient(t *testing.T, h http.HandlerFunc) *ollama.Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := ollama.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func press(s string) tea.KeyPressMsg {
	return tea.KeyPressMsg{Text: s}
}

func runCmds(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		return []tea.Msg{msg}
	}
	var out []tea.Msg
	for _, c := range batch {
		if c == nil {
			continue
		}
		if m := c(); m != nil {
			out = append(out, m)
		}
	}
	return out
}

func boot(t *testing.T, c *ollama.Client) *App {
	t.Helper()
	a := New(c)
	a.Update(tea.WindowSizeMsg{Width: 100, Height: 32})
	return a
}

func TestFormatBytesAndExpires(t *testing.T) {
	if formatBytes(0) != "0 B" || formatBytes(1536) != "1.5 KB" || formatBytes(2000000000) != "1.9 GB" {
		t.Fatalf("bytes: %s %s %s", formatBytes(0), formatBytes(1536), formatBytes(2000000000))
	}
	soon := time.Now().Add(90 * time.Second)
	got := formatExpires(soon)
	if !strings.HasPrefix(got, "in ") {
		t.Fatalf("expires: %s", got)
	}
	if formatExpires(time.Time{}) != "—" {
		t.Fatal(formatExpires(time.Time{}))
	}
	if shortDigest("sha256:abcdef0123456789") != "abcdef012345" {
		t.Fatal(shortDigest("sha256:abcdef0123456789"))
	}
}

func TestRefreshKeepsSelection(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	a := boot(t, c)
	first := []ollama.Model{
		{Name: "alpha", Size: 10, Digest: "a"},
		{Name: "beta", Size: 20, Digest: "b"},
	}
	a.Update(modelsMsg{models: first})
	a.Update(press("j"))
	if a.selectedModel() != "beta" {
		t.Fatalf("selected %q", a.selectedModel())
	}
	a.Update(modelsMsg{models: first})
	if a.selectedModel() != "beta" {
		t.Fatalf("poll reset selection to %q", a.selectedModel())
	}
	a.Update(modelsMsg{models: []ollama.Model{
		{Name: "beta", Size: 20, Digest: "b"},
		{Name: "alpha", Size: 10, Digest: "a"},
	}})
	if a.selectedModel() != "beta" {
		t.Fatalf("reorder reset selection to %q", a.selectedModel())
	}
}

func TestViewShowsModelsAndFillsScreen(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {})
	a := boot(t, c)
	a.Update(modelsMsg{models: []ollama.Model{{Name: "llama3.2", Size: 2 << 30, Details: ollama.Details{QuantizationLevel: "Q4_K_M", ParameterSize: "3B"}}}})
	a.Update(versionMsg{version: "0.11.4"})
	view := a.View().Content
	if !strings.Contains(view, "llama3.2") || !strings.Contains(view, "Models") || !strings.Contains(view, "0.11.4") {
		t.Fatalf("view missing content:\n%s", view)
	}
	if lipgloss.Height(view) != 32 {
		t.Fatalf("height %d", lipgloss.Height(view))
	}
}

func TestPullOverlayAndDelete(t *testing.T) {
	var deleted string
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/delete" {
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			deleted = body["model"]
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{}`)
	})
	a := boot(t, c)
	a.Update(modelsMsg{models: []ollama.Model{{Name: "old:latest", Size: 1}}})

	a.Update(press("p"))
	if a.overlay != overlayPull {
		t.Fatalf("overlay %v", a.overlay)
	}
	if !strings.Contains(a.View().Content, "Pull model") {
		t.Fatal("pull overlay not visible")
	}
	a.Update(press("esc"))
	if a.overlay != overlayNone {
		t.Fatal("esc did not close overlay")
	}

	a.Update(press("d"))
	if a.overlay != overlayDelete || a.confirmName != "old:latest" {
		t.Fatalf("delete overlay %v %q", a.overlay, a.confirmName)
	}
	_, cmd := a.Update(press("y"))
	for _, msg := range runCmds(cmd) {
		a.Update(msg)
	}
	if deleted != "old:latest" {
		t.Fatalf("deleted %q", deleted)
	}
	if !strings.Contains(a.status, "deleted old:latest") {
		t.Fatalf("status %q", a.status)
	}
}

func TestStopSendsKeepAliveZero(t *testing.T) {
	var body map[string]any
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/generate" {
			_ = json.NewDecoder(r.Body).Decode(&body)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"done":true}`)
	})
	a := boot(t, c)
	a.Update(modelsMsg{models: []ollama.Model{{Name: "llama3.2", Size: 10}}})
	a.Update(runningMsg{models: []ollama.RunningModel{{
		Model:     ollama.Model{Name: "llama3.2", Size: 10},
		SizeVRAM:  8,
		ExpiresAt: time.Now().Add(time.Minute),
	}}})
	a.Update(press("tab"))
	if a.focus != focusRunning {
		t.Fatalf("focus %v", a.focus)
	}
	_, cmd := a.Update(press("x"))
	for _, msg := range runCmds(cmd) {
		a.Update(msg)
	}
	if body["model"] != "llama3.2" {
		t.Fatalf("body %#v", body)
	}
	keep, ok := body["keep_alive"].(float64)
	if !ok || keep != 0 {
		t.Fatalf("keep_alive %#v", body["keep_alive"])
	}
	if !strings.Contains(a.status, "unloaded llama3.2") {
		t.Fatalf("status %q", a.status)
	}
}

func TestCopyAndConnBanner(t *testing.T) {
	var copied map[string]string
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/copy" {
			copied = map[string]string{}
			_ = json.NewDecoder(r.Body).Decode(&copied)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{}`)
	})
	a := boot(t, c)
	a.Update(modelsMsg{models: []ollama.Model{{Name: "src", Size: 1}}})
	_, cmd := a.Update(press("c"))
	_ = runCmds(cmd) // focus blink
	if a.overlay != overlayCopy {
		t.Fatal("expected copy overlay")
	}
	a.input.SetValue("dst")
	_, cmd = a.Update(press("enter"))
	for _, msg := range runCmds(cmd) {
		a.Update(msg)
	}
	if copied["source"] != "src" || copied["destination"] != "dst" {
		t.Fatalf("copy %#v", copied)
	}

	a.Update(modelsMsg{err: context.DeadlineExceeded})
	view := a.View().Content
	if a.connErr == nil || !strings.Contains(view, "press s to start") || !strings.Contains(view, "Press s to start it") {
		t.Fatalf("expected stopped state, got:\n%s", view)
	}
	if strings.Contains(view, "Loading") {
		t.Fatal("detail still says loading")
	}
}

func TestPullProgressCancel(t *testing.T) {
	started := make(chan struct{})
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/pull" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		flusher, _ := w.(http.Flusher)
		_, _ = io.WriteString(w, "{\"status\":\"pulling manifest\"}\n{\"status\":\"downloading\",\"total\":100,\"completed\":25}\n")
		flusher.Flush()
		close(started)
		<-r.Context().Done()
	})
	a := boot(t, c)
	a.Update(press("p"))
	a.input.SetValue("tiny")
	_, cmd := a.Update(press("enter"))
	if !a.pulling {
		t.Fatal("expected pull to start")
	}

	deadline := time.After(2 * time.Second)
	var sawProgress bool
	for !sawProgress {
		msgs := runCmds(cmd)
		cmd = nil
		for _, msg := range msgs {
			if p, ok := msg.(pullProgressMsg); ok && p.p.Total > 0 {
				sawProgress = true
			}
			model, next := a.Update(msg)
			a = model.(*App)
			if next != nil {
				cmd = next
			}
		}
		if sawProgress {
			break
		}
		select {
		case <-deadline:
			t.Fatal("timed out waiting for pull progress")
		case <-time.After(10 * time.Millisecond):
		}
		if cmd == nil {
			t.Fatal("pull listener stopped before progress")
		}
	}
	if !strings.Contains(a.View().Content, "downloading") {
		t.Fatalf("progress not shown:\n%s", a.View().Content)
	}

	a.Update(press("ctrl+c"))
	if a.status != "cancelling pull…" {
		t.Fatalf("status %q", a.status)
	}
	<-started
	deadline = time.After(2 * time.Second)
	for a.pulling {
		if cmd == nil {
			t.Fatal("no command while pull still running")
		}
		msgs := runCmds(cmd)
		cmd = nil
		for _, msg := range msgs {
			model, next := a.Update(msg)
			a = model.(*App)
			if next != nil {
				cmd = next
			}
		}
		select {
		case <-deadline:
			t.Fatal("pull did not finish after cancel")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if a.status != "pull cancelled" {
		t.Fatalf("status %q", a.status)
	}
}
