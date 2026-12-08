package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/progress"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"lazyollama/internal/ollama"
)

const pollInterval = 2 * time.Second

type focus int

const (
	focusModels focus = iota
	focusRunning
	focusDetail
)

type overlayKind int

const (
	overlayNone overlayKind = iota
	overlayPull
	overlayCopy
	overlayDelete
)

type detailTab int

const (
	tabInfo detailTab = iota
	tabModelfile
	tabParameters
	tabLicense
	tabCount
)

type tickMsg time.Time

type modelsMsg struct {
	models []ollama.Model
	err    error
}

type runningMsg struct {
	models []ollama.RunningModel
	err    error
}

type versionMsg struct {
	version string
	err     error
}

type showMsg struct {
	name string
	show ollama.Show
	err  error
}

type pullProgressMsg struct {
	p ollama.PullProgress
}

type pullDoneMsg struct {
	err error
}

type actionDoneMsg struct {
	kind   string
	detail string
	err    error
}

// App is the LazyOllama Bubble Tea model.
type App struct {
	client *ollama.Client
	keys   keyMap
	help   help.Model

	models   list.Model
	running  list.Model
	modelDel *rowDelegate
	runDel   *rowDelegate
	detail   viewport.Model
	progress progress.Model
	input    textinput.Model

	focus   focus
	overlay overlayKind
	tab     detailTab

	width  int
	height int

	connErr  error
	modelsOK bool
	version  string
	status   string
	busy     bool
	starting bool

	detailName  string
	show        ollama.Show
	showErr     error
	showLoaded  bool
	showFailed  bool
	showPending string

	pulling       bool
	pullName      string
	pullStatus    string
	pullCompleted int64
	pullTotal     int64
	pullLog       []string
	pullCancel    context.CancelFunc
	pullCh        <-chan tea.Msg

	pendingFilter focus
	copySource    string
	confirmName   string
}

// New builds the TUI bound to client.
func New(client *ollama.Client) *App {
	modelDel := &rowDelegate{line: func(it list.Item) string {
		mi, ok := it.(modelItem)
		if !ok {
			return ""
		}
		return modelLine(mi.model)
	}}
	runDel := &rowDelegate{line: func(it list.Item) string {
		ri, ok := it.(runningItem)
		if !ok {
			return ""
		}
		return runningLine(ri.model)
	}}

	models := newList("Models", modelDel)
	models.SetStatusBarItemName("model", "models")
	running := newList("Running", runDel)
	running.SetStatusBarItemName("running model", "running models")

	input := textinput.New()
	input.CharLimit = 256
	input.Prompt = ""

	bar := progress.New(progress.WithColors(accentColor))

	a := &App{
		client:   client,
		keys:     newKeyMap(),
		help:     help.New(),
		models:   models,
		running:  running,
		modelDel: modelDel,
		runDel:   runDel,
		detail:   viewport.New(),
		progress: bar,
		input:    input,
		focus:    focusModels,
	}
	a.renderDetail()
	return a
}

func newList(title string, del *rowDelegate) list.Model {
	l := list.New(nil, del, 20, 8)
	l.Title = title
	l.SetShowTitle(true)
	l.SetShowFilter(true)
	l.SetShowStatusBar(false)
	l.SetShowPagination(false)
	l.SetShowHelp(false)
	l.SetFilteringEnabled(true)
	l.DisableQuitKeybindings()
	km := list.DefaultKeyMap()
	km.NextPage = key.NewBinding(key.WithKeys("pgdown"))
	km.PrevPage = key.NewBinding(key.WithKeys("pgup"))
	km.Quit = key.NewBinding()
	km.ForceQuit = key.NewBinding()
	km.ShowFullHelp = key.NewBinding()
	km.CloseFullHelp = key.NewBinding()
	l.KeyMap = km
	l.Styles.TitleBar = lipgloss.NewStyle().Padding(0, 0, 0, 1)
	l.Styles.Title = titleBlur
	return l
}

func (m *App) Init() tea.Cmd {
	return tea.Batch(m.tick(), m.fetchVersion(), m.fetchModels(), m.fetchRunning())
}

