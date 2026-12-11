// Package api is an in-memory stand-in for cmdlet bindings, used to exercise a
// generated resource whose calls carry switches (see genframework Op.Switches).
// It keeps the rule the Bypass switch is for: only a manager of a team may
// change it, replace its members or remove it, and a caller who is none has to
// send -Bypass. Calls records every cmdlet received and whether it carried
// the switch.
package api

import (
	"context"
	"errors"
	"sync"
)

// ErrNotManager is what a caller who is no manager gets without -Bypass.
var ErrNotManager = errors.New("this operation can only be performed by a manager of the team")

// ErrNotFound is what a cmdlet returns for a team that does not exist.
var ErrNotFound = errors.New("the team couldn't be found")

// Result is what every cmdlet returns.
type Result struct{ Value []map[string]any }

type NewTeamParams struct {
	Name    string
	Notes   string
	Members []string
	Bypass  *bool
	Quiet   bool
}

type GetTeamParams struct{ Identity string }

type SetTeamParams struct {
	Identity string
	Notes    string
	Bypass   *bool
}

type RemoveTeamParams struct {
	Identity string
	Bypass   *bool
}

type GetTeamMemberParams struct{ Identity string }

type UpdateTeamMemberParams struct {
	Identity string
	Members  []string
	Bypass   *bool
}

// Call is one cmdlet the service received.
type Call struct {
	Cmdlet string
	Bypass bool // it carried -Bypass
	Quiet  bool // it carried -Quiet
}

type Service struct {
	mu    sync.Mutex
	teams map[string]map[string]any
	// Manager: the caller manages every team and needs no -Bypass.
	Manager bool
	// CheckNew applies the manager rule to New-Team as well.
	CheckNew bool
	// Fail makes a cmdlet fail with the given error before any other check.
	Fail map[string]error
	// BypassErr, while set, fails every call that carries -Bypass, as for a
	// caller who may not use the switch.
	BypassErr error
	Calls     []Call
}

// check records the call and returns the error it fails with, if any.
func (s *Service) check(cmdlet string, bypass *bool, quiet, managerRule bool) error {
	on := bypass != nil && *bypass
	s.Calls = append(s.Calls, Call{Cmdlet: cmdlet, Bypass: on, Quiet: quiet})
	switch {
	case s.Fail[cmdlet] != nil:
		return s.Fail[cmdlet]
	case on && s.BypassErr != nil:
		return s.BypassErr
	case managerRule && !s.Manager && !on:
		return ErrNotManager
	}
	return nil
}

func (s *Service) NewTeam(_ context.Context, p NewTeamParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check("New-Team", p.Bypass, p.Quiet, s.CheckNew); err != nil {
		return Result{}, err
	}
	if s.teams == nil {
		s.teams = map[string]map[string]any{}
	}
	s.teams[p.Name] = map[string]any{"Identity": p.Name, "Guid": "guid-" + p.Name, "Name": p.Name, "Notes": p.Notes, "members": append([]string{}, p.Members...)}
	return Result{Value: []map[string]any{s.copyOf(p.Name)}}, nil
}

func (s *Service) GetTeam(_ context.Context, p GetTeamParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls = append(s.Calls, Call{Cmdlet: "Get-Team"})
	if s.teams[p.Identity] == nil {
		return Result{}, nil
	}
	return Result{Value: []map[string]any{s.copyOf(p.Identity)}}, nil
}

func (s *Service) SetTeam(_ context.Context, p SetTeamParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check("Set-Team", p.Bypass, false, true); err != nil {
		return Result{}, err
	}
	t := s.teams[p.Identity]
	if t == nil {
		return Result{}, ErrNotFound
	}
	if p.Notes != "" {
		t["Notes"] = p.Notes
	}
	return Result{}, nil
}

func (s *Service) RemoveTeam(_ context.Context, p RemoveTeamParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check("Remove-Team", p.Bypass, false, true); err != nil {
		return Result{}, err
	}
	if s.teams[p.Identity] == nil {
		return Result{}, ErrNotFound
	}
	delete(s.teams, p.Identity)
	return Result{}, nil
}

func (s *Service) GetTeamMember(_ context.Context, p GetTeamMemberParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls = append(s.Calls, Call{Cmdlet: "Get-TeamMember"})
	t := s.teams[p.Identity]
	if t == nil {
		return Result{}, ErrNotFound
	}
	out := Result{Value: []map[string]any{}}
	for _, m := range t["members"].([]string) {
		out.Value = append(out.Value, map[string]any{"Name": m})
	}
	return out, nil
}

func (s *Service) UpdateTeamMember(_ context.Context, p UpdateTeamMemberParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check("Update-TeamMember", p.Bypass, false, true); err != nil {
		return Result{}, err
	}
	t := s.teams[p.Identity]
	if t == nil {
		return Result{}, ErrNotFound
	}
	t["members"] = append([]string{}, p.Members...)
	return Result{}, nil
}

// Exists reports whether the team is still there.
func (s *Service) Exists(identity string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.teams[identity] != nil
}

func (s *Service) copyOf(identity string) map[string]any {
	out := map[string]any{}
	for k, v := range s.teams[identity] {
		if k != "members" {
			out[k] = v
		}
	}
	return out
}
