package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ---------- data model ----------

type Session struct {
	ID         string
	CWD        string
	Name       string // user-assigned custom title, if any
	Preview    string
	LastActive time.Time
}

type Folder struct {
	Path       string
	LastActive time.Time
	Sessions   []Session
}

// raw JSONL line we care about
type rawLine struct {
	CWD         string          `json:"cwd"`
	SessionID   string          `json:"sessionId"`
	Type        string          `json:"type"`
	CustomTitle string          `json:"customTitle"`
	Message     json.RawMessage `json:"message"`
	// set on lines Claude Code writes itself (compaction summaries, injected context)
	IsCompactSummary bool   `json:"isCompactSummary"`
	IsMeta           bool   `json:"isMeta"`
	Entrypoint       string `json:"entrypoint"` // "sdk-cli" = claude -p / Agent SDK
}

type msgObj struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type contentPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// ---------- scanning ----------

func projectsDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude", "projects")
}

// parse one session .jsonl: returns cwd, session id, first human message preview
func parseSession(path string) (Session, bool) {
	f, err := os.Open(path)
	if err != nil {
		return Session{}, false
	}
	defer f.Close()

	info, _ := f.Stat()
	s := Session{
		ID:         strings.TrimSuffix(filepath.Base(path), ".jsonl"),
		LastActive: info.ModTime(),
	}

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1024*1024), 8*1024*1024)
	lines := 0
	for sc.Scan() && lines < 60 {
		lines++
		var rl rawLine
		if json.Unmarshal(sc.Bytes(), &rl) != nil {
			continue
		}
		if rl.Entrypoint == "sdk-cli" && os.Getenv("CCH_ALL") == "" {
			return Session{}, false // headless run, not a conversation to resume
		}
		if s.CWD == "" && rl.CWD != "" {
			s.CWD = rl.CWD
		}
		if rl.SessionID != "" {
			s.ID = rl.SessionID
		}
		if rl.Type == "custom-title" && rl.CustomTitle != "" {
			s.Name = rl.CustomTitle // keep latest seen within scan window
		}
		if rl.Type == "user" && len(rl.Message) > 0 && !previewIsGood(s.Preview) {
			if p := firstText(rl.Message); p != "" {
				// prefer a real human line over tag/command noise
				if s.Preview == "" || (!isNoise(p) && isNoise(s.Preview)) {
					s.Preview = p
				}
			}
		}
		if s.CWD != "" && previewIsGood(s.Preview) {
			break
		}
	}
	if s.CWD == "" {
		return Session{}, false
	}
	if last := lastUserText(f, info.Size()); last != "" {
		s.Preview = last
	}
	if s.Preview == "" {
		s.Preview = "(no text message)"
	}
	// the sidecar holds the current name, even for renames made deep in the session
	if b, err := os.ReadFile(filepath.Join(strings.TrimSuffix(path, ".jsonl"), "custom-title.json")); err == nil {
		var ct struct {
			CustomTitle string `json:"customTitle"`
		}
		if json.Unmarshal(b, &ct) == nil && ct.CustomTitle != "" {
			s.Name = ct.CustomTitle
		}
	}
	return s, true
}

// lastUserText finds the most recent human-typed message by reading the end of
// the file, widening the window until one turns up (tool results don't count).
func lastUserText(f *os.File, size int64) string {
	for win := int64(256 << 10); ; win *= 4 {
		off := size - win
		if off < 0 {
			off = 0
		}
		buf := make([]byte, size-off)
		if _, err := f.ReadAt(buf, off); err != nil && len(buf) == 0 {
			return ""
		}
		lines := strings.Split(string(buf), "\n")
		if off > 0 {
			lines = lines[1:] // first line is probably cut in half
		}
		for i := len(lines) - 1; i >= 0; i-- {
			if !strings.Contains(lines[i], `"type":"user"`) {
				continue
			}
			var rl rawLine
			if json.Unmarshal([]byte(lines[i]), &rl) != nil || rl.Type != "user" || rl.IsCompactSummary || rl.IsMeta {
				continue
			}
			if p := firstText(rl.Message); previewIsGood(p) {
				return p
			}
		}
		if off == 0 || win >= 16<<20 {
			return ""
		}
	}
}

func isNoise(s string) bool {
	return strings.HasPrefix(s, "<") || strings.HasPrefix(s, "[")
}

func previewIsGood(s string) bool {
	return s != "" && !isNoise(s)
}