func (m *App) tick() tea.Cmd {
	return tea.Tick(pollInterval, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.help.SetWidth(msg.Width)
		return m, nil

	case tickMsg:
		return m, tea.Batch(m.tick(), m.fetchModels(), m.fetchRunning())

	case modelsMsg:
		cmd := m.onModels(msg)
		next := m.watchSelection()
		if !m.pulling {
			m.renderDetail()
		}
		return m, tea.Batch(cmd, next)

	case serveExitMsg:
		m.starting = false
		if msg.err != nil {
			m.status = "ollama exited: " + msg.err.Error()
		} else {
			m.status = "ollama exited"
		}
		if !m.pulling {
			m.renderDetail()
		}
		return m, nil

	case runningMsg:
		cmd := m.onRunning(msg)
		return m, tea.Batch(cmd, m.watchSelection())

	case versionMsg:
		if msg.err == nil && msg.version != "" {
			m.version = msg.version
		}
		return m, nil

	case showMsg:
		if msg.name != m.detailName {
			return m, nil
		}
		m.showPending = ""
		if msg.err != nil {
			m.showErr = msg.err
			m.showFailed = true
			m.showLoaded = false
		} else {
			m.show = msg.show
			m.showErr = nil
			m.showLoaded = true
			m.showFailed = false
		}
		if !m.pulling {
			m.renderDetail()
		}
		return m, nil

	case pullProgressMsg:
		if msg.p.Status != "" && (len(m.pullLog) == 0 || m.pullLog[len(m.pullLog)-1] != msg.p.Status) {
			m.pullLog = append(m.pullLog, msg.p.Status)
			m.detail.SetContent(strings.Join(m.pullLog, "\n"))
			m.detail.GotoBottom()
		}
		if msg.p.Status != "" {
			m.pullStatus = msg.p.Status
		}
		if msg.p.Total > 0 {
			m.pullTotal = msg.p.Total
			m.pullCompleted = msg.p.Completed
		}
		return m, listen(m.pullCh)

	case pullDoneMsg:
		m.pulling = false
		m.pullCancel = nil
		switch {
		case msg.err == nil:
			m.status = "pulled " + m.pullName
		case errors.Is(msg.err, context.Canceled):
			m.status = "pull cancelled"
		default:
			m.status = "pull failed: " + msg.err.Error()
		}
		m.renderDetail()
		if msg.err == nil {
			return m, m.refresh()
		}
		return m, nil

	case actionDoneMsg:
		m.busy = false
		if msg.err != nil {
			m.status = msg.kind + " failed: " + msg.err.Error()
			return m, nil
		}
		m.status = msg.kind + " " + msg.detail
		return m, m.refresh()

	case list.FilterMatchesMsg:
		var cmd tea.Cmd
		if m.pendingFilter == focusRunning {
			m.running, cmd = m.running.Update(msg)
		} else {
			m.models, cmd = m.models.Update(msg)
		}
		return m, tea.Batch(cmd, m.watchSelection())

	case tea.KeyPressMsg:
		if m.models.SettingFilter() || m.running.SettingFilter() {
			if msg.String() == "ctrl+c" {
				return m.handleInterrupt()
			}
			return m.forwardFilter(msg)
		}
		return m.handleKey(msg)

	default:
		if m.models.SettingFilter() || m.running.SettingFilter() {
			return m.forwardFilter(msg)
		}
		if m.overlay == overlayPull || m.overlay == overlayCopy {
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			return m, cmd
		}
		return m, nil
	}
}

func (m *App) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.WindowTitle = "LazyOllama"
	return v
}

