package cli

import (
	"fmt"
	"os"
	"strings"
	"vmgen/internal/theme"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"vmgen/internal/registry"
	"vmgen/internal/ui"
)

// wizardStep is one page of the create wizard.
type wizardStep int

const (
	stepDistro wizardStep = iota
	stepRelease
	stepName
	stepResources
	stepPorts
	stepExtras
	stepUser
	stepPassword
	stepPlan
	stepDone
)

// wizardModel is the Bubble Tea model for the interactive create wizard.
type wizardModel struct {
	step wizardStep

	// collected values
	distro   string
	release  string
	imageURL string
	name     string
	size     string
	ram      string
	cpus     string
	vmuser   string
	vmpass   string
	fwd      []string
	cockpit  bool
	extra    string

	// derived during plan
	url         string
	tag         string
	kind        string
	port        string
	key         string
	pwGenerated bool

	// UI state
	err         string
	ti          textinput.Model
	chooseList  []string // options for a choose sub-menu
	chooseSel   int      // cursor in choose sub-menu
	chooseMulti []bool   // selected flags for multi-select
	chooseDone  bool     // whether the choose sub-menu is finished

	done   bool
	cancel bool
}

var (
	wizTitle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(theme.C(theme.Current.Accent)))
	wizHint     = lipgloss.NewStyle().Foreground(lipgloss.Color(theme.C(theme.Current.Muted))).Italic(true)
	wizError    = lipgloss.NewStyle().Foreground(lipgloss.Color(theme.C(theme.Current.Bad)))
	wizSelected = lipgloss.NewStyle().Foreground(lipgloss.Color(theme.C(theme.Current.Accent))).Bold(true)
	wizNormal   = lipgloss.NewStyle()
)

// Init returns the initial command (focus the text input on the first step that needs it).
func (m wizardModel) Init() tea.Cmd {
	return textinput.Blink
}

// newWizardInput makes a focused text input with the right prompt for a step.
func newWizardInput(prompt, placeholder string) textinput.Model {
	ti := textinput.New()
	ti.Prompt = prompt
	ti.Placeholder = placeholder
	ti.Width = 60
	ti.Focus()
	return ti
}

// textStep reports whether the current step reads free text, so that q is a normal character there.
func (m wizardModel) textStep() bool {
	switch m.step {
	case stepCustomURL, stepName, stepCustomResources, stepCustomPorts, stepCustomExtras, stepUser, stepPassword:
		return true
	}
	return false
}

// stepBack returns the previous step and whether there is one.
func (m wizardModel) stepBack() (wizardStep, bool) {
	switch m.step {
	case stepRelease, stepCustomURL:
		return stepDistro, true
	case stepName:
		if m.imageURL != "" {
			return stepCustomURL, true
		}
		return stepRelease, true
	case stepResources:
		return stepName, true
	case stepCustomResources, stepPorts:
		return stepResources, true
	case stepCustomPorts, stepExtras:
		return stepPorts, true
	case stepCustomExtras, stepUser:
		return stepExtras, true
	case stepPassword:
		return stepUser, true
	case stepPlan:
		return stepPassword, true
	}
	return stepDistro, false
}

// prepareStep moves to a step and sets up the cursor or text input it needs.
func (m *wizardModel) prepareStep(s wizardStep) {
	m.step = s
	switch s {
	case stepDistro:
		m.chooseSel = 0
	case stepRelease:
		m.chooseSel = 0
	case stepCustomURL:
		m.ti = newWizardInput("URL› ", "https://example.com/image.qcow2")
		m.ti.SetValue(m.imageURL)
	case stepName:
		m.ti = newWizardInput("Name› ", "web-dev")
		m.ti.SetValue(m.name)
	case stepResources:
		m.chooseSel = 0
	case stepCustomResources:
		m.ti = newWizardInput("Resources› ", "2 4G 20G")
		m.ti.SetValue(strings.TrimSpace(fmt.Sprintf("%s %s %s", m.cpus, m.ram, m.size)))
	case stepPorts:
		m.chooseList = wizardPortOptions()
		m.chooseMulti = make([]bool, len(m.chooseList))
		m.chooseSel = 0
	case stepCustomPorts:
		m.ti = newWizardInput("Forwards› ", "8080:80, 3000:3000")
	case stepExtras:
		m.chooseSel = 0
	case stepCustomExtras:
		m.ti = newWizardInput("Packages› ", "vim htop")
		m.ti.SetValue(m.extra)
	case stepUser:
		m.ti = newWizardInput("Username› ", "dev")
		m.ti.SetValue(m.vmuser)
	case stepPassword:
		m.ti = newWizardInput("Password› ", "blank = generate")
		m.ti.EchoMode = textinput.EchoPassword
	}
}

