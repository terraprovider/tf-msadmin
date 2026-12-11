// Package api is an in-memory stand-in for cmdlet bindings, used to exercise a
// generated resource with create-time attributes of every type (see
// genframework Attribute.Replace, WriteOnly and DataSourceReads). It returns
// Label as "<label>_<guid>", the way Exchange returns a unified group's Name,
// and never returns the other write-only values.
package api

import (
	"context"
	"errors"
	"sort"
	"sync"
)

// ErrNotFound is what a cmdlet returns for a vault that does not exist.
var ErrNotFound = errors.New("the vault couldn't be found")

// Result is what every cmdlet returns.
type Result struct{ Value []map[string]any }

type NewVaultParams struct {
	Name      string
	Notes     string
	Region    string
	Zone      string
	Secret    string
	CopyOwner bool
	Quota     int64
	Owners    []string
	Label     string
	Alias     string
}

type GetVaultParams struct{ Identity string }

type SetVaultParams struct {
	Identity string
	Notes    string
	Alias    string
}

type RemoveVaultParams struct{ Identity string }

// Service holds vaults by name. Gets counts GetVault calls.
type Service struct {
	mu     sync.Mutex
	vaults map[string]map[string]any
	Gets   int
}

func (s *Service) NewVault(_ context.Context, p NewVaultParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.vaults == nil {
		s.vaults = map[string]map[string]any{}
	}
	guid := "g-" + p.Name
	v := map[string]any{"Identity": p.Name, "Guid": guid, "Name": p.Name, "Notes": p.Notes, "Region": p.Region, "Zone": p.Zone}
	if p.Label != "" {
		v["Label"] = p.Label + "_" + guid
	}
	if p.Alias != "" {
		v["Alias"] = p.Alias + "@vault"
	}
	s.vaults[p.Name] = v
	return Result{Value: []map[string]any{copyOf(v)}}, nil
}

// GetVault returns the vault with the identity, or every vault without one.
func (s *Service) GetVault(_ context.Context, p GetVaultParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Gets++
	if p.Identity == "" {
		names := make([]string, 0, len(s.vaults))
		for n := range s.vaults {
			names = append(names, n)
		}
		sort.Strings(names)
		var all []map[string]any
		for _, n := range names {
			all = append(all, copyOf(s.vaults[n]))
		}
		return Result{Value: all}, nil
	}
	v, ok := s.vaults[p.Identity]
	if !ok {
		return Result{}, ErrNotFound
	}
	return Result{Value: []map[string]any{copyOf(v)}}, nil
}

func (s *Service) SetVault(_ context.Context, p SetVaultParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.vaults[p.Identity]
	if !ok {
		return Result{}, ErrNotFound
	}
	if p.Notes != "" {
		v["Notes"] = p.Notes
	}
	if p.Alias != "" {
		v["Alias"] = p.Alias + "@vault"
	}
	return Result{}, nil
}

func (s *Service) RemoveVault(_ context.Context, p RemoveVaultParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.vaults, p.Identity)
	return Result{}, nil
}

func copyOf(v map[string]any) map[string]any {
	c := make(map[string]any, len(v))
	for k, x := range v {
		c[k] = x
	}
	return c
}