func (m *App) render() string {
	if m.width <= 0 || m.height <= 0 {
		return "LazyOllama"
	}
	if m.width < 56 || m.height < 14 {
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center,
			"LazyOllama needs a larger terminal")
	}

	m.modelDel.focused = m.focus == focusModels
	m.runDel.focused = m.focus == focusRunning
	if m.focus == focusModels {
		m.models.Styles.Title = titleFocused
		m.running.Styles.Title = titleBlur
	} else if m.focus == focusRunning {
		m.models.Styles.Title = titleBlur
		m.running.Styles.Title = titleFocused
	} else {
		m.models.Styles.Title = titleBlur
		m.running.Styles.Title = titleBlur
	}
	if m.modelsOK {
		m.models.SetStatusBarItemName("model", "models — press p to pull")
	}

	bannerH := 0
	if m.connErr != nil {
		bannerH = 1
	}
	helpView := m.help.View(m.keys)
	helpH := lipgloss.Height(helpView)
	statusH := 1
	bodyH := m.height - bannerH - helpH - statusH
	topH := bodyH * 2 / 5
	if topH < 5 {
		topH = min(5, bodyH/2)
	}
	detailH := bodyH - topH
	if topH < 3 || detailH < 3 {
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center,
			"LazyOllama needs a larger terminal")
	}

	leftW := m.width * 3 / 5
	if leftW < 28 {
		leftW = m.width / 2
	}
	rightW := m.width - leftW

	m.sizeLists(leftW, rightW, topH)
	m.sizeDetail(m.width, detailH)

	var sections []string
	if m.connErr != nil {
		sections = append(sections, bannerStyle.Width(m.width).Render(fitWidth(m.bannerText(), m.width)))
	}
	top := lipgloss.JoinHorizontal(lipgloss.Top,
		m.panel(m.focus == focusModels, leftW, topH, m.models.View()),
		m.panel(m.focus == focusRunning, rightW, topH, m.running.View()),
	)
	sections = append(sections,
		top,
		m.panel(m.focus == focusDetail, m.width, detailH, m.detailBody()),
		statusStyle.Width(m.width).Render(fitWidth(m.statusText(), m.width)),
		helpView,
	)
	view := lipgloss.JoinVertical(lipgloss.Left, sections...)
	if m.overlay != overlayNone {
		view = placeOverlay(view, m.overlayView())
	}
	return view
}

func (m *App) sizeLists(leftW, rightW, topH int) {
	frameW, frameH := borderStyle(false).GetFrameSize()
	lw := max(1, leftW-frameW)
	rw := max(1, rightW-frameW)
	h := max(1, topH-frameH)
	m.models.SetSize(lw, h)
	m.running.SetSize(rw, h)
}

func (m *App) sizeDetail(width, height int) {
	frameW, frameH := borderStyle(false).GetFrameSize()
	innerW := max(1, width-frameW)
	innerH := max(1, height-frameH)
	bar := 0
	if m.pulling && m.pullTotal > 0 {
		bar = 1
	}
	vpH := innerH - 1 - bar
	if vpH < 1 {
		vpH = 1
	}
	m.detail.SetWidth(innerW)
	m.detail.SetHeight(vpH)
	m.progress.SetWidth(max(4, innerW))
	m.input.SetWidth(max(8, min(48, innerW-4)))
}

func (m *App) detailBody() string {
	innerW := max(1, m.detail.Width())
	header := fitWidth(m.detailHeader(), innerW)
	parts := []string{header}
	if m.pulling && m.pullTotal > 0 {
		ratio := float64(m.pullCompleted) / float64(m.pullTotal)
		if ratio < 0 {
			ratio = 0
		}
		if ratio > 1 {
			ratio = 1
		}
		parts = append(parts, m.progress.ViewAs(ratio))
	}
	parts = append(parts, m.detail.View())
	return strings.Join(parts, "\n")
}

func (m *App) detailHeader() string {
	if m.pulling {
		label := "Pull " + m.pullName
		if m.pullStatus != "" {
			label += "  " + m.pullStatus
		}
		if m.pullTotal > 0 {
			label += fmt.Sprintf("  %s / %s", formatBytes(m.pullCompleted), formatBytes(m.pullTotal))
		}
		return label
	}
	names := []string{"Info", "Modelfile", "Parameters", "License"}
	var b strings.Builder
	for i, name := range names {
		if i > 0 {
			b.WriteString(tabOff.Render("  "))
		}
		if detailTab(i) == m.tab {
			b.WriteString(tabOn.Render(name))
		} else {
			b.WriteString(tabOff.Render(name))
		}
	}
	return b.String()
}

func (m *App) panel(focused bool, w, h int, body string) string {
	st := borderStyle(focused)
	iw, ih := st.GetFrameSize()
	body = clipBox(body, max(1, w-iw), max(1, h-ih))
	return st.Width(w).Height(h).Render(body)
}

func isAPIError(err error) bool {
	var api *ollama.APIError
	return errors.As(err, &api)
}

