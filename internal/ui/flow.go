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
	switch state {
	case "running":
		return []string{actStop, actRestart, actSuspend, actKill}
	case "suspended":
		return []string{actUnsuspend, actStop, actKill}
	case "stopped":
		return []string{actStart}
	}
	return []string{actRefresh, actKill}
}

// act starts the flow for an action.
func (m Model) act(action string) (Model, tea.Cmd) {
	name := m.cur.Name
	m.ch, m.steps = prompt{}, nil
	switch action {
	case actRefresh:
		return m.refreshNow()
	case actStart:
		return m.bootFlow(actStart, func(m Model, profile config.Profile, mode string) (Model, tea.Cmd) {
			return m.busy("Starting "+name+"...", "started", func(mg *manager.Manager) error {
				if err := mg.ApplyProfile(name, profile.Name); err != nil {
					return err
				}
				return mg.Start(name, mode)
			})
		})
	case actRestart:
		return m.bootFlow(actRestart, func(m Model, profile config.Profile, mode string) (Model, tea.Cmd) {
			return m.confirm(actRestart, "Restart "+name+"?", true, func(m Model) (Model, tea.Cmd) {
				state := m.cur.State // as it is when confirmed, not when the flow began
				return m.busy("Restarting "+name+"...", "restarted", func(mg *manager.Manager) error {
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
		return m.confirm(actStop, "Shut down "+name+"?", true, func(m Model) (Model, tea.Cmd) {
			state := m.cur.State // as it is when confirmed, not when the flow began
			return m.busy("Shutting down "+name+"...", "stopped", func(mg *manager.Manager) error {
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
			return m.confirm(actSuspend, title, true, func(m Model) (Model, tea.Cmd) {
				return m.busy("Suspending "+name+"...", "suspended", func(mg *manager.Manager) error {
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
				return m.busy("Starting "+name+"...", "resumed", func(mg *manager.Manager) error {
					return mg.Start(name, c.mode)
				})
			}
			return m.modePrompt(actUnsuspend, func(m Model, mode string) (Model, tea.Cmd) {
				return m.busy("Starting "+name+"...", "resumed", func(mg *manager.Manager) error {
					return mg.Start(name, mode)
				})
			})
		})
	case actKill:
		return m.confirm(actKill, "Force kill "+name+"?", true, func(m Model) (Model, tea.Cmd) {
			return m.busy("Killing "+name+"...", "killed", func(mg *manager.Manager) error {
				return mg.ForceKill(name)
			})
		})
	}
	return m, nil
}

// bootFlow looks up the profiles, asks for one and a display mode, checks the
// host budget, and then calls next. Used by Start and Restart. The profile
// file's warnings stay on the prompts until the flow ends.
func (m Model) bootFlow(flow string, next func(m Model, profile config.Profile, mode string) (Model, tea.Cmd)) (Model, tea.Cmd) {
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
				tag = "(" + c.reason + ")"
			}
			opts = append(opts, option{
				label: fmt.Sprintf("%-8s %s", p.Name, manager.ResourceLabel(p.CPUs, p.MemBytes())),
				value: p.Name,
				tag:   tag,
			})
		}
		return m.ask(prompt{
			flow:  flow,
			step:  "Profile",
			title: "Resources for this boot",
			opts:  opts,
			list:  listView{cursor: cursor},
			next: func(m Model, profileName string) (Model, tea.Cmd) {
				var profile config.Profile
				for _, p := range c.profiles {
					if p.Name == profileName {
						profile = p
					}
				}
				return m.modePrompt(flow, func(m Model, mode string) (Model, tea.Cmd) {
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
						return m.confirm(flow, bc.budget.Message()+"\nStart "+name+" anyway?", false, func(m Model) (Model, tea.Cmd) {
							return next(m, profile, mode)
						})
					})
				})
			},
		})
	})
}

// modePrompt asks for headless or window, then calls next.
func (m Model) modePrompt(flow string, next func(m Model, mode string) (Model, tea.Cmd)) (Model, tea.Cmd) {
	return m.ask(prompt{
		flow:  flow,
		step:  "Display",
		title: "Display is fixed until the next boot",
		opts:  []option{{label: "Headless", value: modeHeadless}, {label: "With window", value: modeWindow}},
		next:  func(m Model, v string) (Model, tea.Cmd) { return next(m, v) },
	})
}

// confirm asks yes/no as the last step of a flow. Only "Yes" runs next; anything
// else returns to the actions.
func (m Model) confirm(flow, title string, defaultYes bool, next func(m Model) (Model, tea.Cmd)) (Model, tea.Cmd) {
	cursor := 0
	if !defaultYes {
		cursor = 1
	}
	return m.ask(prompt{
		flow:  flow,
		step:  "Confirm",
		title: title,
		opts:  []option{{label: "Yes", value: yes}, {label: "No", value: no}},
		list:  listView{cursor: cursor},
		next: func(m Model, v string) (Model, tea.Cmd) {
			if v == yes {
				return next(m)
			}
			return m.toActions()
		},
	})
}

// ask shows p as the next step of the flow. The step it replaces is kept on a
// stack, so esc goes back to it with the choice made on it still selected.
func (m Model) ask(p prompt) (Model, tea.Cmd) {
	if m.ch.step != "" {
		m.steps = append(append([]prompt(nil), m.steps...), m.ch)
	}
	m.ch = p
	m.mode = dPrompt
	return m, nil
}

// back goes back one step of the flow, or to the actions from its first step.
func (m Model) back() (Model, tea.Cmd) {
	n := len(m.steps)
	if n == 0 {
		return m.toActions()
	}
	m.ch = m.steps[n-1]
	m.steps = m.steps[:n-1]
	m.mode = dPrompt
	return m, nil
}

// toActions shows the actions for the current VM's state. Leaving a flow for
// them ends the flow's warnings and prompts.
func (m Model) toActions() (Model, tea.Cmd) {
	m.mode = dActions
	m.warns = nil
	m.ch, m.steps = prompt{}, nil
	m.setCur(m.cur)
	return m, nil
}