// wizardPortOptions are the forwards offered on the ports page; the last one opens a text field.
func wizardPortOptions() []string {
	return []string{"8080:80", "3000:3000", "5173:5173", "5432:5432", "custom..."}
}

// addForward records a forward once.
func (m *wizardModel) addForward(f string) {
	f = strings.TrimSpace(f)
	if f == "" {
		return
	}
	for _, x := range m.fwd {
		if x == f {
			return
		}
	}
	m.fwd = append(m.fwd, f)
}

// collectPorts copies the ticked port choices into the collected forwards.
func (m *wizardModel) collectPorts() {
	for i, on := range m.chooseMulti {
		if on && i < len(m.chooseList) && m.chooseList[i] != "custom..." {
			m.addForward(m.chooseList[i])
		}
	}
}

// Update handles messages for the wizard.
func (m wizardModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c":
			m.cancel = true
			return m, tea.Quit
		case "esc":
			if prev, ok := m.stepBack(); ok {
				m.prepareStep(prev)
				return m, nil
			}
		case "q":
			if !m.textStep() {
				m.cancel = true
				return m, tea.Quit
			}
		}
	}

	switch m.step {
	case stepDistro:
		return m.updateDistro(msg)
	case stepRelease:
		return m.updateRelease(msg)
	case stepName:
		return m.updateName(msg)
	case stepResources:
		return m.updateResources(msg)
	case stepPorts:
		return m.updatePorts(msg)
	case stepExtras:
		return m.updateExtras(msg)
	case stepUser:
		return m.updateUser(msg)
	case stepPassword:
		return m.updatePassword(msg)
	case stepPlan:
		return m.updatePlan(msg)
	}
	return m, nil
}

// ---- step: distro ----

func (m wizardModel) updateDistro(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "enter":
			m.imageURL = ""
			switch m.chooseSel {
			case 0:
				m.distro = "ubuntu"
				m.chooseList = []string{"24.04", "22.04"}
				m.chooseSel = 0
			case 1:
				m.distro = "debian"
				m.chooseList = []string{"13", "12", "11"}
				m.chooseSel = 0
			case 2:
				m.distro = "fedora"
				m.chooseList = []string{"latest", "41", "40", "39"}
				m.chooseSel = 0
			case 3:
				m.distro = "arch"
				m.chooseList = []string{"latest"}
				m.chooseSel = 0
			case 4:
				m.distro = ""
				m.imageURL = ""
				m.prepareStep(stepCustomURL)
				return m, nil
			}
			m.prepareStep(stepRelease)
			return m, nil
		case "up", "k":
			if m.chooseSel > 0 {
				m.chooseSel--
			}
		case "down", "j":
			if m.chooseSel < 4 {
				m.chooseSel++
			}
		}
	}
	return m, nil
}

func (m wizardModel) updateRelease(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "enter":
			if m.distro == "" {
				m.prepareStep(stepCustomURL)
				return m, nil
			}
			if m.chooseSel < len(m.chooseList) {
				m.release = m.chooseList[m.chooseSel]
			}
			m.prepareStep(stepName)
			return m, nil
		case "up", "k":
			if m.chooseSel > 0 {
				m.chooseSel--
			}
		case "down", "j":
			if m.chooseSel < len(m.chooseList)-1 {
				m.chooseSel++
			}
		}
	}
	return m, nil
}

const stepCustomURL = wizardStep(200)

func (m wizardModel) updateCustomURL(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "enter":
			m.imageURL = strings.TrimSpace(m.ti.Value())
			if m.imageURL == "" {
				m.err = "image URL is required"
				return m, nil
			}
			m.err = ""
			m.prepareStep(stepName)
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.ti, cmd = m.ti.Update(msg)
	return m, cmd
}

// ---- step: name ----