func (m *App) bannerText() string {
	if isAPIError(m.connErr) {
		return " ollama: " + m.connErr.Error()
	}
	return " ollama is stopped · press s to start"
}

func (m *App) stoppedText() string {
	if isAPIError(m.connErr) {
		return m.connErr.Error()
	}
	return "Ollama is stopped.\n\nPress s to start it."
}

func (m *App) startDaemon() (tea.Model, tea.Cmd) {
	if m.starting {
		m.status = "starting ollama…"
		return m, nil
	}
	bin, err := findOllama()
	if err != nil {
		m.status = "ollama not found"
		return m, nil
	}
	exit, err := launchOllama(bin)
	if err != nil {
		m.status = "start failed: " + err.Error()
		return m, nil
	}
	m.starting = true
	m.status = "starting ollama…"
	if !m.pulling {
		m.renderDetail()
	}
	return m, tea.Batch(waitServe(exit), m.fetchModels(), m.fetchVersion())
}

func (m *App) statusText() string {
	ver := m.version
	if ver == "" {
		ver = "…"
	}
	text := fmt.Sprintf(" %s · ollama %s", displayHost(m.client.Host()), ver)
	if m.status != "" {
		text += " · " + m.status
	}
	return text
}

func (m *App) onModels(msg modelsMsg) tea.Cmd {
	if msg.err != nil {
		m.connErr = msg.err
		return nil
	}
	m.connErr = nil
	m.modelsOK = true
	if m.status == "refreshing…" || m.status == "starting ollama…" {
		m.status = ""
		m.starting = false
	}
	return m.setModels(msg.models)
}

func (m *App) onRunning(msg runningMsg) tea.Cmd {
	if msg.err != nil {
		if m.modelsOK && m.connErr == nil && (m.status == "" || m.status == "refreshing…") {
			m.status = msg.err.Error()
		}
		return nil
	}
	return m.setRunning(msg.models)
}

func (m *App) setModels(models []ollama.Model) tea.Cmd {
	if sameModels(m.models.Items(), models) {
		return nil
	}
	keep := m.selectedModel()
	items := make([]list.Item, len(models))
	idx := 0
	for i, model := range models {
		items[i] = modelItem{model: model}
		if model.Name == keep {
			idx = i
		}
	}
	cmd := m.models.SetItems(items)
	if m.models.FilterState() == list.Unfiltered && len(items) > 0 {
		m.models.Select(idx)
	} else if cmd != nil {
		m.pendingFilter = focusModels
	}
	return cmd
}

func (m *App) setRunning(models []ollama.RunningModel) tea.Cmd {
	if sameRunning(m.running.Items(), models) {
		return nil
	}
	keep := m.selectedRunning()
	items := make([]list.Item, len(models))
	idx := 0
	for i, model := range models {
		items[i] = runningItem{model: model}
		if model.Name == keep {
			idx = i
		}
	}
	cmd := m.running.SetItems(items)
	if m.running.FilterState() == list.Unfiltered && len(items) > 0 {
		m.running.Select(idx)
	} else if cmd != nil {
		m.pendingFilter = focusRunning
	}
	return cmd
}

func (m *App) selectedModel() string {
	it, ok := m.models.SelectedItem().(modelItem)
	if !ok {
		return ""
	}
	return it.model.Name
}

func (m *App) selectedRunning() string {
	it, ok := m.running.SelectedItem().(runningItem)
	if !ok {
		return ""
	}
	return it.model.Name
}

func (m *App) findModel(name string) (ollama.Model, bool) {
	for _, it := range m.models.Items() {
		mi, ok := it.(modelItem)
		if ok && mi.model.Name == name {
			return mi.model, true
		}
	}
	return ollama.Model{}, false
}

func (m *App) runningByName(name string) (ollama.RunningModel, bool) {
	for _, it := range m.running.Items() {
		ri, ok := it.(runningItem)
		if !ok {
			continue
		}
		if ri.model.Name == name || ri.model.Model.Model == name {
			return ri.model, true
		}
	}
	return ollama.RunningModel{}, false
}

func (m *App) actionName() string {
	switch m.focus {
	case focusRunning:
		return m.selectedRunning()
	case focusDetail:
		return m.detailName
	default:
		return m.selectedModel()
	}
}

