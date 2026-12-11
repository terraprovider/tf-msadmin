// Package pol is an in-memory stand-in for the cmdlet bindings of a name-keyed
// object with members, used next to package svc to exercise a generated
// resource whose Create follows New-* with a Set-* (see genframework
// Resource.SetAfterCreate). The caller chooses the identity of a policy, and
// New-Policy returns no object, as the cmdlets of some services do. Its members
// are read and replaced by cmdlets of their own. Calls records the order of the
// cmdlets.
package pol

import (
	"context"
	"sync"
)

// Result is what every cmdlet returns.
type Result struct{ Value []map[string]any }

type NewPolicyParams struct{ Identity string }

type GetPolicyParams struct{ Identity string }

type SetPolicyParams struct {
	Identity string
	Notes    string
}

type RemovePolicyParams struct{ Identity string }

type GetPolicyMemberParams struct{ Identity string }

type UpdatePolicyMemberParams struct {
	Identity string
	Members  []string
}

type Service struct {
	mu       sync.Mutex
	policies map[string]map[string]any
	// SetErr, while set, fails every Set-Policy.
	SetErr error
	// GetErr, while set, fails every Get-Policy and Get-PolicyMember.
	GetErr error
	// Calls are the cmdlets received, in order.
	Calls []string
}

func (s *Service) NewPolicy(_ context.Context, p NewPolicyParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls = append(s.Calls, "New-Policy")
	if s.policies == nil {
		s.policies = map[string]map[string]any{}
	}
	s.policies[p.Identity] = map[string]any{"Identity": "Tag:" + p.Identity, "Guid": "guid-" + p.Identity, "Notes": ""}
	return Result{}, nil
}

func (s *Service) GetPolicy(_ context.Context, p GetPolicyParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls = append(s.Calls, "Get-Policy")
	if s.GetErr != nil {
		return Result{}, s.GetErr
	}
	pol := s.policies[p.Identity]
	if pol == nil {
		return Result{}, nil
	}
	out := map[string]any{}
	for k, v := range pol {
		out[k] = v
	}
	return Result{Value: []map[string]any{out}}, nil
}

func (s *Service) SetPolicy(_ context.Context, p SetPolicyParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls = append(s.Calls, "Set-Policy")
	if s.SetErr != nil {
		return Result{}, s.SetErr
	}
	if pol := s.policies[p.Identity]; pol != nil && p.Notes != "" {
		pol["Notes"] = p.Notes
	}
	return Result{}, nil
}

func (s *Service) RemovePolicy(_ context.Context, p RemovePolicyParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls = append(s.Calls, "Remove-Policy")
	delete(s.policies, p.Identity)
	return Result{}, nil
}

func (s *Service) GetPolicyMember(_ context.Context, p GetPolicyMemberParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls = append(s.Calls, "Get-PolicyMember")
	if s.GetErr != nil {
		return Result{}, s.GetErr
	}
	out := Result{Value: []map[string]any{}}
	if pol := s.policies[p.Identity]; pol != nil {
		members, _ := pol["members"].([]string)
		for _, m := range members {
			out.Value = append(out.Value, map[string]any{"Name": m})
		}
	}
	return out, nil
}

func (s *Service) UpdatePolicyMember(_ context.Context, p UpdatePolicyMemberParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls = append(s.Calls, "Update-PolicyMember")
	if pol := s.policies[p.Identity]; pol != nil {
		pol["members"] = append([]string{}, p.Members...)
	}
	return Result{}, nil
}
