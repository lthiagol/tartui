package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"tartui/internal/config"
	"tartui/internal/manager"
)

// The results of the lookups that run before an action.

// resumeCheck is what Unsuspend needs before it starts a VM.
type resumeCheck struct {
	err   error
	mode  string // the mode the VM was last started with, when saved is set
	saved bool
}

// bootChoices is what Start and Restart need before they ask for a profile.
type bootChoices struct {
	profiles []config.Profile
	warns    []string
	def      string
	reason   string
}

// budgetCheck is the host budget for a boot.
type budgetCheck struct {
	budget manager.Budget
	err    error
}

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
		m.setNotes(name)
		return m.refreshNow()
	case actRefresh:
		return m.refreshNow()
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
		return lookup(m, func(mg *manager.Manager) []string {
			return mg.SuspendWarnings(name)
		}, func(m Model, warns []string) (Model, tea.Cmd) {
			title := "Suspend " + name + "?"
			if len(warns) > 0 {
				title = strings.Join(warns, "\n") + "\n" + title
			}
			return m.confirm(title, true, func(m Model) (Model, tea.Cmd) {
				return m.busy("Suspending "+name+"...", func(mg *manager.Manager) error {
					return mg.Suspend(name)
				})
			})
		})
	case actUnsuspend:
		return lookup(m, func(mg *manager.Manager) resumeCheck {
			c := resumeCheck{err: mg.CheckResume(name)}
			c.mode, c.saved = mg.SavedMode(name)
			return c
		}, func(m Model, c resumeCheck) (Model, tea.Cmd) {
			if c.err != nil {
				m.setNotes(name, c.err.Error())
				return m.toActions()
			}
			if c.saved {
				return m.busy("Starting "+name+"...", func(mg *manager.Manager) error {
					return mg.Start(name, c.mode)
				})
			}
			return m.modePrompt(name, func(m Model, mode string) (Model, tea.Cmd) {
				return m.busy("Starting "+name+"...", func(mg *manager.Manager) error {
					return mg.Start(name, mode)
				})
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

// bootFlow looks up the profiles, asks for one and a display mode, checks the
// host budget, and then calls next. Used by Start and Restart. The profile
// file's warnings stay on the prompts until the flow ends.
func (m Model) bootFlow(next func(m Model, profile config.Profile, mode string) (Model, tea.Cmd)) (Model, tea.Cmd) {
	name := m.cur.Name
	return lookup(m, func(mg *manager.Manager) bootChoices {
		profiles, warns := mg.Profiles()
		def, reason := mg.DefaultProfile(name, profiles)
		return bootChoices{profiles: profiles, warns: warns, def: def, reason: reason}
	}, func(m Model, c bootChoices) (Model, tea.Cmd) {
		m.warns = c.warns
		var opts []option
		cursor := 0
		for i, p := range c.profiles {
			tag := ""
			if p.Name == c.def {
				cursor = i
				tag = "  (" + c.reason + ")"
			}
			label := fmt.Sprintf("%-8s %s%s", p.Name,
				manager.ResourceLabel(p.CPUs, p.MemBytes()), tag)
			opts = append(opts, option{label, p.Name})
		}

		return m.choose(name+"  ·  resources for this boot", opts, cursor, scrActions,
			func(m Model, profileName string) (Model, tea.Cmd) {
				var profile config.Profile
				for _, p := range c.profiles {
					if p.Name == profileName {
						profile = p
					}
				}
				return m.modePrompt(name, func(m Model, mode string) (Model, tea.Cmd) {
					return lookup(m, func(mg *manager.Manager) budgetCheck {
						b, err := mg.CheckBudget(name, profile.CPUs, profile.MemBytes())
						return budgetCheck{budget: b, err: err}
					}, func(m Model, bc budgetCheck) (Model, tea.Cmd) {
						if bc.err != nil {
							m.setNotes(name, bc.err.Error())
							return m.toActions()
						}
						if !bc.budget.Over {
							return next(m, profile, mode)
						}
						return m.confirm(bc.budget.Message()+"\nStart "+name+" anyway?", false, func(m Model) (Model, tea.Cmd) {
							return next(m, profile, mode)
						})
					})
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
