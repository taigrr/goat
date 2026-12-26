package goat

import (
	"github.com/taigrr/goat/check"
	"github.com/taigrr/goat/conform"
)

// Result.Status values.
const (
	StatusOK             = check.StatusOK
	StatusInvariant      = check.StatusInvariant
	StatusInvariantInit  = check.StatusInvariantInit
	StatusDeadlock       = check.StatusDeadlock
	StatusActionProperty = check.StatusActionProperty
	StatusLiveness       = check.StatusLiveness
	StatusAssumption     = check.StatusAssumption
	StatusError          = check.StatusError
	StatusIncomplete     = check.StatusIncomplete
	StatusSetupError     = "setup-error"
	StatusStateLimit     = check.StatusStateLimit
)

// ConformResult.Status values (ConformResult can also report StatusSetupError).
const (
	ConformStatusConforms   = conform.StatusConforms
	ConformStatusMismatch   = conform.StatusMismatch
	ConformStatusTraceError = conform.StatusTraceError
	ConformStatusLimit      = conform.StatusLimit
	ConformStatusInvariant  = conform.StatusInvariant
)

// DefaultConformLimit is the candidate limit Conform uses when ConformOptions.Limit is 0.
const DefaultConformLimit = conform.DefaultLimit