func (m wizardModel) updateName(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "enter":
			m.name = m.ti.Value()
			if m.name == "" {
				m.err = "VM name is required"
				return m, nil
			}
			if e := registry.NameError(registry.Base(), m.name); e != "" {
				m.err = "name: " + e
				return m, nil
			}
			m.err = ""
			m.prepareStep(stepResources)
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.ti, cmd = m.ti.Update(msg)
	return m, cmd
}

// ---- step: resources ----

func (m wizardModel) updateResources(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "enter":
			switch m.chooseSel {
			case 0:
				m.cpus = "1"
				m.ram = "2G"
				m.size = "10G"
			case 1:
				m.cpus = "2"
				m.ram = "4G"
				m.size = "20G"
			case 2:
				m.cpus = "4"
				m.ram = "8G"
				m.size = "40G"
			case 3:
				m.prepareStep(stepCustomResources)
				return m, nil
			}
			m.prepareStep(stepPorts)
			return m, nil
		case "up", "k":
			if m.chooseSel > 0 {
				m.chooseSel--
			}
		case "down", "j":
			if m.chooseSel < 3 {
				m.chooseSel++
			}
		}
	}
	return m, nil
}

const stepCustomResources = wizardStep(300)

func (m wizardModel) updateCustomResources(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "enter":
			fields := strings.Fields(m.ti.Value())
			if len(fields) != 3 {
				m.err = "resources: give three values, for example 2 4G 20G"
				return m, nil
			}
			m.cpus, m.ram, m.size = fields[0], fields[1], fields[2]
			m.err = ""
			m.prepareStep(stepPorts)
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.ti, cmd = m.ti.Update(msg)
	return m, cmd
}

// ---- step: ports ----

func (m wizardModel) updatePorts(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "enter":
			if m.chooseSel == len(m.chooseList)-1 {
				m.collectPorts()
				m.prepareStep(stepCustomPorts)
				return m, nil
			}
			if m.chooseSel < len(m.chooseMulti) {
				m.chooseMulti[m.chooseSel] = !m.chooseMulti[m.chooseSel]
			}
		case "up", "k":
			if m.chooseSel > 0 {
				m.chooseSel--
			}
		case "down", "j":
			if m.chooseSel < len(m.chooseList)-1 {
				m.chooseSel++
			}
		case "tab":
			m.collectPorts()
			m.prepareStep(stepExtras)
			return m, nil
		}
	}
	return m, nil
}

const stepCustomPorts = wizardStep(400)

func (m wizardModel) updateCustomPorts(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "enter":
			for _, p := range strings.Split(m.ti.Value(), ",") {
				m.addForward(p)
			}
			m.prepareStep(stepExtras)
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.ti, cmd = m.ti.Update(msg)
	return m, cmd
}

// ---- step: extras ----

func (m wizardModel) updateExtras(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "enter":
			if m.chooseSel == 0 {
				m.cockpit = !m.cockpit
			} else {
				m.prepareStep(stepCustomExtras)
				return m, nil
			}
		case "up", "k":
			if m.chooseSel > 0 {
				m.chooseSel--
			}
		case "down", "j":
			if m.chooseSel < 1 {
				m.chooseSel++
			}
		case "tab":
			m.prepareStep(stepUser)
			return m, nil
		}
	}
	return m, nil
}

const stepCustomExtras = wizardStep(500)

func (m wizardModel) updateCustomExtras(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "enter":
			m.extra = strings.TrimSpace(m.ti.Value())
			m.prepareStep(stepUser)
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.ti, cmd = m.ti.Update(msg)
	return m, cmd
}

// ---- step: user ----

func (m wizardModel) updateUser(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "enter":
			m.vmuser = strings.TrimSpace(m.ti.Value())
			if m.vmuser == "" {
				m.vmuser = "dev"
			}
			m.err = ""
			m.prepareStep(stepPassword)
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.ti, cmd = m.ti.Update(msg)
	return m, cmd
}

// ---- step: password ----

func (m wizardModel) updatePassword(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "enter":
			m.vmpass = m.ti.Value()
			if m.vmpass == "" {
				m.vmpass = randPW()
				m.pwGenerated = true
			}
			m.prepareStep(stepPlan)
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.ti, cmd = m.ti.Update(msg)
	return m, cmd
}

