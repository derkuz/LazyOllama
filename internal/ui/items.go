package ui

import (
	"fmt"
	"io"
	"strings"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"lazyollama/internal/ollama"
)

type modelItem struct {
	model ollama.Model
}

func (i modelItem) FilterValue() string { return i.model.Name }

type runningItem struct {
	model ollama.RunningModel
}

func (i runningItem) FilterValue() string { return i.model.Name }

type rowDelegate struct {
	focused bool
	line    func(list.Item) string
}

func (d *rowDelegate) Height() int                         { return 1 }
func (d *rowDelegate) Spacing() int                        { return 0 }
func (d *rowDelegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }

func (d *rowDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	line := ""
	if d.line != nil {
		line = d.line(item)
	}
	width := m.Width() - 2
	if width < 1 {
		width = 1
	}
	line = ansi.Truncate(line, width, "…")
	style := normalRow
	prefix := "  "
	if index == m.Index() {
		prefix = "> "
		style = selectedDim
		if d.focused {
			style = selectedRow
		}
	}
	fmt.Fprint(w, style.Render(prefix+line))
}

func modelLine(m ollama.Model) string {
	parts := []string{m.Name, formatBytes(m.Size)}
	if q := m.Details.QuantizationLevel; q != "" {
		parts = append(parts, q)
	}
	if p := m.Details.ParameterSize; p != "" {
		parts = append(parts, p)
	}
	return strings.Join(parts, "  ")
}

func runningLine(m ollama.RunningModel) string {
	parts := []string{m.Name}
	if m.SizeVRAM > 0 {
		parts = append(parts, formatBytes(m.SizeVRAM)+" VRAM")
	}
	parts = append(parts, formatExpires(m.ExpiresAt))
	return strings.Join(parts, "  ")
}

func sameModels(items []list.Item, models []ollama.Model) bool {
	if len(items) != len(models) {
		return false
	}
	for i, it := range items {
		mi, ok := it.(modelItem)
		if !ok {
			return false
		}
		got := mi.model
		want := models[i]
		if got.Name != want.Name || got.Size != want.Size || got.Digest != want.Digest ||
			got.Details.QuantizationLevel != want.Details.QuantizationLevel ||
			got.Details.ParameterSize != want.Details.ParameterSize {
			return false
		}
	}
	return true
}

func sameRunning(items []list.Item, models []ollama.RunningModel) bool {
	if len(items) != len(models) {
		return false
	}
	for i, it := range items {
		ri, ok := it.(runningItem)
		if !ok {
			return false
		}
		got := ri.model
		want := models[i]
		if got.Name != want.Name || got.SizeVRAM != want.SizeVRAM || got.ContextLength != want.ContextLength ||
			!got.ExpiresAt.Equal(want.ExpiresAt) || got.Digest != want.Digest {
			return false
		}
	}
	return true
}
