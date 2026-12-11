// Package api is a stand-in for cmdlet bindings, used to compile a generated
// resource with create-time attributes of every type (see genframework
// Attribute.Replace and WriteOnly). The plan test never calls it.
package api

import (
	"context"
	"errors"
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
}

type GetVaultParams struct{ Identity string }

type SetVaultParams struct {
	Identity string
	Notes    string
}

type RemoveVaultParams struct{ Identity string }

// Service holds no vaults: every read finds none.
type Service struct{}

func (s *Service) NewVault(context.Context, NewVaultParams) (Result, error) { return Result{}, nil }

func (s *Service) GetVault(context.Context, GetVaultParams) (Result, error) {
	return Result{}, ErrNotFound
}

func (s *Service) SetVault(context.Context, SetVaultParams) (Result, error) { return Result{}, nil }

func (s *Service) RemoveVault(context.Context, RemoveVaultParams) (Result, error) {
	return Result{}, nil
}