func (m *App) targetName() string {
	switch m.focus {
	case focusRunning:
		return m.selectedRunning()
	case focusDetail:
		return m.detailName
	default:
		return m.selectedModel()
	}
}

func (m *App) watchSelection() tea.Cmd {
	name := m.targetName()
	if name == m.detailName && (name == "" || m.showLoaded || m.showFailed || m.showPending == name) {
		return nil
	}
	m.detailName = name
	m.show = ollama.Show{}
	m.showErr = nil
	m.showLoaded = false
	m.showFailed = false
	m.showPending = ""
	if name != "" {
		m.showPending = name
	}
	if !m.pulling {
		m.renderDetail()
	}
	if name == "" {
		return nil
	}
	return m.fetchShow(name)
}

func (m *App) renderDetail() {
	if m.pulling {
		m.detail.SetContent(strings.Join(m.pullLog, "\n"))
		return
	}
	var body string
	switch m.tab {
	case tabModelfile:
		body = orEmpty(m.show.Modelfile)
	case tabParameters:
		body = orEmpty(m.show.Parameters)
	case tabLicense:
		body = orEmpty(m.show.License)
	default:
		body = m.infoText()
	}
	m.detail.SetContent(body)
}

func orEmpty(s string) string {
	if strings.TrimSpace(s) == "" {
		return "(empty)"
	}
	return s
}

