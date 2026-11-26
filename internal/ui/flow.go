package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"tartui/internal/config"
	"tartui/internal/manager"
)

// actionsFor lists what a VM in this state can do.
func actionsFor(state string) []string {
	var out []string
	switch state {
	case "running":
		out = []string{actStop, actRestart, actSuspend, actKill}
	case "suspended":
		out = []string{actUnsuspend, actStop, actKill}
	case "stopped":
		out = []string{actStart}
	default:
		out = []string{actRefresh, actKill}
	}
	return append(out, actBack)
}

// act starts the flow for a menu entry.
func (m Model) act(action string) (Model, tea.Cmd) {
	name := m.cur.Name
	switch action {
	case actBack:
		m.screen = scrList
		return m, m.refreshCmd()
	case actRefresh:
		return m, m.refreshCmd()
	case actStart:
		return m.bootFlow(func(m Model, profile config.Profile, mode string) (Model, tea.Cmd) {
			return m.busy("Starting "+name+"...", func(mg *manager.Manager) error {
				if err := mg.ApplyProfile(name, profile.Name); err != nil {
					return err
				}
				return mg.Start(name, mode)
			})
		})
	case actRestart:
		state := m.cur.State
		return m.bootFlow(func(m Model, profile config.Profile, mode string) (Model, tea.Cmd) {
			return m.confirm("Restart "+name+"?", true, func(m Model) (Model, tea.Cmd) {
				return m.busy("Restarting "+name+"...", func(mg *manager.Manager) error {
					if err := mg.Stop(name, state); err != nil {
						return err
					}
					if err := mg.ApplyProfile(name, profile.Name); err != nil {
						return err
					}
					return mg.Start(name, mode)
				})
			})
		})
	case actStop:
		state := m.cur.State
		return m.confirm("Shut down "+name+"?", true, func(m Model) (Model, tea.Cmd) {
			return m.busy("Shutting down "+name+"...", func(mg *manager.Manager) error {
				return mg.Stop(name, state)
			})
		})
	case actSuspend:
		title := "Suspend " + name + "?"
		if warns := m.mgr.SuspendWarnings(name); len(warns) > 0 {
			title = strings.Join(warns, "\n") + "\n" + title
		}
		return m.confirm(title, true, func(m Model) (Model, tea.Cmd) {
			return m.busy("Suspending "+name+"...", func(mg *manager.Manager) error {
				return mg.Suspend(name)
			})
		})
	case actUnsuspend:
		if err := m.mgr.CheckResume(name); err != nil {
			m.notes = []string{err.Error()}
			return m, nil
		}
		if mode, ok := m.mgr.SavedMode(name); ok {
			return m.busy("Starting "+name+"...", func(mg *manager.Manager) error {
				return mg.Start(name, mode)
			})
		}
		return m.modePrompt(name, func(m Model, mode string) (Model, tea.Cmd) {
			return m.busy("Starting "+name+"...", func(mg *manager.Manager) error {
				return mg.Start(name, mode)
			})
		})
	case actKill:
		return m.confirm("Force kill "+name+"?", true, func(m Model) (Model, tea.Cmd) {
			return m.busy("Killing "+name+"...", func(mg *manager.Manager) error {
				return mg.ForceKill(name)
			})
		})
	}
	return m, nil
}

// bootFlow asks for a profile and a display mode, checks the host budget, and
// then calls next. Used by Start and Restart.
func (m Model) bootFlow(next func(m Model, profile config.Profile, mode string) (Model, tea.Cmd)) (Model, tea.Cmd) {
	name := m.cur.Name
	profiles, warns := m.mgr.Profiles()
	m.notes = warns

	def, reason := m.mgr.DefaultProfile(name, profiles)
	var opts []option
	cursor := 0
	for i, p := range profiles {
		tag := ""
		if p.Name == def {
			cursor = i
			tag = "  (" + reason + ")"
		}
		label := fmt.Sprintf("%-8s %s%s", p.Name,
			manager.ResourceLabel(p.CPUs, p.MemBytes()), tag)
		opts = append(opts, option{label, p.Name})
	}

	return m.choose(name+"  ·  resources for this boot", opts, cursor, scrActions,
		func(m Model, profileName string) (Model, tea.Cmd) {
			var profile config.Profile
			for _, p := range profiles {
				if p.Name == profileName {
					profile = p
				}
			}
			return m.modePrompt(name, func(m Model, mode string) (Model, tea.Cmd) {
				b, err := m.mgr.CheckBudget(name, profile.CPUs, profile.MemBytes())
				if err != nil {
					m.notes = []string{err.Error()}
					return m.toActions()
				}
				if !b.Over {
					return next(m, profile, mode)
				}
				return m.confirm(b.Message()+"\nStart "+name+" anyway?", false, func(m Model) (Model, tea.Cmd) {
					return next(m, profile, mode)
				})
			})
		})
}

// modePrompt asks for headless or window, then calls next.
func (m Model) modePrompt(name string, next func(m Model, mode string) (Model, tea.Cmd)) (Model, tea.Cmd) {
	return m.choose(name+"  ·  display is fixed until the next boot",
		[]option{{"Headless", modeHeadless}, {"With window", modeWindow}}, 0, scrActions,
		func(m Model, v string) (Model, tea.Cmd) { return next(m, v) })
}
