// Package clients mirrors the provider-side clients contract for the fixture.
package clients

import "github.com/terraprovider/tf-msadmin/genframework/internal/replacetest/api"

type Client struct {
	Svc *api.Service
}