func (m *App) infoText() string {
	name := m.detailName
	if name == "" {
		if m.focus == focusRunning && m.connErr == nil {
			return "No models loaded in memory."
		}
		if m.connErr != nil {
			return m.stoppedText()
		}
		if m.modelsOK {
			return "No local models.\n\nPress p to pull one."
		}
		return "Loading…"
	}
	var b strings.Builder
	line := func(k, v string) {
		if v == "" {
			v = "—"
		}
		fmt.Fprintf(&b, "%-14s %s\n", k, v)
	}
	line("Name", name)
	if model, ok := m.findModel(name); ok {
		line("Size", formatBytes(model.Size))
		line("Modified", formatTime(model.ModifiedAt))
		line("Digest", shortDigest(model.Digest))
		line("Family", model.Details.Family)
		line("Parameters", model.Details.ParameterSize)
		line("Quantization", model.Details.QuantizationLevel)
		line("Format", model.Details.Format)
	}
	if m.showLoaded {
		if m.show.Details.Family != "" {
			// Show can be richer than the list entry. Print it when the list
			// had no family, otherwise the list block above is enough.
			if model, ok := m.findModel(name); !ok || model.Details.Family == "" {
				line("Family", m.show.Details.Family)
				line("Parameters", m.show.Details.ParameterSize)
				line("Quantization", m.show.Details.QuantizationLevel)
				line("Format", m.show.Details.Format)
			}
		}
	}
	if rm, ok := m.runningByName(name); ok {
		b.WriteByte('\n')
		line("VRAM", formatBytes(rm.SizeVRAM))
		line("Context", fmt.Sprintf("%d", rm.ContextLength))
		line("Expires", formatExpires(rm.ExpiresAt))
	}
	switch {
	case m.connErr != nil && !isAPIError(m.connErr):
		b.WriteString("\nOllama is stopped. Press s to start it.\n")
	case m.showErr != nil:
		fmt.Fprintf(&b, "\nshow: %s\n", m.showErr.Error())
	case !m.showLoaded && m.showPending == name:
		b.WriteString("\nLoading details…\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m *App) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.overlay != overlayNone {
		return m.handleOverlayKey(msg)
	}
	switch {
	case msg.String() == "ctrl+c":
		return m.handleInterrupt()
	case key.Matches(msg, m.keys.Quit):
		m.cancelPull()
		return m, tea.Quit
	case key.Matches(msg, m.keys.Help):
		m.help.ShowAll = !m.help.ShowAll
		return m, nil
	case key.Matches(msg, m.keys.Next):
		m.cycle(1)
		return m, m.watchSelection()
	case key.Matches(msg, m.keys.Prev):
		m.cycle(-1)
		return m, m.watchSelection()
	case key.Matches(msg, m.keys.Refresh):
		m.status = "refreshing…"
		return m, m.refresh()
	case key.Matches(msg, m.keys.Start):
		return m.startDaemon()
	case key.Matches(msg, m.keys.Pull):
		return m.openPull()
	case key.Matches(msg, m.keys.Delete):
		return m.openDelete()
	case key.Matches(msg, m.keys.Copy):
		return m.openCopy()
	case key.Matches(msg, m.keys.Stop):
		return m.stopFocused()
	case key.Matches(msg, m.keys.NextTab):
		if !m.pulling {
			m.tab = (m.tab + 1) % tabCount
			m.renderDetail()
		}
		return m, nil
	case key.Matches(msg, m.keys.PrevTab):
		if !m.pulling {
			m.tab = (m.tab + tabCount - 1) % tabCount
			m.renderDetail()
		}
		return m, nil
	default:
		return m.move(msg)
	}
}

func (m *App) move(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.focus == focusDetail {
		switch msg.String() {
		case "j", "down":
			m.detail.ScrollDown(1)
		case "k", "up":
			m.detail.ScrollUp(1)
		case "pgdown":
			m.detail.PageDown()
		case "pgup":
			m.detail.PageUp()
		case "home", "g":
			m.detail.GotoTop()
		case "end", "G":
			m.detail.GotoBottom()
		}
		return m, nil
	}
	var cmd tea.Cmd
	if m.focus == focusRunning {
		m.running, cmd = m.running.Update(msg)
	} else {
		m.models, cmd = m.models.Update(msg)
	}
	return m, tea.Batch(cmd, m.watchSelection())
}

func (m *App) cycle(dir int) {
	order := []focus{focusModels, focusRunning, focusDetail}
	i := 0
	for n, f := range order {
		if f == m.focus {
			i = n
			break
		}
	}
	i = (i + dir) % len(order)
	if i < 0 {
		i += len(order)
	}
	m.focus = order[i]
}

func (m *App) forwardFilter(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	if m.running.SettingFilter() {
		m.running, cmd = m.running.Update(msg)
	} else {
		m.models, cmd = m.models.Update(msg)
	}
	return m, tea.Batch(cmd, m.watchSelection())
}

func (m *App) handleInterrupt() (tea.Model, tea.Cmd) {
	if m.overlay != overlayNone {
		m.closeOverlay()
		return m, nil
	}
	if m.pulling {
		m.cancelPull()
		m.status = "cancelling pull…"
		return m, nil
	}
	return m, tea.Quit
}

func (m *App) handleOverlayKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.overlay == overlayDelete {
		switch msg.String() {
		case "y", "Y":
			name := m.confirmName
			m.overlay = overlayNone
			if name == "" {
				return m, nil
			}
			m.busy = true
			m.status = "deleting " + name + "…"
			return m, m.deleteCmd(name)
		case "n", "N", "esc", "q", "ctrl+c":
			m.overlay = overlayNone
			return m, nil
		default:
			return m, nil
		}
	}
	switch msg.String() {
	case "enter":
		return m.submitOverlay()
	case "esc", "ctrl+c":
		m.closeOverlay()
		return m, nil
	default:
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
}

func (m *App) openPull() (tea.Model, tea.Cmd) {
	if m.pulling {
		m.status = "pull already in progress"
		return m, nil
	}
	if m.busy {
		m.status = "busy…"
		return m, nil
	}
	m.overlay = overlayPull
	m.input.Placeholder = "llama3.2"
	m.input.SetValue("")
	m.input.Prompt = ""
	return m, m.input.Focus()
}

func (m *App) openCopy() (tea.Model, tea.Cmd) {
	if m.pulling || m.busy {
		m.status = "busy…"
		return m, nil
	}
	name := m.actionName()
	if name == "" {
		m.status = "nothing selected"
		return m, nil
	}
	m.copySource = name
	m.overlay = overlayCopy
	m.input.Placeholder = "new-name"
	m.input.SetValue("")
	m.input.Prompt = ""
	return m, m.input.Focus()
}

func (m *App) openDelete() (tea.Model, tea.Cmd) {
	if m.pulling || m.busy {
		m.status = "busy…"
		return m, nil
	}
	name := m.actionName()
	if name == "" {
		m.status = "nothing selected"
		return m, nil
	}
	m.confirmName = name
	m.overlay = overlayDelete
	return m, nil
}

func (m *App) submitOverlay() (tea.Model, tea.Cmd) {
	name := strings.TrimSpace(m.input.Value())
	kind := m.overlay
	source := m.copySource
	m.closeOverlay()
	if name == "" {
		m.status = "name required"
		return m, nil
	}
	switch kind {
	case overlayPull:
		m.status = "pulling " + name + "…"
		return m, m.startPull(name)
	case overlayCopy:
		m.busy = true
		m.status = "copying " + source + "…"
		return m, m.copyCmd(source, name)
	default:
		return m, nil
	}
}

func (m *App) closeOverlay() {
	m.overlay = overlayNone
	m.input.Blur()
	m.input.SetValue("")
}

func (m *App) stopFocused() (tea.Model, tea.Cmd) {
	if m.busy {
		m.status = "busy…"
		return m, nil
	}
	name := m.actionName()
	if name == "" {
		m.status = "nothing selected"
		return m, nil
	}
	if _, ok := m.runningByName(name); !ok {
		m.status = name + " is not loaded"
		return m, nil
	}
	m.busy = true
	m.status = "unloading " + name + "…"
	return m, m.stopCmd(name)
}

func (m *App) overlayView() string {
	var body string
	switch m.overlay {
	case overlayPull:
		body = "Pull model\n\n" + m.input.View() + "\n\nenter pull    esc cancel"
	case overlayCopy:
		body = "Copy " + m.copySource + " to\n\n" + m.input.View() + "\n\nenter copy    esc cancel"
	case overlayDelete:
		body = "Delete " + m.confirmName + "?\n\nThis removes the model from disk.\n\ny confirm    n cancel"
	default:
		return ""
	}
	width := max(24, min(56, m.width-8))
	return overlayStyle.Width(width).Render(body)
}

func (m *App) refresh() tea.Cmd {
	m.showLoaded = false
	m.showFailed = false
	cmds := []tea.Cmd{m.fetchModels(), m.fetchRunning(), m.fetchVersion()}
	if m.detailName != "" {
		m.showPending = m.detailName
		cmds = append(cmds, m.fetchShow(m.detailName))
	}
	return tea.Batch(cmds...)
}

func (m *App) fetchModels() tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		models, err := c.List(ctx)
		return modelsMsg{models: models, err: err}
	}
}