// ---- step: plan ----

func (m wizardModel) updatePlan(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "enter":
			m.done = true
			return m, tea.Quit
		case "c", "C":
			m.cancel = true
			return m, tea.Quit
		}
	}
	return m, nil
}

// View renders the current wizard step.
func (m wizardModel) View() string {
	var b strings.Builder
	b.WriteString(wizTitle.Render("vmgen create — interactive wizard") + "\n\n")

	if m.err != "" {
		b.WriteString(wizError.Render("✗ "+m.err) + "\n\n")
	}

	switch m.step {
	case stepDistro:
		b.WriteString(wizHint.Render("Choose a distribution (arrows to move, enter to pick):\n\n"))
		opts := []string{"ubuntu", "debian", "fedora", "arch", "custom image URL"}
		for i, o := range opts {
			if i == m.chooseSel {
				b.WriteString(wizSelected.Render("› "+o) + "\n")
			} else {
				b.WriteString(wizNormal.Render("  "+o) + "\n")
			}
		}
	case stepRelease:
		if m.distro == "" {
			b.WriteString(wizHint.Render("Custom image URL:\n\n") + m.ti.View() + "\n")
			b.WriteString(wizHint.Render("enter: confirm  ·  esc: back\n"))
		} else {
			b.WriteString(wizHint.Render(fmt.Sprintf("Choose a release for %s:\n\n", m.distro)) + "\n")
			for i, o := range m.chooseList {
				if i == m.chooseSel {
					b.WriteString(wizSelected.Render("› "+o) + "\n")
				} else {
					b.WriteString(wizNormal.Render("  "+o) + "\n")
				}
			}
		}
	case stepName:
		b.WriteString(wizHint.Render("VM name:\n\n") + m.ti.View() + "\n")
		b.WriteString(wizHint.Render("enter: confirm  ·  esc: back\n"))
	case stepResources:
		b.WriteString(wizHint.Render("Choose resources:\n\n"))
		opts := []string{"small  (1 CPU / 2G RAM / 10G disk)", "medium (2 CPU / 4G RAM / 20G disk)", "large  (4 CPU / 8G RAM / 40G disk)", "custom"}
		for i, o := range opts {
			if i == m.chooseSel {
				b.WriteString(wizSelected.Render("› "+o) + "\n")
			} else {
				b.WriteString(wizNormal.Render("  "+o) + "\n")
			}
		}
	case stepCustomResources:
		b.WriteString(wizHint.Render("Custom resources: CPUs, RAM and disk (for example 2 4G 20G), enter to continue:\n\n") + m.ti.View() + "\n")
	case stepPorts:
		b.WriteString(wizHint.Render("Port forwards (space to toggle, tab to continue):\n\n"))
		for i, o := range m.chooseList {
			mark := "○"
			if m.chooseMulti[i] {
				mark = "●"
			}
			prefix := "  "
			if i == m.chooseSel {
				prefix = wizSelected.Render("› ")
			}
			b.WriteString(prefix + mark + " " + o + "\n")
		}
	case stepCustomPorts:
		b.WriteString(wizHint.Render("Custom forwards (HOST:GUEST comma-separated, enter to continue):\n\n") + m.ti.View() + "\n")
	case stepExtras:
		b.WriteString(wizHint.Render("Extras:\n\n"))
		cockpitMark := "○"
		if m.cockpit {
			cockpitMark = "●"
		}
		if m.chooseSel == 0 {
			b.WriteString(wizSelected.Render(fmt.Sprintf("› %s Cockpit web console (https://localhost:9090)\n", cockpitMark)))
		} else {
			b.WriteString(wizNormal.Render(fmt.Sprintf("  %s Cockpit web console (https://localhost:9090)\n", cockpitMark)))
		}
		if m.chooseSel == 1 {
			b.WriteString(wizSelected.Render("› Extra packages...") + "\n")
		} else {
			b.WriteString(wizNormal.Render("  Extra packages...") + "\n")
		}
	case stepCustomExtras:
		b.WriteString(wizHint.Render("Extra packages (space-separated, enter to continue):\n\n") + m.ti.View() + "\n")
	case stepUser:
		b.WriteString(wizHint.Render("Username:\n\n") + m.ti.View() + "\n")
		b.WriteString(wizHint.Render("enter: confirm  ·  esc: back\n"))
	case stepPassword:
		b.WriteString(wizHint.Render("Password (blank = generate one):\n\n") + m.ti.View() + "\n")
		b.WriteString(wizHint.Render("enter: confirm  ·  esc: back\n"))
	case stepPlan:
		b.WriteString(m.planView() + "\n")
		b.WriteString(wizHint.Render("enter: create VM  ·  c: cancel\n"))
	}

	footer := "ctrl+c/q: quit  ·  esc: back"
	if m.textStep() {
		footer = "ctrl+c: quit  ·  esc: back"
	}
	b.WriteString("\n" + wizHint.Render(footer))
	return b.String()
}