func firstText(raw json.RawMessage) string {
	var m msgObj
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	// content may be a plain string
	var str string
	if json.Unmarshal(m.Content, &str) == nil {
		return clean(str)
	}
	// or an array of parts
	var parts []contentPart
	if json.Unmarshal(m.Content, &parts) == nil {
		for _, p := range parts {
			if p.Type == "text" && strings.TrimSpace(p.Text) != "" {
				return clean(p.Text)
			}
		}
	}
	return ""
}

func clean(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	// collapse whitespace
	s = strings.Join(strings.Fields(s), " ")
	return s
}

func scan() ([]Folder, error) {
	root := projectsDir()
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	byCWD := map[string]*Folder{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		files, _ := os.ReadDir(dir)
		for _, fe := range files {
			if fe.IsDir() || !strings.HasSuffix(fe.Name(), ".jsonl") {
				continue
			}
			sess, ok := parseSession(filepath.Join(dir, fe.Name()))
			if !ok {
				continue
			}
			fld := byCWD[sess.CWD]
			if fld == nil {
				fld = &Folder{Path: sess.CWD}
				byCWD[sess.CWD] = fld
			}
			fld.Sessions = append(fld.Sessions, sess)
			if sess.LastActive.After(fld.LastActive) {
				fld.LastActive = sess.LastActive
			}
		}
	}
	folders := make([]Folder, 0, len(byCWD))
	for _, f := range byCWD {
		sort.Slice(f.Sessions, func(i, j int) bool {
			return f.Sessions[i].LastActive.After(f.Sessions[j].LastActive)
		})
		folders = append(folders, *f)
	}
	sort.Slice(folders, func(i, j int) bool {
		return folders[i].LastActive.After(folders[j].LastActive)
	})
	return folders, nil
}

// ---------- tui ----------

var (
	colBorder   = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	titleStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("81"))
	selStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(lipgloss.Color("81"))
	dimStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	baseStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("252"))
	activeTitle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("81"))
	idleTitle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("244"))
	helpStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
)

type model struct {
	folders   []Folder
	pane      int // 0 folders, 1 sessions
	fIdx      int
	sIdx      int
	filter    string
	filtering bool
	allView   bool      // tab: flat list of every session instead of folders
	all       []Session // every session, newest first
	aIdx      int
	short     *shortener
	w, h      int
	chosen    *Session
	quit      bool
	err       error
}

func (m model) Init() tea.Cmd { return nil }

// folders visible under the current filter
func (m model) visFolders() []int {
	if m.filter == "" {
		idx := make([]int, len(m.folders))
		for i := range m.folders {
			idx[i] = i
		}
		return idx
	}
	q := strings.ToLower(m.filter)
	var out []int
	for i, f := range m.folders {
		if strings.Contains(strings.ToLower(f.Path), q) {
			out = append(out, i)
		}
	}
	return out
}

// visAll: indexes into m.all matching the filter. Name matches rank first,
// then path matches, then last-message matches; newest first within each.
func (m model) visAll() []int {
	q := strings.ToLower(m.filter)
	var byName, byPath, byMsg []int
	for i, s := range m.all {
		switch {
		case q == "" || strings.Contains(strings.ToLower(s.Name), q):
			byName = append(byName, i)
		case strings.Contains(strings.ToLower(s.CWD), q):
			byPath = append(byPath, i)
		case strings.Contains(strings.ToLower(s.Preview), q):
			byMsg = append(byMsg, i)
		}
	}
	return append(append(byName, byPath...), byMsg...)
}

func (m *model) clampF(vis []int) {
	if len(vis) == 0 {
		m.fIdx = 0
		return
	}
	if m.fIdx >= len(vis) {
		m.fIdx = len(vis) - 1
	}
	if m.fIdx < 0 {
		m.fIdx = 0
	}
}

