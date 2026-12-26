// Package config holds tenants and host definitions.
package config

import (
	"errors"
	"regexp"
)

// DefaultTenant is used when no tenant was chosen yet.
const DefaultTenant = "global"

// legacyDefaultTenant is the default tenant of sx <= 0.2.
const legacyDefaultTenant = "default"

var (
	tenantRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	hostRe   = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]{0,62}$`)
	safeRe   = regexp.MustCompile(`^[^\s"'\\#\x00-\x1f\x7f]+$`)
	groupRe  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,32}$`)

	ErrNotFound = errors.New("not found")
)
