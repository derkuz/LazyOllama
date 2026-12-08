package ui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	tea "charm.land/bubbletea/v2"
)

type serveExitMsg struct {
	err error
}

func findOllama() (string, error) {
	if p, err := exec.LookPath("ollama"); err == nil {
		return p, nil
	}
	var candidates []string
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		candidates = append(candidates, filepath.Join(local, "Programs", "Ollama", "ollama.exe"))
	}
	if pf := os.Getenv("ProgramFiles"); pf != "" {
		candidates = append(candidates, filepath.Join(pf, "Ollama", "ollama.exe"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates,
			filepath.Join(home, ".local", "bin", "ollama"),
			"/usr/local/bin/ollama",
			"/usr/bin/ollama",
		)
	}
	for _, candidate := range candidates {
		info, err := os.Stat(candidate)
		if err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("ollama executable not found")
}

func waitServe(exit <-chan error) tea.Cmd {
	return func() tea.Msg {
		err, ok := <-exit
		if !ok {
			return nil
		}
		return serveExitMsg{err: err}
	}
}