func (m model) curFolder() *Folder {
	vis := m.visFolders()
	if len(vis) == 0 {
		return nil
	}
	if m.fIdx >= len(vis) {
		return nil
	}
	return &m.folders[vis[m.fIdx]]
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		return m, nil
	case tea.KeyMsg:
		if msg.String() == "tab" {
			m.allView = !m.allView
			m.fIdx, m.sIdx, m.aIdx = 0, 0, 0
			return m, nil
		}
		if m.filtering {
			switch msg.String() {
			case "esc":
				m.filtering = false
				m.filter = ""
				m.fIdx, m.sIdx, m.aIdx = 0, 0, 0
			case "enter":
				m.filtering = false
			case "backspace":
				if r := []rune(m.filter); len(r) > 0 {
					m.filter = string(r[:len(r)-1])
				}
				m.fIdx, m.sIdx, m.aIdx = 0, 0, 0
			default:
				if len(msg.Runes) == 1 {
					m.filter += string(msg.Runes)
					m.fIdx, m.sIdx, m.aIdx = 0, 0, 0
				}
			}
			return m, nil
		}

		if m.allView {
			switch msg.String() {
			case "ctrl+c", "q":
				return m, tea.Quit
			case "/":
				m.filtering = true
			case "up", "k":
				m.aIdx--
			case "down", "j":
				m.aIdx++
			case "pgup":
				m.aIdx -= m.h - 5
			case "pgdown":
				m.aIdx += m.h - 5
			case "enter":
				if vis := m.visAll(); m.aIdx >= 0 && m.aIdx < len(vis) {
					s := m.all[vis[m.aIdx]]
					m.chosen = &s
					return m, tea.Quit
				}
			}
			if n := len(m.visAll()); m.aIdx >= n {
				m.aIdx = n - 1
			}
			if m.aIdx < 0 {
				m.aIdx = 0
			}
			return m, nil
		}

		switch msg.String() {
		case "ctrl+c", "q":
			m.quit = true
			return m, tea.Quit
		case "/":
			m.filtering = true
			m.pane = 0
			return m, nil
		case "up", "k":
			if m.pane == 0 {
				m.fIdx--
			} else {
				m.sIdx--
			}
		case "down", "j":
			if m.pane == 0 {
				m.fIdx++
			} else {
				m.sIdx++
			}
		case "right", "l":
			if m.pane == 0 && m.curFolder() != nil {
				m.pane = 1
				m.sIdx = 0
			}
		case "left", "h":
			if m.pane == 1 {
				m.pane = 0
			}
		case "enter":
			if m.pane == 0 {
				if m.curFolder() != nil {
					m.pane = 1
					m.sIdx = 0
				}
			} else {
				f := m.curFolder()
				vs := []int(nil)
				if f != nil {
					vs = allIdx(f)
				}
				if m.sIdx >= 0 && m.sIdx < len(vs) {
					s := f.Sessions[vs[m.sIdx]]
					m.chosen = &s
					return m, tea.Quit
				}
			}
		}

		// clamp
		vis := m.visFolders()
		m.clampF(vis)
		if m.pane == 1 {
			if f := m.curFolder(); f != nil {
				if m.sIdx < 0 {
					m.sIdx = 0
				}
				if n := len(f.Sessions); m.sIdx >= n {
					m.sIdx = n - 1
				}
			}
		}
	}
	return m, nil
}