func (m *App) fetchRunning() tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		models, err := c.PS(ctx)
		return runningMsg{models: models, err: err}
	}
}

func (m *App) fetchVersion() tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		version, err := c.Version(ctx)
		return versionMsg{version: version, err: err}
	}
}

func (m *App) fetchShow(name string) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		show, err := c.Show(ctx, name)
		return showMsg{name: name, show: show, err: err}
	}
}

func (m *App) deleteCmd(name string) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := c.Delete(ctx, name)
		return actionDoneMsg{kind: "deleted", detail: name, err: err}
	}
}

func (m *App) copyCmd(source, destination string) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := c.Copy(ctx, source, destination)
		return actionDoneMsg{kind: "copied", detail: source + " → " + destination, err: err}
	}
}

func (m *App) stopCmd(name string) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := c.Stop(ctx, name)
		return actionDoneMsg{kind: "unloaded", detail: name, err: err}
	}
}

func (m *App) startPull(name string) tea.Cmd {
	m.cancelPull()
	ctx, cancel := context.WithCancel(context.Background())
	m.pullCancel = cancel
	m.pulling = true
	m.pullName = name
	m.pullStatus = "starting"
	m.pullCompleted = 0
	m.pullTotal = 0
	m.pullLog = []string{"starting"}
	ch := make(chan tea.Msg, 32)
	m.pullCh = ch
	client := m.client
	go func() {
		defer close(ch)
		err := client.Pull(ctx, name, func(p ollama.PullProgress) {
			select {
			case ch <- pullProgressMsg{p}:
			case <-ctx.Done():
			}
		})
		ch <- pullDoneMsg{err: err}
	}()
	m.renderDetail()
	return listen(ch)
}

func (m *App) cancelPull() {
	if m.pullCancel != nil {
		m.pullCancel()
		m.pullCancel = nil
	}
}

func listen(ch <-chan tea.Msg) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return nil
		}
		return msg
	}
}