// planView renders the plan summary for the final step.
func (m wizardModel) planView() string {
	var b strings.Builder
	b.WriteString(wizTitle.Render("Plan summary") + "\n\n")
	b.WriteString(fmt.Sprintf("  name:      %s\n", m.name))
	b.WriteString(fmt.Sprintf("  distro:    %s\n", m.distro))
	if m.release != "" {
		b.WriteString(fmt.Sprintf("  release:   %s\n", m.release))
	}
	if m.imageURL != "" {
		b.WriteString(fmt.Sprintf("  image:     %s\n", m.imageURL))
	} else {
		image := m.distro
		if m.release != "" {
			image += " " + m.release
		}
		b.WriteString(fmt.Sprintf("  image:     %s\n", image))
	}
	b.WriteString(fmt.Sprintf("  size:      %s\n", m.size))
	b.WriteString(fmt.Sprintf("  ram:       %s\n", m.ram))
	b.WriteString(fmt.Sprintf("  cpus:      %s\n", m.cpus))
	b.WriteString(fmt.Sprintf("  user:      %s\n", m.vmuser))
	port := m.port
	if port == "" {
		port = "auto (SSH forward)"
	}
	b.WriteString(fmt.Sprintf("  port:      %s\n", port))
	if len(m.fwd) > 0 {
		b.WriteString(fmt.Sprintf("  forwards:  %s\n", strings.Join(m.fwd, " ")))
	}
	if m.cockpit {
		b.WriteString("  cockpit:   yes\n")
	}
	if m.extra != "" {
		b.WriteString(fmt.Sprintf("  packages:  %s\n", m.extra))
	}
	b.WriteString(fmt.Sprintf("  password:  %s", m.vmpass))
	if m.pwGenerated {
		b.WriteString("  (generated)")
	}
	b.WriteString("\n")
	return b.String()
}

// runWizard runs the interactive create wizard and then calls cmdCreate with the collected flags.
func runWizard(args []string) error {
	m := wizardModel{
		step:      stepDistro,
		chooseSel: 0,
		distro:    "ubuntu",
		release:   "",
		name:      "",
		size:      "20G",
		ram:       "4G",
		cpus:      "2",
		vmuser:    "dev",
		vmpass:    "",
		cockpit:   false,
		extra:     "",
		err:       "",
	}
	m.prepareStep(stepDistro)

	p := tea.NewProgram(m, tea.WithOutput(os.Stderr), tea.WithInput(os.Stdin))
	final, err := p.Run()
	if err != nil {
		return err
	}

	wm := final.(wizardModel)
	if wm.cancel || !wm.done {
		ui.Info("cancelled")
		return nil
	}

	var flags []string
	if wm.imageURL != "" {
		flags = append(flags, "-i", wm.imageURL)
	} else {
		flags = append(flags, "-d", wm.distro)
		if wm.release != "" {
			flags = append(flags, "-R", wm.release)
		}
	}
	flags = append(flags, "-n", wm.name)
	flags = append(flags, "-s", wm.size)
	flags = append(flags, "-r", wm.ram)
	flags = append(flags, "-c", wm.cpus)
	flags = append(flags, "-u", wm.vmuser)
	if wm.vmpass != "" {
		flags = append(flags, "-P", wm.vmpass)
	}
	for _, f := range wm.fwd {
		flags = append(flags, "-f", f)
	}
	if wm.cockpit {
		flags = append(flags, "--cockpit")
	}
	if wm.extra != "" {
		flags = append(flags, "-e", wm.extra)
	}
	flags = append(flags, "-y")

	return cmdCreate(flags)
}