func relTime(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 48*time.Hour:
		return "yesterday"
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

func truncate(s string, n int) string {
	if n <= 1 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// middleTruncate keeps the head and tail of s, eliding the middle with "…".
func middleTruncate(s string, n int) string {
	r := []rune(s)
	if n <= 1 {
		return ""
	}
	if len(r) <= n {
		return s
	}
	keep := n - 1 // room for the ellipsis
	head := (keep + 1) / 2
	tail := keep - head
	return string(r[:head]) + "…" + string(r[len(r)-tail:])
}

func (m model) View() string {
	if m.err != nil {
		return "error: " + m.err.Error() + "\n"
	}
	if m.w == 0 {
		return "loading…"
	}
	leftW := m.w * 42 / 100
	if leftW < 24 {
		leftW = 24
	}
	rightW := m.w - leftW - 3
	if rightW < 20 {
		rightW = 20
	}
	rows := m.h - 5
	if rows < 3 {
		rows = 3
	}

	if m.allView {
		return m.viewAll(rows)
	}
	vis := m.visFolders()

	// ----- left pane -----
	var lb strings.Builder
	lt := idleTitle
	if m.pane == 0 {
		lt = activeTitle
	}
	lb.WriteString(lt.Render("FOLDERS") + "\n")
	lb.WriteString(m.searchLine("search paths: / · tab: all sessions") + "\n")
	start := 0
	if m.fIdx >= rows {
		start = m.fIdx - rows + 1
	}
	const timeCol = 11 // "%-10s" + trailing space
	for i := start; i < len(vis) && i < start+rows; i++ {
		f := m.folders[vis[i]]
		pathW := leftW - timeCol - 1
		path := m.short.Display(f.Path, pathW)
		label := fmt.Sprintf("%-10s %s", relTime(f.LastActive), path)
		if i == m.fIdx {
			lb.WriteString(selStyle.Width(leftW).Render(label) + "\n")
		} else {
			lb.WriteString(baseStyle.Render(label) + "\n")
		}
	}
	if len(vis) == 0 {
		lb.WriteString(dimStyle.Render("(no matches)") + "\n")
	}

	// ----- right pane -----
	var rb strings.Builder
	rt := idleTitle
	if m.pane == 1 {
		rt = activeTitle
	}
	rb.WriteString(rt.Render("SESSIONS") + "\n")
	f := m.curFolder()
	if f != nil {
		rb.WriteString(dimStyle.Render(truncate(f.Path, rightW)) + "\n")
		sstart := 0
		if m.sIdx >= rows {
			sstart = m.sIdx - rows + 1
		}
		// name column width: fit the longest name in this folder, clamped
		nameW := 0
		vs := allIdx(f)
		for _, si := range vs {
			if n := len([]rune(f.Sessions[si].Name)); n > nameW {
				nameW = n
			}
		}
		if nameW > 24 {
			nameW = 24
		}
		for i := sstart; i < len(vs) && i < sstart+rows; i++ {
			s := f.Sessions[vs[i]]
			label := fmt.Sprintf("%-10s %s", relTime(s.LastActive), s.Preview)
			if nameW > 0 {
				name := truncate(s.Name, nameW)
				if name == "" {
					name = "·" // marker for unnamed
				}
				label = fmt.Sprintf("%-10s %-*s  %s", relTime(s.LastActive), nameW, name, s.Preview)
			}
			label = truncate(label, rightW-2)
			if m.pane == 1 && i == m.sIdx {
				rb.WriteString(selStyle.Width(rightW).Render(label) + "\n")
			} else {
				rb.WriteString(baseStyle.Render(label) + "\n")
			}
		}
	} else {
		rb.WriteString("\n" + dimStyle.Render("no folder selected") + "\n")
	}

	left := lipgloss.NewStyle().Width(leftW).Render(lb.String())
	sep := colBorder.Render(" │ ")
	right := lipgloss.NewStyle().Width(rightW).Render(rb.String())
	body := lipgloss.JoinHorizontal(lipgloss.Top, left, sep, right)

	status := ""
	if f != nil {
		status = f.Path
	}
	help := "↑/↓ move   →/enter drill in   ←/h back   / search   tab all sessions   enter resume   q quit"
	return titleStyle.Render("cch — claude session history") + "\n" +
		body + "\n" +
		dimStyle.Render(truncate(status, m.w)) + "\n" +
		helpStyle.Render(truncate(help, m.w))
}

func (m model) searchLine(hint string) string {
	if m.filtering || m.filter != "" {
		cursor := ""
		if m.filtering {
			cursor = "▏"
		}
		return dimStyle.Render("/" + m.filter + cursor)
	}
	return dimStyle.Render(hint)
}

// viewAll: one flat list of every session — time, name, short path, last message.
func (m model) viewAll(rows int) string {
	vis := m.visAll()
	nameW, pathW := 0, 0
	for _, i := range vis {
		s := m.all[i]
		if n := runeLen(s.Name); n > nameW {
			nameW = n
		}
	}
	if nameW > 24 {
		nameW = 24
	}
	if nameW < 1 {
		nameW = 1
	}
	pathW = m.w / 4
	if pathW > 30 {
		pathW = 30
	}
	if pathW < 12 {
		pathW = 12
	}

	var b strings.Builder
	b.WriteString(activeTitle.Render(fmt.Sprintf("ALL SESSIONS (%d)", len(vis))) + "\n")
	b.WriteString(m.searchLine("search names, paths, messages: / · tab: folders") + "\n")
	start := 0
	if m.aIdx >= rows {
		start = m.aIdx - rows + 1
	}
	for i := start; i < len(vis) && i < start+rows; i++ {
		s := m.all[vis[i]]
		name := truncate(s.Name, nameW)
		if name == "" {
			name = "·"
		}
		label := fmt.Sprintf("%-10s %-*s  %-*s  %s", relTime(s.LastActive), nameW, name,
			pathW, m.short.Display(s.CWD, pathW), s.Preview)
		label = truncate(label, m.w-1)
		if i == m.aIdx {
			b.WriteString(selStyle.Width(m.w).Render(label) + "\n")
		} else {
			b.WriteString(baseStyle.Render(label) + "\n")
		}
	}
	if len(vis) == 0 {
		b.WriteString(dimStyle.Render("(no matches)") + "\n")
	}
	for i := len(vis) - start; i < rows; i++ {
		b.WriteString("\n")
	}
	status := ""
	if m.aIdx < len(vis) {
		status = m.all[vis[m.aIdx]].CWD
	}
	help := "↑/↓ move   pgup/pgdn page   / search   tab folders   enter resume   q quit"
	return titleStyle.Render("cch — claude session history") + "\n" + b.String() +
		dimStyle.Render(truncate(status, m.w)) + "\n" + helpStyle.Render(truncate(help, m.w))
}

// skipPermissions decides whether resumed sessions get
// --dangerously-skip-permissions. Flags win over CCH_SKIP_PERMISSIONS; default off.
func skipPermissions() bool {
	skip := false
	switch strings.ToLower(os.Getenv("CCH_SKIP_PERMISSIONS")) {
	case "1", "true", "yes", "on":
		skip = true
	}
	for _, a := range os.Args[1:] {
		switch a {
		case "-y", "--skip-permissions", "--dangerously-skip-permissions":
			skip = true
		case "--no-skip-permissions":
			skip = false
		case "-h", "--help":
			fmt.Print(`cch — browse and resume Claude Code sessions

usage: cch [flags]

  -y, --skip-permissions   resume with --dangerously-skip-permissions
  --no-skip-permissions    resume normally (overrides CCH_SKIP_PERMISSIONS)
  -h, --help               show this help

environment:
  CCH_SKIP_PERMISSIONS=1   make --skip-permissions the default
  CCH_ALL=1                include headless sessions (claude -p / Agent SDK)
  CCH_DUMP=1               print a text summary instead of opening the UI
`)
			os.Exit(0)
		default:
			fmt.Fprintf(os.Stderr, "cch: unknown flag %q (see cch --help)\n", a)
			os.Exit(2)
		}
	}
	return skip
}

func main() {
	skip := skipPermissions()
	folders, err := scan()
	if os.Getenv("CCH_DUMP") != "" {
		if err != nil {
			fmt.Fprintln(os.Stderr, "scan error:", err)
			os.Exit(1)
		}
		fmt.Printf("%d folders\n", len(folders))
		for i, f := range folders {
			if i >= 8 {
				break
			}
			fmt.Printf("\n[%s] %s (%d sessions)\n", relTime(f.LastActive), f.Path, len(f.Sessions))
			for j, s := range f.Sessions {
				if j >= 3 {
					break
				}
				fmt.Printf("   %-10s %-14s %.8s  %s\n", relTime(s.LastActive), "["+s.Name+"]", s.ID, truncate(s.Preview, 60))
			}
		}
		return
	}
	m := model{folders: folders, err: err, short: newShortener(folders)}
	for _, f := range folders {
		m.all = append(m.all, f.Sessions...)
	}
	sortAll(m.all)
	if err == nil && len(folders) == 0 {
		fmt.Fprintln(os.Stderr, "cch: no sessions found under", projectsDir())
		os.Exit(1)
	}

	p := tea.NewProgram(m, tea.WithAltScreen())
	res, err := p.Run()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cch:", err)
		os.Exit(1)
	}
	fm := res.(model)
	if fm.chosen == nil {
		return // quit without choosing
	}

	s := fm.chosen
	// hand off to claude --resume <id> in the session's own folder
	if err := os.Chdir(s.CWD); err != nil {
		fmt.Fprintf(os.Stderr, "cch: cannot cd to %s: %v\n", s.CWD, err)
		os.Exit(1)
	}
	claude, err := findClaude()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cch: claude not found on PATH")
		os.Exit(1)
	}
	args := []string{"claude", "--resume", s.ID}
	if skip {
		args = append(args, "--dangerously-skip-permissions")
	}
	env := os.Environ()
	if err := syscall.Exec(claude, args, env); err != nil {
		fmt.Fprintln(os.Stderr, "cch: exec failed:", err)
		os.Exit(1)
	}
}

func findClaude() (string, error) {
	// PATH lookup
	for _, dir := range strings.Split(os.Getenv("PATH"), ":") {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, "claude")
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p, nil
		}
	}
	// common install spots
	home, _ := os.UserHomeDir()
	for _, p := range []string{
		filepath.Join(home, ".local", "bin", "claude"),
		filepath.Join(home, ".claude", "local", "claude"),
		"/usr/local/bin/claude",
	} {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("not found")
}

func allIdx(f *Folder) []int {
	idx := make([]int, len(f.Sessions))
	for i := range idx {
		idx[i] = i
	}
	return idx
}

func sortAll(ss []Session) {
	sort.Slice(ss, func(i, j int) bool { return ss[i].LastActive.After(ss[j].LastActive) })
}
